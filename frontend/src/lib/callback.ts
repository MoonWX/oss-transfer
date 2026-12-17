import { t as tr } from "./i18n";
import { api } from "./api";

export function callbackSources() {
  return {
    jdcloud: {
      label: tr("京东云 OSS"),
      auth: "signed",
      hint: tr("在源桶添加通知规则，选择对象创建事件。"),
      event: "s3:ObjectCreated:*",
    },
    aws: {
      label: "AWS S3",
      auth: "header",
      hint: tr("在 EventBridge 设置 API 目标和请求头，保留完整事件。"),
      event: "Object Created / s3:ObjectCreated:*",
    },
    aliyun: {
      label: tr("阿里云 OSS"),
      auth: "url",
      hint: tr("用事件总线或 SMQ 的 HTTP 订阅推送原始事件。"),
      event: "ObjectCreated:*",
    },
    volcengine: {
      label: tr("火山引擎 TOS"),
      auth: "header",
      hint: tr("通过函数服务或 Kafka 消费端转发 TOS 原始事件。"),
      event: "tos:ObjectCreated:*",
    },
    tencent: {
      label: tr("腾讯云 COS"),
      auth: "header",
      hint: tr("用云函数转发 COS 事件。桶名需含 APPID。"),
      event: "cos:ObjectCreated:*",
    },
    huawei: {
      label: tr("华为云 OBS"),
      auth: "header",
      hint: tr("通过 FunctionGraph 转发 OBS 或 SMN 消息。"),
      event: "ObjectCreated:*",
    },
    baidu: {
      label: tr("百度智能云 BOS"),
      auth: "url",
      hint: tr("在 BOS 配置实时事件通知，选择 HTTP 推送。"),
      event:
        "PutObject / PostObject / AppendObject / CopyObject / CompleteMultipartUpload",
    },
    ksyun: {
      label: tr("金山云 KS3"),
      auth: "url",
      hint: tr("通过事件总线推送 KS3 原始事件。"),
      event: "ks3:ObjectCreated:*",
    },
    qiniu: {
      label: tr("七牛云 Kodo"),
      auth: "url",
      hint: tr("在空间的事件通知中填写回调地址。"),
      event: "put / mkfile / copy / move / fetch",
    },
    minio: {
      label: "MinIO",
      auth: "header",
      hint: tr("选用 Webhook，将密钥设为 Bearer 令牌。"),
      event: "s3:ObjectCreated:*",
    },
    seaweedfs: {
      label: "SeaweedFS",
      auth: "header",
      hint: tr(
        "为 /buckets/ 下的桶配置 Filer Webhook，密钥填入 bearer_token。",
      ),
      event: "create / update / rename",
    },
    ceph: {
      label: "Ceph RGW",
      auth: "url",
      hint: tr("创建 HTTP 推送主题，再绑定桶通知。"),
      event: "s3:ObjectCreated:*",
    },
    s3: {
      label: tr("S3 兼容通知"),
      auth: "header",
      hint: tr("转发 S3 Records，对象键保持 URL 编码。"),
      event: "s3:ObjectCreated:*",
    },
    gcs: {
      label: "Google Cloud Storage",
      auth: "url",
      hint: tr("使用 Pub/Sub 推送订阅，保留消息封装。"),
      event: "OBJECT_FINALIZE",
    },
    azure: {
      label: "Azure Blob Storage",
      auth: "url",
      hint: tr("使用 Event Grid 事件架构。源连接需支持 S3 协议。"),
      event: "Microsoft.Storage.BlobCreated",
    },
    cloudflare: {
      label: "Cloudflare R2",
      auth: "header",
      hint: tr("用队列消费者转发每条 R2 事件的消息体。"),
      event: "PutObject / CopyObject / CompleteMultipartUpload",
    },
    backblaze: {
      label: "Backblaze B2",
      auth: "header",
      hint: tr("在 B2 事件通知的 Webhook 中添加自定义请求头。"),
      event: "b2:ObjectCreated:*",
    },
    oracle: {
      label: "Oracle Cloud Object Storage",
      auth: "header",
      hint: tr("用 OCI Functions 转发对象创建和更新事件。"),
      event: "createobject / updateobject",
    },
    webhook: {
      label: tr("通用 Webhook"),
      auth: "header",
      hint: tr("每次提交一个桶，填写原始对象键。"),
      event: '{"bucket":"…","keys":["…"]}',
    },
  } as const;
}
export type Provider = keyof ReturnType<typeof callbackSources>;
export function isProvider(p: unknown): p is Provider {
  return typeof p === "string" && Object.hasOwn(callbackSources(), p);
}

