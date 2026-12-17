#!/usr/bin/env python3
"""Relay one dedicated bucket notification stream to one continuous task.

Use the installed OSS Transfer CLI on the Master or a host with an authorized
CLI profile. Only the selected queue SDK is required. A failed delivery stops
the consumer before the source message or any later Kafka offset is committed.
"""

import argparse
import base64
import binascii
import json
import os
import subprocess
import sys
from urllib.parse import urlsplit


MAX_BYTES = 2 << 20


class BridgeError(Exception):
    pass


def decode(raw):
    """Unwrap an SNS notification or an SMQ Base64 body, never an object key."""
    for _ in range(3):
        if isinstance(raw, str):
            raw = raw.encode("utf-8")
        if not isinstance(raw, bytes) or not 0 < len(raw) <= MAX_BYTES:
            raise BridgeError("Empty or oversized message")
        try:
            body = json.loads(raw.decode("utf-8"))
        except (UnicodeError, ValueError):
            try:
                raw = base64.b64decode(raw.strip(), validate=True)
            except (binascii.Error, ValueError):
                raise BridgeError("Expected a JSON or Base64 notification") from None
            continue
        if not isinstance(body, dict):
            break
        if body.get("Type") == "Notification" and isinstance(body.get("Message"), str):
            raw = body["Message"]
            continue
        if isinstance(body.get("Records"), list) or isinstance(body.get("events"), list):
            return body
        if isinstance(body.get("keys"), list) and isinstance(body.get("bucket"), str):
            return body
        if body.get("Event") == "s3:TestEvent" and body.get("Service") == "Amazon S3":
            return body
        break
    raise BridgeError("Expected a supported object event")


def forward(raw, task, cli):
    payload = decode(raw)
    encoded = json.dumps(payload, ensure_ascii=False, separators=(",", ":"), allow_nan=False).encode("utf-8")
    if len(encoded) > MAX_BYTES:
        raise BridgeError("Decoded notification exceeds 2 MiB")
    # Only the queue SDK needs the provider environment. Keep event bodies
    # off the command line, and never log keys or an upstream receipt handle.
    env = {k: v for k, v in os.environ.items() if not k.startswith(("AWS_", "ALIBABA_CLOUD_"))}
    result = subprocess.run(
        [cli, "--json", "task", "events", str(task), "--file", "-"],
        input=encoded, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
        env=env, timeout=90, check=False,
    )
    if result.returncode != 0:
        raise BridgeError("CLI delivery failed. Check the task, queue capacity and CLI profile.")
    try:
        reply = json.loads(result.stdout)
        receipt = reply["data"]
        fields = {key: receipt[key] for key in ("accepted", "coalesced", "ignored", "pending")}
        count = sum(len(payload.get(key, [])) for key in ("keys", "Records", "events"))
        if payload.get("Event") == "s3:TestEvent":
            count = 1
        if (reply.get("success") is not True
                or any(type(v) is not int or v < 0 for v in fields.values())
                or fields["accepted"] + fields["ignored"] != count
                or fields["coalesced"] > fields["accepted"]):
            raise ValueError
    except (KeyError, AttributeError, TypeError, ValueError):
        raise BridgeError("No complete Master receipt") from None
    return fields


def relay(raw, acknowledge, submit):
    fields = submit(raw)
    acknowledge()
    print(json.dumps(fields, sort_keys=True), flush=True)


def consume_sqs(client, url, submit, once):
    while True:
        page = client.receive_message(QueueUrl=url, MaxNumberOfMessages=1, WaitTimeSeconds=20)
        for msg in page.get("Messages", []):
            receipt = msg["ReceiptHandle"]
            relay(msg["Body"], lambda: client.delete_message(QueueUrl=url, ReceiptHandle=receipt), submit)
        if once:
            return


def consume_smq(queue, submit, once):
    from mns.mns_exception import MNSExceptionBase
    # OSS notification rules and direct messages can differ in whether the
    # body is Base64. Ask the SDK for the raw body and unwrap it once here.
    queue.set_encoding(False)
    while True:
        try:
            msg = queue.receive_message(20)
        except MNSExceptionBase as exc:
            if getattr(exc, "type", "") != "MessageNotExist":
                raise
        else:
            handle = msg.receipt_handle
            relay(msg.message_body, lambda: queue.delete_message(handle), submit)
        if once:
            return


