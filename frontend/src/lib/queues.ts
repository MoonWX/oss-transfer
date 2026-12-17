import { useApi } from "./api";
import {
  draftPattern,
  isProvider,
  validRule,
  receiverOrigin,
  type Provider,
} from "./callback";
import type { TransferForm } from "./transferDraft";
import { t as tr } from "./i18n";

export const queuePath = "/api/master/queue-connections";
export const receiverPath = "/api/master/receivers";
export const drivers = [
  "kafka",
  "rabbitmq",
  "redis",
  "rocketmq",
  "jetstream",
  "pulsar",
  "amqp10",
  "sqs",
  "smq",
  "pubsub",
  "servicebus",
] as const;
export type Driver = (typeof drivers)[number];
export type QueueProfile = {
  id: string;
  name: string;
  type: Driver;
  address?: string;
};
type DriverFields = {
  name: string;
  channel: string;
  example: string;
  address?: string;
  addressHint?: string;
  group?: string;
  requiredGroup?: boolean;
};
export function queueFields(type: Driver): DriverFields {
  const topic = tr("主题");
  const name = tr("队列名");
  const group = tr("消费组");
  const address = tr("服务地址");
  const example = "oss-events";
  switch (type) {
    case "kafka":
      return {
        name: "Kafka",
        channel: topic,
        example,
        group,
        address: tr("Broker 地址"),
        addressHint: "mq.example.com:9093",
      };
    case "rabbitmq":
      return {
        name: "RabbitMQ",
        channel: name,
        example,
        address,
        addressHint: "amqps://mq.example.com:5671",
      };
    case "redis":
      return {
        name: "Redis Streams",
        channel: tr("Stream 键"),
        example,
        group,
        address,
        addressHint: "rediss://mq.example.com:6379",
      };
    case "rocketmq":
      return {
        name: "RocketMQ",
        channel: topic,
        example: "TransferEvents",
        group,
        requiredGroup: true,
        address: tr("接入点"),
        addressHint: "mq.example.com:8081",
      };
    case "jetstream":
      return {
        name: "NATS JetStream",
        channel: "Stream",
        example: "TRANSFER",
        group: tr("持久消费者"),
        requiredGroup: true,
        address,
        addressHint: "tls://mq.example.com:4222",
      };
    case "pulsar":
      return {
        name: "Apache Pulsar",
        channel: topic,
        example: "persistent://transfer/migration/oss-events",
        group: tr("订阅名称"),
        address,
        addressHint: "pulsar+ssl://mq.example.com:6651",
      };
    case "amqp10":
      return {
        name: "AMQP 1.0",
        channel: name,
        example,
        address,
        addressHint: "amqps://mq.example.com:5671",
      };
    case "sqs":
      return {
        name: "Amazon SQS",
        channel: tr("队列 URL"),
        example: "https://sqs.us-east-1.amazonaws.com/000000000000/oss-events",
        address: tr("区域"),
        addressHint: "us-east-1",
      };
    case "smq":
      return {
        name: tr("阿里云 SMQ"),
        channel: name,
        example,
        address,
        addressHint: "https://0000000000000000.mns.cn-hangzhou.aliyuncs.com",
      };
    case "pubsub":
      return {
        name: "Google Cloud Pub/Sub",
        channel: topic,
        example,
        group: tr("拉取订阅"),
        requiredGroup: true,
        address: tr("项目 ID"),
        addressHint: "example-project",
      };
    case "servicebus":
      return { name: "Azure Service Bus", channel: name, example };
  }
}

export type QueueBinding = {
  connectionId: string;
  mode: "callback" | "direct" | "receiver";
  receiverId?: string;
  channel: string;
  group?: string;
  consumer?: string;
  field?: string;
  queueType?: "quorum" | "classic";
  messageGroup?: string;
  subject?: string;
  quarantine?: string;
  format?: Provider;
  ruleId?: string;
};
export function newQueue(profile?: QueueProfile): QueueBinding {
  return { connectionId: profile?.id ?? "", mode: "callback", channel: "" };
}

