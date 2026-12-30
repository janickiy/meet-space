"""Installer and upgrade regression checks; never deploy applications or contact Docker."""

import importlib.util
import json
import os
from contextlib import ExitStack
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest
from unittest import mock


ROOT = Path(__file__).resolve().parents[2]


# load загружает модуль установщика из файла под указанным именем.
#
# @args
#   - name: имя загружаемого модуля.
#   - path: путь к скрипту.
def load(name, path):
    spec = importlib.util.spec_from_file_location(name, ROOT / path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


wizard = load('wizard', 'scripts/install/wizard.py')
source = load('source_installer', 'scripts/install/from-source.py')
images = load('images_installer', 'scripts/install/from-images.py')
legacy = load('legacy_retirement', 'scripts/install/retire-legacy-services.py')
SERVICES = {'api', 'media-worker', 'record-worker', 'product-worker', 'frontend', 'minio',
            'postgres', 'redis', 'coturn', 'proxy', 'prometheus'}


class ServiceInventoryTest(unittest.TestCase):
    # setUp создаёт временный каталог установки и тестовый манифест служб.
    def setUp(self):
        self.scratch = tempfile.TemporaryDirectory(prefix='meetspace-inventory-')
        self.addCleanup(self.scratch.cleanup)
        self.root = Path(self.scratch.name)
        (self.root / 'config').mkdir()
        self.manifest = {'version': 'v0.0.0-test', 'deploymentLayout': 'hardened-shared-host',
                         'images': {name: 'sha256:' + '1' * 64 for name in SERVICES}}

    # Сверяет перечни служб в исходных и релизных конфигурациях.
    def test_inventories_match_source_and_release_layouts(self):
        self.assertEqual(source.SERVICES, SERVICES)
        wizard.validate_service_inventory(self.manifest)
        classic = {**self.manifest, 'deploymentLayout': 'classic',
                   'images': {**self.manifest['images'], 'grafana': 'sha256:' + '2' * 64}}
        wizard.validate_service_inventory(classic)
        for layout, expected in (('classic', SERVICES | {'grafana'}), ('hardened-shared-host', SERVICES)):
            result = subprocess.check_output(['bash', '-c', 'source "$1/scripts/release/common.sh"; '
                                              'select_release_services "$2"; printf "%s\\n" "${RELEASE_SERVICES[@]}"',
                                              'test', str(ROOT), layout], text=True)
            self.assertEqual(set(result.splitlines()), expected)

    # Проверяет отклонение устаревших и неполных пакетов без смены их меток.
    def test_old_or_incomplete_package_is_not_relabelled(self):
        for old in ({name: ref for name, ref in self.manifest['images'].items() if name != 'record-worker'},
                    {**self.manifest['images'], 'worker': 'sha256:' + '3' * 64},
                    {**self.manifest['images'], 'rabbitmq': 'sha256:' + '3' * 64},
                    {**self.manifest['images'], 'live-worker': 'sha256:' + '4' * 64}):
            with self.assertRaisesRegex(RuntimeError, 'record-worker'):
                wizard.validate_service_inventory({**self.manifest, 'images': old})
        with self.assertRaises(RuntimeError):
            wizard.validate_service_inventory({**self.manifest, 'deploymentLayout': 'unexpected'})

    # Проверяет, что скрипт выпуска отклоняет лишние образы.
    @unittest.skipUnless(shutil.which('jq'), 'jq is unavailable')
    def test_shell_inventory_check_rejects_extra_images(self):
        path = self.root / 'manifest.json'
        script = ('source "$1/scripts/release/common.sh"; select_release_services hardened-shared-host; '
                  'RELEASE_MANIFEST="$2"; verify_service_inventory')
        path.write_text(json.dumps(self.manifest))
        good = subprocess.run(['bash', '-c', script, 'test', str(ROOT), str(path)], capture_output=True)
        self.assertEqual(good.returncode, 0, good.stderr)
        path.write_text(json.dumps({**self.manifest, 'images': {**self.manifest['images'], 'worker': 'old'}}))
        bad = subprocess.run(['bash', '-c', script, 'test', str(ROOT), str(path)], capture_output=True)
        self.assertNotEqual(bad.returncode, 0)
        self.assertIn(b'record-worker', bad.stderr)

    # Проверяет отсутствие удалённых параметров провайдера в примерах конфигурации.
    def test_examples_have_no_removed_provider_configuration(self):
        for filename in ('.env.example', '.env.production.example', '.env.staging.example'):
            keys = [line.split('=', 1)[0] for line in (ROOT / filename).read_text().splitlines() if '=' in line]
            for key in keys:
                self.assertFalse(key.startswith(('LIVE_', 'TRANSCRIPTION_', 'STT_', 'AI_', 'EMBEDDING', 'RABBIT_MQ_')),
                                 (filename, key))
                self.assertNotIn(key, ('MEETING_ANALYTICS_ENABLED', 'PRODUCT_TEMP_PATH',
                                      'PRODUCT_MAX_REPROCESS', 'PRODUCT_REPROCESS_COOLDOWN',
                                      'WORKER_INTERNAL_URL', 'WORKER_INTERNAL_SECRET',
                                      'WEBRTC_UDP_PORT', 'WEBRTC_TCP_PORT', 'WEBRTC_NAT_IPS'))
            self.assertIn('WEBRTC_ICE_SERVERS_JSON', keys)
        self.assertNotIn('ffmpeg', (ROOT / 'dockers/product-worker/Dockerfile').read_text().lower())
        self.assertIn('./cmd/record-worker', (ROOT / 'dockers/record-worker/Dockerfile').read_text())
        self.assertFalse((ROOT / 'dockers/live-worker/Dockerfile').exists())
        self.assertFalse((ROOT / 'docker-compose.vector.yml').exists())
        self.assertIn('scripts/install/retire-legacy-services.py', source.DEPLOYMENT_FILES)

    # Проверяет повторную настройку мониторинга с сохранением пользовательских подключений томов.
    def test_monitoring_is_idempotent_and_keeps_operator_mounts(self):
        path = self.root / 'config/compose.json'
        path.write_text(json.dumps({'services': {'api': {'labels': {'fixture': 'keep'}},
                                                'prometheus': {'volumes': ['metrics-data:/prometheus']},
                                                'live-worker': {'profiles': ['live']}}}))
        for _ in range(2):
            wizard.configure_monitoring(self.root)
        overlay = json.loads(path.read_text())
        self.assertEqual(overlay['services']['api']['labels'], {'fixture': 'keep'})
        self.assertEqual(len(overlay['services']['prometheus']['volumes']), 2)
        self.assertNotIn('live-worker', overlay['services'])
        config = json.loads((self.root / 'config/prometheus.json').read_text())
        targets = {host for item in config['scrape_configs'][0]['static_configs'] for host in item['targets']}
        self.assertEqual(targets, {'api:8085', 'media-worker:8091', 'record-worker:8090', 'product-worker:8092'})
        self.assertNotIn('--profile', wizard.compose_args(self.root, self.manifest, {'project': 'meetspace-test'}))

    # Проверяет версию, права доступа и отсутствие перенаправления у сохранённого установщика.
    def test_saved_manager_is_current_private_and_not_redirected(self):
        wizard.save_installer_runtime(self.root)
        saved = self.root / 'config/installer.py'
        self.assertEqual(saved.read_bytes(), (ROOT / 'scripts/install/wizard.py').read_bytes())
        self.assertEqual(saved.stat().st_mode & 0o777, 0o600)
        self.assertIn(str(saved), (self.root / 'manage.sh').read_text())
        saved.unlink()
        saved.symlink_to(ROOT / 'scripts/install/wizard.py')
        with self.assertRaises(RuntimeError):
            wizard.save_installer_runtime(self.root)

    # Проверяет отказ от управления чужим проектом до изменения служб.
    def test_management_rejects_foreign_project_before_touching_services(self):
        state = {'domain': 'fixture.invalid', 'project': 'meetspace', 'token': 'owned-id'}
        # docker имитирует обнаружение контейнера другого проекта.
        #
        # @args
        #   - args: команда и её параметры для имитации.
        #   - kwargs: дополнительные настройки вызывающего кода.
        def docker(*args, **kwargs):
            if args[:3] == ('docker', 'container', 'ls'):
                return 'existing-container'
            if args[:3] == ('docker', 'container', 'inspect'):
                return 'different-owner'
            self.fail(f'Unexpected Docker command: {args[:3]}')
        (self.root / 'installation.json').write_text(json.dumps(state))
        with mock.patch.object(wizard, 'inspect_existing_install', return_value=(state, self.manifest)), \
                mock.patch.object(wizard, 'metadata', return_value=self.manifest), \
                mock.patch.object(wizard, 'require_local_docker'), \
                mock.patch.object(wizard, 'run', side_effect=docker), \
                mock.patch.object(wizard, 'validate_certificate') as certificate:
            with self.assertRaisesRegex(RuntimeError, 'посторонние ресурсы'):
                wizard.manage(self.root, 'reload-tls', [])
            certificate.assert_not_called()

    # Проверяет возможность завершить прерванную установку и сохранить состояние при ошибке.
    def test_interrupted_completion_can_resume_and_preserves_saved_state_on_failure(self):
        state = {'domain': 'fixture.invalid', 'project': 'meetspace', 'token': 'fixture', 'complete': False}
        saved = self.root / 'installation.json'
        original = json.dumps(state)
        saved.write_text(original)
        # A previous process may have stopped before replacing installation.json.
        (self.root / 'installation.json.next').write_text('interrupted')
        with ExitStack() as stack:
            for name in ('check_project', 'save_installer_runtime', 'configure_monitoring',
                         'certificates', 'run', 'verify_public'):
                stack.enter_context(mock.patch.object(wizard, name))
            stack.enter_context(mock.patch.object(wizard, 'yes', return_value=False))
            with mock.patch.object(Path, 'replace', side_effect=OSError('simulated I/O failure')):
                with self.assertRaises(OSError):
                    wizard.install(self.root, state, self.manifest)
            self.assertFalse(state['complete'])
            self.assertEqual(saved.read_text(), original)
            wizard.install(self.root, state, self.manifest)
            self.assertTrue(state['complete'])
            self.assertEqual(json.loads(saved.read_text()), state)
            self.assertEqual(saved.stat().st_mode & 0o777, 0o600)
            with self.assertRaisesRegex(RuntimeError, 'уже установлен'):
                wizard.install(self.root, state, self.manifest)

    # Проверяет освобождение пути новой установки при ошибке копирования комплекта.
    def test_failed_bundle_copy_leaves_new_installation_path_available(self):
        destination = self.root / 'meetspace'
        answers = {'Домен MeetSpace (например meet.company.ru)': 'call.example.invalid',
                   'Каталог установки': str(destination), 'Выберите вариант': '2',
                   'Абсолютный каталог fullchain.pem и privkey.pem': str(self.root / 'certs')}
        # preflight имитирует ответы Docker на предварительные проверки условий установки.
        #
        # @args
        #   - args: команда и её параметры для имитации.
        #   - kwargs: дополнительные настройки вызывающего кода.
        def preflight(*args, **kwargs):
            if args[:2] == ('docker', 'info'):
                return json.dumps({'NCPU': 4, 'MemTotal': 8 * 1024**3, 'DockerRootDir': str(self.root)})
            return '[]' if args[0] == 'ip' else ''
        with ExitStack() as stack:
            for name in ('check_project', 'validate_certificate', 'configure_smtp', 'check_ports', 'warn_disk_space'):
                stack.enter_context(mock.patch.object(wizard, name, return_value=None))
            stack.enter_context(mock.patch.object(wizard, 'ask', side_effect=lambda label, default='', validate=None:
                                                  answers.get(label, default)))
            stack.enter_context(mock.patch.object(wizard, 'yes', return_value=True))
            stack.enter_context(mock.patch.object(wizard, 'detect_server_ipv4', return_value='192.0.2.1'))
            stack.enter_context(mock.patch.object(wizard, 'safe_root', return_value=True))
            stack.enter_context(mock.patch.object(wizard, 'run', side_effect=preflight))
            stack.enter_context(mock.patch.object(shutil, 'which', return_value='/fixture/ip'))
            stack.enter_context(mock.patch.object(shutil, 'copytree', side_effect=OSError('simulated disk full')))
            with self.assertRaisesRegex(OSError, 'simulated disk full'):
                wizard.configure(self.root / 'bundle', self.manifest)
            self.assertFalse(destination.exists())
            self.assertEqual(list(self.root.glob('.meetspace-prepare-*')), [])

    # Проверяет отклонение ссылок и сохранение inode при обновлении подключённого файла.
    def test_configuration_writes_reject_links_and_keep_bind_inode(self):
        target = self.root / 'config/generated.json'
        wizard.update_owned_configuration(target, '{}\n', 0o644)
        inode = target.stat().st_ino
        wizard.update_owned_configuration(target, '[]\n', 0o644)
        self.assertEqual(target.stat().st_ino, inode)
        linked = self.root / 'config/symlink.json'
        linked.symlink_to(target)
        with self.assertRaises(OSError):
            wizard.update_owned_configuration(linked, 'do not write')
        os.link(target, self.root / 'config/hardlink.json')
        with self.assertRaises(RuntimeError):
            wizard.update_owned_configuration(target, 'do not write')
        self.assertEqual(target.read_text(), '[]\n')

    # Проверяет изоляцию профилей Compose от переменных родительского процесса.
    def test_profiles_cannot_be_injected_by_parent_environment(self):
        with mock.patch.dict(os.environ, {'COMPOSE_PROFILES': 'unexpected'}), mock.patch.object(wizard.subprocess, 'run') as run:
            wizard.run('docker', 'compose', 'config', '--quiet')
            self.assertEqual(run.call_args.kwargs['env']['COMPOSE_PROFILES'], '')

    # Проверяет создание новой конфигурации без изменения файлов релиза.
    @unittest.skipUnless(shutil.which('docker'), 'Docker Compose CLI is unavailable')
    def test_fresh_configuration_renders_without_mutating_release(self):
        prepared = self.root / 'preparation'
        installed = self.root / 'meetspace'
        for directory in ('config', 'secrets', 'storage', 'bundle/deployment'):
            (prepared / directory).mkdir(parents=True)
        deployment = prepared / 'bundle/deployment'
        for name in ('docker-compose.production.yml', 'docker-compose.hardened.yml', '.env.production.example'):
            shutil.copyfile(ROOT / name, deployment / name)
        original = {path.name: path.read_bytes() for path in deployment.iterdir()}
        state = {'root': str(installed), 'domain': 'fixture.invalid', 'ip': '192.0.2.1',
                 'project': 'meetspace-test', 'subnet': '172.30.240.0/24', 'token': 'fixture',
                 'adminEnabled': True, 'adminHTTPSPort': 9443}
        original_run = wizard.run
        # render имитирует чтение конфигурации Compose и числа доступных процессоров.
        #
        # @args
        #   - args: команда и её параметры для имитации.
        #   - kwargs: дополнительные настройки вызывающего кода.
        def render(*args, **kwargs):
            if args[:2] == ('docker', 'info'):
                return json.dumps({'NCPU': 2})
            self.assertEqual(args[:2], ('docker', 'compose'))
            self.assertIn('config', args)
            return original_run(*args, **kwargs)
        with mock.patch.object(wizard, 'run', side_effect=render):
            wizard.make_configuration(prepared, self.manifest, state, {'SMTP_HOST': 'smtp.example.invalid'})
            self.assertFalse(installed.exists())
            prepared.rename(installed)
            actual = wizard.run(*wizard.compose_args(installed, self.manifest, state), '--profile', '*',
                                'config', '--format', 'json', capture=True)
        services = json.loads(actual)['services']
        self.assertEqual(set(services), SERVICES | {'migrate'})
        for name in ('api', 'record-worker', 'media-worker', 'product-worker'):
            settings = services[name]['environment']
            self.assertEqual(settings['DB_MAX_OPEN'], '10', name)
            self.assertEqual(settings['DB_MAX_IDLE'], '10' if name == 'product-worker' else '2', name)
        self.assertEqual(services['product-worker']['environment']['EMAIL_PROVIDER_MODE'], 'smtp')
        deployment = installed / 'bundle/deployment'
        for name, data in original.items():
            self.assertEqual((deployment / name).read_bytes(), data)
        for name in ('config/meetspace.env', 'config/compose.json', 'manage.sh'):
            text = (installed / name).read_text()
            self.assertIn(str(installed), text)
            self.assertNotIn(str(prepared), text)
        env = (installed / 'config/meetspace.env').read_text()
        self.assertIn('RECORD_WORKER_IMAGE=', env)
        self.assertIn('ADMIN_ENABLED=true\n', env)
        self.assertIn('ADMIN_HTTPS_PORT=9443\n', env)
        self.assertIn('ADMIN_PUBLIC_URL=https://fixture.invalid:9443\n', env)
        self.assertNotIn('LIVE_', env)
        keys = {line.split('=', 1)[0] for line in env.splitlines() if '=' in line}
        self.assertTrue({'MEDIA_INTERNAL_SECRET', 'METRICS_SECRET', 'WEBRTC_ICE_SERVERS_JSON'} <= keys)
        self.assertTrue(keys.isdisjoint({'WORKER_INTERNAL_URL', 'WORKER_INTERNAL_SECRET',
                                        'WEBRTC_UDP_PORT', 'WEBRTC_TCP_PORT', 'WEBRTC_NAT_IPS'}))

    # Сверяет состав локальных и производственных конфигураций Compose.
    @unittest.skipUnless(shutil.which('docker'), 'Docker Compose CLI is unavailable')
    def test_local_and_production_compose_inventories(self):
        # Render copied templates only: do not read the operator's .env or contact a daemon.
        for path in ROOT.glob('docker-compose*.yml'):
            shutil.copyfile(path, self.root / path.name)
        environment = self.root / '.env'
        values = {'RELEASE_ENV_FILE': str(environment), 'RECORDER_STORAGE_DIR': str(self.root / 'storage'),
                  'TLS_CERT_DIR': str(self.root / 'certs'), 'TURN_TLS_CERT_DIR': str(self.root / 'certs'),
                  'PUBLIC_FRONTEND_URL': 'https://fixture.invalid', 'MINIO_PUBLIC_ENDPOINT': 'https://fixture.invalid',
                  'POSTGRES_USER': 'fixture', 'POSTGRES_PASSWORD': 'synthetic-fixture',
                  'DB_MAX_OPEN': '10', 'DB_MAX_IDLE': '2', 'PRODUCT_WORKER_DB_MAX_IDLE': '10',
                  'REDIS_PASSWORD': 'synthetic-fixture',
                  'JWT_SECRET': 'application-only-fixture',
                  'WORKER_PORT': '18900',
                  'MINIO_ROOT_USER': 'fixture',
                  'MINIO_ROOT_PASSWORD': 'synthetic-fixture',
                  'ADMIN_ENABLED': 'true', 'ADMIN_HTTPS_PORT': '9443',
                  'ADMIN_PUBLIC_URL': 'https://fixture.invalid:9443'}
        values.update({name.upper().replace('-', '_') + '_IMAGE': 'fixture/image@sha256:' + '1' * 64
                       for name in SERVICES | {'grafana'}})
        values['OBJECT_STORAGE_IMAGE'] = values['MINIO_IMAGE']
        environment.write_text(''.join(f'{key}={value}\n' for key, value in values.items()))
        env = {key: value for key, value in os.environ.items() if key in ('PATH', 'HOME', 'LANG', 'LC_ALL')}
        variants = (
            ('docker-compose.yml',),
            ('docker-compose.yml', 'docker-compose.smtp.yml'),
            ('docker-compose.yml', 'docker-compose.local-admin.yml'),
            ('docker-compose.yml', 'docker-compose.ldap-dev.yml'),
            ('docker-compose.yml', 'docker-compose.media-range.yml'),
            ('docker-compose.yml', 'docker-compose.media-udp.yml'),
            ('docker-compose.production.yml',),
            ('docker-compose.production.yml', 'docker-compose.grafana.yml'),
            ('docker-compose.production.yml', 'docker-compose.hardened.yml', 'docker-compose.shared-host.yml'),
            ('docker-compose.production.yml', 'docker-compose.grafana.yml', 'docker-compose.release-local.yml',
             'docker-compose.release-local-grafana.yml'),
            ('docker-compose.production.yml', 'docker-compose.hardened.yml', 'docker-compose.release-local.yml',
             'docker-compose.release-local-hardened.yml'),
        )
        # SMTP's private env_file is a fixture too, not an operator credential file.
        (self.root / '.env.smtp').write_text('SMTP_HOST=smtp.fixture.invalid\n')
        values['SMTP_ENV_FILE'] = str(self.root / '.env.smtp')
        environment.write_text(''.join(f'{key}={value}\n' for key, value in values.items()))
        for variant in variants:
            args = ['docker', 'compose', '--project-name', 'meetspace-test', '--env-file', str(environment),
                    *[argument for filename in variant for argument in ('-f', str(self.root / filename))],
                    '--profile', '*', 'config', '--format', 'json']
            config = json.loads(subprocess.check_output(args, env=env, text=True))
            self.assertIn('record-worker', config['services'])
            self.assertNotIn('worker', config['services'])
            self.assertNotIn('live-worker', config['services'])
            self.assertNotIn('rabbitmq', config['services'])
            self.assertNotIn('rabbitmq', config.get('volumes', {}))
            for name in ('api', 'record-worker', 'api-debug', 'record-worker-debug'):
                if name in config['services']:
                    self.assertIn('postgres', config['services'][name]['depends_on'])
            self.assertEqual(config['services']['api']['environment']['ADMIN_HTTP_PORT'], '8082')
            self.assertEqual(config['services']['api']['environment']['ADMIN_ENABLED'], 'true')
            self.assertNotIn(8082, [port['target'] for service in config['services'].values()
                                   for port in service.get('ports', [])])
            proxy = config['services']['proxy' if variant[0] == 'docker-compose.production.yml' else 'https']
            self.assertEqual(proxy['environment']['ADMIN_ENABLED'], 'true')
            self.assertTrue(any(port['target'] == 8081 and port['published'] == '9443'
                                for port in proxy['ports']))
            for service in ('record-worker', 'record-worker-debug'):
                for port in config['services'].get(service, {}).get('ports', []):
                    self.assertIn(port['target'], (18900, 2346) if variant[0] == 'docker-compose.yml' else (8090,))
                    self.assertEqual(port.get('host_ip'), '127.0.0.1')
            services = config['services']
            self.assertEqual(services['product-worker']['environment']['DB_MAX_IDLE'], '10', variant)
            for name in ('api', 'media-worker', 'record-worker'):
                self.assertEqual(services[name]['environment']['DB_MAX_IDLE'], '2', (variant, name))
            if len(variant) == 1:
                # Older deployments can use a smaller pool and have no worker override.
                legacy = {key: value for key, value in values.items() if key != 'PRODUCT_WORKER_DB_MAX_IDLE'}
                legacy['DB_MAX_OPEN'] = '4'
                environment.write_text(''.join(f'{key}={value}\n' for key, value in legacy.items()))
                try:
                    old = json.loads(subprocess.check_output(args, env=env, text=True))
                    self.assertEqual(old['services']['product-worker']['environment']['DB_MAX_IDLE'], '2')
                finally:
                    environment.write_text(''.join(f'{key}={value}\n' for key, value in values.items()))
            self.assertEqual(services['api']['environment']['JWT_SECRET'], 'application-only-fixture')
            for name in ('postgres', 'redis', 'minio', 'coturn'):
                if name in services:
                    self.assertNotIn('JWT_SECRET', services[name].get('environment', {}), name)
            self.assertEqual(services['redis']['environment']['REDIS_PASSWORD'], 'synthetic-fixture')
            for name in ('postgres', 'redis'):
                self.assertEqual(services['media-worker']['depends_on'][name]['condition'], 'service_healthy')
            self.assertIn('/health/ready', ' '.join(services['media-worker']['healthcheck']['test']))
            for name, service in services.items():
                self.assertEqual(service['logging']['driver'], 'local', name)
            for name in ('api', 'media-worker', 'record-worker', 'product-worker'):
                self.assertEqual(services[name]['stop_grace_period'], '45s', name)
            for name in ('prometheus', 'grafana'):
                if name in services:
                    self.assertEqual(services[name]['restart'], 'unless-stopped', name)
            if variant[0] == 'docker-compose.production.yml':
                self.assertEqual(services['record-worker']['entrypoint'], ['/app/record-worker'])

    # Проверяет отклонение старого индекса до скачивания архива.
    def test_old_prebuilt_index_fails_before_archive_download(self):
        for version in (None, 2):
            with self.assertRaisesRegex(RuntimeError, 'record-worker'):
                images.select_archive({'schemaVersion': 1, 'serviceInventoryVersion': version},
                                      'v1.0.0', 'linux/amd64')

    # Проверяет защитные условия запуска из Make и явного запуска миграций.
    def test_make_startup_and_explicit_migration_paths_are_guarded(self):
        makefile = (ROOT / 'Makefile').read_text()
        for target in ('up', 'restart', 'migrate-up', 'debug-api', 'debug-record-worker', 'debug-both'):
            body = makefile.split('\n' + target + ':\n', 1)[1].split('\n\n', 1)[0]
            self.assertIn('retire-legacy-services.py --check-migration --retire-queue', body, target)
            commands = body.splitlines()
            guard = next(i for i, line in enumerate(commands) if 'retire-legacy-services.py' in line)
            self.assertFalse(any(' up ' in line or ' go run ' in line for line in commands[:guard]), target)

    # Проверяет пропуск несовместимых индексов при поиске последней версии.
    def test_latest_skips_incompatible_indexes_without_download(self):
        release = {'tag_name': 'v1.0.0', 'published_at': '2026-10-20T00:00:00Z'}
        assets = {'prebuilt.json': {'browser_download_url': 'https://fixture.invalid/prebuilt.json'}}
        with mock.patch.object(images, 'read_json', side_effect=[[release], {'schemaVersion': 1}]), \
                mock.patch.object(images, 'release_assets', return_value=assets), \
                mock.patch.object(images, 'download') as download:
            with self.assertRaisesRegex(RuntimeError, 'совместимого'):
                images.resolve_release('latest', 'linux/amd64')
            download.assert_not_called()

    # Проверяет отказ от старого архива до создания выходного каталога.
    @unittest.skipUnless(shutil.which('node'), 'Node is unavailable')
    def test_archive_tool_rejects_legacy_before_creating_output(self):
        package = self.root / 'package'
        package.mkdir()
        (package / 'release.json').write_text(json.dumps({
            'artifactMode': 'archive', 'securityScanned': True, 'sourceDirty': False,
            'sourceFingerprintVerified': True, 'images': {'worker': 'old'}}))
        destination = self.root / 'must-not-exist'
        result = subprocess.run(['node', str(ROOT / 'scripts/release/prepare-archive.mjs'),
                                 str(package), str(destination)], capture_output=True, text=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('Incompatible inventory', result.stderr)
        self.assertFalse(destination.exists())


class LegacyRetirementTest(unittest.TestCase):
    # fake_docker моделирует команды Docker для устаревшей службы записи.
    #
    # @args
    #   - active: число активных задач записи.
    #   - running: запущен ли контейнер.
    #   - wrong_labels: имитировать ли чужие метки.
    #   - drain_error: имитировать ли ошибку завершения задач.
    def fake_docker(self, *, active=0, running=True, wrong_labels=False, drain_error=False):
        self.calls = []
        container = 'a' * 64
        # run регистрирует запросы Docker и отвечает от имени контейнера записи.
        #
        # @args
        #   - args: команда и её параметры для имитации.
        def run(*args):
            self.calls.append(args)
            if args[1] == 'ps':
                return container if args[-1].endswith('=worker') else ''
            if args[1] == 'inspect':
                if '--format' in args:
                    return 'false'
                return json.dumps([{'Id': container, 'State': {'Running': running},
                                    'Config': {'Labels': {'com.docker.compose.project': 'other' if wrong_labels else 'meetspace-test',
                                                          'com.docker.compose.service': 'worker'}}}])
            if args[1] == 'exec':
                if drain_error:
                    raise subprocess.CalledProcessError(1, ['docker'])
                return json.dumps({'draining': True, 'active': active})
            return ''
        return run

    # Проверяет остановку старой службы записи после завершения задач и запрета перезапуска.
    def test_old_recorder_is_drained_then_disabled_and_stopped(self):
        with mock.patch.object(legacy, 'run', side_effect=self.fake_docker()):
            legacy.retire('meetspace-test')
        actions = [call[1] for call in self.calls]
        self.assertLess(actions.index('exec'), actions.index('update'))
        self.assertLess(actions.index('update'), actions.index('stop'))
        self.assertEqual(actions.count('exec'), 2)
        self.assertTrue(any('--restart=no' in call for call in self.calls))
        self.assertFalse(any('rm' in call or 'kill' in call for call in self.calls))

    # Проверяет сохранение контейнера и политики перезапуска при активных задачах или ошибке.
    def test_active_or_failed_drain_never_stops_or_changes_restart_policy(self):
        for settings in ({'active': 1}, {'drain_error': True}):
            with mock.patch.object(legacy, 'run', side_effect=self.fake_docker(**settings)), \
                    mock.patch.object(legacy.time, 'monotonic', side_effect=[0, 301]):
                with self.assertRaises((RuntimeError, subprocess.CalledProcessError)):
                    legacy.retire('meetspace-test')
            self.assertFalse(any(call[1] in ('stop', 'update') for call in self.calls))

    # Проверяет отказ от остановки контейнера с чужими метками.
    def test_foreign_labels_fail_closed(self):
        with mock.patch.object(legacy, 'run', side_effect=self.fake_docker(wrong_labels=True)):
            with self.assertRaises(RuntimeError):
                legacy.retire('meetspace-test')
        self.assertFalse(any(call[1] in ('stop', 'exec', 'update') for call in self.calls))

    # Проверяет запрет автозапуска ранее остановленного контейнера после перезапуска Docker.
    def test_stopped_legacy_container_stays_stopped_after_daemon_restart(self):
        with mock.patch.object(legacy, 'run', side_effect=self.fake_docker(running=False)):
            legacy.retire('meetspace-test')
        self.assertTrue(any(call[1] == 'update' for call in self.calls))
        self.assertFalse(any(call[1] in ('exec', 'stop') for call in self.calls))

    # queue_docker моделирует проверку состояния старого брокера и его очередей.
    #
    # @args
    #   - queues: ответ со списком очередей и числами сообщений.
    #   - running: работает ли контейнер брокера.
    def queue_docker(self, queues, running=True):
        self.calls = []
        container = 'a' * 64

        # run возвращает тестовые ответы Docker для проверки очередей.
        #
        # @args
        #   - args: команда и её параметры для имитации.
        def run(*args):
            self.calls.append(args)
            if args[1] == 'ps':
                self.assertIn('label=com.docker.compose.project=meetspace-test', args)
                self.assertIn('label=com.docker.compose.service=rabbitmq', args)
                return container
            if args[1] == 'inspect':
                if '--format' in args:
                    return 'false'
                return json.dumps([{'Id': container, 'State': {'Running': running},
                                    'Config': {'Labels': {'com.docker.compose.project': 'meetspace-test',
                                                          'com.docker.compose.service': 'rabbitmq'}}}])
            if args[1] == 'exec':
                self.assertEqual(args[2], container)
                if 'list_vhosts' in args:
                    return json.dumps([{'name': '/'}, {'name': 'meetings'}])
                self.assertIn('list_queues', args)
                return json.dumps(queues if args[args.index('-p') + 1] == 'meetings' else [])
            return ''
        return run

    # Проверяет предварительный осмотр очередей без изменений и сохранение данных при остановке.
    def test_queue_preflight_is_read_only_and_retirement_preserves_data(self):
        for retire in (False, True):
            with mock.patch.object(legacy, 'run', side_effect=self.queue_docker([])):
                legacy.check_legacy_queue('meetspace-test', retire=retire)
            self.assertEqual(sum('list_queues' in call for call in self.calls), 2)
            self.assertEqual(any('--restart=no' in call for call in self.calls), retire)
            self.assertEqual(any('stop' in call for call in self.calls), retire)
            self.assertFalse(any('rm' in call or 'kill' in call for call in self.calls))

    # Проверяет отказ от остановки брокера при непустых либо непроверенных очередях.
    def test_pending_or_unverified_queues_never_stop_the_broker(self):
        for counts in ({'messages_ready': 1, 'messages_unacknowledged': 0},
                       {'messages_ready': 0, 'messages_unacknowledged': 1},
                       {'messages_ready': 0}, {'messages_ready': False, 'messages_unacknowledged': 0}):
            with mock.patch.object(legacy, 'run', side_effect=self.queue_docker([dict(counts, name='commands')])):
                with self.assertRaises(RuntimeError):
                    legacy.check_legacy_queue('meetspace-test', retire=True)
            self.assertFalse(any(call[1] in ('stop', 'update') for call in self.calls))

    # Проверяет учёт сообщений в карантине без блокирования остановки брокера.
    def test_quarantined_messages_are_reported_but_do_not_block_retirement(self):
        queues = [{'name': 'commands.failed', 'messages_ready': 1, 'messages_unacknowledged': 0}]
        with mock.patch.object(legacy, 'run', side_effect=self.queue_docker(queues)), \
                mock.patch.object(legacy.sys, 'stderr') as stderr:
            legacy.check_legacy_queue('meetspace-test', retire=True)
        self.assertIn('.failed', str(stderr.write.call_args_list))
        self.assertTrue(any('stop' in call for call in self.calls))

    # Проверяет, что для вывода из эксплуатации остановленный брокер не запускается.
    def test_stopped_broker_is_never_restarted_for_retirement(self):
        with mock.patch.object(legacy, 'run', side_effect=self.queue_docker([], running=False)):
            legacy.check_legacy_queue('meetspace-test', retire=True)
        self.assertFalse(any(call[1] in ('exec', 'start', 'stop', 'rm') for call in self.calls))
        self.assertTrue(any('--restart=no' in call for call in self.calls))

    # migration_docker моделирует состояние базы и служб при проверке миграции.
    #
    # @args
    #   - applied: применена ли миграция очистки.
    #   - active_service: работает ли зависимая служба.
    def migration_docker(self, *, applied=False, active_service=None):
        # run имитирует ответы Docker о миграциях и запущенных службах.
        #
        # @args
        #   - args: команда и её параметры для имитации.
        def run(*args):
            if args[1] == 'ps':
                service = args[-1].split('=')[-1]
                return 'b' * 64 if service in ('postgres', active_service) else ''
            if 'to_regclass' in args[-1]:
                return 't'
            if '000037_remove_speech_features.up.sql' in args[-1]:
                return 't' if applied else 'f'
            raise AssertionError(args)
        return run

    # Проверяет требование остановить приложения перед миграцией очистки.
    def test_pending_cleanup_requires_all_applications_stopped(self):
        for service in legacy.APPLICATION_SERVICES:
            with mock.patch.object(legacy, 'run', side_effect=self.migration_docker(active_service=service)):
                with self.assertRaisesRegex(RuntimeError, 'maintenance window'):
                    legacy.require_migration_quiescence('meetspace-test')

    # Проверяет возможность обычных обновлений после выполнения миграции очистки.
    def test_applied_cleanup_does_not_block_later_normal_upgrades(self):
        with mock.patch.object(legacy, 'run', side_effect=self.migration_docker(applied=True, active_service='api')):
            legacy.require_migration_quiescence('meetspace-test')

    # Проверяет установку с новой схемой без применения исторической очистки.
    def test_fresh_table_baseline_does_not_require_historical_cleanup(self):
        # run имитирует ответ базы данных с новой исходной схемой.
        #
        # @args
        #   - args: команда и её параметры для имитации.
        def run(*args):
            if args[1] == 'ps':
                return 'b' * 64 if args[-1].endswith(('=postgres', '=api')) else ''
            if 'to_regclass' in args[-1]:
                return 't'
            if "'000050_table_baseline.up.sql'" in args[-1]:
                return 't'
            return 'f'
        with mock.patch.object(legacy, 'run', side_effect=run):
            legacy.require_migration_quiescence('meetspace-test')

    # Проверяет разрешение очистки после остановки приложений.
    def test_stopped_applications_allow_pending_cleanup(self):
        with mock.patch.object(legacy, 'run', side_effect=self.migration_docker()):
            legacy.require_migration_quiescence('meetspace-test')

    # Проверяет требование остановить приложения при отсутствии базы данных или журнала миграций.
    def test_missing_database_or_ledger_is_safe_only_with_stopped_apps(self):
        for database in (False, True):
            for active in (False, True):
                # run имитирует отсутствие базы данных или журнала применённых миграций.
                #
                # @args
                #   - args: команда и её параметры для имитации.
                def run(*args):
                    if args[1] == 'ps':
                        if args[-1].endswith('=postgres') and database:
                            return 'b' * 64
                        return 'a' * 64 if args[-1].endswith('=api') and active else ''
                    return 'f'  # A running PostgreSQL has no ledger yet.
                with mock.patch.object(legacy, 'run', side_effect=run):
                    if active:
                        with self.assertRaisesRegex(RuntimeError, 'maintenance window'):
                            legacy.require_migration_quiescence('meetspace-test')
                    else:
                        legacy.require_migration_quiescence('meetspace-test')

    # Проверяет блокирование перехода при сбое проверки базы или неоднозначном результате.
    def test_ambiguous_or_failed_database_inspection_blocks_transition(self):
        with mock.patch.object(legacy, 'run', return_value='a' * 64 + '\n' + 'b' * 64):
            with self.assertRaisesRegex(RuntimeError, 'Ambiguous'):
                legacy.require_migration_quiescence('meetspace-test')
        with mock.patch.object(legacy, 'run', side_effect=['b' * 64, 'unexpected']):
            with self.assertRaisesRegex(RuntimeError, 'ledger'):
                legacy.require_migration_quiescence('meetspace-test')
        with mock.patch.object(legacy, 'run', side_effect=['b' * 64, subprocess.CalledProcessError(1, ['docker'])]):
            with self.assertRaises(subprocess.CalledProcessError):
                legacy.require_migration_quiescence('meetspace-test')


if __name__ == '__main__':
    unittest.main()