def kafka_config(path):
    with open(path, encoding="utf-8") as stream:
        cfg = json.load(stream)
    if not isinstance(cfg, dict) or not cfg.get("bootstrap.servers") or not cfg.get("group.id"):
        raise BridgeError("Kafka configuration needs bootstrap.servers and a dedicated group.id")
    cfg.update({"enable.auto.commit": False, "enable.auto.offset.store": False})
    cfg.setdefault("auto.offset.reset", "earliest")
    return cfg


def consume_kafka(consumer, topic, submit, once):
    def acknowledge(message):
        offsets = consumer.commit(message=message, asynchronous=False)
        if not offsets or any(item.error is not None for item in offsets):
            raise BridgeError("Kafka offset could not be committed")

    try:
        consumer.subscribe([topic])
        while True:
            msg = consumer.poll(20.0)
            if msg is not None:
                if msg.error() is not None:
                    raise BridgeError("Kafka could not deliver a message")
                relay(msg.value(), lambda: acknowledge(msg), submit)
            if once:
                return
    finally:
        consumer.close()


def https_endpoint(value):
    url = urlsplit(value)
    if (url.scheme != "https" or not url.hostname or url.username is not None
            or url.password is not None or url.query or url.fragment):
        raise argparse.ArgumentTypeError("Use an HTTPS address without credentials or a query")
    return value


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--task", type=int, required=True, help="Continuous task ID")
    parser.add_argument("--cli", default="oss-transfer-cli", help="Installed CLI executable")
    parser.add_argument("--once", action="store_true", help="Return after one poll or input line")
    sources = parser.add_subparsers(dest="source", required=True)
    sqs = sources.add_parser("sqs", help="Amazon S3 via a dedicated SQS queue (boto3)")
    sqs.add_argument("--queue-url", type=https_endpoint, required=True)
    sqs.add_argument("--region", required=True)
    smq = sources.add_parser("smq", help="Alibaba Cloud OSS via SMQ (aliyun-mns-sdk)")
    smq.add_argument("--endpoint", type=https_endpoint, required=True)
    smq.add_argument("--queue", required=True)
    kafka = sources.add_parser("kafka", help="TOS via Kafka (confluent-kafka)")
    kafka.add_argument("--config", required=True, help="Consumer configuration JSON file")
    kafka.add_argument("--topic", required=True)
    sources.add_parser("stdin", help="One JSON notification per line, one receipt per success")
    args = parser.parse_args()
    if args.task < 1:
        parser.error("Supply a positive task ID")

    def submit(raw):
        return forward(raw, args.task, args.cli)

    if args.source == "sqs":
        import boto3
        client = boto3.client("sqs", region_name=args.region)
        consume_sqs(client, args.queue_url, submit, args.once)
    elif args.source == "smq":
        from mns.account import Account
        if urlsplit(args.endpoint).path not in ("", "/"):
            parser.error("SMQ requires an HTTPS origin")
        account = Account(args.endpoint.rstrip("/"), os.environ["ALIBABA_CLOUD_ACCESS_KEY_ID"],
                          os.environ["ALIBABA_CLOUD_ACCESS_KEY_SECRET"],
                          os.environ.get("ALIBABA_CLOUD_SECURITY_TOKEN", ""))
        consume_smq(account.get_queue(args.queue), submit, args.once)
    elif args.source == "kafka":
        from confluent_kafka import Consumer
        consume_kafka(Consumer(kafka_config(args.config)), args.topic, submit, args.once)
    else:
        while True:
            line = sys.stdin.buffer.readline(MAX_BYTES + 2)
            if not line:
                break
            relay(line.rstrip(b"\r\n"), lambda: None, submit)
            if args.once:
                break


if __name__ == "__main__":
    try:
        main()
    except KeyboardInterrupt:
        sys.exit(130)
    except BridgeError as exc:
        sys.exit(str(exc))
    except ImportError as exc:
        sys.exit("Install the queue SDK for this source: " + str(exc.name))
    except Exception as exc:
        # A provider exception may contain a body, connection configuration
        # or receipt handle. Expose the class only in unattended service logs.
        sys.exit("Relay stopped ({}). Check delivery and queue settings.".format(type(exc).__name__))
