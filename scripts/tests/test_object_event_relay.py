"""Cloud function invocation and delivery tests using a local HTTP double."""
import importlib.util
import io
import json
import os
from pathlib import Path
import unittest
from unittest import mock

source = Path(__file__).resolve().parents[1] / "object_event_relay.py"
spec = importlib.util.spec_from_file_location("object_event_relay", source)
relay = importlib.util.module_from_spec(spec)
spec.loader.exec_module(relay)

URL = "https://callback.example.org/api/hooks/volcengine/r" + "a" * 32
TOKEN = "b" * 43
EVENT = {"type": "faas.tos.event", "data": {"events": [
    {"eventSource": "tos", "eventName": "tos:ObjectCreated:Put",
     "tos": {"bucket": {"name": "src"}, "object": {"key": "文 件+%2B"}}}
]}}


class CloudFunctionTest(unittest.TestCase):
    def setUp(self):
        env = mock.patch.dict(os.environ, {
            "OSS_TRANSFER_CALLBACK_URL": URL,
            "OSS_TRANSFER_CALLBACK_TOKEN": TOKEN,
        }, clear=True)
        env.start()
        self.addCleanup(env.stop)
        patch = mock.patch.object(relay, "HTTPSConnection")
        self.transport = patch.start()
        self.addCleanup(patch.stop)
        self.client = self.transport.return_value
        self.client.getresponse.return_value.status = 200

    def test_handler_preserves_body_and_requires_authenticated_destination(self):
        body = json.dumps(EVENT).encode()
        for handler, payload in [(relay.handler, EVENT), (relay.main_handler, body.decode()),
                                 (relay.lambda_handler, body)]:
            self.assertEqual(handler(payload, None)["statusCode"], 200)
            self.transport.assert_called_with("callback.example.org", None, timeout=10)
            args, kwargs = self.client.request.call_args
            self.assertEqual(args, ("POST", URL[len("https://callback.example.org"):]))
            self.assertEqual(json.loads(kwargs["body"]), EVENT)
            self.assertEqual(kwargs["headers"]["X-Oss-Transfer-Token"], TOKEN)
        self.assertEqual(relay.oci_handler(None, io.BytesIO(body)), "OK")
        self.assertEqual(self.client.close.call_count, 4)

    def test_credential_never_follows_redirects_or_reaches_errors(self):
        for status in (202, 302, 400, 403, 404, 429, 503):
            self.client.getresponse.return_value.status = status
            with self.assertRaises(relay.DeliveryError) as err:
                relay.forward(EVENT)
            self.assertNotIn(URL, str(err.exception))
            self.assertNotIn(TOKEN, str(err.exception))
        self.assertEqual(self.client.request.call_count, 7)
        self.client.request.side_effect = OSError(URL + TOKEN)
        with self.assertRaises(relay.DeliveryError) as err:
            relay.handler(EVENT, None)
        self.assertNotIn(TOKEN, str(err.exception))

    def test_bad_configuration_and_oversized_events_do_not_open_connections(self):
        for url in [URL.replace("https", "http"), URL + "?x=1", URL + "#" + TOKEN,
                    URL.replace("callback.", "invalid@callback."), URL + "/" + TOKEN,
                    URL.replace("volcengine", "jdcloud"), URL.replace("volcengine", "other")]:
            with mock.patch.dict(os.environ, {"OSS_TRANSFER_CALLBACK_URL": url}):
                with self.assertRaises(relay.DeliveryError):
                    relay.forward(EVENT)
        for body in [None, b"", b"x" * (relay.MAX_BYTES + 1), {"value": float("inf")}]:
            with self.assertRaises(relay.DeliveryError):
                relay.forward(body)
        with self.assertRaises(relay.DeliveryError):
            relay.oci_handler(None, io.BytesIO(b"x" * (relay.MAX_BYTES + 1)))
        self.transport.assert_not_called()

    def test_all_forwardable_providers_accept_draft_and_task_routes(self):
        providers = relay._HEADER | relay._LINK
        self.assertIn("s3", providers)
        self.assertNotIn("jdcloud", providers)
        for provider in sorted(providers):
            for route in ("1", "r" + "1" * 32):
                with self.subTest(provider=provider, route=route):
                    path = f"/api/hooks/{provider}/{route}"
                    headers = {"Content-Type": "application/json"}
                    if provider in relay._LINK:
                        path += "/" + TOKEN
                        token = ""
                    else:
                        token = TOKEN
                        headers["X-Oss-Transfer-Token"] = TOKEN
                    with mock.patch.dict(os.environ, {
                        "OSS_TRANSFER_CALLBACK_URL": "https://callback.example.org" + path,
                        "OSS_TRANSFER_CALLBACK_TOKEN": token,
                    }):
                        relay.forward(b"{}")
                    self.client.request.assert_called_with("POST", path, body=b"{}", headers=headers)

    def test_link_receiver_uses_only_the_embedded_credential(self):
        url = "https://callback.example.org:8443/api/hooks/aliyun/15/" + TOKEN
        with mock.patch.dict(os.environ, {"OSS_TRANSFER_CALLBACK_URL": url,
                                          "OSS_TRANSFER_CALLBACK_TOKEN": ""}):
            relay.forward(EVENT)
        self.transport.assert_called_once_with("callback.example.org", 8443, timeout=10)
        args, kwargs = self.client.request.call_args
        self.assertTrue(args[1].endswith("/" + TOKEN))
        self.assertEqual(kwargs["headers"], {"Content-Type": "application/json"})


if __name__ == "__main__":
    unittest.main()
