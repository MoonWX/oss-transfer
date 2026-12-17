"""Offline tests. No queue, credentials or deployed service is required."""
import base64
import contextlib
import importlib.util
import io
import json
import os
from pathlib import Path
import sys
import tempfile
import unittest
from types import SimpleNamespace
from unittest import mock


def script(name):
    path = Path(__file__).resolve().parents[1] / (name + ".py")
    spec = importlib.util.spec_from_file_location(name, path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


bridge = script("forward-object-events")
disk = script("sample-disk-io")
EVENT = {"Records": [{"eventSource": "aws:s3", "eventName": "ObjectCreated:Put",
                      "s3": {"bucket": {"name": "source"}, "object": {"key": "a+b%2Bc"}}}]}
RAW = json.dumps(EVENT).encode()
RECEIPT = {"pending": 1, "ignored": 0, "accepted": 1, "coalesced": 0}


class RelayTest(unittest.TestCase):
    def setUp(self):
        self.stdout = io.StringIO()
        redirect = contextlib.redirect_stdout(self.stdout)
        redirect.__enter__()
        self.addCleanup(redirect.__exit__, None, None, None)

    def test_sns_smq_and_unmodified_keys(self):
        sns = {"Type": "Notification", "Message": RAW.decode()}
        self.assertEqual(bridge.decode(base64.b64encode(json.dumps(sns).encode())), EVENT)
        for body in (b"", b"{}", b"not-json", b'{"Message":"ignore"}', b'[]',
                     b"x" * (bridge.MAX_BYTES + 1)):
            with self.assertRaises(bridge.BridgeError):
                bridge.decode(body)

    def test_validate_cli_response_and_minimize_subprocess_environment(self):
        success = {"success": True, "data": RECEIPT}
        with mock.patch.object(bridge.subprocess, "run") as run, mock.patch.dict(
            os.environ, {"ALIBABA_CLOUD_ACCESS_KEY_ID": "fixture", "AWS_REGION": "test"}
        ):
            run.return_value = SimpleNamespace(returncode=0, stdout=json.dumps(success))
            self.assertEqual(bridge.forward(RAW, 101, "oss-transfer-cli"), RECEIPT)
            args, kwargs = run.call_args
            self.assertEqual(args[0], ["oss-transfer-cli", "--json", "task", "events", "101", "--file", "-"])
            self.assertNotIn("ALIBABA_CLOUD_ACCESS_KEY_ID", kwargs["env"])
            self.assertNotIn("AWS_REGION", kwargs["env"])
            self.assertEqual(json.loads(kwargs["input"]), EVENT)
            for code, output in [(1, success), (0, {}), (0, {"success": True, "data": {}}),
                                 (0, {"success": False, "data": RECEIPT}),
                                 (0, {"success": True, "data": dict(RECEIPT, accepted=0)})]:
                run.return_value = SimpleNamespace(returncode=code, stdout=json.dumps(output))
                with self.assertRaises(bridge.BridgeError):
                    bridge.forward(RAW, 101, "oss-transfer-cli")

    def test_sqs_ack_only_after_submit(self):
        client = mock.Mock()
        client.receive_message.return_value = {"Messages": [{"Body": RAW, "ReceiptHandle": "receipt"}]}
        def deliver(payload):
            client.delete_message.assert_not_called()
            self.assertEqual(payload, RAW)
            return RECEIPT
        with self.assertRaises(bridge.BridgeError):
            bridge.consume_sqs(client, "test", mock.Mock(side_effect=bridge.BridgeError()), True)
        client.delete_message.assert_not_called()
        bridge.consume_sqs(client, "test", deliver, True)
        client.delete_message.assert_called_once_with(QueueUrl="test", ReceiptHandle="receipt")
        self.assertEqual(json.loads(self.stdout.getvalue()), RECEIPT)

    def test_smq_receipt_is_only_deleted_for_success(self):
        class ClientError(Exception):
            type = "MessageNotExist"
        module = SimpleNamespace(MNSExceptionBase=ClientError)
        with mock.patch.dict(sys.modules, {"mns.mns_exception": module}):
            q = mock.Mock()
            q.receive_message.return_value = SimpleNamespace(message_body=RAW, receipt_handle="handle")
            with self.assertRaises(OSError):
                bridge.consume_smq(q, mock.Mock(side_effect=OSError), True)
            q.delete_message.assert_not_called()
            bridge.consume_smq(q, lambda _: RECEIPT, True)
            q.delete_message.assert_called_once_with("handle")
            q.receive_message.side_effect = ClientError()
            bridge.consume_smq(q, mock.Mock(side_effect=AssertionError), True)
            self.assertEqual(q.delete_message.call_count, 1)

    def test_kafka_failed_submission_stops_without_committing_later_offset(self):
        client = mock.Mock()
        first = mock.Mock()
        first.value.return_value = RAW
        first.error.return_value = None
        client.poll.side_effect = [first, mock.Mock()]
        with self.assertRaises(bridge.BridgeError):
            bridge.consume_kafka(client, "topic", mock.Mock(side_effect=bridge.BridgeError()), False)
        client.poll.assert_called_once()
        client.commit.assert_not_called()
        client.close.assert_called_once()
        client.poll.side_effect = [first]
        client.commit.return_value = [SimpleNamespace(error=None)]
        bridge.consume_kafka(client, "topic", lambda _: RECEIPT, True)
        client.commit.assert_called_once_with(message=first, asynchronous=False)
        with tempfile.TemporaryDirectory() as folder:
            path = Path(folder) / "test.json"
            path.write_text(json.dumps({"bootstrap.servers": "test", "group.id": "fixture",
                                        "enable.auto.commit": True, "enable.auto.offset.store": True}))
            cfg = bridge.kafka_config(path)
            self.assertFalse(cfg["enable.auto.commit"])
            self.assertFalse(cfg["enable.auto.offset.store"])
            self.assertEqual(cfg["auto.offset.reset"], "earliest")


class SamplerTest(unittest.TestCase):
    def test_summary_uses_full_elapsed_time_and_only_sampled_file_peaks(self):
        def snap(t, amount, opened):
            data = {"write_bytes": amount, "read_bytes": 0}
            return t, {"agent": ((15, 5), data, {"open_spool_files": opened}),
                       "block-vda": ("8:0", data, {})}
        series = [snap(0, 5, 0), snap(1, 3_000_005, 4), snap(4, 4_000_005, 1)]
        args = SimpleNamespace(interval=1, count=2, summary=True)
        with mock.patch.object(disk, "snapshot", side_effect=series), mock.patch.object(disk.time, "sleep"):
            result, = disk.collect(args)
        self.assertEqual((result["seconds"], result["windows"]), (4, 2))
        agent = result["counters"]["agent"]
        self.assertEqual(agent["write_Bps"], 1_000_000)
        self.assertEqual(agent["write_MBps"], 1)
        self.assertEqual(agent["write_MiBps"], 0.9537)
        self.assertEqual(agent["max_open_spool_files"], 4)
        self.assertNotIn("open_spool_files", agent)
        self.assertNotIn("max_open_spool_files", result["counters"]["block-vda"])
        args.summary = False
        with mock.patch.object(disk, "snapshot", side_effect=series), mock.patch.object(disk.time, "sleep"):
            items = list(disk.collect(args))
        self.assertEqual([row["counters"]["agent"]["open_spool_files"] for row in items], [4, 1])

    def test_summary_rejects_a_restart_between_matching_endpoints(self):
        data = {"write_bytes": 1, "read_bytes": 2}
        series = [(t, {"agent": ((15, start), data, {})}) for t, start in enumerate([5, 6, 5])]
        args = SimpleNamespace(interval=1, count=2, summary=True)
        with mock.patch.object(disk, "snapshot", side_effect=series), mock.patch.object(disk.time, "sleep"):
            with self.assertRaises(ValueError):
                list(disk.collect(args))

    def test_read_write_and_cancelled_are_reported_separately(self):
        one = {"write_bytes": 10, "read_bytes": 20, "cancelled_write_bytes": 0}
        two = {"write_bytes": 1010, "read_bytes": 120, "cancelled_write_bytes": 800}
        data = disk.delta((3, {"agent": ((1, 5), one, {})}), (5, {"agent": ((1, 5), two, {})}))
        self.assertEqual(data["counters"]["agent"]["write_Bps"], 500)
        self.assertEqual(data["counters"]["agent"]["read_Bps"], 50)
        self.assertEqual(data["counters"]["agent"]["cancelled_write_bytes"], 800)
        for bad in [(7, {"agent": ((1, 6), two, {})}), (7, {}),
                    (8, {"agent": ((1, 5), {**two, "read_bytes": 0}, {})})]:
            with self.assertRaises(ValueError):
                disk.delta((3, {"agent": ((1, 5), one, {})}), bad)

    def test_temp_count_reports_only_counts(self):
        with mock.patch.object(os, "listdir", return_value=["1", "2", "3", "4"]), mock.patch.object(
            os, "readlink",
            side_effect=["/private/spool/oss-transfer-part-1000",
                         "/private/incoming/.oss-transfer-" + "1"*32 + "-" + "f"*32 + ".tmp",
                         "/private/spool/.oss-transfer-" + "2"*32 + "-" + "f"*32 + ".tmp (deleted)",
                         FileNotFoundError()],
        ):
            self.assertEqual(disk.temp_counts("test"), {"open_spool_files": 2, "open_local_temps": 1})


if __name__ == "__main__":
    unittest.main()
