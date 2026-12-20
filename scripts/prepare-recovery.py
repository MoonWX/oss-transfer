#!/usr/bin/env python3
"""Prepare offline source-key lists. Never create a task or write a destination."""
import argparse
import csv
import heapq
import io
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import zipfile
from collections import Counter, defaultdict


def rows(archive, name):
    with archive.open(name) as data, io.TextIOWrapper(data, encoding="utf-8-sig", newline="") as text:
        reader = csv.DictReader(text, strict=True)
        if not reader.fieldnames or len(set(reader.fieldnames)) != len(reader.fieldnames):
            raise ValueError("invalid header in " + name)
        for row in reader:
            if None in row or None in row.values():
                raise ValueError("invalid column count in " + name)
            # The report escapes spreadsheet formulas and literal apostrophes.
            yield {k: v[1:] if v.startswith("'") else v for k, v in row.items()}


def task_id(value):
    if not str(value).isascii() or not str(value).isdigit() or not 0 < int(value) < 2**53:
        raise ValueError("invalid task ID")
    return int(value)


def classify(row):
    key = row["sourceKey"]
    if row["result"] == "UNKNOWN":
        return "UNKNOWN"
    if row["targetCommitted"] != "false":
        return "CHECK_DESTINATION"
    if not key or key != row["logicalKey"] or not row["sourceBucket"] or not row["sourceS3Alias"]:
        return "CHECK_SOURCE"
    # Raw line lists cannot express every object key. Do not silently trim,
    # normalize path segments or interpret a CR/LF as a second entry.
    if (not key.strip() or len(key.encode()) > 1024 or any(ch in key for ch in "\0\r\n\\")
            or any(part in ("", ".", "..") for part in key.split("/"))):
        return "CHECK_KEY"
    return ""


def line(file, obj):
    file.write(json.dumps(obj, ensure_ascii=False) + "\n")


def read_report(path, selected, seen):
    with zipfile.ZipFile(path) as archive:
        for name in ("report-metadata.json", "file-results.csv", "task-summary.csv"):
            if archive.namelist().count(name) != 1:
                raise ValueError("missing or duplicate " + name)
        meta = json.loads(archive.read("report-metadata.json"))
        if meta["schemaVersion"] != 4:
            raise ValueError("expected an OSS Transfer schema 4 report")
        tasks = {}
        for info in meta["tasks"]:
            number = task_id(info["parentTaskId"])
            if selected and number not in selected:
                continue
            if number in seen:
                raise ValueError(f"duplicate task #{number}")
            seen.add(number)
            if info.get("legacyHistorical") or not info["stableSnapshot"]:
                raise ValueError(f"#{number} historical or changing report, re-export after the task ends")
            tasks[number] = info
        if not tasks:
            return
        summary = {}
        for row in rows(archive, "task-summary.csv"):
            number = task_id(row["parentTaskId"])
            if number in tasks and row["rowType"] == "TASK":
                if number in summary or row["direction"] not in ("OSS_TO_LOCAL", "OSS_TO_OSS"):
                    raise ValueError(f"#{number} expected a single OSS source task")
                summary[number] = row
        counts, sizes, candidates = defaultdict(Counter), defaultdict(Counter), defaultdict(list)
        for row in rows(archive, "file-results.csv"):
            number = task_id(row["parentTaskId"])
            if number not in tasks:
                continue
            status, size = row["result"], int(row["size"])
            if (size < 0 or status not in ("SUCCESS", "SKIPPED", "FAILED", "UNPROCESSED", "UNKNOWN")
                    or row["direction"] != summary[number]["direction"]):
                raise ValueError(f"#{number} invalid row")
            counts[number][status] += 1
            sizes[number][status] += size
            if status in ("SUCCESS", "SKIPPED"):
                continue
            entry = {k: row[k] for k in ("sourceS3Alias", "sourceBucket", "sourceKey", "logicalKey",
                     "destinationPath", "destinationKey", "result", "reasonCode", "targetCommitted")}
            entry.update(size=size, review=classify(row))
            if ("OSS:" + entry["sourceS3Alias"] + "/" + entry["sourceBucket"]) != summary[number]["sourceEndpoint"]:
                raise ValueError(f"#{number} inconsistent source")
            candidates[number].append(entry)
        # A sync report can contain older failures for keys subsequently copied.
        # Count those keys across all results, without retaining successful rows.
        occurrences = {n: dict.fromkeys((e["sourceKey"] for e in items), 0)
                       for n, items in candidates.items()}
        if occurrences:
            for row in rows(archive, "file-results.csv"):
                keys = occurrences.get(task_id(row["parentTaskId"]))
                if keys and row["sourceKey"] in keys:
                    keys[row["sourceKey"]] += 1
        for number, info in tasks.items():
            if (sum(counts[number].values()) != info["fileRows"]
                    or any(counts[number][k] != info["resultCounts"].get(k, 0)
                           or sizes[number][k] != info["resultBytes"].get(k, 0)
                           for k in set(counts[number]) | set(info["resultCounts"]))):
                raise ValueError(f"#{number} row totals do not match the report")
            for entry in candidates[number]:
                if occurrences[number][entry["sourceKey"]] > 1:
                    entry["review"] = "REPEATED_KEY"
            yield number, info, summary[number], candidates[number]


