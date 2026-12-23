[English](README.md) | 简体中文

# 独立事件接收器

存储通知经过负载均衡器和接收器写入外部队列。Master 负责消费，Agent 负责传输。Master 停机时，只要接收器和队列仍然可用，通知就可以继续入队。接收器不需要 Master 的密钥、数据库或存储访问凭证。

## 从控制台接入

已有静态回调或队列直读任务可继续使用原配置。新任务如需由控制台生成地址、查看各副本和队列积压，先注册接收组。每个接收组使用一个负载均衡入口，绑定一种事件来源、一个源桶、一个允许的前缀和一个专用队列。入口和 Master 均使用 HTTPS，仅 IP 回环地址允许使用 HTTP。

### 注册接收组

1. 备份 Master 数据库和密钥。首次注册会提高数据库最低读取版本。需要回退旧版时，应成对恢复备份，另行处理备份后的任务变更。
2. 在 Master 保存源存储和外部队列连接。为接收组创建专用主题，按需创建隔离主题。按[注册示例](register-kafka.json)填写连接名称、桶名、前缀、副本名和对外入口。入口只填写协议、主机和可选端口。独立消费组由任务自动生成，填写固定消费组或使用不支持独立消费组的队列时，只能绑定一份草稿或一个任务。
3. 在受信任的管理机上解压队列组件，校验 `SHA256SUMS`。在 Bash 中运行下列命令，按提示输入 Master 管理员会话令牌。管理令牌仅用于注册，不要分发给副本。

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

输出目录必须是新目录。`group.json` 中的 `id` 是接收组 ID。`replica-a.env` 和 `replica-b.env` 分别保存各副本的控制凭据，注册后无法从列表读取。若注册响应丢失，先通过管理员接口 `GET /api/master/receivers` 核对。`DELETE /api/master/receivers/<组ID>` 只能移除没有有效草稿和任务引用的组。

### 启动与使用

1. 每台主机只接收自己的环境文件，重命名为 `receiver.env`。按[托管配置](kafka-console.json)准备 `receiver.json`，填写组 ID、副本名和 Master 地址。填写与队列连接一致的代理地址列表、主题和协议，配置接收器独立的写入凭据。Kafka 读取积压还需要查询分区位点及消费组的权限。采样失败不会阻断投递。
2. 代理与副本跨主机通信时，按[双向 TLS 示例](kafka-jdcloud.json)配置监听地址、证书、私钥和客户端 CA。京东云将注册文件和副本中的事件来源均设为 `jdcloud`。控制台按任务分配凭据和规则，不要填写 `ingress.tokenEnv`、`ruleId` 或 `queueFormat`。按下文校验命令和 systemd 步骤启动。手动启动时，先为 `stateFile` 创建仅服务账户可写的独立目录。
3. 在**创建迁移**中选择**持续同步**、**外部队列**和**独立接收器**。选择匹配的组，点击**生成回调地址**，按**源桶通知设置**配置新增和更新事件。确认通知后提交任务。未提交的地址 24 小时后过期。重置会保留同一路由和已入队事件，移除草稿后重新生成的地址使用新路由。
4. 在任务详情展开**事件接入**。副本通常每 2 秒向 Master 上报一次，15 秒未收到上报则显示离线。积压每 5 秒采样，保留最近 90 次读数。多个副本观察同一队列时只取最新样本。积压为零只说明队列已消费，对象是否写入需结合待处理对象、失败记录和比对结果判断。

Kafka 使用所有分区的位点差，Redis Streams 和 JetStream 计入待确认消息，RabbitMQ 只统计可投递消息，SQS 和 SMQ 提供估算值，Azure Service Bus 统计活动消息。RocketMQ、Pulsar、AMQP 1.0 和 Pub/Sub 暂无积压读数。无有效样本时显示“—”。共享主题上的其他路由也会计入消费组积压。

接收器把受限的凭据摘要和路由保存在本地校验文件。Master 中断期间，副本可在上次授权的有效期内继续接收，最长 24 小时。离线重启以已落盘的授权为准。请保持时钟同步。离线副本可能暂时接受已重置或停用的凭据。凭据泄露时立即在入口封禁旧请求并隔离失联副本。中断后检查上游重试和积压，必要时手动补漏。

## 静态接入方式

| 示例 | 存储侧 | 持续同步任务 |
| --- | --- | --- |
| [通用回调](kafka-webhook.json) | 向 `/events` 发送 POST 请求，使用 `X-Oss-Transfer-Token` 或 Bearer 令牌 | 直接消费，格式选 `webhook` |
| [京东云](kafka-jdcloud.json) | 向 `/events/<令牌>` 发送签名通知，规则 ID 与 `ruleId` 一致 | 直接消费，格式选 `jdcloud`，填同一规则 ID |

