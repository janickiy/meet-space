#!/usr/bin/env python3
"""Exercise package.sh security collection with stubbed images/scans, without Docker."""
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[2]
SERVICES = ['api', 'media-worker', 'record-worker', 'product-worker', 'frontend', 'minio',
            'postgres', 'redis', 'coturn', 'proxy', 'prometheus']
VERSION = 'v0.6.1-prebuilt.test'
COMMIT = 'a' * 40
SOURCE = 'b' * 64


@unittest.skipUnless(shutil.which('jq'), 'package.sh requires jq')
class PackageSecurityCollectionTests(unittest.TestCase):
    # setUp создаёт временный каталог и подменяет команды упаковки для проверки без реальных образов.
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory(prefix='package-security-test-')
        self.addCleanup(self.temporary.cleanup)
        self.root = Path(self.temporary.name)
        scripts = self.root / 'scripts/release'
        scripts.mkdir(parents=True)
        for name in ('package.sh', 'common.sh'):
            shutil.copyfile(ROOT / 'scripts/release' / name, scripts / name)
        self.bin = self.root / 'bin'
        self.bin.mkdir()
        docker = self.bin / 'docker'
        docker.write_text('#!' + sys.executable + '\n' + r'''
import hashlib,json,os,sys
from pathlib import Path
args=sys.argv[1:]
with open(os.environ['TEST_DOCKER_LOG'],'a') as log: log.write(json.dumps(args)+'\n')
if args[:2] == ['image','inspect']:
    ref=args[-1]
    if '--platform' in args and os.environ.get('TEST_LEGACY_INSPECT') == 'true':
        raise SystemExit('unknown flag: --platform')
    cached_wrong_platform = ref == 'postgres:16.16-alpine' and os.environ.get('TEST_WRONG_PLATFORM') == 'true'
    if cached_wrong_platform and '--platform' in args and not Path(os.environ['TEST_PLATFORM_PULLED']).exists():
        # A local multi-platform index may exist without the requested config/layers.
        print(json.dumps([{'Id': 'sha256:' + 'd' * 64, 'Os': '', 'Architecture': ''}]))
        raise SystemExit(0)
    image='sha256:'+hashlib.sha256(ref.encode()).hexdigest()
    if '--format' in args:
        print(image)
    else:
        wrong_default = ref.startswith('fixture/api:') and os.environ.get('TEST_WRONG_DEFAULT') == 'true'
        wrong_platform = cached_wrong_platform and not Path(os.environ['TEST_PLATFORM_PULLED']).exists()
        arch = 'arm64' if wrong_platform or (wrong_default and '--platform' not in args) else 'amd64'
        print(json.dumps([{'Id':image,'Os':'linux','Architecture':arch,'Config':{'Labels':{
            'org.opencontainers.image.version':os.environ['TEST_VERSION'],
            'org.opencontainers.image.revision':os.environ['TEST_COMMIT'],
            'io.go-recorder.source-sha256':os.environ['TEST_SOURCE']}}}]))
elif args[:2] == ['image','save']:
    if os.environ.get('TEST_EXPORT_FAILURE') == 'true':
        raise SystemExit(9)
    Path(args[args.index('--output')+1]).write_bytes(b'fixture archive, not Docker images\n')
elif args == ['pull', '--platform', 'linux/amd64', 'postgres:16.16-alpine']:
    Path(os.environ['TEST_PLATFORM_PULLED']).touch()
else:
    raise SystemExit('Unexpected Docker operation: '+repr(args))
''')
        docker.chmod(0o755)
        # package.sh invokes bash explicitly; this script preserves scan exit codes
        # and supplies real, checksummed report files for the package manifest.
        (scripts / 'scan-image.sh').write_text('''#!/usr/bin/env bash
set -euo pipefail
exec "$TEST_PYTHON" "$TEST_SCAN_STUB" "$@"
''')
        scan = self.root / 'scan.py'
        scan.write_text(r'''
import hashlib,json,os,sys
from pathlib import Path
reference,service,directory=sys.argv[1:4]
with open(os.environ['TEST_SCAN_LOG'],'a') as log: log.write(service+'\n')
failed=service in os.environ.get('TEST_FAILED_SERVICES','').split(',')
scan={'SchemaVersion':2,'Metadata':{'ImageID':'sha256:'+hashlib.sha256(reference.encode()).hexdigest(),
    'ImageConfig':{'architecture':'amd64'}},'Results':[{'Target':service,'Vulnerabilities':
    [{'VulnerabilityID':'TEST-HIGH','Severity':'HIGH'}] if failed else []}]}
Path(directory,service+'.scan.json').write_text(json.dumps(scan)+'\n')
Path(directory,service+'.sbom.json').write_text(json.dumps({'bomFormat':'CycloneDX'})+'\n')
raise SystemExit(7 if failed else 0)
''')
        self.build = self.root / 'build.json'
        self.build.write_text(json.dumps({'schemaVersion': 1, 'sourceDirty': False, 'version': VERSION,
            'commit': COMMIT, 'sourceSHA256': SOURCE, 'platform': 'linux/amd64',
            'deploymentLayout': 'hardened-shared-host',
            'images': {service: 'fixture/' + service + ':' + VERSION for service in SERVICES}}))
        self.environment = dict(os.environ, PATH=str(self.bin) + os.pathsep + os.environ['PATH'],
            TEST_PYTHON=sys.executable, TEST_SCAN_STUB=str(scan), TEST_VERSION=VERSION,
            TEST_COMMIT=COMMIT, TEST_SOURCE=SOURCE,
            TRIVY_IMAGE='fixture/trivy@sha256:' + 'c' * 64)

    # run_package запускает упаковку в указанном режиме и собирает журналы Docker и сканирования.
    #
    # @args
    #   - name: имя каталога вывода.
    #   - collect: собирать ли все ошибки сканирования.
    #   - failed: службы со сбоем сканирования.
    #   - mode: режим упаковки.
    #   - extra: дополнительные параметры запуска.
    #   - env_overrides: переопределения переменных окружения.
    def run_package(self, name, *, collect=False, failed=(), mode='archive', extra=(), **env_overrides):
        output = self.root / name
        docker_log, scan_log = self.root / (name + '-docker.log'), self.root / (name + '-scan.log')
        env = dict(self.environment, TEST_DOCKER_LOG=str(docker_log), TEST_SCAN_LOG=str(scan_log),
                   TEST_FAILED_SERVICES=','.join(failed),
                   TEST_PLATFORM_PULLED=str(self.root / (name + '-platform-pulled')), **env_overrides)
        command = ['bash', str(self.root / 'scripts/release/package.sh'), '--build', str(self.build),
                   '--output', str(output), '--mode', mode]
        if collect:
            command.append('--collect-security-failures')
        process = subprocess.run(command + list(extra), env=env, text=True, capture_output=True, timeout=30)
        scans = scan_log.read_text().splitlines() if scan_log.exists() else []
        docker = [json.loads(line) for line in docker_log.read_text().splitlines()] if docker_log.exists() else []
        return process, output, scans, docker

    # assert_no_package проверяет отсутствие опубликованных артефактов и команд экспорта.
    #
    # @args
    #   - output: каталог результатов.
    #   - docker: журнал команд Docker.
    def assert_no_package(self, output, docker):
        for name in ('release.json', 'images.tar', 'SHA256SUMS'):
            self.assertFalse((output / name).exists(), name)
        self.assertFalse(any(args[:2] == ['image', 'save'] or args[:1] == ['push'] for args in docker))

    # Проверяет сканирование всех образов с учётом двух ошибок и без экспорта.
    def test_collects_two_failures_and_scans_every_image_without_export(self):
        process, output, scans, docker = self.run_package('collect-failures', collect=True, failed=('api', 'frontend'))
        self.assertNotEqual(0, process.returncode)
        self.assertEqual(SERVICES, scans)
        self.assertIn('Image security gates failed for: api frontend', process.stdout + process.stderr)
        self.assert_no_package(output, docker)
        for service in SERVICES:
            self.assertTrue((output / (service + '.scan.json')).is_file())
            self.assertTrue((output / (service + '.sbom.json')).is_file())

    # Проверяет остановку на первой ошибке сканирования с исходным кодом завершения.
    def test_default_keeps_fail_fast_and_original_scan_exit_code(self):
        process, output, scans, docker = self.run_package('fail-fast', failed=('api', 'frontend'))
        self.assertEqual(7, process.returncode)
        self.assertEqual(['api'], scans)
        self.assert_no_package(output, docker)

    # Проверяет отклонение сбора ошибок вне архивного режима до запуска Docker.
    def test_collection_rejects_nonarchive_modes_before_docker_or_scanning(self):
        for mode in ('registry', 'local'):
            with self.subTest(mode=mode):
                process, output, scans, docker = self.run_package('reject-' + mode, collect=True, mode=mode)
                self.assertNotEqual(0, process.returncode)
                self.assertIn('allowed only with --mode archive', process.stdout + process.stderr)
                self.assertEqual([], scans)
                self.assertEqual([], docker)
                self.assert_no_package(output, docker)

    # Проверяет обязательность проверок безопасности в режиме сбора ошибок.
    def test_collection_cannot_skip_security_gates(self):
        process, output, scans, docker = self.run_package('reject-skip', collect=True, extra=('--skip-security-local',))
        self.assertNotEqual(0, process.returncode)
        self.assertIn('cannot skip security gates', process.stdout + process.stderr)
        self.assertEqual([], scans)
        self.assertEqual([], docker)
        self.assert_no_package(output, docker)

    # Проверяет наличие собранного административного прокси до инспекции образов.
    def test_requires_built_admin_proxy_before_inspecting_images(self):
        manifest = json.loads(self.build.read_text())
        for index, value in enumerate((None, '', '  ')):
            with self.subTest(value=value):
                manifest['images']['proxy'] = value
                self.build.write_text(json.dumps(manifest))
                process, output, scans, docker = self.run_package(f'missing-built-proxy-{index}')
                self.assertNotEqual(0, process.returncode)
                self.assertIn('Incompatible build inventory', process.stderr)
                self.assertEqual([], scans)
                self.assertEqual([], docker)
                self.assert_no_package(output, docker)

    # Сравнивает артефакты успешной упаковки с включённым и выключенным сбором ошибок.
    def test_success_produces_identical_artifacts_with_and_without_collection(self):
        packages = []
        for name, collect in [('normal-success', False), ('collect-success', True)]:
            process, output, scans, docker = self.run_package(name, collect=collect)
            self.assertEqual(0, process.returncode, process.stdout + process.stderr)
            self.assertEqual(SERVICES, scans)
            self.assertEqual(1, sum(args[:2] == ['image', 'save'] for args in docker))
            manifest = json.loads((output / 'release.json').read_text())
            self.assertTrue(manifest['securityScanned'])
            self.assertEqual(set(SERVICES), set(manifest['securityEvidence']))
            self.assertEqual(hashlib.sha256((output / 'images.tar').read_bytes()).hexdigest(), manifest['archiveSHA256'])
            packages.append({name: (output / name).read_bytes() for name in ('release.json', 'images.tar', 'SHA256SUMS')})
        self.assertEqual(packages[0], packages[1])

    # Проверяет загрузку инфраструктурных образов для запрошенной архитектуры.
    def test_infrastructure_is_pulled_for_the_requested_architecture(self):
        manifest = json.loads(self.build.read_text())
        del manifest['images']['postgres']
        self.build.write_text(json.dumps(manifest))
        process, output, _, docker = self.run_package('cross-platform', TEST_WRONG_PLATFORM='true')
        self.assertEqual(0, process.returncode, process.stderr)
        self.assertIn(['pull', '--platform', 'linux/amd64', 'postgres:16.16-alpine'], docker)
        self.assertTrue((output / 'release.json').is_file())

    # Проверяет явный выбор платформы при отсутствии такой возможности у docker inspect.
    def test_explicit_platform_packages_on_docker_without_platform_inspect(self):
        process, output, scans, docker = self.run_package('legacy-inspect', TEST_LEGACY_INSPECT='true')
        self.assertEqual(0, process.returncode, process.stderr)
        self.assertEqual(SERVICES, scans)
        self.assertIn(['image', 'inspect', 'fixture/api:' + VERSION], docker)
        export, = [args for args in docker if args[:2] == ['image', 'save']]
        self.assertEqual(['--platform', 'linux/amd64'], export[2:4])
        self.assertTrue((output / 'release.json').is_file())

    # Проверяет запрос нужной платформы, если платформа Docker по умолчанию отличается.
    def test_uses_platform_inspect_if_default_platform_differs(self):
        process, _, scans, docker = self.run_package('wrong-default', TEST_WRONG_DEFAULT='true')
        self.assertEqual(0, process.returncode, process.stderr)
        self.assertEqual(SERVICES, scans)
        self.assertIn(['image', 'inspect', '--platform', 'linux/amd64', 'fixture/api:' + VERSION], docker)

    # Проверяет отсутствие манифеста релиза при сбое экспорта.
    def test_export_failure_leaves_no_release_manifest(self):
        process, output, _, docker = self.run_package('export-failure', TEST_EXPORT_FAILURE='true')
        self.assertEqual(9, process.returncode)
        self.assertTrue(any(args[:2] == ['image', 'save'] for args in docker))
        self.assertFalse((output / 'release.json').exists())
        self.assertFalse((output / 'SHA256SUMS').exists())

    # Проверяет упаковку нативной сборки без явного указания платформы.
    def test_native_build_without_explicit_platform_remains_packagable(self):
        manifest = json.loads(self.build.read_text())
        manifest['platform'] = ''
        self.build.write_text(json.dumps(manifest))
        process, output, _, docker = self.run_package('native', mode='local', extra=('--skip-security-local',))
        self.assertEqual(0, process.returncode, process.stderr)
        self.assertTrue((output / 'release.json').is_file())
        self.assertTrue(all('--platform' not in args for args in docker))


if __name__ == '__main__':
    unittest.main()
