"""Checks for the offline recovery lists. No network or customer data."""
import csv
import importlib.util
import io
import json
from pathlib import Path
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch
import zipfile

spec = importlib.util.spec_from_file_location("prepare_recovery", Path(__file__).parents[1] / "prepare-recovery.py")
app = importlib.util.module_from_spec(spec)
spec.loader.exec_module(app)


def write_csv(archive, name, header, rows):
    buf = io.StringIO(newline="")
    writer = csv.writer(buf)
    writer.writerow(header.split())
    for row in rows:
        writer.writerow([("'" + v if v and v[0] in "'=+-@\t\r\n" else v)
                         if isinstance(v, str) else v for v in row])
    archive.writestr(name, buf.getvalue())


def report(file, tasks, mismatch=False):
    metadata, summaries, objects = [], [], []
    for number, rows in tasks.items():
        count, size = app.Counter(), app.Counter()
        for key, status, length, committed in rows:
            count[status] += 1
            size[status] += length
            objects.append([number, "OSS_TO_LOCAL", key, "src", "bucket", key, "/old/" + key, "", length,
                            status, "", "true" if committed else "false"])
        metadata.append(dict(parentTaskId=number, stableSnapshot=True, fileRows=len(rows) + int(mismatch),
                             resultCounts=count, resultBytes=size, scanComplete=True, countsReconciled=not count["UNKNOWN"],
                             partialReasons=["NODE_REPORT_INCOMPLETE"] if count["UNKNOWN"] else []))
        summaries.append(["TASK", number, "OSS_TO_LOCAL", "OSS:src/bucket", "PRESERVE"])
    with zipfile.ZipFile(file, "w", zipfile.ZIP_DEFLATED) as z:
        z.writestr("report-metadata.json", json.dumps(dict(schemaVersion=4, tasks=metadata)))
        write_csv(z, "task-summary.csv", "rowType parentTaskId direction sourceEndpoint keyMappingMode", summaries)
        write_csv(z, "file-results.csv", "parentTaskId direction logicalKey sourceS3Alias sourceBucket sourceKey destinationPath destinationKey size result reasonCode targetCommitted", objects)


class OfflineRecoveryTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.work = Path(tmp.name)
        self.a, self.b = self.work / "a.zip", self.work / "b.zip"
        self.out = self.work / "out"
        self.args = SimpleNamespace(output=self.out, reports=[self.a, self.b], task=[], parts=2, cli="oss-transfer-cli")

    def test_two_reports_including_large_child_and_unsafe_outcomes(self):
        expected = {"目录/" + str(i) for i in range(13412)} | {"'=a", "@a", "=SUM(1)", " spaced ", "+foo", "中文, #;bar"}
        items = [(key, "FAILED", 4, False) for key in sorted(expected)]
        report(self.a, {2: items + [("skip", "SKIPPED", 3, False), ("done", "SUCCESS", 10, True)]})
        report(self.b, {8: [("new", "UNPROCESSED", 0, False), ("verify", "FAILED", 7, True),
                            ("unknown", "UNKNOWN", 2, False), ("a\nb", "FAILED", 1, False),
                            ("a", "FAILED", 5, False), ("a", "SUCCESS", 5, True)]})
        self.assertEqual(app.prepare(self.args), 3)
        lists = [(self.out / "task-2" / part / "source-keys.incr").read_text().splitlines()
                 for part in ("part-001", "part-002")]
        self.assertEqual([len(keys) for keys in lists], [6709, 6709])
        self.assertEqual(set(lists[0] + lists[1]), expected)
        self.assertEqual((self.out / "task-8/part-001/source-keys.incr").read_text(), "new\n")
        self.assertEqual({json.loads(row)["review"] for row in (self.out / "task-8/review.jsonl").read_text().splitlines()},
                         {"CHECK_DESTINATION", "UNKNOWN", "CHECK_KEY", "REPEATED_KEY"})
        with self.assertRaisesRegex(ValueError, "exists"):
            app.prepare(self.args)

    def test_rejects_partial_input_and_duplicate_task(self):
        report(self.a, {2: [("a", "FAILED", 1, False)]})
        report(self.b, {8: [("b", "FAILED", 1, False)]}, mismatch=True)
        with self.assertRaisesRegex(ValueError, "totals"):
            app.prepare(self.args)
        self.assertFalse(self.out.exists())
        self.args.reports = [self.a, self.a]
        with self.assertRaisesRegex(ValueError, "duplicate"):
            app.prepare(self.args)
        self.assertFalse(self.out.exists())

    def test_cli_downloads_only_selected_reports(self):
        def run(cmd):
            self.assertEqual(cmd[:3], ["oss-transfer-cli", "task", "report"])
            self.assertEqual(cmd[4], "--output")
            report(cmd[5], {int(cmd[3]): [("same", "FAILED", 4, False)]})
            return SimpleNamespace(returncode=3)
        self.args.task, self.args.reports = [2, 9], []
        with patch.object(app.subprocess, "run", side_effect=run) as r:
            self.assertEqual(app.prepare(self.args), 0)
            self.assertEqual(r.call_count, 2)
        self.assertEqual(len(list(self.out.glob("*/part-001/source-keys.incr"))), 2)


if __name__ == "__main__":
    unittest.main()
