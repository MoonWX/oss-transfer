English | [简体中文](README.zh-CN.md)

# Independent event receiver

Storage notifications pass through a load balancer and a receiver into an external queue. The Master consumes events and Agents transfer objects. While the Master is down, notifications can still enter the queue if the receiver and broker are available. The receiver needs no Master key, database or storage credentials.

## Connect through the console

Existing static callbacks and direct subscriptions keep their configuration. To issue callback addresses and monitor replicas and backlog from the console, register a receiver group first. Each group uses one load-balanced origin, one event provider, a source bucket, an allowed prefix and a dedicated queue. Use HTTPS for both the public origin and Master. HTTP is allowed only on loopback IP addresses.

### Register a group

1. Back up the Master database and key. The first registration raises the minimum database reader version. Before downgrading, plan to restore both backups and account for subsequent task changes.
2. Save the source storage and external queue connections on Master. Create a dedicated topic and, optionally, a quarantine topic. Set the connection name, bucket, prefix, replica names and public origin in the [registration example](register-kafka.json). Supply only the scheme, host and optional port. Tasks receive independent consumer groups automatically. A fixed consumer group or a queue without independent consumer groups supports only one outstanding draft or task at a time.
3. Extract the queue package and verify `SHA256SUMS` on a trusted administrative host. Run these commands in Bash and enter the Master administrator session token at the prompt. Use this token only during registration. Keep it off the replicas.

```bash
umask 077
(
  set +x
  read -rs -p 'OSS_TRANSFER_ADMIN_TOKEN: ' OSS_TRANSFER_ADMIN_TOKEN
  export OSS_TRANSFER_ADMIN_TOKEN
  ./oss-transfer-queue receiver register -master https://master.example.com \
    -config receiver/register-kafka.json -out private-replicas
)
```

The output directory must be new. Use `id` from `group.json` as the receiver group ID. Each replica gets a distinct credential in `replica-a.env` or `replica-b.env`. The listing cannot recover these secrets. If the response is lost, check `GET /api/master/receivers` as an administrator before retrying. `DELETE /api/master/receivers/<group-id>` removes a group only after all current drafts and task references are gone.

### Start the replicas and create a task

1. Send each host only its own environment file and rename it to `receiver.env`. Use the [managed example](kafka-console.json) as `receiver.json`. Set the group ID, replica name and Master origin. Match the broker list, topic and transport to the saved queue connection. Give the receiver separate write credentials. Kafka backlog monitoring also requires permission to query partition and consumer group offsets. Failed sampling does not block delivery.
2. For a remote proxy, configure the listener, certificate, private key and client CA as in the [mutual TLS example](kafka-jdcloud.json). For JD Cloud, set the provider to `jdcloud` in both files. The console assigns task credentials and rules. Omit `ingress.tokenEnv`, `ruleId` and `queueFormat`. Use the validation commands and systemd instructions below. For a manual start, first create a dedicated directory for `stateFile` writable only by the service account.
3. In the creation form select continuous sync, the external queue and **Independent receiver**. Choose a matching group and generate a callback address. Follow the source bucket instructions to enable creation and update notifications. Verify delivery and submit the task. Unclaimed addresses expire after 24 hours. Rotation preserves the route and queued events. Removing the draft and generating another address starts a new route.
4. Open the event input panel in task details. Replicas normally report to Master every 2 seconds and appear offline after 15 seconds without a report. The chart retains up to 90 samples taken every 5 seconds. Only the newest observation of a shared queue counts. Zero backlog means that the consumer has caught up. Check pending objects, failures and comparison results to verify writes.

Kafka reports the sum of partition offset differences. Redis Streams and JetStream include unacknowledged messages. RabbitMQ counts deliverable messages. SQS and SMQ return estimates. Azure Service Bus counts active messages. RocketMQ, Pulsar, AMQP 1.0 and Pub/Sub currently have no backlog readings. A dash indicates missing data. Other routes on a shared topic also contribute to group lag.

The receiver caches scoped credential hashes and routes in an authenticated local file. If Master is unavailable, each replica can continue receiving until the last authorization expires, at most 24 hours. An offline restart uses the last persisted lease. Keep clocks synchronized. Disconnected replicas can temporarily accept rotated or disabled credentials. If a credential leaks, block old requests at ingress immediately and isolate disconnected replicas. Check upstream retries and backlog after an outage and run reconciliation if needed.

## Static input and task format

| Example | Storage notification | Continuous sync task |
| --- | --- | --- |
| [Generic webhook](kafka-webhook.json) | POST to `/events` with `X-Oss-Transfer-Token` or a Bearer token | Direct consumption, `webhook` format |
| [JD Cloud](kafka-jdcloud.json) | Signed POST to `/events/<token>` with a rule ID matching `ruleId` | Direct consumption, `jdcloud` format, same rule ID |

`ingress.provider` selects the request parser. `ingress.queueFormat` defaults to `webhook`, which keeps only the bucket and literal keys. Only verified JD Cloud notifications can use `jdcloud` to retain the rule ID. `prefix` matches the decoded key literally. Include the trailing `/` for a directory prefix. Delete events never trigger deletions.

## Deploy a static configuration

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

Use separate failure domains with the same source, prefix and queue. Static replicas share a callback token and rule. Console-managed replicas use separate control credentials. The [HAProxy example](haproxy.cfg) exposes only event routes and uses mutual TLS to the backends. Replace addresses, certificate paths and hostnames. Use redundant ingress. On the private network, use `/healthz` for liveness and route normally to replicas returning 200 on `/readyz`. If none can reach the broker, the example falls back to replicas returning 200 on `/acceptz`. They still have valid authorization and local storage. Both checks withdraw a draining replica or one with a failed journal write or insufficient capacity.

### Local outbox

Use a separate persistent volume for each replica. Set `ingress.outboxFile` to an absolute path in a dedicated private directory, such as `/var/lib/oss-transfer-receiver/a/outbox/events.db`. Use mode 0700 for the directory and 0600 for the file. Console deployments default to `<stateFile>.outbox/events.db`. Static deployments use systemd's `STATE_DIRECTORY/events.db` when available. Otherwise the user configuration directory holds a separate journal for each configuration path. Drain the journal before moving a configuration or explicitly reuse the original path.

Each journal holds up to 100,000 entries or 128 MiB of message bodies. Allow for additional disk overhead and restrict access to object names. Watch `pending` and `bytes` in the logs. When the broker is unavailable the receiver persists validated notifications and retries automatically. Only a broker acknowledgement results in success. Senders must retry 503 and 429 responses. Drain the backlog before changing a route or queue and preserve the journal.

Connect notifications before starting the task. After its initial scan, write to an isolated prefix, stop one replica and briefly stop the Master, then write another batch. Check the backlog. After recovery, check consumer progress, quarantine, object counts and contents. Under load, monitor `publishFailures` in receiver logs, consumer lag and task failures.

### Failure boundaries

Notifications that need publishing succeed only after queue acknowledgement. The standalone Kafka receiver waits up to 3 seconds, including time queued for a batch. On timeout it returns 503 so the proxy or sender can retry. Timeouts and retries can cause duplicates. Tasks check the latest source contents. Proxy retries are limited by body size. Two receivers cannot compensate for a single ingress failure, a single Kafka broker failure or notifications the upstream never delivers. Use replicated queues with minimum in-sync replicas, upstream retries and scheduled reconciliation. Reconcile manually after gaps or downtime beyond retention.
