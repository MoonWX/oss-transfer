#!/usr/bin/env python3
"""Sample OSS Transfer I/O and a Linux block device without opening task data.

All byte counters are deltas over the same window. Device and process counters
have different scopes. Do not subtract them to attribute a particular write.
The only output is JSON Lines. File names, arguments and object keys stay local.
"""
import argparse
import json
import os
import re
import subprocess
import sys
import time


def service_pid(role):
    try:
        raw = subprocess.check_output(
            ["systemctl", "show", "-p", "MainPID", "oss-transfer-" + role],
            stderr=subprocess.DEVNULL, timeout=5, universal_newlines=True,
        )
    except (OSError, subprocess.SubprocessError):
        return None
    match = re.fullmatch(r"MainPID=([1-9][0-9]*)", raw.strip())
    return int(match.group(1)) if match else None


def start_ticks(base):
    # Fields after the final ')' start with field 3, the process state.
    with open(os.path.join(base, "stat"), encoding="utf-8", errors="replace") as f:
        return int(f.read().rsplit(")", 1)[1].split()[19])


def temp_counts(base):
    counts = {"open_spool_files": 0, "open_local_temps": 0}
    directory = os.path.join(base, "fd")
    for entry in os.listdir(directory):
        try:
            path = os.readlink(os.path.join(directory, entry))
        except FileNotFoundError:
            continue
        name = os.path.basename(path)
        if name.startswith("oss-transfer-part-"):
            counts["open_spool_files"] += 1
        elif re.fullmatch(r"\.oss-transfer-[0-9a-f]{32}-[0-9a-f]{32}\.tmp( \(deleted\))?", name):
            if os.path.basename(os.path.dirname(path)) == "spool":
                counts["open_spool_files"] += 1
            else:
                counts["open_local_temps"] += 1
    return counts


def process_stats(pid, sample_files):
    base = "/proc/{}".format(pid)
    start = start_ticks(base)
    counters = {}
    with open(os.path.join(base, "io"), encoding="ascii") as f:
        for line in f:
            name, value = line.split(":", 1)
            if name in ("read_bytes", "write_bytes", "cancelled_write_bytes", "wchar", "syscw"):
                counters[name] = int(value)
    if len(counters) != 5:
        raise ValueError("Missing process I/O counters")
    files = temp_counts(base) if sample_files else {}
    if start_ticks(base) != start:
        raise ValueError("Process replaced while sampling")
    return (pid, start), counters, files


def device_stats(device):
    path = "/sys/class/block/" + device
    with open(path + "/dev", encoding="ascii") as f:
        identity = f.read().strip()
    with open(path + "/stat", encoding="ascii") as f:
        stats = f.read().split()
    # Linux block accounting reports 512-byte sectors regardless of block size.
    return identity, {"read_bytes": int(stats[2]) * 512, "write_bytes": int(stats[6]) * 512}, {}


def snapshot(args):
    targets = [("pid-{}".format(pid), pid) for pid in args.pid]
    if not targets:
        for role in ("master", "agent"):
            pid = service_pid(role)
            if pid:
                targets.append((role, pid))
    if not targets:
        raise ValueError("No running OSS Transfer unit. Supply --pid for a custom service.")
    result = {name: process_stats(pid, args.sample_files) for name, pid in targets}
    if args.device:
        result["block-" + args.device] = device_stats(args.device)
    return time.monotonic(), result


def delta(before, after):
    elapsed = after[0] - before[0]
    if elapsed <= 0 or before[1].keys() != after[1].keys():
        raise ValueError("Service or clock changed during sample")
    records = {}
    for name, (identity, latest, files) in after[1].items():
        previous, initial, _ = before[1][name]
        if previous != identity:
            raise ValueError("Service restarted or device changed during sample")
        diff = {k: value - initial[k] for k, value in latest.items()}
        if any(value < 0 for value in diff.values()):
            raise ValueError("Counter reset during sample")
        for key in ("read", "write"):
            diff[key + "_Bps"] = round(diff[key + "_bytes"] / elapsed, 2)
        diff.update(files)
        records[name] = diff
    return {"end_utc": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
            "seconds": round(elapsed, 3), "counters": records}


def collect(args):
    first = sample = snapshot(args)
    started = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
    peaks = {}
    for _ in range(args.count):
        time.sleep(args.interval)
        latest = snapshot(args)
        # Check every interval, even for a summary. A restart or a counter
        # reset in the middle must invalidate the entire comparison.
        window = delta(sample, latest)
        if args.summary:
            for name, (_, _, files) in latest[1].items():
                for key, value in files.items():
                    peaks[name, key] = max(peaks.get((name, key), 0), value)
        else:
            yield window
        sample = latest
    if args.summary:
        # Endpoints preserve elapsed time and avoid averaging rounded rates.
        result = delta(first, sample)
        result.update(start_utc=started, windows=args.count)
        for name, (_, _, files) in sample[1].items():
            row = result["counters"][name]
            for key in files:
                row.pop(key)
                row["max_" + key] = peaks[name, key]
            row["write_MBps"] = round(row["write_Bps"] / 1_000_000, 4)
            row["write_MiBps"] = round(row["write_Bps"] / (1 << 20), 4)
        yield result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--pid", action="append", type=int, default=[],
                        help="Process ID. Repeat for multiple services. Default: systemd MainPID.")
    parser.add_argument("--device", help="Optional block name such as vda or nvme0n1")
    parser.add_argument("--interval", type=int, default=30, help="Seconds per window")
    parser.add_argument("--count", type=int, default=1, help="Number of windows")
    parser.add_argument("--summary", action="store_true",
                        help="Print only one full-window average and sampled peak file counts")
    parser.add_argument("--sample-files", action="store_true",
                        help="Count open retry and local temporary files at the end of each window")
    args = parser.parse_args()
    if (not 1 <= args.interval <= 86400 or not 1 <= args.count <= 86400
            or any(pid < 1 for pid in args.pid)
            or args.device is not None and not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_.!-]*", args.device)):
        parser.error("Invalid interval, count, process ID or block device")
    try:
        for result in collect(args):
            print(json.dumps(result, sort_keys=True), flush=True)
    except OSError as err:
        sys.exit("I/O counters unavailable. Check device, PID and permissions (errno {}).".format(err.errno))
    except (ValueError, IndexError, KeyError):
        sys.exit("Inconsistent counters or service restart. Check the selection and retry.")


if __name__ == "__main__":
    main()
