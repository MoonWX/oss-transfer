[English](README.md) | 简体中文

# 独立事件接收器

存储通知经过负载均衡器和接收器写入外部队列。Master 负责消费，Agent 负责传输。Master 停机时，只要接收器和队列仍然可用，通知就可以继续入队。接收器不需要 Master 的密钥、数据库或存储访问凭证。

## 选择接入方式

| 示例 | 存储侧 | 持续同步任务 |
| --- | --- | --- |
| [通用回调](kafka-webhook.json) | 向 `/events` 发送 POST 请求，使用 `X-Oss-Transfer-Token` 或 Bearer 令牌 | 直接消费，格式选 `webhook` |
| [京东云](kafka-jdcloud.json) | 向 `/events/<令牌>` 发送签名通知，规则 ID 与 `ruleId` 一致 | 直接消费，格式选 `jdcloud`，填同一规则 ID |

`ingress.provider` 决定如何解析请求。`ingress.queueFormat` 默认是 `webhook`，只保留桶名和原始对象键。仅经过验签的京东云通知还能选择 `jdcloud`，保留规则 ID。`prefix` 按解码后的对象键逐字匹配，目录前缀要带末尾的 `/`。删除通知不会触发删除。

## 部署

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

将两个副本放在不同故障域，使用同一令牌、规则、前缀和队列。[HAProxy 示例](haproxy.cfg) 对外仅开放通知路径，向后端使用双向 TLS。替换地址、证书路径和证书域名，使用冗余入口。私网的 `/healthz` 检查进程，`/readyz` 返回 200 才接流量。队列写入失败、探测过期或服务退出时就绪检查返回 503。

先接好通知，再启动任务。确认首次扫描结束后，在隔离前缀写入对象，停掉一个副本并短暂停止 Master，再写一批。检查队列积压，恢复后核对消费进度、隔离主题、对象数量和内容。压测时监控接收器日志的 `publishFailures`、队列延迟和任务失败数。

### 故障边界

需要入队的通知在队列确认后才返回成功。独立 Kafka 接收器最多等待 3 秒，包含等待批量发送的时间。超过时限返回 503，由入口或上游重试。超时或重试可能导致重复通知，任务按源端最新内容核对。负载均衡器重试受请求体大小限制。双副本无法弥补单点入口、单节点 Kafka 故障或上游未投递。生产环境应使用多副本队列，配置最小同步副本数、上游重试和周期补漏。中断超出保留期或发现通知缺口时手动补漏。
