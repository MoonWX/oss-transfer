export const queueMessages: Record<string, { en: string; ja: string }> = {
  "回调已停用，新变更仅定期补漏。": {
    en: "Callback disabled. Scheduled scans pick up new changes.",
    ja: "コールバックは無効です。新しい変更は定期スキャンで検出します。",
  },
  独立接收器: { en: "Independent receiver", ja: "独立レシーバー" },
  "源桶回调由 Master 接收。独立接收器可在 Master 离线时接收。已有队列通知时选队列直读。":
    {
      en: "Master handles bucket callbacks. An independent receiver can keep receiving while Master is offline. For existing queue notifications, read directly from the queue.",
      ja: "バケットの通知は Master が受信します。独立レシーバーは Master の停止中も受信できます。キューに通知済みの場合は直接読み取ります。",
    },
  全部来源: { en: "All sources", ja: "すべての送信元" },
  队列详情: { en: "Queue details", ja: "キューの詳細" },
  "各分区末尾与消费组位点的差值之和。未提交的分区从最早可读位点起算。": {
    en: "Sum of end offsets minus group offsets across partitions. Partitions without a commit start at the earliest readable offset.",
    ja: "各パーティションの末尾と消費グループのオフセットとの差の合計です。未コミットの場合は最古の読み取り可能な位置から計算します。",
  },
  "消费组未读和待确认的消息总数。": {
    en: "Unread and unacknowledged messages in this group.",
    ja: "このグループの未読と確認待ちのメッセージの合計です。",
  },
  "持久消费者未读和待确认的消息总数。": {
    en: "Unread and unacknowledged messages for this durable consumer.",
    ja: "永続コンシューマーの未読と確認待ちのメッセージの合計です。",
  },
  "可投递的消息数，不含待确认消息。": {
    en: "Messages ready for delivery, excluding those awaiting acknowledgment.",
    ja: "配信可能なメッセージ数です。確認待ちは含みません。",
  },
  "估算值，含处理中和延迟消息。": {
    en: "Estimate including in-flight and delayed messages.",
    ja: "処理中と遅延メッセージを含む概算です。",
  },
  "队列中的活动消息数。": {
    en: "Active messages in the queue.",
    ja: "キューのアクティブなメッセージ数です。",
  },
  "该队列暂不提供积压读数。": {
    en: "Backlog metrics are unavailable for this queue.",
    ja: "このキューの滞留数は取得できません。",
  },
  等待更多采样: { en: "Waiting for more samples", ja: "次の計測待ち" },
  "峰值 {n}": { en: "Peak {n}", ja: "最大 {n}" },
  队列积压趋势: { en: "Queue backlog over time", ja: "キュー滞留数の推移" },
  "{n} 条": { en: "{n} messages", ja: "{n} 件" },
  副本: { en: "Replica", ja: "レプリカ" },
  接收状态: { en: "Receiver", ja: "受信状態" },
  最近检查: { en: "Last check", ja: "最終確認" },
  就绪: { en: "Ready", ja: "準備完了" },
  已连接: { en: "Connected", ja: "接続済み" },
  未就绪: { en: "Not ready", ja: "準備未完了" },
  连接异常: { en: "Disconnected", ja: "接続エラー" },
  同步配置中: { en: "Updating", ja: "設定同期中" },
  状态未知: { en: "Unknown", ja: "状態不明" },
  副本状态: { en: "Replica status", ja: "レプリカの状態" },
  "接收器状态不可用。": {
    en: "Receiver status is unavailable.",
    ja: "レシーバーの状態を取得できません。",
  },
  数据过期: { en: "Stale data", ja: "古いデータ" },
  部分离线: { en: "Partially offline", ja: "一部オフライン" },
  全部离线: { en: "All offline", ja: "すべてオフライン" },
  未连接: { en: "Disconnected", ja: "未接続" },
  "上次更新 {time}": { en: "Last update {time}", ja: "最終更新 {time}" },
  等待重新连接: { en: "Waiting to reconnect", ja: "再接続待ち" },
  "{offline} 已离线，{ready} 可接收事件。": {
    en: "{offline} is offline. {ready} can receive events.",
    ja: "{offline} はオフラインです。{ready} は受信可能です。",
  },
  "状态更新失败，恢复连接后自动刷新。": {
    en: "Refresh failed. Updates resume when the connection recovers.",
    ja: "更新に失敗しました。再接続後に自動で更新します。",
  },
  "等待副本同步回调配置。": {
    en: "Waiting for replicas to apply the callback settings.",
    ja: "レプリカへのコールバック設定の反映を待っています。",
  },
  "暂无可用副本，回调可能漏收。": {
    en: "No replicas are ready. Callbacks may be missed.",
    ja: "利用可能なレプリカがなく、通知を取りこぼす可能性があります。",
  },
  "部分副本不可用，请检查负载均衡的健康检查。": {
    en: "Some replicas are unavailable. Check the load balancer’s health probes.",
    ja: "一部のレプリカが利用できません。ロードバランサーのヘルスチェックを確認してください。",
  },
  "更新于 {time}": { en: "Updated {time}", ja: "{time} 更新" },
  队列积压: { en: "Queue backlog", ja: "キュー滞留数" },
  暂无有效采样: { en: "No recent samples", ja: "有効な計測値なし" },
  采样时间: { en: "Sampled at", ja: "計測時刻" },
  消费位点: { en: "Consumer offset", ja: "消費オフセット" },
  回调设置: { en: "Callback settings", ja: "コールバック設定" },
  隔离消息: { en: "Quarantined", ja: "隔離メッセージ" },
  "{ready}/{total} 就绪": {
    en: "{ready}/{total} ready",
    ja: "{ready}/{total} 準備完了",
  },
  请先选择源桶: {
    en: "Choose a source bucket first",
    ja: "先に転送元バケットを選択",
  },
  选择接收器: { en: "Select a receiver", ja: "レシーバーを選択" },
  没有匹配的接收器: {
    en: "No matching receiver",
    ja: "一致するレシーバーなし",
  },
  接收器: { en: "Receiver", ja: "レシーバー" },
  "接收器或源范围已变更，请重新选择。": {
    en: "The receiver or source scope changed. Select a receiver again.",
    ja: "レシーバーまたは転送元の範囲が変わりました。選択し直してください。",
  },
  "请核对事件来源、源桶和前缀，或联系管理员注册接收器。": {
    en: "Check the event source, bucket and prefix, or ask an administrator to register a receiver.",
    ja: "送信元、バケット、プレフィックスを確認するか、管理者にレシーバーの登録を依頼してください。",
  },
  隔离队列: { en: "Quarantine queue", ja: "隔離キュー" },
  "请更新源桶通知。副本同步后旧凭据失效。": {
    en: "Update the bucket notification. Old credentials expire as each replica syncs.",
    ja: "バケット通知を更新してください。各レプリカの同期後に古い認証情報が失効します。",
  },
  "此地址不再绑定任务。已入队的事件不会随新地址同步。": {
    en: "This address can no longer be linked to a task. Queued events will not transfer to a new address.",
    ja: "このアドレスはタスクに紐付けられなくなります。キュー内のイベントは新しいアドレスに引き継がれません。",
  },
  "离线副本最长 24 小时仍可能接受旧凭据。": {
    en: "Offline replicas may accept old credentials for up to 24 hours.",
    ja: "オフラインのレプリカは最大 24 時間、古い認証情報を受け付ける場合があります。",
  },
  等待副本就绪: { en: "Waiting for replicas", ja: "レプリカ準備中" },
  已验证: { en: "Verified", ja: "検証済み" },
  等待验证: { en: "Awaiting verification", ja: "検証待ち" },
  回调操作: { en: "Callback actions", ja: "コールバック操作" },
  "复制通知规则 ID": {
    en: "Copy notification rule ID",
    ja: "通知ルール ID をコピー",
  },
  待处理对象: { en: "Pending objects", ja: "処理待ちオブジェクト" },
  "从专用队列读取{provider}原始事件，只允许可信来源写入。": {
    en: "Read raw {provider} events from a dedicated queue. Allow only trusted publishers.",
    ja: "専用キューから {provider} の元イベントを読み取ります。書き込みは信頼できる送信元だけに許可してください。",
  },
  消息队列: {
    en: "Message queue",
    ja: "メッセージキュー",
  },
  内置队列: {
    en: "Built-in",
    ja: "内蔵キュー",
  },
  外部队列: {
    en: "External",
    ja: "外部キュー",
  },
  "每个任务使用独立消费组。多个任务共用一个组可能漏收事件。": {
    en: "Use a separate group for each task. Shared groups can miss events.",
    ja: "タスクごとに専用のグループを使用してください。共有するとイベントを取りこぼす場合があります。",
  },
  连接失败: {
    en: "Connection failed",
    ja: "接続に失敗しました",
  },
  主题: {
    en: "Topic",
    ja: "トピック",
  },
  异常消息隔离主题: {
    en: "Quarantine topic",
    ja: "隔離トピック",
  },
  "隔离 Subject": {
    en: "Quarantine subject",
    ja: "隔離用 Subject",
  },
  异常消息隔离队列: {
    en: "Quarantine queue",
    ja: "隔離キュー",
  },
  消费者名称: {
    en: "Consumer name",
    ja: "コンシューマー名",
  },
  消息字段: {
    en: "Message field",
    ja: "メッセージフィールド",
  },
  队列类型: {
    en: "Queue type",
    ja: "キューの種類",
  },
  "消息组 ID": {
    en: "Message group ID",
    ja: "メッセージグループ ID",
  },
  不启用: {
    en: "Off",
    ja: "無効",
  },
  "格式错误的消息可单独隔离。请使用独立队列，限制访问权限。": {
    en: "Isolate malformed messages in a separate queue with restricted access.",
    ja: "形式が不正なメッセージを隔離します。アクセスを制限した専用キューを使用してください。",
  },
  "与其他任务共用消费组可能漏收事件。": {
    en: "Sharing a group across tasks can cause missed events.",
    ja: "他のタスクとグループを共有するとイベントを取りこぼす場合があります。",
  },
  队列连接: {
    en: "Queue connection",
    ja: "キュー接続",
  },
  选择队列连接: {
    en: "Select a connection",
    ja: "接続を選択",
  },
  暂无可用连接: {
    en: "No connections",
    ja: "接続なし",
  },
  新建连接: {
    en: "New connection",
    ja: "接続を追加",
  },
  "Master 未安装队列组件。": {
    en: "Install the queue component on the Master.",
    ja: "Master にキューコンポーネントをインストールしてください。",
  },
  "队列连接已失效，请重新选择。": {
    en: "This connection is unavailable. Choose another.",
    ja: "この接続は利用できません。再選択してください。",
  },
  "队列名称和地址不能包含凭据或查询参数。": {
    en: "Remove credentials and query parameters from queue names and addresses.",
    ja: "キュー名とアドレスに認証情報やクエリパラメーターは指定できません。",
  },
  接入方式: {
    en: "Delivery",
    ja: "受信方法",
  },
  源桶回调: {
    en: "Bucket callback",
    ja: "バケット通知",
  },
  队列直读: {
    en: "Read from queue",
    ja: "キューから受信",
  },
  "源桶回调先将通知写入队列。源桶已向队列投递时，选择队列直读。": {
    en: "Bucket callbacks write notifications to the queue. Read directly if the bucket already sends events to it.",
    ja: "バケット通知はコールバック経由でキューに書き込みます。すでに配信済みの場合はキューから受信します。",
  },
  消息格式: {
    en: "Message format",
    ja: "メッセージ形式",
  },
  "更改事件接入方式？": {
    en: "Change event delivery?",
    ja: "受信方法を変更しますか？",
  },
  "创建任务后，旧回调地址将失效。请更新源桶通知。": {
    en: "Creating the task will revoke the old callback URL. Update the bucket notifications.",
    ja: "タスク作成時に旧 URL が無効になります。バケットの通知設定を更新してください。",
  },
  继续: {
    en: "Continue",
    ja: "続行",
  },
  消息格式说明: {
    en: "Message format details",
    ja: "メッセージ形式の詳細",
  },
  队列选项: {
    en: "Queue options",
    ja: "キューの設定",
  },
  "地址可达，未验证凭据和队列权限。": {
    en: "Endpoint reachable. Credentials and queue permissions are unverified.",
    ja: "接続先に到達しました。認証情報とキューの権限は未確認です。",
  },
  连接成功: {
    en: "Connected",
    ja: "接続しました",
  },
  "请填写连接名称。": {
    en: "Enter a connection name.",
    ja: "接続名を入力してください。",
  },
  "请检查地址和认证信息。": {
    en: "Check the endpoint and credentials.",
    ja: "接続先と認証情報を確認してください。",
  },
  新建队列连接: {
    en: "New queue connection",
    ja: "キュー接続を追加",
  },
  通用队列: {
    en: "Message brokers",
    ja: "メッセージブローカー",
  },
  云消息服务: {
    en: "Cloud messaging",
    ja: "クラウドメッセージング",
  },
  认证方式: {
    en: "Authentication",
    ja: "認証方法",
  },
  无认证: {
    en: "None",
    ja: "認証なし",
  },
  "仅 TLS": {
    en: "TLS only",
    ja: "TLS のみ",
  },
  选填: {
    en: "Optional",
    ja: "任意",
  },
  访问令牌: {
    en: "Access token",
    ja: "アクセストークン",
  },
  连接字符串: {
    en: "Connection string",
    ja: "接続文字列",
  },
  "AWS 默认凭据链": {
    en: "Default AWS credential chain",
    ja: "AWS のデフォルト認証情報チェーン",
  },
  应用默认凭据: {
    en: "Application Default Credentials",
    ja: "アプリケーションのデフォルト認証情報",
  },
  高级选项: {
    en: "Advanced",
    ja: "詳細設定",
  },
  "会话超时（秒）": {
    en: "Session timeout (seconds)",
    ja: "セッションタイムアウト（秒）",
  },
  "仅本机调试，允许明文连接": {
    en: "Allow plaintext on loopback for local testing",
    ja: "ローカルテスト用にループバックで平文接続を許可",
  },
  命名空间: {
    en: "Namespace",
    ja: "名前空間",
  },
  "临时安全令牌（可选）": {
    en: "Session token (optional)",
    ja: "一時トークン（任意）",
  },
  保存并使用: {
    en: "Save and use",
    ja: "保存して使用",
  },
  "事件未能入库，等待重试。": {
    en: "Could not save the event. Waiting to retry.",
    ja: "イベントを保存できませんでした。再試行を待っています。",
  },
  "队列连接异常，正在重试。": {
    en: "Queue connection interrupted. Retrying.",
    ja: "キューとの接続が切れました。再試行中です。",
  },
  正在连接: {
    en: "Connecting",
    ja: "接続中",
  },
  "源端删除不影响目标。": {
    en: "Source deletions do not affect the destination.",
    ja: "転送元の削除は転送先に反映されません。",
  },
  "与其他任务共用队列可能漏收事件。": {
    en: "Sharing a queue across tasks can cause missed events.",
    ja: "タスク間でキューを共有するとイベントを取りこぼす場合があります。",
  },
  队列名: {
    en: "Queue name",
    ja: "キュー名",
  },
  消费组: {
    en: "Consumer group",
    ja: "コンシューマーグループ",
  },
  服务地址: {
    en: "Endpoint",
    ja: "サービス URL",
  },
  "Broker 地址": {
    en: "Broker addresses",
    ja: "ブローカーアドレス",
  },
  "Stream 键": {
    en: "Stream key",
    ja: "ストリームキー",
  },
  接入点: {
    en: "Endpoint",
    ja: "エンドポイント",
  },
  持久消费者: {
    en: "Durable consumer",
    ja: "永続コンシューマー",
  },
  订阅名称: {
    en: "Subscription name",
    ja: "サブスクリプション名",
  },
  "队列 URL": {
    en: "Queue URL",
    ja: "キュー URL",
  },
  区域: {
    en: "Region",
    ja: "リージョン",
  },
  "阿里云 SMQ": {
    en: "Alibaba Cloud SMQ",
    ja: "Alibaba Cloud SMQ",
  },
  拉取订阅: {
    en: "Pull subscription",
    ja: "プルサブスクリプション",
  },
  "项目 ID": {
    en: "Project ID",
    ja: "プロジェクト ID",
  },
};
