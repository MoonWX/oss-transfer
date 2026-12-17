// Cloudflare Queue consumer. Configure both bindings as Worker secrets.
// One queue and one callback should cover the same source bucket.
function destination(env) {
  const token = env.OSS_TRANSFER_CALLBACK_TOKEN;
  const raw = env.OSS_TRANSFER_CALLBACK_URL;
  if (
    typeof raw !== "string" ||
    !/^https:\/\/[^\s\\/?#@]+\/api\/hooks\/cloudflare\/(?:r[0-9a-f]{32}|[1-9][0-9]{0,15})$/.test(
      raw,
    ) ||
    typeof token !== "string" ||
    !/^[A-Za-z0-9_-]{43}$/.test(token)
  ) {
    throw new Error("Invalid R2 callback configuration");
  }
  return { url: raw, token };
}

// Bound concurrent HTTPS requests and acknowledge each message separately.
// The Master checks the current object and serializes writes to each key.
const concurrency = 4;
async function deliver(message, { url, token }) {
  try {
    const body =
      typeof message.body === "string"
        ? message.body
        : JSON.stringify(message.body);
    if (!body || new TextEncoder().encode(body).length > 2 << 20) {
      throw new Error("Invalid R2 event size");
    }
    const result = await fetch(url, {
      method: "POST",
      redirect: "error",
      headers: {
        "Content-Type": "application/json",
        "X-Oss-Transfer-Token": token,
      },
      body,
    });
    // Ignore response data, including errors returned by a reverse proxy.
    await result.body?.cancel();
    if (result.status !== 200) throw new Error("Callback rejected the event");
  } catch {
    message.retry();
    return;
  }
  message.ack();
}

export default {
  async queue(batch, env) {
    const target = destination(env);
    const messages = batch.messages.values();
    const workers = Math.min(concurrency, batch.messages.length);
    await Promise.all(
      Array.from({ length: workers }, async () => {
        for (const message of messages) await deliver(message, target);
      }),
    );
  },
};
