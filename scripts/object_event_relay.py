"""Forward one cloud function invocation to a preconfigured callback.

Set OSS_TRANSFER_CALLBACK_URL and, for a header-based receiver,
OSS_TRANSFER_CALLBACK_TOKEN in the function's protected configuration.
Use a private storage trigger, never an anonymous HTTP trigger. A failed
delivery raises an exception so the event source can retry the invocation.
"""

from http.client import HTTPSConnection, HTTPException
import json
import os
import re
from urllib.parse import urlsplit


MAX_BYTES = 2 << 20
_ROUTES = re.compile(
    r"/api/hooks/([a-z][a-z0-9]*)/([1-9][0-9]{0,15}|r[0-9a-f]{32})(?:/([a-zA-Z0-9_-]{43}))?"
)
_HEADER = {
    "aws", "volcengine", "tencent", "huawei", "minio", "seaweedfs", "s3",
    "cloudflare", "backblaze", "oracle", "webhook",
}
_LINK = {"aliyun", "baidu", "ksyun", "qiniu", "ceph", "gcs", "azure"}


class DeliveryError(Exception):
    """Safe to report to a function runtime, without URLs, tokens or payloads."""


def _destination():
    url = os.environ.get("OSS_TRANSFER_CALLBACK_URL", "")
    token = os.environ.get("OSS_TRANSFER_CALLBACK_TOKEN", "")
    bad = DeliveryError("Invalid callback configuration")
    if any(ord(c) <= 32 or ord(c) >= 127 for c in url) or any(c in url for c in "?#\\"):
        raise bad
    try:
        parsed = urlsplit(url)
        host = parsed.hostname
        port = parsed.port
    except ValueError:
        raise bad from None
    if (parsed.scheme != "https" or not host or port == 0 or parsed.username is not None
            or parsed.password is not None):
        raise bad
    match = _ROUTES.fullmatch(parsed.path)
    if not match:
        raise bad
    provider, _, secret = match.groups()
    headers = {"Content-Type": "application/json"}
    if provider in _HEADER:
        if secret or not re.fullmatch(r"[a-zA-Z0-9_-]{43}", token):
            raise bad
        headers["X-Oss-Transfer-Token"] = token
    elif provider not in _LINK or not secret or token:
        # JD Cloud signs the actual request. Configure it directly.
        raise bad
    return host, port, parsed.path, headers


def _body(event):
    try:
        if isinstance(event, (dict, list)):
            event = json.dumps(event, ensure_ascii=False, allow_nan=False, separators=(",", ":"))
        if isinstance(event, str):
            event = event.encode("utf-8")
        if not isinstance(event, bytes) or not 0 < len(event) <= MAX_BYTES:
            raise DeliveryError("Invalid event body or size")
    except (ValueError, TypeError, RecursionError):
        raise DeliveryError("Cannot serialize event") from None
    return event


def forward(event):
    host, port, path, headers = _destination()
    data = _body(event)
    # Do not follow redirects or let input data select a destination.
    conn = HTTPSConnection(host, port, timeout=10)
    try:
        conn.request("POST", path, body=data, headers=headers)
        response = conn.getresponse()
        if response.status != 200:
            raise DeliveryError("Callback rejected the event (HTTP %d)" % response.status)
    except (OSError, HTTPException, ValueError):
        raise DeliveryError("Callback delivery failed") from None
    finally:
        conn.close()


def handler(event, context):
    """Volcengine veFaaS, Huawei FunctionGraph or other event-first runtimes."""
    forward(event)
    return {"statusCode": 200, "body": "OK"}


# Common default names for AWS Lambda and Tencent Cloud SCF.
lambda_handler = main_handler = handler


def oci_handler(ctx, data=None):
    """Oracle Functions supplies a byte stream after the invocation context."""
    if data is None:
        raise DeliveryError("Missing event")
    forward(data.read(MAX_BYTES + 1))
    return "OK"
