export const queueMessages: Record<string, { en: string; ja: string }> = {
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
