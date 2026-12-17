English | [简体中文](README.zh-CN.md)

# Independent event receiver

Storage notifications pass through a load balancer and a receiver into an external queue. The Master consumes events and Agents transfer objects. While the Master is down, notifications can still enter the queue if the receiver and broker are available. The receiver needs no Master key, database or storage credentials.

## Choose the input and task format

| Example | Storage notification | Continuous sync task |
| --- | --- | --- |
| [Generic webhook](kafka-webhook.json) | POST to `/events` with `X-Oss-Transfer-Token` or a Bearer token | Direct consumption, `webhook` format |
| [JD Cloud](kafka-jdcloud.json) | Signed POST to `/events/<token>` with a rule ID matching `ruleId` | Direct consumption, `jdcloud` format, same rule ID |

`ingress.provider` selects the request parser. `ingress.queueFormat` defaults to `webhook`, which keeps only the bucket and literal keys. Only verified JD Cloud notifications can use `jdcloud` to retain the rule ID. `prefix` matches the decoded key literally. Include the trailing `/` for a directory prefix. Delete events never trigger deletions.

## Deploy

1. Provision a dedicated topic, consumer group and quarantine topic. Allow the receiver to describe and write to the topic. Use a separate group per task. Set retention to cover the longest outage plus the time needed to drain the backlog.
2. Extract the queue package and run these commands in the extracted directory. Generate the token once and distribute it securely to every replica. Protect the environment file and keep tokens out of command lines, tickets and proxy logs.

```sh
sha256sum -c SHA256SUMS
umask 077
( set -C && printf 'SOURCE_TOKEN=%s\n' "$(./oss-transfer-queue receiver -generate-token)" > receiver.env )
cp -n receiver/kafka-webhook.json receiver.json
```

3. Edit `receiver.json` to set the bucket, prefix, port and Kafka addresses. Plaintext is limited to loopback. For multiple hosts, start with the JD Cloud example, add `QUEUE_PASSWORD` to `receiver.env` and supply a server certificate, private key and proxy client CA. Use only `ingress` and `queue` for the standalone receiver. Omit `delivery` and `quarantine`.
4. In a trusted shell, load the environment, check the configuration and queue, then start the service.

```sh
set -a
. ./receiver.env
set +a
./oss-transfer-queue receiver -config receiver.json -check
./oss-transfer-queue receiver -config receiver.json -probe
./oss-transfer-queue receiver -config receiver.json
```

`-check` works offline. `-probe` neither consumes nor sends test messages. Kafka checks the target topic, partition leaders and in-sync replicas. Other drivers check the resource or transport. Verify write access and end-to-end transfer with real objects.

### Run under systemd

Run as an administrator on each Linux host. Create a non-login `oss-transfer-receiver` user and group first. Relative certificate paths resolve under the instance directory. Restrict key access to the service account. Each instance needs its own port and configuration directory.

```sh
install -D -m 0755 oss-transfer-queue /opt/oss-transfer-receiver/bin/oss-transfer-queue
install -m 0644 receiver/oss-transfer-receiver@.service /etc/systemd/system/
dir=/etc/oss-transfer-receiver/photos
install -d -m 0750 -g oss-transfer-receiver "$dir"
install -m 0640 -g oss-transfer-receiver receiver.json "$dir/"
install -m 0600 receiver.env "$dir/"
systemctl daemon-reload
systemctl enable --now oss-transfer-receiver@photos
```

## Two replicas and acceptance checks

Use separate failure domains and the same token, rule, prefix and queue. The [HAProxy example](haproxy.cfg) exposes only event routes and uses mutual TLS to the backends. Replace addresses, certificate paths and hostnames. Use redundant ingress. On the private network, check liveness at `/healthz` and route traffic only when `/readyz` returns 200. A failed publish, stale probe or shutdown makes readiness return 503.

Connect notifications before starting the task. After its initial scan, write to an isolated prefix, stop one replica and briefly stop the Master, then write another batch. Check the backlog. After recovery, check consumer progress, quarantine, object counts and contents. Under load, monitor `publishFailures` in receiver logs, consumer lag and task failures.

### Failure boundaries

Notifications that need publishing succeed only after queue acknowledgement. The standalone Kafka receiver waits up to 3 seconds, including time queued for a batch. On timeout it returns 503 so the proxy or sender can retry. Timeouts and retries can cause duplicates. Tasks check the latest source contents. Proxy retries are limited by body size. Two receivers cannot compensate for a single ingress failure, a single Kafka broker failure or notifications the upstream never delivers. Use replicated queues with minimum in-sync replicas, upstream retries and scheduled reconciliation. Reconcile manually after gaps or downtime beyond retention.