`ingress.provider` 决定如何解析请求。`ingress.queueFormat` 默认是 `webhook`，只保留桶名和原始对象键。仅经过验签的京东云通知还能选择 `jdcloud`，保留规则 ID。`prefix` 按解码后的对象键逐字匹配，目录前缀要带末尾的 `/`。删除通知不会触发删除。

## 静态配置部署

1. 创建专用主题、消费组和隔离主题。接收器需要查询主题元数据和写入权限。给每个任务分配独立消费组。保留期至少覆盖最长停机时间和处理积压所需的时间。
2. 解压队列组件，从解压目录执行下列命令。令牌只生成一次，在所有副本间安全分发。使用受保护的环境文件，避免在命令行、工单和代理日志里暴露令牌。

```sh
sha256sum -c SHA256SUMS
umask 077
( set -C && printf 'SOURCE_TOKEN=%s\n' "$(./oss-transfer-queue receiver -generate-token)" > receiver.env )
cp -n receiver/kafka-webhook.json receiver.json
```

3. 按实际桶、前缀、端口和 Kafka 地址修改 `receiver.json`。示例的明文模式只允许回环地址。多机部署参考京东云示例，在 `receiver.env` 中增加 `QUEUE_PASSWORD`，提供服务端证书、私钥和代理客户端 CA。独立接收器只用 `ingress` 和 `queue`，不要配置 `delivery` 或 `quarantine`。
4. 在可信环境中加载环境变量，先检查配置，再检查队列，最后启动服务。

```sh
set -a
. ./receiver.env
set +a
./oss-transfer-queue receiver -config receiver.json -check
./oss-transfer-queue receiver -config receiver.json -probe
./oss-transfer-queue receiver -config receiver.json
```

`-check` 离线校验。`-probe` 不消费、不写入测试消息。Kafka 会检查目标主题、分区主副本和同步副本。其他队列按驱动检查资源或连接。探测通过仍需实测写权限和端到端传输。

### 用 systemd 托管

在每台 Linux 主机上以管理员身份执行。预先创建无登录权限的 `oss-transfer-receiver` 用户和同名组。相对证书路径以实例目录为准，私钥仅允许服务账户读取。不同实例需要各自的端口和配置目录。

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

## 双副本与验收

将两个副本放在不同故障域，保持来源、前缀和队列一致。静态模式共用回调令牌和规则，控制台模式使用各自的副本凭据。[HAProxy 示例](haproxy.cfg) 对外仅开放通知路径，向后端使用双向 TLS。替换地址、证书路径和证书域名，使用冗余入口。私网使用 `/healthz` 检查进程，正常流量走 `/readyz` 返回 200 的副本。全部副本无法连接队列时，示例会尝试 `/acceptz` 返回 200 的副本。这些副本仍有有效授权和本地暂存能力。待发记录写入失败、容量不足或正在退出时，两种入口均会停止分流。

### 本地待发日志

每个副本使用独立的持久卷。可将 `ingress.outboxFile` 指向专用私有目录中的绝对路径，如 `/var/lib/oss-transfer-receiver/a/outbox/events.db`。目录权限设为 0700，文件权限设为 0600。控制台接入默认使用 `<stateFile>.outbox/events.db`。静态接入优先使用 systemd 的 `STATE_DIRECTORY/events.db`，其余情况在用户配置目录按配置文件路径区分。移动配置前先排空日志，或显式指定原日志路径。

每个日志最多暂存 10 万条、128 MiB 的有效消息体。实际磁盘开销更高，需预留空间并限制目录访问。日志含对象名。监控日志中的 `pending` 和 `bytes`。队列不可用时，已验证的消息会先持久化并自动重试。只有队列确认后才返回成功。收到 503 或 429 时，上游仍需重试。切换路由或队列前先排空积压，切勿直接删除日志。

先接好通知，再启动任务。确认首次扫描结束后，在隔离前缀写入对象，停掉一个副本并短暂停止 Master，再写一批。检查队列积压，恢复后核对消费进度、隔离主题、对象数量和内容。压测时监控接收器日志的 `publishFailures`、队列延迟和任务失败数。

### 故障边界

需要入队的通知在队列确认后才返回成功。独立 Kafka 接收器最多等待 3 秒，包含等待批量发送的时间。超过时限返回 503，由入口或上游重试。超时或重试可能导致重复通知，任务按源端最新内容核对。负载均衡器重试受请求体大小限制。双副本无法弥补单点入口、单节点 Kafka 故障或上游未投递。生产环境应使用多副本队列，配置最小同步副本数、上游重试和周期补漏。中断超出保留期或发现通知缺口时手动补漏。
