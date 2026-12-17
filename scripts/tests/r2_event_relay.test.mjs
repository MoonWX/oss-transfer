import assert from "node:assert/strict";
import test from "node:test";
import relay from "../r2_event_relay.mjs";

const env = {
  OSS_TRANSFER_CALLBACK_URL:
    "https://example.invalid/api/hooks/cloudflare/r" + "7".repeat(32),
  OSS_TRANSFER_CALLBACK_TOKEN: "b".repeat(43),
};
test("R2 acknowledges only durable responses and preserves object keys", async ({
  mock,
}) => {
  const body = {
    action: "CopyObject",
    bucket: "photos",
    object: { key: "ab 文 +%2B" },
  };
  const replies = [200, 503, 429, 302, 200, 0];
  const calls = [];
  mock.method(globalThis, "fetch", async (url, options) => {
    calls.push([url, options]);
    const status = replies.shift();
    if (!status) throw new Error("offline");
    return { status };
  });
  const result = [];
  const messages = replies.map((_, i) => ({
    body: i % 2 ? JSON.stringify(body) : body,
    ack: () => (result[i] = "ack"),
    retry: () => (result[i] = "retry"),
  }));
  await relay.queue({ messages }, env);
  assert.deepEqual(result, ["ack", "retry", "retry", "retry", "ack", "retry"]);
  for (const [url, opts] of calls) {
    assert.equal(url, env.OSS_TRANSFER_CALLBACK_URL);
    assert.equal(opts.redirect, "error");
    assert.equal(
      opts.headers["X-Oss-Transfer-Token"],
      env.OSS_TRANSFER_CALLBACK_TOKEN,
    );
    assert.deepEqual(JSON.parse(opts.body), body);
  }
});

test("rejects other routes without exposing secrets", async ({ mock }) => {
  const stub = mock.method(globalThis, "fetch", async () => {
    throw new Error("unexpected");
  });
  for (const url of [
    "http://example.org/api/hooks/cloudflare/1",
    "https://example.org/api/hooks/aws/1",
    env.OSS_TRANSFER_CALLBACK_URL + "?extra",
  ]) {
    await assert.rejects(
      relay.queue({ messages: [] }, { ...env, OSS_TRANSFER_CALLBACK_URL: url }),
      /Invalid R2/,
    );
  }
  assert.equal(stub.mock.callCount(), 0);
});

test("R2 bounds concurrency, frees responses and retries only failed records", async ({
  mock,
}) => {
  let active = 0,
    peak = 0,
    closed = 0;
  let release;
  const blocked = new Promise((resolve) => {
    release = resolve;
  });
  mock.method(globalThis, "fetch", async (_url, { body }) => {
    active++;
    peak = Math.max(peak, active);
    await blocked;
    return {
      status: JSON.parse(body).id === 7 ? 429 : 200,
      body: {
        async cancel() {
          closed++;
          active--;
        },
      },
    };
  });
  const acks = new Set(),
    retries = [];
  const messages = Array.from({ length: 17 }, (_, id) => ({
    body: { id },
    ack: () => acks.add(id),
    retry: () => retries.push(id),
  }));
  const run = relay.queue({ messages }, env);
  assert.equal(active, 4);
  assert.equal(acks.size, 0);
  release();
  await run;
  assert.equal(active, 0);
  assert.equal(peak, 4);
  assert.equal(closed, messages.length);
  assert.deepEqual(retries, [7]);
  assert.equal(acks.size, 16);
  assert.equal(acks.has(7), false);
});
