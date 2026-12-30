"""Opt-in isolated Nginx tests: RUN_ADMIN_PROXY_TESTS=1 python3 -m unittest discover -s scripts/install.

Uses an already present nginx:1.30.9-alpine image, ephemeral certificates and owned
containers; publishes no host ports and never reads the installation environment.
"""
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import time
import unittest
import uuid


ROOT = Path(__file__).resolve().parents[2]


@unittest.skipUnless(os.environ.get('RUN_ADMIN_PROXY_TESTS') == '1', 'opt-in Docker proxy test')
class AdminProxyTest(unittest.TestCase):
    # setUp готовит временные сертификаты и файлы для проверки прокси в Docker.
    def setUp(self):
        if not shutil.which('docker') or not shutil.which('openssl'):
            self.skipTest('docker and openssl are required')
        self.name = 'meetspace-admin-test-' + uuid.uuid4().hex[:12]
        self.scratch = tempfile.TemporaryDirectory(prefix='meetspace-admin-proxy-')
        self.addCleanup(self.scratch.cleanup)
        self.addCleanup(lambda: subprocess.run(['docker', 'rm', '-f', self.name],
                                               stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL))
        self.path = Path(self.scratch.name)
        key = self.path / 'privkey.pem'
        subprocess.run(['openssl', 'genpkey', '-algorithm', 'RSA', '-pkeyopt', 'rsa_keygen_bits:2048',
                        '-out', str(key)], check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        subprocess.run(['openssl', 'req', '-x509', '-new', '-days', '1',
                        '-subj', '/CN=localhost', '-key', str(key),
                        '-out', str(self.path / 'fullchain.pem')], check=True,
                       stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        (self.path / 'index.html').write_text('<h1>Admin fixture</h1>')

    # start_proxy запускает изолированный контейнер Nginx и ожидает готовности прокси.
    #
    # @args
    #   - enabled: значение переключателя ADMIN_ENABLED.
    #   - origin: подключать ли тестовый сервер записей.
    def start_proxy(self, enabled, *, origin=False):
        config = (ROOT / 'dockers/production/nginx.conf').read_text()
        routes = (ROOT / 'dockers/production/routes.conf').read_text()
        storage = '127.0.0.1:19000' if origin else '127.0.0.1:9'
        config_path = self.path / 'proxy.conf'
        config_path.write_text(config.replace('api:8085', '127.0.0.1:9')
                               .replace('frontend:8080', '127.0.0.1:9')
                               .replace('minio:9000', storage))
        routes_path = self.path / 'routes.conf'
        routes_path.write_text(routes.replace('minio:9000', storage))
        mounts = [
            (config_path, '/etc/nginx/conf.d/default.conf'),
            (routes_path, '/etc/nginx/snippets/recorder-routes.conf'),
            (self.path, '/run/certs'),
        ]
        if origin:
            endpoint = self.path / 'origin.conf'
            endpoint.write_text(
                'server { listen 127.0.0.1:19000; '
                'add_header X-Fixture-Method $request_method; '
                'add_header X-Fixture-URI $request_uri; '
                'add_header X-Fixture-Host $http_host; return 200 "recording"; }'
            )
            mounts.append((endpoint, '/etc/nginx/conf.d/origin.conf'))
        packaged = os.environ.get('ADMIN_PROXY_TEST_IMAGE')
        if not packaged:
            mounts.extend([
            (ROOT / 'dockers/production/admin.conf.template', '/etc/meetspace/admin.conf.template'),
            (ROOT / 'dockers/production/25-admin-config.sh', '/docker-entrypoint.d/25-admin-config.sh'),
            (self.path / 'index.html', '/usr/share/nginx/admin/index.html'),
            ])
        args = ['docker', 'run', '-d', '--name', self.name, '--network', 'none',
                '-e', 'ADMIN_ENABLED=' + enabled]
        for source, target in mounts:
            args.extend(['-v', f'{source}:{target}:ro'])
        args.append(packaged or 'nginx:1.30.9-alpine')
        subprocess.run(args, check=True, stdout=subprocess.DEVNULL)
        for _ in range(30):
            result = self.http_status(443, '/api/v1/admin/auth/me')
            if result == 404:
                return
            time.sleep(.1)
        logs = subprocess.run(['docker', 'logs', self.name], capture_output=True, text=True)
        self.fail('Nginx did not become ready: ' + logs.stdout + logs.stderr)

    # http_status получает HTTP-статус ответа тестового прокси.
    #
    # @args
    #   - port: порт внутри контейнера.
    #   - path: путь запроса.
    def http_status(self, port, path):
        result = subprocess.run(['docker', 'exec', self.name, 'wget', '--no-check-certificate',
                                 '--server-response', '-T', '2', '-O', '/dev/null',
                                 f'https://127.0.0.1:{port}{path}'], capture_output=True, text=True)
        statuses = re.findall(r'HTTP/\d(?:\.\d)? (\d{3})', result.stderr)
        return int(statuses[-1]) if statuses else None

    # Проверяет изоляцию включённой панели администратора от публичного API.
    def test_enabled_admin_is_separate_from_public_api(self):
        self.start_proxy('true')
        self.assertEqual(self.http_status(8081, '/'), 200)
        self.assertEqual(self.http_status(8081, '/users'), 200)
        self.assertEqual(self.http_status(8081, '/api/v1/auth/me'), 404)
        self.assertEqual(self.http_status(443, '/api/v1/admin'), 404)
        self.assertEqual(self.http_status(443, '/api/v1/admin/auth/me'), 404)
        for path in ['/api/v1/%61dmin/auth/me', '/api%2fv1%2fadmin%2fauth%2fme',
                     '/api/v1/admin%2fauth%2fme', '//api/v1//admin//auth/me',
                     '/api/v1/x/../admin/auth/me']:
            with self.subTest(path=path):
                self.assertEqual(self.http_status(443, path), 404)
        if os.environ.get('ADMIN_PROXY_TEST_IMAGE'):
            html = subprocess.check_output(['docker', 'exec', self.name, 'cat',
                                            '/usr/share/nginx/admin/index.html'], text=True)
            scripts = re.findall(r'src="(/assets/[^"]+\.js)"', html)
            self.assertTrue(scripts, 'Packaged index must reference its built JavaScript')
            for script in scripts:
                self.assertEqual(self.http_status(8081, script), 200)
        subprocess.run(['docker', 'exec', self.name, 'nginx', '-t'], check=True,
                       stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)

    # Проверяет конфигурацию Nginx до запуска хранилища.
    def test_nginx_config_is_valid_before_storage_starts(self):
        image = os.environ.get('ADMIN_PROXY_TEST_IMAGE') or 'nginx:1.30.9-alpine'
        for config in ('production/nginx.conf', 'production/nginx-external-tls.conf', 'https/nginx.conf'):
            with self.subTest(config=config):
                args = ['docker', 'run', '--rm', '--network', 'none', '--entrypoint', 'nginx']
                for source, target in [
                    (ROOT / 'dockers' / config, '/etc/nginx/conf.d/default.conf'),
                    (ROOT / 'dockers/production/routes.conf', '/etc/nginx/snippets/recorder-routes.conf'),
                    (self.path, '/run/certs'),
                    (self.path / 'fullchain.pem', '/etc/nginx/certs/go-recorder-server.crt'),
                    (self.path / 'privkey.pem', '/etc/nginx/certs/go-recorder-server.key'),
                ]:
                    args.extend(['-v', f'{source}:{target}:ro'])
                result = subprocess.run([*args, image, '-t'], capture_output=True, text=True)
                self.assertEqual(result.returncode, 0, result.stderr)

    # Проверяет сохранение метода чтения и подписанного пути при проксировании записей.
    def test_recording_proxy_preserves_read_method_and_signed_request_target(self):
        self.start_proxy('false', origin=True)
        path = '/recordings/fixtures/sample%20clip.mp4?part=one%2Ftwo&fixture=1'
        for flags, method in [([], 'GET'), (['--head'], 'HEAD'), (['-X', 'POST'], 'POST')]:
            with self.subTest(method=method):
                headers = subprocess.check_output([
                    'docker', 'exec', self.name, 'curl', '--insecure', '--silent', '--show-error',
                    '--dump-header', '-', '--output', '/dev/null', *flags, '-H', 'Host: fixture.invalid',
                    'https://127.0.0.1' + path,
                ], text=True).splitlines()
                if method == 'POST':
                    self.assertIn(' 403 ', headers[0])
                    self.assertFalse(any(h.startswith('X-Fixture-') for h in headers))
                else:
                    self.assertIn(' 200 ', headers[0])
                    self.assertIn('X-Fixture-Method: ' + method, headers)
                    self.assertIn('X-Fixture-URI: ' + path, headers)
                    self.assertIn('X-Fixture-Host: fixture.invalid', headers)

    # Проверяет отсутствие приватных ссылок в журнале прокси.
    def test_private_links_are_absent_from_proxy_logs(self):
        self.start_proxy('false')
        self.assertEqual(self.http_status(443, '/public-log-check'), 502)
        marker = 'fixture-private-link-08'
        for path in [f'/i/{marker}', f'/api/v1/conference-invites/{marker}',
                     f'/api/v1/conference-invites/{marker}/join',
                     f'/meetings/fixture/join?invite={marker}',
                     f'/recordings/fixture/object?signature={marker}']:
            self.assertEqual(self.http_status(443, path), 502)
        logs = subprocess.run(['docker', 'logs', self.name], check=True,
                              capture_output=True, text=True)
        self.assertIn('/public-log-check', logs.stdout)
        self.assertNotIn(marker, logs.stdout + logs.stderr)

    # Проверяет отключение административного порта при сохранении запрета на публичном порту.
    def test_disabled_admin_has_no_listener_but_public_denial_remains(self):
        self.start_proxy('false')
        self.assertIsNone(self.http_status(8081, '/'))
        self.assertEqual(self.http_status(443, '/api/v1/admin/auth/me'), 404)
        result = subprocess.run(['docker', 'exec', self.name, 'test', '!', '-e',
                                 '/etc/nginx/conf.d/meetspace-admin.conf'])
        self.assertEqual(result.returncode, 0)


@unittest.skipUnless(os.environ.get('RUN_ADMIN_PROXY_TESTS') == '1', 'opt-in Docker infrastructure test')
class TurnEntrypointTest(unittest.TestCase):
    # Проверяет требование непустых и доступных для чтения TLS-файлов для TURN.
    def test_turn_requires_readable_nonempty_tls_material(self):
        image = 'nginx:1.30.9-alpine'
        with tempfile.TemporaryDirectory(prefix='meetspace-turn-') as name:
            path = Path(name)
            path.chmod(0o755)
            stub = path / 'turnserver'
            stub.write_text('#!/bin/sh\necho fixture-turn-started\n')
            stub.chmod(0o755)
            (path / 'fullchain.pem').write_text('fixture')
            (path / 'fullchain.pem').chmod(0o644)
            key = path / 'privkey.pem'
            for case in ('missing', 'empty', 'unreadable', 'ready'):
                with self.subTest(case=case):
                    if case != 'missing':
                        if key.exists():
                            key.chmod(0o600)
                        key.write_text('' if case == 'empty' else 'fixture')
                        key.chmod(0 if case == 'unreadable' else 0o644)
                    result = subprocess.run([
                        'docker', 'run', '--rm', '--network', 'none', '--user', '1000:1000',
                        '--entrypoint', '/bin/sh', '-e', 'TURN_REALM=fixture.invalid',
                        '-e', 'TURN_PUBLIC_IP=127.0.0.1', '-e', 'TURN_SHARED_SECRET=fixture',
                        '-v', f'{path}:/run/certs:ro',
                        '-v', f'{ROOT}/dockers/turn/turnserver.conf:/etc/coturn/turnserver.conf:ro',
                        '-v', f'{ROOT}/dockers/turn/entrypoint.sh:/opt/turn-entrypoint.sh:ro',
                        '-v', f'{stub}:/usr/local/bin/turnserver:ro', image, '/opt/turn-entrypoint.sh',
                    ], capture_output=True, text=True)
                    self.assertEqual(result.returncode, 0 if case == 'ready' else 1, result.stderr)
                    self.assertEqual('fixture-turn-started' in result.stdout, case == 'ready')


if __name__ == '__main__':
    unittest.main()
