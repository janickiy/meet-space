import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[2]
IMAGE = "sha256:" + "a" * 64


class ReleaseLifecycleTest(unittest.TestCase):
    # setUp создаёт временное окружение со служебными командами для проверки жизненного цикла релиза.
    def setUp(self):
        scratch = tempfile.TemporaryDirectory()
        self.addCleanup(scratch.cleanup)
        self.root = Path(scratch.name)
        directory = self.root / "scripts" / "release"
        directory.mkdir(parents=True)
        self.script = directory / "release.sh"
        shutil.copyfile(ROOT / "scripts/release/release.sh", self.script)
        common = (ROOT / "scripts/release/common.sh").read_text()
        (directory / "common.sh").write_text(common + """
parse_release_args() {
    RELEASE_MANIFEST="$CASE_DIR/release.json"
    RELEASE_ENVIRONMENT=local
    RELEASE_LAYOUT=classic
    RELEASE_PROJECT=fixture
}
validate_release() { RELEASE_APPLICATIONS=(api frontend); RELEASE_SERVICES=(api); RELEASE_ARTIFACT_MODE=; RELEASE_VERSION=v0.0.0; }
require_release_approval() { :; }
acquire_release_lock() { :; }
retire_legacy_services() { :; }
compose() { docker compose "$@"; }
""")
        (self.root / "release.json").write_text(json.dumps({
            "images": dict.fromkeys(("api", "frontend", "proxy", "postgres", "redis", "minio", "coturn"), IMAGE)
        }))
        docker = self.root / "docker"
        docker.write_text("""#!/usr/bin/env python3
import os, sys
from pathlib import Path
args = sys.argv[1:]
service = args[-1]
case = Path(os.environ["CASE_DIR"])
if args[:2] == ["image", "inspect"]:
    sys.exit(0)
if args[0] not in ("inspect", "compose"):
    sys.exit(1)
if args[:2] == ["compose", "ps"]:
    if service == "frontend" and os.environ.get("STOPPED") == "true" and args[2] == "-q":
        sys.exit(0)
    print(service)
elif args[:3] == ["compose", "config", "--hash"]:
    print(service, "c" * 64)
elif "up" in args:
    with (case / "actions").open("a") as out:
        print("up", service, file=out)
elif "exec" in args:
    with (case / "actions").open("a") as out:
        print("drain", args[3], file=out)
    print('{"draining":true,"active":0}')
elif args[0] == "inspect":
    fmt = args[2]
    if "Config.Image" in fmt:
        print("sha256:" + ("b" if service == "frontend" and os.environ.get("WRONG_IMAGE") == "true" else "a") * 64)
    elif "config-hash" in fmt:
        print(("d" if service == "api" and os.environ.get("CHANGED_CONFIG") == "true" else "c") * 64)
    elif "State.Running" in fmt:
        print("true")
    elif service == "frontend" and os.environ.get("STOPPED") == "true":
        print("exited")
    else:
        print("healthy")
else:
    sys.exit(1)
""")
        docker.chmod(0o755)

    # run_release выполняет выбранную операцию релиза в изолированном тестовом окружении.
    #
    # @args
    #   - action: команда сценария релиза.
    #   - case: настройки тестового случая.
    def run_release(self, action, **case):
        result = subprocess.run(
            ["bash", str(self.script), action], capture_output=True, text=True, timeout=10,
            env=dict(CASE_DIR=str(self.root), RELEASE_HEALTH_TIMEOUT="4", **case,
                     PATH=str(self.root) + os.pathsep + os.environ["PATH"]),
        )
        actions = self.root / "actions"
        return result, actions.read_text().splitlines() if actions.exists() else []

    # Проверяет применение новой конфигурации без смены образа.
    def test_deploy_applies_new_configuration_without_new_image(self):
        result, actions = self.run_release("deploy", CHANGED_CONFIG="true")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("up api", actions)
        self.assertIn("drain api", actions)
        self.assertLess(actions.index("drain api"), actions.index("up api"))
        self.assertNotIn("up frontend", actions)

    # Проверяет отказ от возобновления при несовпадении образа остановленного контейнера.
    def test_resume_rejects_mismatched_stopped_container_before_recreating_anything(self):
        result, actions = self.run_release("resume", WRONG_IMAGE="true", STOPPED="true")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("frontend image differs", result.stderr)
        self.assertEqual(actions, [])

    # Проверяет сообщение об остановившемся контейнере при проверке работоспособности.
    def test_health_reports_an_exited_container(self):
        result, _ = self.run_release("deploy", STOPPED="true")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("frontend stopped before readiness", result.stderr)


if __name__ == "__main__":
    unittest.main()
