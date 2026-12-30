import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[2]
COMMIT = "a" * 40


class BuildResumeTest(unittest.TestCase):
    # Проверяет неизменность идентификатора исходников при появлении в них артефактов сборки.
    def test_artifacts_inside_source_do_not_change_resume_fingerprint(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            scripts = root / "scripts/release"
            scripts.mkdir(parents=True)
            for name in ("common.sh", "build.sh"):
                shutil.copyfile(ROOT / "scripts/release" / name, scripts / name)
            (root / "go.mod").write_text("module fixture.invalid/project\n")
            docker = root / "docker"
            docker.write_text("""#!/bin/sh
if [ "$1" = build ]; then
    printf 'fixture compiler failed\n' >&2
    exit 7
fi
exit 1
""")
            docker.chmod(0o755)
            command = ["bash", str(scripts / "build.sh"), "--version", "v0.0.0-fixture",
                       "--registry", "fixture", "--commit", COMMIT, "--output", str(root / "test-output")]
            env = dict(PATH=str(root) + os.pathsep + os.environ["PATH"], CI_COMMIT_SHA=COMMIT)
            first = subprocess.run(command, env=env, capture_output=True, text=True, timeout=10)
            self.assertEqual(first.returncode, 7, first.stderr)
            second = subprocess.run(command + ["--resume"], env=env, capture_output=True, text=True, timeout=10)
            self.assertEqual(second.returncode, 7, second.stderr)
            self.assertIn("fixture compiler failed", second.stderr)


if __name__ == "__main__":
    unittest.main()
