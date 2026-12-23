#!/usr/bin/env python3
"""Check that target-test artifacts cannot silently omit tests or change identity."""
import copy
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import stat
import struct
import tempfile
import unittest
from unittest import mock

ROOT = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location("test_binaries", ROOT / ".github/acceptance/test-binaries.py")
TESTS = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(TESTS)


class TestArtifacts(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory(prefix="go test artifacts ")
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        self.repo, self.directory = self.root / "repo", self.root / "artifacts"
        self.repo.mkdir()
        (self.directory / "bin").mkdir(parents=True)
        self.commit = "a" * 40
        self.environment = mock.patch.dict(os.environ, {"GITHUB_SHA": self.commit, "GITHUB_ENV": ""})
        self.environment.start()
        self.addCleanup(self.environment.stop)
        (self.repo / "go.mod").write_text("module github.com/MoonWX/oss-transfer\n")
        for relative in ("internal/agentservice/service_test.go", "internal/task/integer_test.go", "cli/cli_test.go"):
            path = self.repo / relative
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("package qa\n")
        (self.repo / "cli/go.mod").write_text("module oss-transfer-cli\n")
        (self.repo / "internal/task/windows_test.go").write_text("//go:build windows\n\npackage qa\n")
        self.manifest = {"schema": 1, "platform": "linux/armv7", "commit": self.commit, "goVersion": "go1.26.5",
                         "testSources": TESTS.source_inventory(self.repo, TESTS.PLATFORMS["linux/armv7"], "go1.26.5"),
                         "tests": [], "fixtures": []}
        for cwd in ("internal/agentservice", "internal/task", "cli"):
            binary = "bin/" + cwd.replace("/", "-") + ".test"
            self.elf(binary)
            self.manifest["tests"].append({"cwd": cwd, "package": "oss-transfer-cli" if cwd == "cli" else "github.com/MoonWX/oss-transfer/" + cwd,
                                           "binary": binary, "sha256": TESTS.digest(self.directory / binary),
                                           "testFiles": sorted(p for p in self.manifest["testSources"] if str(Path(p).parent) == cwd)})
        for name in TESTS.FIXTURES:
            source = ".github/acceptance/fixtures/" + name + ".go"
            path = self.repo / source
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("package main\n")
            binary = "bin/" + name
            self.elf(binary)
            self.manifest["fixtures"].append({"name": name, "source": source, "sourceSha256": TESTS.digest(path),
                                              "binary": binary, "sha256": TESTS.digest(self.directory / binary)})
        self.save()

    def elf(self, binary):
        header = bytearray(64)
        header[:6] = b"\x7fELF\x01\x01"
        struct.pack_into("<H", header, 18, 40)
        (self.directory / binary).write_bytes(header)

    def save(self):
        (self.directory / "manifest.json").write_text(json.dumps(self.manifest))

    def verify(self, **kwargs):
        return TESTS.verify("linux/armv7", self.directory, self.repo, **kwargs)

    def test_verified_artifacts_restore_mode_and_publish_quoted_paths_without_go(self):
        env_file = self.root / "test.env"
        github_env = self.root / "github.env"
        with mock.patch.dict(os.environ, {"GITHUB_ENV": str(github_env)}), mock.patch.object(TESTS.subprocess, "check_output", side_effect=AssertionError("external tools are forbidden")):
            self.verify(env_file=env_file)
        for item in self.manifest["tests"] + self.manifest["fixtures"]:
            self.assertTrue((self.directory / item["binary"]).stat().st_mode & stat.S_IXUSR)
        text = env_file.read_text()
        self.assertIn("export QA_MULTIPART_TEST_BINARY='", text)
        self.assertEqual(len(github_env.read_text().splitlines()), 3)

    def test_missing_or_duplicate_packages_and_test_sources_fail_closed(self):
        original = copy.deepcopy(self.manifest)
        for mutation in ("omit-package", "duplicate-package", "omit-file", "omit-inventory", "wrong-cwd"):
            with self.subTest(mutation=mutation):
                self.manifest = copy.deepcopy(original)
                if mutation == "omit-package":
                    self.manifest["tests"].pop()
                elif mutation == "duplicate-package":
                    self.manifest["tests"].append(copy.deepcopy(self.manifest["tests"][0]))
                elif mutation == "omit-file":
                    self.manifest["tests"][0]["testFiles"] = []
                elif mutation == "omit-inventory":
                    self.manifest["testSources"].pop("internal/task/integer_test.go")
                else:
                    self.manifest["tests"][0]["cwd"] = "../outside"
                self.save()
                with self.assertRaises(ValueError):
                    self.verify()

    def test_changed_source_commit_or_binary_is_rejected(self):
        with mock.patch.dict(os.environ, {"GITHUB_SHA": "b" * 40}):
            with self.assertRaises(ValueError):
                self.verify()
        path = self.repo / "internal/task/integer_test.go"
        original = path.read_text()
        path.write_text(original + "// changed\n")
        with self.assertRaises(ValueError):
            self.verify()
        path.write_text(original)
        binary = self.directory / self.manifest["tests"][0]["binary"]
        binary.write_bytes(binary.read_bytes() + b"corrupted")
        with self.assertRaises(ValueError):
            self.verify()

    def test_wrong_elf_architecture_is_rejected_even_with_updated_checksum(self):
        item = self.manifest["tests"][0]
        path = self.directory / item["binary"]
        data = bytearray(path.read_bytes())
        struct.pack_into("<H", data, 18, 62)
        path.write_bytes(data)
        item["sha256"] = TESTS.digest(path)
        self.save()
        with self.assertRaises(ValueError):
            self.verify()

    def test_binary_symlink_cannot_escape_artifact_directory(self):
        item = self.manifest["tests"][0]
        path = self.directory / item["binary"]
        outside = self.root / "outside.test"
        path.rename(outside)
        path.symlink_to(outside)
        with self.assertRaises(ValueError):
            self.verify()

    def test_target_constraints_keep_arm_tests_and_exclude_other_platforms(self):
        directory = self.repo / "internal/task"
        cases = {"boundary_linux_arm_test.go": ("package qa\n", True),
                 "boundary_linux_amd64_test.go": ("package qa\n", False),
                 "boundary_freebsd_test.go": ("package qa\n", False),
                 "portable_test.go": ("//go:build (linux || freebsd) && !cgo && go1.26\n\npackage qa\n", True),
                 "native_test.go": ("//go:build cgo || (freebsd && amd64)\n\npackage qa\n", False)}
        for name, (source, expected) in cases.items():
            path = directory / name
            path.write_text(source)
            self.assertEqual(TESTS.selected_test(path, TESTS.PLATFORMS["linux/armv7"], "go1.26.5"), expected, name)

    def test_verification_failure_still_writes_evidence(self):
        self.manifest["fixtures"] = []
        self.save()
        output = self.root / "evidence"
        self.assertEqual(TESTS.run("linux/armv7", self.directory, self.repo, output, 2), 1)
        evidence = json.loads((output / "evidence.json").read_text())
        self.assertEqual(evidence["phase"], "verify")
        self.assertEqual(evidence["result"], "failed")

    def test_runner_keeps_all_package_logs_when_one_process_fails(self):
        manifest = copy.deepcopy(self.manifest)
        manifest["tests"] = manifest["tests"][:2]
        for index, item in enumerate(manifest["tests"]):
            path = self.directory / item["binary"]
            path.write_text("#!/bin/sh\nprintf '%s\\n' 'package output' '--- PASS: TestFixture (0.00s)' 'PASS'\nexit " + str(index) + "\n")
            path.chmod(0o755)
        output = self.root / "run"
        with mock.patch.object(TESTS, "verify", return_value=manifest):
            self.assertEqual(TESTS.run("linux/armv7", self.directory, self.repo, output, 2), 1)
        evidence = json.loads((output / "evidence.json").read_text())
        self.assertEqual(len(evidence["packages"]), 2)
        self.assertEqual({item["exitCode"] for item in evidence["packages"]}, {0, 1})
        for item in evidence["packages"]:
            self.assertIn("package output", (output / item["log"]).read_text())

    def test_success_exit_without_tests_cannot_pass(self):
        manifest = copy.deepcopy(self.manifest)
        manifest["tests"] = manifest["tests"][:1]
        path = self.directory / manifest["tests"][0]["binary"]
        path.write_text("#!/bin/sh\nprintf 'helper returned successfully\\n'\n")
        path.chmod(0o755)
        output = self.root / "no-tests"
        with mock.patch.object(TESTS, "verify", return_value=manifest):
            self.assertEqual(TESTS.run("linux/armv7", self.directory, self.repo, output, 2), 1)
        result = json.loads((output / "evidence.json").read_text())["packages"][0]
        self.assertEqual(result["exitCode"], 0)
        self.assertEqual(result["passedTests"], 0)
        self.assertEqual(result["result"], "failed")

    def test_transient_group_teardown_requires_confirmed_exit(self):
        process = mock.Mock(pid=123, returncode=0)
        with mock.patch.object(TESTS.time, "sleep"), mock.patch.object(
                TESTS.os, "killpg", side_effect=[PermissionError(), PermissionError(), ProcessLookupError()]) as send:
            TESTS.reap_session(process)
        self.assertEqual(send.call_args_list, [
            mock.call(123, TESTS.signal.SIGKILL), mock.call(123, 0), mock.call(123, 0)])

    def test_group_cleanup_preserves_permission_errors(self):
        for code, responses in ((None, [PermissionError()]), (0, [PermissionError(), None]),
                                (1, PermissionError())):
            process = mock.Mock(pid=123, returncode=code)
            with self.subTest(code=code), mock.patch.object(TESTS.time, "sleep"), mock.patch.object(
                    TESTS.os, "killpg", side_effect=responses) as send, self.assertRaises(PermissionError):
                TESTS.reap_session(process)
            self.assertEqual(send.call_args_list[0], mock.call(123, TESTS.signal.SIGKILL))
            self.assertTrue(all(call == mock.call(123, 0) for call in send.call_args_list[1:]))
            process.wait.assert_not_called()

    def test_all_platforms_use_native_package_timeout_with_cleanup_grace(self):
        manifest = copy.deepcopy(self.manifest)
        manifest["tests"] = manifest["tests"][:1]
        for platform in TESTS.SUPPORTED:
            with self.subTest(platform=platform):
                timeout = 900
                process = mock.Mock(pid=123456, wait=mock.Mock(return_value=0))

                def start(command, **kwargs):
                    self.assertIn(f"-test.timeout={timeout}s", command)
                    kwargs["stdout"].write("--- PASS: TestFixture (0.00s)\nPASS\n")
                    return process

                output = self.root / platform.replace("/", "-")
                with mock.patch.object(TESTS, "verify", return_value=manifest), \
                        mock.patch.object(TESTS.subprocess, "Popen", side_effect=start), \
                        mock.patch.object(TESTS.os, "killpg"):
                    self.assertEqual(TESTS.run(platform, self.directory, self.repo, output, 1), 0)
                process.wait.assert_any_call(timeout=timeout + 15)
                evidence = json.loads((output / "evidence.json").read_text())
                self.assertEqual(evidence["packages"][0]["timeoutSeconds"], timeout)

    def test_one_compile_per_module_rejects_colliding_or_missing_executables(self):
        packages = [{"ImportPath": "github.com/MoonWX/oss-transfer/internal/task"},
                    {"ImportPath": "github.com/MoonWX/oss-transfer/cmd/task"}]
        with mock.patch.object(TESTS.subprocess, "run", side_effect=AssertionError("go must not run")):
            with self.assertRaisesRegex(ValueError, "collide"):
                TESTS.compile_module(".", packages, self.root, {}, "linux/armv7")
        packages = [{"ImportPath": "github.com/MoonWX/oss-transfer/internal/task"},
                    {"ImportPath": "github.com/MoonWX/oss-transfer/internal/agent"}]
        calls = []

        def go(command, **kwargs):
            calls.append(command)
            # A silently skipped package must not shrink the artifact.
            (Path(command[command.index("-o") + 1]) / "task.test").write_bytes(b"binary")
            return mock.Mock(returncode=0)

        (self.root / "missing").mkdir()
        with mock.patch.object(TESTS.subprocess, "run", side_effect=go):
            with self.assertRaisesRegex(ValueError, "agent.test"):
                TESTS.compile_module(".", packages, self.root / "missing", {}, "linux/armv7")
        self.assertEqual(len(calls), 1)
        self.assertEqual(calls[0][:5], ["go", "test", "-c", "-trimpath", "-ldflags=-s -w"])
        self.assertEqual(calls[0][-1], "./...")

    def test_master_runs_as_shards_that_cover_every_listed_test_once(self):
        manifest = copy.deepcopy(self.manifest)
        (self.repo / "internal/master").mkdir(parents=True)
        master = {"cwd": "internal/master", "package": "github.com/MoonWX/oss-transfer/internal/master",
                  "binary": "bin/internal-master.test", "sha256": "0" * 64, "testFiles": []}
        manifest["tests"] = [manifest["tests"][1], master]
        listed = ["TestA", "TestB", "TestC", "TestD", "TestUntimed"]
        ran = self.root / "ran"
        script = self.directory / master["binary"]
        script.write_text("#!/bin/sh\n"
                          "for arg; do case $arg in -test.list) printf '%s\\n' " + " ".join(listed) + "; exit 0;; "
                          "-test.run=*) pattern=${arg#-test.run=};; esac; done\n"
                          "for name in " + " ".join(listed) + "; do\n"
                          "  if printf '%s\\n' \"$name\" | grep -Eq \"$pattern\"; then\n"
                          "    echo \"$name\" >> '" + str(ran) + "'; echo \"--- PASS: $name (0.00s)\"; fi\n"
                          "done\necho PASS\n")
        script.chmod(0o755)
        task = self.directory / manifest["tests"][0]["binary"]
        task.write_text("#!/bin/sh\nprintf '%s\\n' '--- PASS: TestTask (0.00s)' PASS\n")
        task.chmod(0o755)
        timings = {"package": "internal/master", "shards": 3, "packageOrder": ["internal/master"],
                   "seconds": {"TestA": 5, "TestB": 4, "TestC": 3, "TestD": 1}}
        output = self.root / "sharded"
        with mock.patch.object(TESTS, "verify", return_value=manifest), \
                mock.patch.object(TESTS.SHARDS, "load_timings", return_value=timings):
            self.assertEqual(TESTS.run("linux/armv7", self.directory, self.repo, output, 4), 0)
        self.assertEqual(sorted(ran.read_text().split()), listed)
        evidence = json.loads((output / "evidence.json").read_text())
        shards = [item for item in evidence["packages"] if item["package"].endswith("/master")]
        self.assertEqual([item["shard"] for item in shards], ["1/3", "2/3", "3/3"])
        self.assertEqual(sum(item["tests"] for item in shards), len(listed))
        self.assertEqual(evidence["untimedTests"], ["TestUntimed"])
        self.assertEqual(len({item["log"] for item in evidence["packages"]}), 4)

    def test_platform_scope_skips_neutral_packages_and_runs_declared_master_tests(self):
        manifest = copy.deepcopy(self.manifest)
        (self.repo / "internal/master").mkdir(parents=True)
        (self.repo / "internal/master/platform_test.go").write_text(
            "package master\n\nfunc TestB(t *testing.T) {}\nfunc TestD(t *testing.T) {}\n")
        master = {"cwd": "internal/master", "package": "github.com/MoonWX/oss-transfer/internal/master",
                  "binary": "bin/internal-master.test", "sha256": "0" * 64, "testFiles": []}
        manifest["tests"] = [manifest["tests"][0], manifest["tests"][1], master]
        listed = ["TestA", "TestB", "TestC", "TestD"]
        ran = self.root / "ran-platform"
        script = self.directory / master["binary"]
        script.write_text("#!/bin/sh\n"
                          "for arg; do case $arg in -test.list) printf '%s\\n' " + " ".join(listed) + "; exit 0;; "
                          "-test.run=*) pattern=${arg#-test.run=};; esac; done\n"
                          "for name in " + " ".join(listed) + "; do\n"
                          "  if printf '%s\\n' \"$name\" | grep -Eq \"$pattern\"; then\n"
                          "    echo \"$name\" >> '" + str(ran) + "'; echo \"--- PASS: $name (0.00s)\"; fi\n"
                          "done\necho PASS\n")
        script.chmod(0o755)
        for item in manifest["tests"][:2]:
            path = self.directory / item["binary"]
            path.write_text("#!/bin/sh\necho " + item["cwd"] + " >> '" + str(ran) + "'\n"
                            "printf '%s\\n' '--- PASS: TestOther (0.00s)' PASS\n")
            path.chmod(0o755)
        timings = {"package": "internal/master", "shards": 3, "packageOrder": ["internal/master"],
                   "platformScope": {"skipPackages": ["internal/task"], "packageTestFiles": ["platform_test.go"], "shards": 2},
                   "seconds": {"TestA": 5, "TestB": 4, "TestC": 3, "TestD": 1}}
        output = self.root / "platform-scope"
        with mock.patch.object(TESTS, "verify", return_value=manifest), \
                mock.patch.object(TESTS.SHARDS, "load_timings", return_value=timings):
            self.assertEqual(TESTS.run("linux/armv7", self.directory, self.repo, output, 4, "platform"), 0)
        self.assertEqual(sorted(ran.read_text().split()), ["TestB", "TestD", "internal/agentservice"])
        evidence = json.loads((output / "evidence.json").read_text())
        self.assertEqual((evidence["scope"], evidence["skippedPackages"], evidence["platformTests"]),
                         ("platform", ["internal/task"], ["TestB", "TestD"]))
        self.assertEqual([item["shard"] for item in evidence["packages"] if "shard" in item], ["1/2", "2/2"])
        # The same artifact under the full scope runs every package and test.
        ran.unlink()
        with mock.patch.object(TESTS, "verify", return_value=manifest), \
                mock.patch.object(TESTS.SHARDS, "load_timings", return_value=timings):
            self.assertEqual(TESTS.run("linux/armv7", self.directory, self.repo, self.root / "full-scope", 4), 0)
        self.assertEqual(sorted(ran.read_text().split()), listed + ["internal/agentservice", "internal/task"])

    def test_platform_scope_rejects_a_skipped_package_missing_from_the_artifact(self):
        timings = {"package": "internal/master", "shards": 3, "packageOrder": [], "seconds": {},
                   "platformScope": {"skipPackages": ["internal/renamed"], "packageTestFiles": []}}
        output = self.root / "renamed"
        with mock.patch.object(TESTS, "verify", return_value=self.manifest), \
                mock.patch.object(TESTS.SHARDS, "load_timings", return_value=timings):
            self.assertEqual(TESTS.run("linux/armv7", self.directory, self.repo, output, 4, "platform"), 1)
        self.assertIn("skips unknown packages", json.loads((output / "evidence.json").read_text())["error"])

    def test_unparseable_master_listing_fails_the_run(self):
        manifest = copy.deepcopy(self.manifest)
        (self.repo / "internal/master").mkdir(parents=True)
        manifest["tests"] = [{"cwd": "internal/master", "package": "github.com/MoonWX/oss-transfer/internal/master",
                              "binary": "bin/internal-master.test", "sha256": "0" * 64, "testFiles": []}]
        script = self.directory / "bin/internal-master.test"
        script.write_text("#!/bin/sh\necho 'TestA'; echo 'fatal: cannot list'\n")
        script.chmod(0o755)
        output = self.root / "bad-listing"
        with mock.patch.object(TESTS, "verify", return_value=manifest):
            self.assertEqual(TESTS.run("linux/armv7", self.directory, self.repo, output, 4), 1)
        evidence = json.loads((output / "evidence.json").read_text())
        self.assertIn("Unexpected go test -list output", evidence["error"])
        self.assertEqual(evidence["packages"], [])


class NativeFixtureArtifacts(unittest.TestCase):
    """Native acceptance runs no Go: it gets only the executables it would compile."""

    def setUp(self):
        temporary = tempfile.TemporaryDirectory(prefix="native fixtures ")
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        self.repo, self.directory = self.root / "repo", self.root / "fixtures"
        self.repo.mkdir()
        (self.directory / "bin").mkdir(parents=True)
        self.commit = "c" * 40
        environment = mock.patch.dict(os.environ, {"GITHUB_SHA": self.commit, "GITHUB_ENV": ""})
        environment.start()
        self.addCleanup(environment.stop)
        (self.repo / "go.mod").write_text("module github.com/MoonWX/oss-transfer\n")
        # A Windows checkout converts sources to CRLF; the Linux build saw LF.
        sources = {"internal/agentservice/recovery_test.go": "package agentservice\r\n",
                   "internal/agentservice/local_path_linux_test.go": "//go:build linux\n\npackage agentservice\n",
                   "internal/task/integer_test.go": "package task\n"}
        for relative, text in sources.items():
            path = self.repo / relative
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(text.encode())
        self.manifest = {"schema": 1, "kind": "fixtures", "platform": "windows/arm64", "commit": self.commit,
                         "goVersion": "go1.26.5", "tests": [], "fixtures": [],
                         "testSources": {"internal/agentservice/recovery_test.go":
                                         hashlib.sha256(b"package agentservice\n").hexdigest()}}
        binary = "bin/internal-agentservice.test.exe"
        self.pe(binary)
        self.manifest["tests"].append({"package": "github.com/MoonWX/oss-transfer/internal/agentservice",
                                       "cwd": "internal/agentservice", "binary": binary,
                                       "testFiles": ["internal/agentservice/recovery_test.go"],
                                       "sha256": TESTS.digest(self.directory / binary)})
        for name in TESTS.FIXTURES:
            source = ".github/acceptance/fixtures/" + name + ".go"
            path = self.repo / source
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("package main\n")
            self.pe("bin/" + name + ".exe")
            self.manifest["fixtures"].append({"name": name, "source": source, "sourceSha256": TESTS.source_digest(path),
                                              "binary": "bin/" + name + ".exe",
                                              "sha256": TESTS.digest(self.directory / ("bin/" + name + ".exe"))})
        self.save()

    def pe(self, binary, machine=0xAA64):
        data = bytearray(128)
        data[:2] = b"MZ"
        struct.pack_into("<I", data, 60, 64)
        data[64:68] = b"PE\0\0"
        struct.pack_into("<H", data, 68, machine)
        (self.directory / binary).write_bytes(data)

    def save(self):
        (self.directory / "manifest.json").write_text(json.dumps(self.manifest))

    def test_fixture_bundle_publishes_all_three_executables_for_its_platform(self):
        env_file = self.root / "fixtures.env"
        manifest = TESTS.verify("windows/arm64", self.directory, self.repo, env_file=env_file)
        self.assertEqual(len(manifest["tests"]), 1)
        text = env_file.read_text()
        for variable in ("QA_MULTIPART_TEST_BINARY", "QA_FAILURE_MASTER", "QA_ROLLBACK_CLI"):
            self.assertIn("export " + variable + "=", text)
        self.assertIn("internal-agentservice.test.exe", text)

    def test_fixture_bundle_rejects_wrong_kind_platform_architecture_or_source(self):
        with self.assertRaisesRegex(ValueError, "platform or commit differs"):
            TESTS.verify("windows/amd64", self.directory, self.repo)
        # An emulated platform needs every test package, never a fixture bundle.
        self.manifest["platform"] = "linux/armv7"
        self.save()
        with self.assertRaisesRegex(ValueError, "kind does not match"):
            TESTS.verify("linux/armv7", self.directory, self.repo)
        self.manifest["platform"] = "windows/amd64"
        self.save()
        with self.assertRaisesRegex(ValueError, "Test executable has the wrong platform"):
            TESTS.verify("windows/amd64", self.directory, self.repo)
        self.manifest["platform"] = "windows/arm64"
        del self.manifest["kind"]
        self.save()
        with self.assertRaisesRegex(ValueError, "kind does not match"):
            TESTS.verify("windows/arm64", self.directory, self.repo)
        self.manifest["kind"] = "fixtures"
        self.save()
        (self.repo / "internal/agentservice/new_test.go").write_text("package agentservice\n")
        with self.assertRaisesRegex(ValueError, "inventory"):
            TESTS.verify("windows/arm64", self.directory, self.repo)

    def test_windows_constraints_exclude_unix_only_tests(self):
        path = self.repo / "internal/agentservice/unix_test.go"
        path.write_text("//go:build unix\n\npackage agentservice\n")
        self.assertFalse(TESTS.selected_test(path, TESTS.PLATFORMS["windows/arm64"], "go1.26.5"))
        self.assertTrue(TESTS.selected_test(path, TESTS.PLATFORMS["darwin/arm64"], "go1.26.5"))


if __name__ == "__main__":
    unittest.main()