export type CallbackBinding = {
  id: string;
  receiverId?: string;
  provider?: string;
  ruleId?: string;
  confirmedAt?: string;
  lastReceived?: string;
  accepted: number;
  ignored: number;
};
export type CallbackInfo = {
  provider: Provider;
  sourceBucket: string;
  sourceS3Alias?: string;
  objectKey?: string;
  prefix?: string;
  auth?: string;
  headerName?: string;
  headerValue?: string;
  path?: string;
  callback?: CallbackBinding;
  receiverId?: string;
  receiverOrigin?: string;
  receiverReady?: number;
  receiverUpdating?: boolean;
};
export type IssuedCallback = {
  provider: Provider;
  id: string;
  url: string;
  source: string;
  prefix?: string;
  ruleId?: string;
  secret?: string;
};

export const validRule = /^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$/;
export const draftPattern = /^[0-9a-f]{32}$/;
export const callbackHeader = "X-Oss-Transfer-Token";
const credential = /^[A-Za-z0-9_-]{43}$/;
export const draftPath = "/api/master/callback-drafts";

export function validBinding(provider: Provider, b: CallbackBinding) {
  return (
    Boolean(b.id) &&
    (!b.provider || b.provider === provider) &&
    (provider === "jdcloud" ? validRule.test(b.ruleId ?? "") : !b.ruleId)
  );
}
export function callbackStatus(b?: CallbackBinding, provider?: Provider) {
  if (!b) return tr("未配置");
  if (b.accepted > 0) return tr("已收到事件");
  if (b.lastReceived) return tr("事件已过滤");
  if (b.confirmedAt || (provider !== "jdcloud" && provider !== "azure"))
    return tr("等待事件");
  return tr("待验证");
}

export function receiverOrigin(raw: string) {
  if (typeof raw !== "string" || !/^https?:\/\/[^\\/?#@\s]+$/.test(raw))
    return false;
  try {
    const url = new URL(raw);
    return (
      url.protocol === "https:" ||
      /^127\.\d+\.\d+\.\d+$/.test(url.hostname) ||
      url.hostname === "[::1]"
    );
  } catch {
    return false;
  }
}

// Do not use an origin supplied solely by the issuance response. An
// independent receiver must match the group selected before that request.
export function issuedCallback(
  data: CallbackInfo,
  provider: Provider,
  rule: string | undefined,
  taskID?: number,
  receiver?: { id: string; publicUrl: string },
): IssuedCallback {
  const invalid = () => new Error(tr("回调设置未确认，请刷新。"));
  const binding = data?.callback;
  if (
    !data ||
    data.provider !== provider ||
    !binding ||
    !validBinding(provider, binding) ||
    (!taskID && !draftPattern.test(binding.id)) ||
    (rule && binding.ruleId !== rule) ||
    typeof data.path !== "string"
  )
    throw invalid();
  if (
    receiver
      ? !draftPattern.test(receiver.id) ||
        !receiverOrigin(receiver.publicUrl) ||
        data.receiverOrigin !== receiver.publicUrl ||
        data.receiverId !== receiver.id ||
        binding.receiverId !== receiver.id
      : data.receiverOrigin != null ||
        data.receiverId != null ||
        binding.receiverId != null
  )
    throw invalid();
  const base = receiver
    ? "/events"
    : "/api/hooks/" + provider + "/" + (taskID || "r" + binding.id);
  const header = callbackSources()[provider].auth === "header";
  if (header) {
    if (
      data.path !== base ||
      data.headerName !== callbackHeader ||
      !credential.test(data.headerValue ?? "")
    )
      throw invalid();
  } else if (
    data.headerName != null ||
    data.headerValue != null ||
    !data.path.startsWith(base + "/") ||
    !credential.test(data.path.slice(base.length + 1))
  )
    throw invalid();
  return {
    provider,
    id: binding.id,
    url: (receiver?.publicUrl ?? window.location.origin) + data.path,
    secret: data.headerValue,
    source: data.sourceBucket,
    prefix: data.objectKey || data.prefix,
    ruleId: binding.ruleId,
  };
}

export async function discardDraft(id: string) {
  if (draftPattern.test(id))
    await api(draftPath + "/" + id, { method: "DELETE" });
}