def distribute(folder, number, info, summary, items, parts):
    folder.mkdir(mode=0o700)
    review = [e for e in items if e["review"]]
    ready = [e for e in items if not e["review"]]
    queues = [(0, 0, index) for index in range(min(parts, len(ready)))]
    groups = [[] for _ in queues]
    for entry in sorted(ready, key=lambda x: (-x["size"], x["sourceKey"])):
        size, count, index = heapq.heappop(queues)
        groups[index].append(entry)
        heapq.heappush(queues, (size + entry["size"], count + 1, index))
    for i, group in enumerate(groups, 1):
        directory = folder / f"part-{i:03}"
        directory.mkdir(mode=0o700)
        with (directory / "source-keys.incr").open("x", encoding="utf-8", newline="\n") as keys, \
                (directory / "items.jsonl").open("x", encoding="utf-8", newline="\n") as data:
            for entry in group:
                keys.write(entry["sourceKey"] + "\n")
                line(data, entry)
    if review:
        with (folder / "review.jsonl").open("x", encoding="utf-8") as out:
            for entry in review:
                line(out, entry)
    report = dict(taskId=number, source=summary["sourceEndpoint"],
                  originalMapping={k: v for k, v in summary.items() if k.startswith("keyMapping")},
                  sourceKeysOnly=True, resultCounts=info["resultCounts"],
                  scanComplete=info["scanComplete"], countsReconciled=info["countsReconciled"],
                  partialReasons=info["partialReasons"], ready=len(ready), review=len(review),
                  parts=[dict(part=i, files=len(g), bytes=sum(e["size"] for e in g))
                         for i, g in enumerate(groups, 1)])
    (folder / "summary.json").write_text(json.dumps(report, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    return report


def prepare(args):
    if args.output.exists() or args.output.is_symlink():
        raise ValueError("output already exists")
    if not args.reports and not args.task:
        raise ValueError("provide report ZIPs or --task ID")
    if not 1 <= args.parts <= 256:
        raise ValueError("--parts must be in 1..256")
    wanted = set(args.task)
    if len(wanted) != len(args.task):
        raise ValueError("duplicate --task")
    seen, reports = set(), []
    with tempfile.TemporaryDirectory(prefix=".oss-recovery-", dir=args.output.parent) as tmp:
        dest = Path(tmp) / "lists"
        dest.mkdir(mode=0o700)
        paths = list(args.reports)
        if not paths:
            for number in args.task:
                path = Path(tmp) / f"{number}.zip"
                result = subprocess.run([args.cli, "task", "report", str(number), "--output", str(path)])
                if result.returncode not in (0, 3):
                    raise ValueError(f"cannot export task #{number}")
                paths.append(path)
        for path in paths:
            for number, info, summary, items in read_report(path, wanted, seen):
                reports.append(distribute(dest / f"task-{number}", number, info, summary, items, args.parts))
        if not seen or wanted - seen:
            raise ValueError("missing selected tasks " + str(sorted(wanted - seen)))
        if args.output.exists() or args.output.is_symlink():
            raise ValueError("output already exists")
        dest.rename(args.output)
    needs_review = False
    for report in reports:
        print(f"#{report['taskId']}  {report['source']}  ready={report['ready']}  review={report['review']}"
              f"  parts={len(report['parts'])}  {', '.join(report['partialReasons'])}")
        needs_review |= bool(report["review"] or not report["scanComplete"] or not report["countsReconciled"])
    print(f"Source keys only. Check each summary.json for original path mapping. Output: {args.output}")
    return 3 if needs_review else 0


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("reports", type=Path, nargs="*", help="one or more original task report ZIPs")
    parser.add_argument("--task", type=task_id, action="append", default=[],
                        help="select an ID, repeatable. Without ZIPs, read reports via the installed CLI")
    parser.add_argument("--cli", default="oss-transfer-cli", help="path to the installed CLI")
    parser.add_argument("--parts", type=int, default=1, help="split each task by size across N lists")
    parser.add_argument("--output", "-o", type=Path, required=True, help="new directory for the lists")
    os.umask(0o077)
    csv.field_size_limit(16 * 1024 * 1024)
    try:
        return prepare(parser.parse_args())
    except (OSError, ValueError, KeyError, TypeError, csv.Error, zipfile.BadZipFile, RuntimeError) as exc:
        print(f"Cannot prepare recovery: {exc}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    sys.exit(main())
