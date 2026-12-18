#!/usr/bin/env python3
"""Offline checks that failed acceptance retains bounded, sanitized evidence."""

import ast
import importlib.util
import json
from pathlib import Path
import re
import sys
import tempfile
import types
import unittest
from unittest import mock


ROOT = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location("cluster_diagnostics", ROOT / ".github/acceptance/cluster.py")
CLUSTER = importlib.util.module_from_spec(SPEC)
# These tests never use S3. Keep the diagnostic failure paths runnable without
# installing the acceptance client's dependencies or starting any service.
with mock.patch.dict(sys.modules, {"boto3": types.ModuleType("boto3"),
                                  "botocore": types.ModuleType("botocore"),
                                  "botocore.config": types.SimpleNamespace(Config=object)}):
    SPEC.loader.exec_module(CLUSTER)


class DiagnosticsTest(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.addCleanup(self.temporary.cleanup)
        self.harness = object.__new__(CLUSTER.Harness)
        self.harness.root = Path(self.temporary.name)
        self.harness.evidence = {}
        self.harness.secrets = ["known-secret"]

    def test_startup_credentials_redacted_before_the_harness_can_read_them(self):
        output = self.harness.scrub(
            "Initial administrator: admin\nInitial password: unseen_random-password\n"
            "Open the console to complete setup. Setup token: unseen_legacy-token\n")
        self.assertIn("Initial administrator: admin", output)
        self.assertIn("Initial password: [redacted]", output)
        self.assertIn("Setup token: [redacted]", output)
        self.assertNotIn("unseen_", output)

    def test_all_acceptance_redactors_hide_localized_startup_credentials(self):
        # Exercise the real scrub functions without starting their services or
        # installing S3 clients. Nested runtime helpers only close over secrets.
        for filename, function_name in (
                ('install.py', 'scrub'), ('setup.py', 'scrub'),
                ('cluster.py', 'scrub'), ('docker.py', 'scrub'),
                ('runtime-smoke.py', 'redact'), ('local-cli.py', 'scrub')):
            path = ROOT / '.github/acceptance' / filename
            source = ast.parse(path.read_text(encoding='utf-8'))
            functions = [node for node in ast.walk(source)
                         if isinstance(node, ast.FunctionDef) and node.name == function_name]
            self.assertEqual(len(functions), 1, filename)
            scope = {'re': re, 'secrets': [], 'private_values': []}
            exec(compile(ast.Module(body=functions, type_ignores=[]), str(path), 'exec'), scope)
            function = scope[function_name]
            if functions[0].args.args[0].arg == 'self':
                function = function.__get__(types.SimpleNamespace(secrets=[]))
            for label in ('Initial password', 'Setup token', '初始密码', '初始化密钥'):
                for colon in (': ', '：'):
                    with self.subTest(file=filename, label=label, colon=colon):
                        line = label + colon + 'unseen_random-password'
                        output = function('Installation: /tmp/master\n' + line + '\nTasks: cli task list\n')
                        self.assertNotIn('unseen_random-password', output)
                        self.assertIn('[redacted]', output)
                        self.assertIn('Installation: /tmp/master\n', output)
                        self.assertIn('\nTasks: cli task list\n', output)
                        # Evidence is sometimes serialized before scrubbing.
                        encoded = function(json.dumps({'message': line}))
                        self.assertNotIn('unseen_random-password', encoded)
                        self.assertIn('[redacted]', json.loads(encoded)['message'])

    def test_installer_password_extraction_accepts_both_terminal_languages(self):
        for filename in ('install.py', 'setup.py'):
            path = ROOT / '.github/acceptance' / filename
            tree = ast.parse(path.read_text(encoding='utf-8'))
            patterns = [ast.literal_eval(node.value) for node in tree.body
                        if isinstance(node, ast.Assign) and any(
                            isinstance(target, ast.Name) and target.id == 'INITIAL_PASSWORD_PATTERN'
                            for target in node.targets)]
            self.assertEqual(len(patterns), 1, filename)
            for label in ('Initial password', '初始密码'):
                for colon in (': ', '：'):
                    with self.subTest(file=filename, label=label, colon=colon):
                        output = ('Installation: /tmp/master\n' + label + colon +
                                  'current-password_1\nTasks: cli task list\n')
                        self.assertEqual(re.findall(patterns[0], output, re.MULTILINE),
                                         ['current-password_1'])
                        self.assertEqual(re.findall(patterns[0], label + colon + 'invalid password',
                                                    re.MULTILINE), [])

    def test_timeout_retains_last_poll_and_only_bounded_safe_fields(self):
        failure = AssertionError("original task completion timeout")
        last = {"taskIndex": 4, "status": "RUNNING", "putObjectCount": 12,
                "executionNodeIp": "node-known-secret", "errorCode": "x" * 400,
                "accessKey": "unknown-access", "secretKey": "unknown-secret",
                "sourceEndpoint": {"password": "nested-secret"},
                "errorMessage": "unexpected credential in upstream error"}
        self.harness.task = mock.Mock(side_effect=[dict(last, putObjectCount=1), last])
        self.harness.api = mock.Mock(return_value={"items": [dict(last, childTaskId=f"4-{i}") for i in range(30)],
                                                   "totalCount": 30})

        def timeout(check, description, seconds):
            self.assertIsNone(check())
            self.assertIsNone(check())
            raise failure

        with mock.patch.object(CLUSTER, "eventually", side_effect=timeout), self.assertRaises(AssertionError) as raised:
            self.harness.wait_task(4, timeout=120)
        self.assertIs(raised.exception, failure)
        self.harness.api.assert_called_once_with("/api/master/tasks/4/children?offset=0&limit=20",
                                                 timeout=3, max_bytes=256 * 1024)
        encoded = (self.harness.root / "evidence.json").read_text()
        diagnostic = json.loads(encoded)["taskWaitFailure"]
        self.assertEqual(diagnostic["task"]["putObjectCount"], 12)
        self.assertEqual(diagnostic["timeoutSeconds"], 120)
        self.assertEqual(diagnostic["task"]["executionNodeIp"], "node-[redacted]")
        self.assertEqual(len(diagnostic["task"]["errorCode"]), 256)
        self.assertEqual(len(diagnostic["children"]), 20)
        self.assertTrue(diagnostic["childrenTruncated"])
        for excluded in ("known-secret", "unknown-access", "unknown-secret", "nested-secret", "upstream error"):
            self.assertNotIn(excluded, encoded)

    def test_diagnostic_api_or_disk_failure_does_not_replace_original_error(self):
        for disk_failure in (False, True):
            with self.subTest(disk_failure=disk_failure):
                failure = OSError("original polling failure")
                self.harness.task = mock.Mock(side_effect=failure)
                self.harness.api = mock.Mock(side_effect=TimeoutError("known-secret"))
                save = CLUSTER.Harness.save.__get__(self.harness)
                self.harness.save = mock.Mock(side_effect=OSError("disk unavailable")) if disk_failure else save
                with self.assertRaises(OSError) as raised:
                    self.harness.wait_task(4)
                self.assertIs(raised.exception, failure)
                diagnostic = self.harness.evidence["taskWaitFailure"]
                self.assertIsNone(diagnostic["task"])
                self.assertEqual(diagnostic["childrenErrorType"], "TimeoutError")
                self.assertNotIn("known-secret", json.dumps(diagnostic))

    def sampler(self):
        sampler = mock.MagicMock()
        sampler.samples = [[1.0, 0, 0], [2.0, 128, 64]]
        sampler.__enter__.return_value = sampler
        sampler.__exit__.return_value = False
        self.harness.buckets = {"rate": "fixture-bucket"}
        self.harness.download_body = mock.Mock(return_value={})
        self.harness.create = mock.Mock(side_effect=[4, 5])
        self.harness.task_report = mock.Mock()
        return sampler

    def test_bandwidth_timeout_still_writes_physical_samples(self):
        sampler = self.sampler()
        failure = AssertionError("original bandwidth wait timeout")
        self.harness.wait_task = mock.Mock(side_effect=failure)
        with mock.patch.object(CLUSTER, "GrowthSampler", return_value=sampler), self.assertRaises(AssertionError) as raised:
            self.harness.bandwidth({})
        self.assertIs(raised.exception, failure)
        self.harness.wait_task.assert_called_once_with(4, timeout=120)
        self.assertEqual(json.loads((self.harness.root / "bandwidth-samples.json").read_text()), sampler.samples)
        sampler.evaluate.assert_not_called()

    def test_sample_write_failure_preserves_existing_failure(self):
        sampler = self.sampler()
        failure = AssertionError("original bandwidth wait timeout")
        self.harness.wait_task = mock.Mock(side_effect=failure)
        with mock.patch.object(CLUSTER, "GrowthSampler", return_value=sampler), \
                mock.patch.object(Path, "write_text", side_effect=OSError("disk unavailable")), \
                self.assertRaises(AssertionError) as raised:
            self.harness.bandwidth({})
        self.assertIs(raised.exception, failure)

    def test_successful_wait_does_not_collect_failure_diagnostics(self):
        completed = {"taskIndex": 4, "status": "COMPLETED"}
        self.harness.task = mock.Mock(return_value=completed)
        self.harness.api = mock.Mock()
        self.assertEqual(self.harness.wait_task(4), completed)
        self.harness.api.assert_not_called()
        self.assertEqual(self.harness.evidence, {})

    def test_payload_sampling_tracks_publication_without_counting_empty_padding_or_owner_markers(self):
        stage = self.harness.root / ".oss-transfer-staging-agent"
        stage.mkdir()
        (stage / ".oss-transfer-namespace").write_bytes(b"owner")
        pending = stage / ".oss-transfer-active.tmp"
        pending.write_bytes(b"abcd")
        target = self.harness.root / "large.bin"
        other = self.harness.root / "other.bin"
        other.write_bytes(b"123")
        names = [target.name, other.name]
        self.assertEqual(CLUSTER.measured_payload_bytes(self.harness.root, names), 7)
        target.hardlink_to(pending)
        self.assertEqual(CLUSTER.measured_payload_bytes(self.harness.root, names), 7)
        pending.unlink()
        self.assertEqual(CLUSTER.measured_payload_bytes(self.harness.root, names), 7)
        target.rename(pending)

        # Publication between discovery and stat must not lose the payload.
        original_stat = Path.stat

        def publish(path, *args, **kwargs):
            if path == pending:
                pending.rename(target)
            return original_stat(path, *args, **kwargs)

        with mock.patch.object(Path, "stat", publish):
            self.assertEqual(CLUSTER.measured_payload_bytes(self.harness.root, names), 7)
        self.assertTrue(target.exists())

    def test_payload_sampler_timestamps_the_measurement_and_skips_only_empty_keys(self):
        sampler = CLUSTER.GrowthSampler([Path("one"), Path("two")],
                                        {"a": {"size": 1}, "padding": {"size": 0}, "b": {"size": 2}})
        with mock.patch.object(CLUSTER.time, "monotonic", side_effect=[10.0, 10.5]), \
                mock.patch.object(CLUSTER, "measured_payload_bytes", side_effect=[1, 3]) as read:
            sampler.sample()
        self.assertEqual(sampler.samples, [[10.25, 1, 3]])
        self.assertEqual(sampler.longest_read, 0.5)
        self.assertEqual(read.call_args_list, [mock.call(Path("one"), ("a", "b")), mock.call(Path("two"), ("a", "b"))])

    def test_regressing_sample_fails_the_check_even_if_earlier_windows_passed(self):
        sampler = CLUSTER.GrowthSampler([self.harness.root], {"a": {"size": 4}})
        sampler.samples = [[1.0, 3]]

        def last_read(*_):
            sampler.stop_event.set()
            return 0

        with mock.patch.object(CLUSTER, "measured_payload_bytes", last_read):
            with self.assertRaisesRegex(AssertionError, "measured bytes fell from 3 to 0"):
                with sampler:
                    sampler.thread.join()
        self.assertEqual(sampler.samples[-1][1], 0)

    def test_two_mbps_sampling_rejects_independent_two_mbps_node_budgets(self):
        total, rate = 8 * CLUSTER.MIB, 250_000
        sampler = CLUSTER.GrowthSampler([], {})
        normal = [[index / 5, min(total, index * rate // 5), min(total, index * rate // 5)]
                  for index in range(180)]
        sampler.samples = normal
        result = sampler.evaluate(rate, [total, total])
        self.assertTrue(all(len(task["windows"]) >= 3 for task in result))
        # Two Agents independently spending the full 2 Mbps parent budget
        # produce 2.5 MB in five seconds. Also reject 30% overspeed so a slow
        # emulated CPU cannot hide a missing limiter inside boundary allowance.
        for factor in (1.3, 2):
            with self.subTest(factor=factor):
                sampler.samples = [[stamp, min(total, int(first * factor)), min(total, int(second * factor))]
                                   for stamp, first, second in normal]
                with self.assertRaisesRegex(AssertionError, "exceeded its cluster bandwidth"):
                    sampler.evaluate(rate, [total, total])


class RecoveryInjectionTest(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        self.harness = object.__new__(CLUSTER.Harness)
        self.harness.root = self.root
        self.harness.args = types.SimpleNamespace(recovery_bandwidth_mbps=16, single_upload=False)
        self.harness.buckets = {"source": "source", "rate": "rate"}
        self.harness.nodes = ["agent-1", "agent-2"]

    def test_node_test_limits_only_its_own_workers_and_restores_both_agents_on_failure(self):
        h = self.harness
        h.buckets["destination"] = "target"
        for serial in (False, True):
            with self.subTest(serial=serial):
                h.args.serial_node_objects = serial
                h.evidence = {"parameters": {}}
                initial = {node: {"maxConcurrentChildren": 9, "objectsPerChild": index + 3}
                           for index, node in enumerate(h.nodes)}
                current = {node: dict(value) for node, value in initial.items()}

                def api(path, body=None, method=None):
                    if path == "/api/master/worker-status":
                        return {"workers": {node: {"executionStatus": dict(value)} for node, value in current.items()}}
                    self.assertEqual(method, "PUT")
                    current[path.split("/")[-1]].update(body)

                def create(*args):
                    for node in h.nodes:
                        self.assertEqual(current[node]["maxConcurrentChildren"], 1)
                        self.assertEqual(current[node]["objectsPerChild"], 1 if serial else initial[node]["objectsPerChild"])
                    raise RuntimeError("injected create failure")

                h.api, h.create = api, create
                with self.assertRaisesRegex(RuntimeError, "injected create failure"):
                    h.node_membership({"item": {}})
                self.assertEqual(initial, current)

    def test_finished_transfer_cannot_satisfy_an_injection_check(self):
        CLUSTER.require_unfinished(False, 3, 256, "Stop", 16)
        for finished, published in ((True, 0), (False, 256)):
            with self.subTest(finished=finished, published=published):
                with self.assertRaisesRegex(AssertionError, "finished before injection.*RECOVERY_BANDWIDTH_MBPS"):
                    CLUSTER.require_unfinished(finished, published, 256, "Crash", 16)

    def test_published_files_count_only_complete_targets(self):
        manifest = {"a.bin": {"size": 4}, "b.bin": {"size": 4}, "c.bin": {"size": 4}}
        (self.root / "a.bin").write_bytes(b"full")
        (self.root / "b.bin").write_bytes(b"pa")
        self.assertEqual(CLUSTER.published_files(self.root, manifest), ["a.bin"])

    def test_stop_check_fails_loudly_when_the_upload_already_finished(self):
        manifest = {f"{index:04d}.bin": {"size": 1} for index in range(256)}
        self.harness.create = mock.Mock(return_value=7)
        self.harness.list_objects = mock.Mock(return_value={"resume/" + key: 1 for key in manifest})
        self.harness.task = mock.Mock(return_value={"status": "COMPLETED"})
        self.harness.api = mock.Mock()
        with self.assertRaisesRegex(AssertionError, "Stop test transfer finished before injection"):
            self.harness.recovery(self.root, manifest)
        self.harness.api.assert_not_called()
        self.assertEqual(self.harness.create.call_args.args[1]["taskBandwidthLimitMbps"], 16)

    def test_stop_that_arrives_after_completion_names_the_cause(self):
        manifest = {f"{index:04d}.bin": {"size": 1} for index in range(256)}
        self.harness.create = mock.Mock(return_value=7)
        self.harness.list_objects = mock.Mock(return_value={"resume/0000.bin": 1, "resume/0001.bin": 1,
                                                            "resume/0002.bin": 1, "resume/0003.bin": 1})
        self.harness.task = mock.Mock(side_effect=[{"status": "RUNNING"}, {"status": "COMPLETED"}])
        self.harness.api = mock.Mock()
        self.harness.wait_task = mock.Mock(side_effect=AssertionError("Task 7 ended as COMPLETED"))
        with self.assertRaisesRegex(AssertionError, "Stop test transfer finished before injection"):
            self.harness.recovery(self.root, manifest)

    def test_crash_hook_inspects_disk_after_both_kills_and_before_restart(self):
        events = []
        process = lambda name: mock.Mock(kill=lambda: events.append("kill " + name), wait=mock.Mock())
        self.harness.master = process("master")
        self.harness.agent_processes = [process("agent")]
        self.harness.api = mock.Mock(return_value={"nodes": [{"address": "a", "id": 1}]})
        self.harness.start_master = lambda: events.append("start master")
        self.harness.start_agent = lambda index: events.append("start agent")
        self.harness.online = mock.Mock(return_value=[{"address": "a", "id": 1}])
        self.harness.task = mock.Mock(return_value={"status": "RUNNING"})
        self.harness.kill_restart(7, killed=lambda: events.append("inspect"))
        self.assertEqual(events, ["kill master", "kill agent", "inspect", "start master", "start agent"])

    def test_crash_check_reads_the_download_layout_and_fails_when_fully_published(self):
        manifest = {f"{index:04d}.bin": {"size": 1} for index in range(4)}
        objects = {"resume/" + key: 1 for key in manifest}
        listed = iter([{key: 1 for key in list(objects)[:index]} for index in (4, 2, 2, 2)])
        self.harness.list_objects = mock.Mock(side_effect=lambda *args: next(listed, {"resume/0000.bin": 1, "resume/0001.bin": 1}))
        self.harness.create = mock.Mock(side_effect=[7, 7, 8])
        self.harness.api = mock.Mock()
        self.harness.wait_task = mock.Mock(return_value={"putObjectCount": 2})
        statuses = iter([{"status": "RUNNING"}, {"status": "STOPPED"}])
        self.harness.task = mock.Mock(side_effect=lambda task_id: next(statuses, {"status": "RUNNING"}))
        self.harness.verify_task = mock.Mock(return_value={})
        self.harness.verify_s3 = mock.Mock()
        self.harness.record = mock.Mock()
        target = self.root / "crash-download"
        # The download writes PREFIX/KEY under the target, as verify_local reads it.
        (target / "rate").mkdir(parents=True)
        (target / "rate" / (".oss-transfer-" + "0" * 64 + "-" + "0" * 32 + ".tmp")).write_bytes(b"x" * (2 * CLUSTER.MIB))
        for key in manifest:
            (target / "rate" / key).write_bytes(b"x")

        def kill_restart(task_id, killed=None):
            if killed:
                killed()
        self.harness.kill_restart = kill_restart
        with mock.patch.object(CLUSTER.time, "sleep"), \
                self.assertRaisesRegex(AssertionError, r"Crash test transfer finished before injection \(4/4"):
            self.harness.recovery(self.root / "upload", manifest)

    def test_fixtures_upload_before_the_exclusive_gate_and_measurements_after(self):
        tree = ast.parse((ROOT / ".github/acceptance/cluster.py").read_text(encoding="utf-8"))
        main = next(node for node in tree.body if isinstance(node, ast.FunctionDef) and node.name == "main")
        lines = {}
        for node in ast.walk(main):
            if isinstance(node, ast.Call):
                name = getattr(node.func, "attr", getattr(node.func, "id", None))
                if name in ("rate_fixture", "wait_for_exclusive", "bandwidth", "recovery"):
                    lines.setdefault(name, []).append(node.lineno)
        self.assertEqual(len(lines["rate_fixture"]), 2)
        self.assertLess(max(lines["rate_fixture"]), min(lines["wait_for_exclusive"]))
        self.assertLess(max(lines["wait_for_exclusive"]), min(lines["bandwidth"] + lines["recovery"]))


if __name__ == "__main__":
    unittest.main()