// A task refers to one saved profile. Never persist credentials, even when
// restoring an older draft, or submit hidden fields from another driver.
const bindingKeys = new Set<keyof QueueBinding>([
  "connectionId",
  "receiverId",
  "mode",
  "channel",
  "group",
  "consumer",
  "field",
  "queueType",
  "messageGroup",
  "subject",
  "quarantine",
  "format",
  "ruleId",
]);
export function safeQueue(value: unknown): value is QueueBinding {
  if (!value || typeof value !== "object" || Array.isArray(value)) return false;
  const q = value as QueueBinding;
  return (
    (q.mode === "callback" || q.mode === "direct" || q.mode === "receiver") &&
    (q.mode === "receiver"
      ? q.receiverId === undefined || draftPattern.test(q.receiverId)
      : !q.receiverId) &&
    (q.connectionId === "" || draftPattern.test(q.connectionId)) &&
    typeof q.channel === "string" &&
    (q.queueType === undefined ||
      q.queueType === "classic" ||
      q.queueType === "quorum") &&
    (q.format === undefined || isProvider(q.format)) &&
    Object.entries(q).every(
      ([key, v]) =>
        bindingKeys.has(key as keyof QueueBinding) &&
        (v === undefined ||
          (typeof v === "string" && !/[?#@\u0000-\u001f]/.test(v))),
    )
  );
}
export function fifoGroup(q: QueueBinding) {
  return (
    (q.mode !== "direct" && q.channel.trim().endsWith(".fifo")) ||
    q.quarantine?.trim().endsWith(".fifo")
  );
}
export function bindingFor(q: QueueBinding, type: Driver): QueueBinding {
  const clean: QueueBinding = {
    connectionId: q.connectionId,
    mode: q.mode,
    channel: q.channel.trim(),
    quarantine: q.quarantine?.trim() || undefined,
  };
  if (q.mode === "receiver") clean.receiverId = q.receiverId;
  if (queueFields(type).group) clean.group = q.group?.trim() || undefined;
  if (type === "redis") {
    clean.field = q.field?.trim() || undefined;
    clean.consumer = q.consumer?.trim() || undefined;
  }
  if (type === "jetstream") clean.subject = q.subject?.trim();
  if (type === "rabbitmq")
    clean.queueType =
      q.mode === "receiver" ? q.queueType : (q.queueType ?? "quorum");
  if (type === "sqs" && (fifoGroup(q) || q.mode === "receiver"))
    clean.messageGroup = q.messageGroup?.trim();
  if (q.mode === "direct") {
    clean.format = q.format;
    if (q.format === "jdcloud") clean.ruleId = q.ruleId?.trim();
  }
  return clean;
}
export function queueReady(q: QueueBinding, profile?: QueueProfile) {
  if (!profile || profile.id !== q.connectionId || !safeQueue(q)) return false;
  const b = bindingFor(q, profile.type);
  if (
    !b.channel ||
    (b.quarantine && b.quarantine.toLowerCase() === b.channel.toLowerCase())
  )
    return false;
  if (queueFields(profile.type).requiredGroup && !b.group) return false;
  if (
    profile.type === "jetstream" &&
    (!b.subject || b.subject === b.quarantine)
  )
    return false;
  if (profile.type === "sqs" && fifoGroup(b) && !b.messageGroup) return false;
  return (
    b.mode === "callback" ||
    (b.mode === "receiver" && !!b.receiverId) ||
    (isProvider(b.format) &&
      (b.format !== "jdcloud" || validRule.test(b.ruleId ?? "")))
  );
}
export type ReceiverGroup = {
  id: string;
  name: string;
  publicUrl: string;
  provider: Provider;
  sourceS3Alias: string;
  sourceBucket: string;
  prefix?: string;
  queue: QueueBinding;
  replicas: string[];
  ready: number;
};
export type QueuePoint = {
  at: number;
  lag: number;
  end?: number;
  committed?: number;
  quarantine?: number;
};
export type ReceiverStatus = Pick<
  ReceiverGroup,
  "id" | "name" | "publicUrl" | "provider" | "ready"
> & {
  replicas: {
    name: string;
    state: "ready" | "offline" | "unavailable" | "updating";
    checkedAt?: number;
  }[];
  sample?: QueuePoint;
  history?: QueuePoint[];
};
export function receiverMatches(r: ReceiverGroup, form: TransferForm) {
  return (
    r.sourceS3Alias === form.sourceAlias &&
    r.sourceBucket === form.sourceBucket.trim() &&
    (form.sourceMode === "all" ? "" : form.sourceSelection).startsWith(
      r.prefix ?? "",
    ) &&
    (!form.callbackProvider || r.provider === form.callbackProvider)
  );
}
export function useQueueCatalog(q?: QueueBinding, form?: TransferForm) {
  const { data, loading, error, refresh } = useApi<{
    data: QueueProfile[];
    available: boolean;
  }>(q ? queuePath : null);
  const profiles =
    data?.data?.filter(
      (p) => drivers.includes(p.type) && draftPattern.test(p.id),
    ) ?? [];
  const profile = profiles.find((p) => p.id === q?.connectionId);
  const available = !!data?.available;
  const managed = q?.mode === "receiver";
  const directory = useApi<{ success: boolean; data: ReceiverGroup[] }>(
    managed ? receiverPath : null,
    5000,
  );
  const receivers = (
    directory.data?.success && Array.isArray(directory.data.data)
      ? directory.data.data
      : []
  ).filter(
    (r) =>
      r &&
      draftPattern.test(r.id) &&
      typeof r.name === "string" &&
      receiverOrigin(r.publicUrl) &&
      isProvider(r.provider) &&
      Array.isArray(r.replicas) &&
      r.replicas.length > 0 &&
      Number.isSafeInteger(r.ready) &&
      r.ready >= 0 &&
      r.ready <= r.replicas.length &&
      safeQueue(r.queue) &&
      r.queue.mode === "receiver" &&
      r.queue.receiverId === r.id &&
      profiles.some((p) => p.id === r.queue.connectionId),
  );
  const receiver = receivers.find((r) => r.id === q?.receiverId);
  const bound =
    !!receiver &&
    !!form &&
    !!profile &&
    q?.connectionId === receiver.queue.connectionId &&
    receiverMatches(receiver, form) &&
    form.callbackProvider === receiver.provider &&
    JSON.stringify(bindingFor(q, profile.type)) ===
      JSON.stringify(bindingFor(receiver.queue, profile.type));
  return {
    profiles,
    profile,
    receivers,
    receiver,
    directory,
    bound,
    loading,
    error,
    refresh,
    available,
    ready:
      !q ||
      (available &&
        !error &&
        queueReady(q, profile) &&
        (!managed || (bound && !directory.error && !!receiver?.ready))),
  };
}
export type QueueCatalog = ReturnType<typeof useQueueCatalog>;
export type QueueStatus = Pick<
  QueueBinding,
  "channel" | "mode" | "group" | "format" | "quarantine" | "subject" | "field"
> &
  Pick<QueueProfile, "type" | "name"> & {
    state: string;
    receiverId?: string;
    receiver?: ReceiverStatus;
  };
