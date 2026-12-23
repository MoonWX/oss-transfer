export const tasksMessages: Record<string, { en: string; ja: string }> = {
  补传中: { en: "Recovering", ja: "再転送中" },
  已补传: { en: "Recovered", ja: "再転送済み" },
  补传未完成: { en: "Recovery incomplete", ja: "再転送未完了" },
  待核对: { en: "Needs review", ja: "要確認" },
  原目标记录: { en: "Original result", ja: "元の転送結果" },
  补传任务: { en: "Recovery tasks", ja: "再転送タスク" },
  原目标传输统计: {
    en: "Original destination statistics",
    ja: "元の転送先の統計",
  },
  "已向新目标补传 {n} 个对象": {
    en: "Copied {n} objects to the new destinations.",
    ja: "新しい転送先に {n} 件を再転送しました。",
  },
  "已补传 {written} / {total} 个对象": {
    en: "Recovered {written} of {total} objects",
    ja: "{total} 件中 {written} 件を再転送しました。",
  },
  "已补传 {written} 个对象，{remaining} 个待核对": {
    en: "Recovered {written} objects. Check {remaining} more.",
    ja: "{written} 件を再転送しました。{remaining} 件は確認が必要です。",
  },
  "已补传 {written} 个对象，{remaining} 个未完成": {
    en: "Recovered {written} objects. {remaining} remain.",
    ja: "{written} 件を再転送しました。残り {remaining} 件です。",
  },
  "已跳过 {n} 个对象，请核对源和新目标。": {
    en: "Compare the {n} skipped objects at the source and new destination.",
    ja: "スキップした {n} 件を転送元と新しい転送先で照合してください。",
  },
  "部分对象无法确认写入结果，请检查任务报告。": {
    en: "Some writes are unconfirmed. Check the task report.",
    ja: "一部の書き込み結果を確認できません。タスクレポートを確認してください。",
  },
  没有可迁移的对象: {
    en: "No objects to transfer",
    ja: "転送対象のオブジェクトはありません。",
  },
  "结束前 {n} 分钟": { en: "Final {n} min", ja: "終了前 {n} 分" },
  "结束前 {n} 小时": { en: "Final {n} h", ja: "終了前 {n} 時間" },
  创建补传任务: { en: "Create recovery tasks", ja: "再転送タスクを作成" },
  "扫描或结果不完整，请核对清单中的 summary.json。": {
    en: "Some results or scanned files are missing. Check summary.json.",
    ja: "スキャンまたは結果が不完全です。summary.json を確認してください。",
  },
  "已导出 {count} 个文件，另有 {review} 个需复核。": {
    en: "Listed {count} files. Review {review} more.",
    ja: "{count} 件を出力しました。ほかに {review} 件の確認が必要です。",
  },
  "已导出 {count} 个未传文件。": {
    en: "Listed {count} untransferred files.",
    ja: "未転送の {count} 件を出力しました。",
  },
  导出未传清单: { en: "Export pending files", ja: "未転送一覧を出力" },
  "{n} 个文件": { en: "{n} files", ja: "{n} ファイル" },
  "无法确认分配结果，请重试。": {
    en: "Could not verify the allocation. Try again.",
    ja: "割り当て結果を確認できません。もう一度お試しください。",
  },
  "已创建补传任务 {ids}": {
    en: "Created recovery tasks {ids}",
    ja: "再転送タスク {ids} を作成しました",
  },
  "提交结果待确认。按原分配重试，不会重复创建。": {
    en: "Submission unconfirmed. Retry the same allocation to avoid duplicate tasks.",
    ja: "送信結果が未確認です。同じ割り当てで再試行してもタスクは重複しません。",
  },
  换目标补传: { en: "Retry elsewhere", ja: "別の転送先に再転送" },
  "{n} 个对象失败": { en: "{n} objects failed", ja: "{n} 件の転送に失敗" },
  添加目标: { en: "Add destination", ja: "転送先を追加" },
  未分配文件: { en: "No files assigned", ja: "割り当てなし" },
  无法获取可用空间: { en: "Free space unavailable", ja: "空き容量は不明です" },
  "可用 {size}": { en: "{size} free", ja: "空き {size}" },
  没有可用的执行节点: {
    en: "No Agent available",
    ja: "使用可能な実行ノードがありません",
  },
  "上限 {unit}": { en: "Limit ({unit})", ja: "上限 ({unit})" },
  移除目标: { en: "Remove destination", ja: "転送先を削除" },
  "还有 {value} 未分配。请增加目标或调整上限。": {
    en: "Unassigned: {value}. Add a destination or raise the limit.",
    ja: "未割り当て {value}。転送先を追加するか上限を調整してください。",
  },
  "大文件优先，按目标顺序分配。上限留空时使用可用空间。": {
    en: "Largest files first, in destination order. Blank limits use available space.",
    ja: "大きいファイルから転送先の順に割り当てます。上限が空欄の場合は空き容量を使用します。",
  },
  "另有 {n} 个文件需复核，已排除。请查看清单中的 review.jsonl。": {
    en: "{n} files excluded. Check review.jsonl in the exported list.",
    ja: "確認が必要な {n} 件を除外しました。出力した一覧の review.jsonl を確認してください。",
  },
  "没有可自动补传的文件。": {
    en: "No files are eligible for automatic retry.",
    ja: "自動で再転送できるファイルはありません。",
  },
  "按源端当前版本补传，跳过目标已有文件。保留原目标记录。": {
    en: "Copies the current source versions and skips existing files. Original destination records are retained.",
    ja: "転送元の現行バージョンを使用し、転送先の既存ファイルはスキップします。元の転送先の記録は保持されます。",
  },
  "按原目标的未传清单重新分配，可能重复补传。": {
    en: "Using the original destination’s list again may copy some files twice.",
    ja: "元の転送先の未転送一覧で再割り当てするため、一部のファイルが重複して転送される場合があります。",
  },
  调整目标: { en: "Edit destinations", ja: "転送先を編集" },
  预览分配: { en: "Preview allocation", ja: "割り当てを確認" },
  确认提交结果: { en: "Check submission", ja: "送信結果を確認" },
  "创建 {n} 个任务": { en: "Create {n} tasks", ja: "タスクを {n} 件作成" },
  "抽样的 {n} 条均为{reason}。": {
    en: "All {n} sampled records show {reason}.",
    ja: "抽出した {n} 件はすべて「{reason}」です。",
  },
  "抽样 {n} 条，{count} 条为{reason}。": {
    en: "{count} of {n} sampled records show {reason}.",
    ja: "抽出した {n} 件のうち {count} 件は「{reason}」です。",
  },
  "为 /buckets/ 下的桶配置 Filer Webhook，密钥填入 bearer_token。": {
    en: "Use the Filer webhook for a bucket under /buckets/. Set bearer_token to the secret.",
    ja: "/buckets/ 配下のバケットで Filer Webhook を使い、bearer_token にシークレットを設定します。",
  },
  "回调已绑定任务 #{id}。": {
    en: "This callback belongs to task #{id}.",
    ja: "このコールバックはタスク #{id} に登録済みです。",
  },
  事件来源: { en: "Event source", ja: "イベントソース" },
  稍后接入: { en: "Connect later", ja: "後で設定" },
  自动生成: { en: "Automatic", ja: "自動生成" },
  请求体: { en: "Request body", ja: "リクエスト本文" },
  请求头: { en: "Header", ja: "ヘッダー" },
  密钥: { en: "Secret", ja: "シークレット" },
  隐藏: { en: "Hide", ja: "隠す" },
  显示完整内容: { en: "Show in full", ja: "すべて表示" },
  复制密钥: { en: "Copy secret", ja: "シークレットをコピー" },
  回调地址: { en: "Callback URL", ja: "コールバック URL" },
  源桶通知设置: {
    en: "Source notification settings",
    ja: "転送元バケットの通知設定",
  },
  创建并开始同步: { en: "Create and start sync", ja: "作成して同期を開始" },
  "旧地址未能撤销，24 小时后失效。": {
    en: "Could not revoke the URL. It expires within 24 hours.",
    ja: "URL を取り消せませんでした。24 時間以内に失効します。",
  },
  "已生成。未保存地址或密钥时，请重置。": {
    en: "Already issued. Reset if you lost the URL or secret.",
    ja: "発行済みです。URL やシークレットを紛失した場合は再発行してください。",
  },
  "请勿泄露密钥。未提交的地址 24 小时后失效。": {
    en: "Keep the secret private. Unused URLs expire in 24 hours.",
    ja: "シークレットは非公開にしてください。未登録の URL は 24 時間で失効します。",
  },
  "请勿泄露地址。未提交的地址 24 小时后失效。": {
    en: "Keep the URL private. Unused URLs expire in 24 hours.",
    ja: "URL は非公開にしてください。未登録の URL は 24 時間で失効します。",
  },
  输入或选择桶名: {
    en: "Type or select a bucket",
    ja: "バケット名を入力または選択",
  },
  刷新列表: { en: "Refresh list", ja: "一覧を更新" },
  "无权列出存储桶，请输入桶名": {
    en: "No permission to list buckets. Enter a bucket name.",
    ja: "一覧を取得する権限がありません。バケット名を入力してください。",
  },
  "无法获取列表，请输入桶名": {
    en: "Could not load buckets. Enter a bucket name.",
    ja: "一覧を取得できません。バケット名を入力してください。",
  },
  "未列出存储桶，请输入桶名": {
    en: "No buckets listed. Enter a bucket name.",
    ja: "一覧は空です。バケット名を入力してください。",
  },
  移除回调: { en: "Remove callback", ja: "コールバックを解除" },
  "移除回调？": { en: "Remove callback?", ja: "コールバックを解除しますか？" },
  "已收到的事件会保留。": {
    en: "Buffered events will be kept.",
    ja: "受信済みのイベントは保持されます。",
  },
  "旧地址立即失效，请更新源桶通知。": {
    en: "The old URL stops working immediately. Update the source bucket notification.",
    ja: "旧 URL は直ちに失効します。転送元バケットの通知設定を更新してください。",
  },
  "旧地址和密钥立即失效，请更新源桶通知。": {
    en: "The old URL and secret stop working immediately. Update the source bucket notification.",
    ja: "旧 URL とシークレットは直ちに失効します。転送元バケットの通知設定を更新してください。",
  },
  "旧地址立即失效，暂存的事件将清空。": {
    en: "This revokes the URL and clears its buffered events.",
    ja: "以前の URL は直ちに失効し、一時保存したイベントは削除されます。",
  },
  "密钥仅显示一次，请妥善保管。": {
    en: "This secret is shown only once. Keep it private.",
    ja: "シークレットの表示は一度だけです。安全に保管してください。",
  },
  "在 EventBridge 设置 API 目标和请求头，保留完整事件。": {
    en: "Use an EventBridge API destination with the header. Send the full event.",
    ja: "EventBridge の API 送信先にヘッダーを設定し、イベント全体を送信します。",
  },
  "阿里云 OSS": { en: "Alibaba Cloud OSS", ja: "Alibaba Cloud OSS" },
  "用事件总线或 SMQ 的 HTTP 订阅推送原始事件。": {
    en: "Use EventBridge or an SMQ HTTP subscription to send the original event.",
    ja: "EventBridge または SMQ の HTTP サブスクリプションで元のイベントを送信します。",
  },
  "火山引擎 TOS": { en: "Volcengine TOS", ja: "Volcengine TOS" },
  "通过函数服务或 Kafka 消费端转发 TOS 原始事件。": {
    en: "Forward the TOS event through a function or a Kafka consumer.",
    ja: "関数または Kafka コンシューマーから TOS イベントを転送します。",
  },
  "腾讯云 COS": { en: "Tencent Cloud COS", ja: "Tencent Cloud COS" },
  "用云函数转发 COS 事件。桶名需含 APPID。": {
    en: "Forward COS events via SCF. Include the APPID in the bucket name.",
    ja: "SCF で COS イベントを転送します。バケット名には APPID を含めます。",
  },
  "华为云 OBS": { en: "Huawei Cloud OBS", ja: "Huawei Cloud OBS" },
  "通过 FunctionGraph 转发 OBS 或 SMN 消息。": {
    en: "Forward OBS or SMN messages through FunctionGraph.",
    ja: "FunctionGraph で OBS または SMN メッセージを転送します。",
  },
  "百度智能云 BOS": { en: "Baidu Cloud BOS", ja: "Baidu Cloud BOS" },
  "在 BOS 配置实时事件通知，选择 HTTP 推送。": {
    en: "Set up HTTP delivery for real-time BOS events.",
    ja: "BOS のリアルタイムイベント通知で HTTP 配信を設定します。",
  },
  "金山云 KS3": { en: "Kingsoft Cloud KS3", ja: "Kingsoft Cloud KS3" },
  "通过事件总线推送 KS3 原始事件。": {
    en: "Send the original KS3 event through the event bus.",
    ja: "イベントバスから元の KS3 イベントを送信します。",
  },
  "七牛云 Kodo": { en: "Qiniu Kodo", ja: "Qiniu Kodo" },
  "在空间的事件通知中填写回调地址。": {
    en: "Set the callback URL in the bucket notification settings.",
    ja: "バケットのイベント通知にコールバック URL を設定します。",
  },
  "选用 Webhook，将密钥设为 Bearer 令牌。": {
    en: "Choose Webhook and use the secret as a Bearer token.",
    ja: "Webhook を選び、シークレットを Bearer トークンに設定します。",
  },
  "创建 HTTP 推送主题，再绑定桶通知。": {
    en: "Create an HTTP push topic and bind a bucket notification.",
    ja: "HTTP プッシュトピックを作成し、バケット通知を関連付けます。",
  },
  "S3 兼容通知": { en: "S3-compatible events", ja: "S3 互換通知" },
  "转发 S3 Records，对象键保持 URL 编码。": {
    en: "Forward S3 Records with URL-encoded keys.",
    ja: "キーを URL エンコードしたまま S3 Records を転送します。",
  },
  "使用 Pub/Sub 推送订阅，保留消息封装。": {
    en: "Use a Pub/Sub push subscription with message wrapping enabled.",
    ja: "Pub/Sub のプッシュ配信でメッセージのラッピングを有効にします。",
  },
  "使用 Event Grid 事件架构。源连接需支持 S3 协议。": {
    en: "Use the Event Grid schema. An S3-compatible source connection is required.",
    ja: "Event Grid スキーマを使います。転送元には S3 互換接続が必要です。",
  },
  "用队列消费者转发每条 R2 事件的消息体。": {
    en: "Forward each R2 message body from a queue consumer.",
    ja: "キューのコンシューマーから R2 の各メッセージ本文を転送します。",
  },
  "在 B2 事件通知的 Webhook 中添加自定义请求头。": {
    en: "Add the custom header to the B2 event webhook.",
    ja: "B2 のイベント通知で Webhook にカスタムヘッダーを追加します。",
  },
  "用 OCI Functions 转发对象创建和更新事件。": {
    en: "Use OCI Functions to forward object creation and update events.",
    ja: "OCI Functions でオブジェクトの作成と更新を転送します。",
  },
  "通用 Webhook": { en: "Custom webhook", ja: "汎用 Webhook" },
  "每次提交一个桶，填写原始对象键。": {
    en: "Send literal object keys for one bucket per request.",
    ja: "リクエストごとに 1 つのバケットと元のオブジェクトキーを送信します。",
  },
  未配置: { en: "Not configured", ja: "未設定" },
  已收到事件: { en: "Events received", ja: "イベント受信済み" },
  事件已过滤: { en: "Events filtered", ja: "対象外のイベントのみ" },
  等待事件: { en: "Awaiting events", ja: "イベント待ち" },
  待验证: { en: "Awaiting verification", ja: "検証待ち" },
  "回调设置未确认，请刷新。": {
    en: "Callback status unknown. Refresh to check.",
    ja: "設定を確認できません。更新してください。",
  },
  "已停用回调，请移除源桶对应规则。": {
    en: "Callback disabled. Remove the rule from the source bucket.",
    ja: "コールバックを無効にしました。転送元バケットのルールを削除してください。",
  },
  "京东云 OSS": { en: "JD Cloud OSS", ja: "JD Cloud OSS" },
  "通知规则 ID": { en: "Rule ID", ja: "通知ルール ID" },
  重置地址: { en: "Rotate URL", ja: "URL を再発行" },
  "限 1 至 128 位，以字母或数字开头，可含点、短横线和下划线。": {
    en: "Use 1–128 characters. Start with a letter or digit. Periods, hyphens and underscores are allowed.",
    ja: "1～128 文字の英数字で開始し、ピリオド、ハイフン、アンダースコアも使用できます。",
  },
  生成回调地址: { en: "Create callback URL", ja: "URL を発行" },
  "地址仅显示一次，请妥善保管。": {
    en: "This URL is shown only once. Keep it private.",
    ja: "URL は一度だけ表示されます。安全に保管してください。",
  },
  其他接入方式: { en: "Other integrations", ja: "その他の連携方法" },
  "重置回调地址？": {
    en: "Rotate the callback URL?",
    ja: "コールバック URL を再発行しますか？",
  },
  "停用回调？": {
    en: "Disable the callback?",
    ja: "コールバックを無効にしますか？",
  },
  "旧地址立即失效，请同步更新源桶通知规则。": {
    en: "The old URL expires immediately. Update the notification rule on the source bucket.",
    ja: "旧 URL はすぐに無効になります。転送元バケットの通知ルールを更新してください。",
  },
  "不再接收此回调的通知，已入队的事件会保留。": {
    en: "New notifications to this URL will stop. Queued events are retained.",
    ja: "この URL での通知の受信を停止します。受信済みのイベントは保持されます。",
  },
  京东云回调地址: {
    en: "JD Cloud callback URL",
    ja: "JD Cloud コールバック URL",
  },
  "当前为 HTTP，建议改用 HTTPS。": {
    en: "This URL uses HTTP. Use HTTPS when possible.",
    ja: "HTTP を使用中です。HTTPS を推奨します。",
  },
  "在源桶添加通知规则，选择对象创建事件。": {
    en: "Add a notification rule for object creation on the source bucket.",
    ja: "転送元バケットにオブジェクト作成の通知ルールを追加してください。",
  },
  事件类型: { en: "Event type", ja: "イベントタイプ" },
  复制地址: { en: "Copy URL", ja: "URL をコピー" },
  任务未创建: { en: "Task not created", ja: "タスクは作成されませんでした" },
  "第 {n} 条筛选条件的通配符转义不完整。": {
    en: "Filter {n} ends with an incomplete wildcard escape.",
    ja: "条件 {n} のワイルドカードのエスケープが不完全です。",
  },
  "第 {n} 条筛选条件的正则表达式缺少右括号。": {
    en: "Filter {n} is missing a closing parenthesis in the regular expression.",
    ja: "条件 {n} の正規表現に閉じ括弧がありません。",
  },
  "第 {n} 条筛选条件的正则表达式无效。": {
    en: "Filter {n} has an invalid regular expression.",
    ja: "条件 {n} の正規表現が無効です。",
  },
  "测试文件清理失败，请检查目录权限。": {
    en: "Could not remove the test file. Check directory permissions.",
    ja: "テストファイルを削除できません。ディレクトリの権限を確認してください。",
  },
  "{node} 找不到测试文件。请检查各节点是否挂载了同一目录。": {
    en: "{node} cannot find the test file. Check that all nodes mount the same directory.",
    ja: "{node} でテストファイルが見つかりません。各ノードで同じディレクトリがマウントされているか確認してください。",
  },
  "{node} 无法读取测试文件。请检查挂载和读取权限。": {
    en: "{node} cannot read the test file. Check the mount and read permissions.",
    ja: "{node} でテストファイルを読み取れません。マウントと読み取り権限を確認してください。",
  },
  "目录校验失败，请检查挂载和读写权限。": {
    en: "Directory check failed. Check the mount and permissions.",
    ja: "ディレクトリを確認できません。マウントと読み書き権限を確認してください。",
  },
  "按源端当前版本复查 {n} 个失败对象。": {
    en: "Check {n} failed objects against the current source versions.",
    ja: "転送元の最新の状態で失敗した {n} 件を再確認します。",
  },
  "已安排复查 {n} 个失败对象。": {
    en: "Queued {n} failed objects for a fresh check.",
    ja: "失敗した {n} 件を再確認するように設定しました。",
  },
  "还有失败对象，可再次重试。": {
    en: " Retry again for the remaining objects.",
    ja: "残りのオブジェクトはもう一度再試行してください。",
  },
  "{n} 个对象仍未同步。": {
    en: "{n} objects are still out of sync.",
    ja: "{n} 件のオブジェクトが未同期です。",
  },
  源连接地址: { en: "Source endpoint", ja: "転送元のエンドポイント" },
  目标连接地址: { en: "Destination endpoint", ja: "転送先のエンドポイント" },
  每小时: { en: "Hourly", ja: "1 時間ごと" },
  "明天 {time}": { en: "Tomorrow {time}", ja: "明日 {time}" },
  "URL 和目标 Key": {
    en: "URL and destination key",
    ja: "URL と転送先キー",
  },
  "URL 清单": {
    en: "URL list",
    ja: "URL リスト",
  },
  "URL 清单 → 对象存储": {
    en: "URL list → Object storage",
    ja: "URL リスト → オブジェクトストレージ",
  },
  "URL 清单需包含 1 至 128 行，最多 64 KiB。": {
    en: "Enter 1 to 128 URLs, up to 64 KiB in total.",
    ja: "URL リストは 1～128 行、合計 64 KiB 以内で入力してください。",
  },
  "URL 清单（{n} 项）": {
    en: "URL list ({n})",
    ja: "URL リスト（{n} 件）",
  },
  "{n} 个对象等待重试。": {
    en: "Objects awaiting retry: {n}.",
    ja: "{n} 件のオブジェクトが再試行待ちです。",
  },
  一次性迁移: {
    en: "Run once",
    ja: "1 回のみ",
  },
  上次收到事件: {
    en: "Last event",
    ja: "最終イベント",
  },
  上次核对: {
    en: "Last check",
    ja: "最終確認",
  },
  下次补漏: {
    en: "Next reconciliation",
    ja: "次回の全件照合",
  },
  不早于: {
    en: "On or after",
    ja: "以降",
  },
  事件接入: {
    en: "Connect events",
    ja: "イベント連携",
  },
  仅大小不同时覆盖: {
    en: "Overwrite if size differs",
    ja: "サイズが異なる場合のみ上書き",
  },
  修改时间: {
    en: "Modified",
    ja: "更新日時",
  },
  修改时间不早于: {
    en: "Modified on or after",
    ja: "更新日時の下限（含む）",
  },
  "修改时间的起止条件各限一条。": {
    en: "Use one start and one end time at most.",
    ja: "開始日時と終了日時は 1 つずつ指定できます。",
  },
  前缀: {
    en: "Prefix",
    ja: "プレフィックス",
  },
  包含: {
    en: "Include",
    ja: "含める",
  },
  "变更核对失败，稍后重试。": {
    en: "Change check failed. Retrying later.",
    ja: "変更の確認に失敗しました。後で再試行します。",
  },
  同步中: {
    en: "Syncing",
    ja: "同期中",
  },
  "地址将随任务保存。请勿填写凭据或签名链接。": {
    en: "URLs are saved with the task. Omit credentials and signed URLs.",
    ja: "URL はタスクに保存されます。認証情報や署名付き URL は入力しないでください。",
  },
  复制任务: {
    en: "Copy task",
    ja: "タスクを複製",
  },
  "大小相同就跳过，内容改动可能漏传。": {
    en: "Changes that keep the same size are skipped.",
    ja: "サイズが同じ場合、内容が変わっても同期されません。",
  },
  对象存储: {
    en: "Object storage",
    ja: "オブジェクトストレージ",
  },
  对象筛选: {
    en: "Object filters",
    ja: "オブジェクトフィルター",
  },
  "将源桶的新增、更新通知转发到此任务。源端删除不影响目标。": {
    en: "Forward create and update events from the source bucket. Source deletions leave the destination intact.",
    ja: "転送元バケットの作成・更新イベントを転送してください。転送元の削除は反映されません。",
  },
  "将覆盖目标同名对象或文件。": {
    en: "Existing objects or files with the same name will be replaced.",
    ja: "転送先にある同名のオブジェクトやファイルを上書きします。",
  },
  "尚未收到事件。未接入时仅定期补漏。": {
    en: "No events received yet. Until connected, only scheduled checks run.",
    ja: "イベント未受信です。連携するまでは定期照合のみ実行します。",
  },
  待同步: {
    en: "Sync pending",
    ja: "同期待ち",
  },
  待处理: {
    en: "Pending",
    ja: "未処理",
  },
  "待处理 {n}": {
    en: "Pending {n}",
    ja: "未処理 {n} 件",
  },
  执行方式: {
    en: "Run mode",
    ja: "実行方法",
  },
  持续同步: {
    en: "Continuous sync",
    ja: "継続同期",
  },
  排除: {
    en: "Exclude",
    ja: "除外",
  },
  排除优先: {
    en: "Exclusions take priority",
    ja: "除外を優先",
  },
  "无法读取任务配置。": {
    en: "Could not load task settings.",
    ja: "タスク設定を読み込めません。",
  },
  早于: {
    en: "Before",
    ja: "より前",
  },
  "最多可设置 100 条对象规则。": {
    en: "Use up to 100 object rules.",
    ja: "オブジェクトのルールは 100 件まで設定できます。",
  },
  本地目录: {
    en: "Local path",
    ja: "ローカル",
  },
  "条件 {n} · 匹配内容": {
    en: "Filter {n} · Pattern",
    ja: "条件 {n} · パターン",
  },
  "条件 {n} · 匹配方式": {
    en: "Filter {n} · Match type",
    ja: "条件 {n} · 一致条件",
  },
  "条件 {n} · 范围": {
    en: "Filter {n} · Scope",
    ja: "条件 {n} · 対象",
  },
  正则表达式: {
    en: "Regular expression",
    ja: "正規表現",
  },
  "每 {n} 分钟": {
    en: "Every {n} minutes",
    ja: "{n} 分ごと",
  },
  "每 {n} 小时": {
    en: "Every {n} hours",
    ja: "{n} 時間ごと",
  },
  "每行一个公开 HTTP(S) 地址和目标 Key，用制表符分隔。最多 128 行、64 KiB。仅支持默认端口，源站须支持 HEAD 和 GET。":
    {
      en: "Enter one public HTTP(S) URL and destination key per line, separated by a tab. Limit 128 lines and 64 KiB. The server must support HEAD and GET on the default port.",
      ja: "各行に公開 HTTP(S) URL と転送先キーをタブ区切りで入力します。上限は 128 行、64 KiB です。標準ポートで HEAD と GET に対応したサーバーが必要です。",
    },
  添加条件: {
    en: "Add filter",
    ja: "条件を追加",
  },
  清单格式: {
    en: "List format",
    ja: "リストの形式",
  },
  清单详情: {
    en: "List details",
    ja: "リストの詳細",
  },
  "源端删除不影响目标。未接入事件时仅定期补漏。": {
    en: "Source deletions are ignored. Without events, only scheduled checks run.",
    ja: "転送元の削除は反映されません。イベント未連携時は定期照合のみ実行します。",
  },
  "相对源前缀匹配。包含条件满足任一条即可，命中排除条件则跳过。修改时间须同时满足。":
    {
      en: "Match paths relative to the source prefix. Match any include rule, no exclude rules and all time bounds.",
      ja: "転送元プレフィックスからの相対パスを照合します。いずれかの包含条件とすべての日時条件を満たし、除外条件に該当しないものが対象です。",
    },
  "移除条件 {n}": {
    en: "Remove filter {n}",
    ja: "条件 {n} を削除",
  },
  "第 {n} 条规则须为 1 至 1024 字节，不能包含空字符。": {
    en: "Rule {n} must contain 1 to 1024 bytes without NUL.",
    ja: "ルール {n} は NUL を含まない 1～1024 バイトで入力してください。",
  },
  "第 {n} 行的目标 Key 重复。": {
    en: "Duplicate destination key on line {n}.",
    ja: "{n} 行目の転送先キーが重複しています。",
  },
  "第 {n} 行需要公开 HTTP(S) 地址和目标 Key。": {
    en: "Line {n} needs a public HTTP(S) URL and a destination key.",
    ja: "{n} 行目に公開 HTTP(S) URL と転送先キーを入力してください。",
  },
  "第 {n} 项需要 URL 清单和目标桶。": {
    en: "Item {n} requires a URL list and destination bucket.",
    ja: "{n} 件目に URL リストと転送先バケットが必要です。",
  },
  立即补漏: { en: "Reconcile now", ja: "今すぐ再照合" },
  "立即补漏？": { en: "Reconcile now?", ja: "今すぐ再照合しますか？" },
  "按任务的筛选和覆盖规则同步。事件仍会接收。": {
    en: "Sync uses this task’s filters and overwrite policy. Events will still be received.",
    ja: "タスクのフィルターと上書き設定に従って同期します。イベント受信は継続します。",
  },
  "扫描源端和核对目标可能产生请求费用。": {
    en: "Scanning the source and checking the destination may incur request charges.",
    ja: "転送元の走査と転送先の確認でリクエスト料金が発生する場合があります。",
  },
  开始补漏: { en: "Start reconciliation", ja: "再照合を開始" },
  "已安排补漏。": {
    en: "Reconciliation scheduled.",
    ja: "再照合を受け付けました。",
  },
  已安排补漏: { en: "Scheduled", ja: "再照合待ち" },
  "补漏已在进行。": {
    en: "Reconciliation is already in progress.",
    ja: "再照合はすでに進行中です。",
  },
  等待变更: {
    en: "Waiting for changes",
    ja: "変更待ち",
  },
  补漏中: {
    en: "Reconciling",
    ja: "全件照合中",
  },
  补漏扫描: {
    en: "Reconciliation",
    ja: "全件照合",
  },
  覆盖规则: {
    en: "Overwrite rules",
    ja: "上書き条件",
  },
  "请填写第 {n} 条筛选条件。": {
    en: "Complete filter {n}.",
    ja: "条件 {n} を入力してください。",
  },
  通配符: {
    en: "Wildcard",
    ja: "ワイルドカード",
  },
  错误详情: {
    en: "Error details",
    ja: "エラーの詳細",
  },
  首次迁移: {
    en: "Initial transfer",
    ja: "初回転送",
  },
  "重试运行中任务的失败项？": {
    en: "Retry failed objects of the running task?",
    ja: "実行中タスクの失敗項目を再試行しますか？",
  },
  "仅重新传输任务 #{id} 中已结束子任务的失败对象（当前共 {count} 个失败对象）。正在进行的传输不会中断，已成功或已跳过的对象不会重复传输。":
    {
      en: "Only the failed objects of finished child tasks of task #{id} are transferred again ({count} failed objects now). Transfers in progress are not interrupted, and succeeded or skipped objects are not transferred again.",
      ja: "タスク #{id} の終了したサブタスクの失敗オブジェクトのみを再転送します（現在 {count} 件）。進行中の転送は中断されず、成功またはスキップしたオブジェクトは再転送されません。",
    },
  "仍在运行的子任务中的失败对象，需等该子任务结束后再重试。": {
    en: "Failed objects of child tasks that are still running can be retried after those child tasks finish.",
    ja: "実行中のサブタスクの失敗オブジェクトは、そのサブタスクの終了後に再試行できます。",
  },
  "已开始重试任务 #{id} 的 {objects} 个失败对象（{children} 个子任务），正在进行的传输不受影响。":
    {
      en: "Retrying {objects} failed objects ({children} child tasks) of task #{id}; transfers in progress continue.",
      ja: "タスク #{id} の失敗オブジェクト {objects} 件（サブタスク {children} 件）の再試行を開始しました。進行中の転送は継続します。",
    },
  "部分失败项未能重试：{value1}": {
    en: "Some failed objects could not be retried: {value1}",
    ja: "一部の失敗項目は再試行できませんでした：{value1}",
  },
  "没有可立即重试的失败对象。": {
    en: "No failed objects can be retried right now.",
    ja: "今すぐ再試行できる失敗オブジェクトはありません。",
  },
  "其他子任务可能还有未重试的失败对象，可再次重试。": {
    en: " Other child tasks may still have failed objects that were not retried; you can retry again.",
    ja: "ほかのサブタスクにも再試行していない失敗オブジェクトが残っている可能性があります。もう一度再試行できます。",
  },
  "重试中…": { en: "Retrying…", ja: "再試行中…" },
  确认重试: { en: "Confirm retry", ja: "再試行を確定" },
  "正在提交停止请求…": {
    en: "Sending stop request…",
    ja: "停止リクエストを送信中…",
  },
  "搜索或输入任务 ID": {
    en: "Search or enter a task ID",
    ja: "タスク ID を検索・入力",
  },
  清理已处理记录: { en: "Clear resolved records", ja: "解決済みの記録を削除" },
  "清理已处理记录？": {
    en: "Clear resolved records?",
    ja: "解決済みの記録を削除しますか？",
  },
  确认清理: { en: "Clear records", ja: "記録を削除" },
  "清理当前筛选范围内 {count} 条已恢复或已跳过的记录。任务和未解决的失败记录会保留。":
    {
      en: "Clear {count} recovered or skipped records matching the current filters. Tasks and unresolved failures will remain.",
      ja: "現在のフィルターに一致する復旧済み・スキップ済みの記録 {count} 件を削除します。タスクと未解決の失敗記録は残ります。",
    },
  "已清理 {count} 条已处理记录。": {
    en: "Cleared {count} resolved records.",
    ja: "解決済みの記録を {count} 件削除しました。",
  },
  文件进度: { en: "File progress", ja: "ファイルの進捗" },
  刷新文件进度: { en: "Refresh file progress", ja: "ファイルの進捗を更新" },
  更新执行节点后可查看文件进度: {
    en: "Update the execution node to view file progress",
    ja: "実行ノードを更新すると、ファイルの進捗を表示できます",
  },
  进度暂未更新: {
    en: "Progress has not updated",
    ja: "進捗が更新されていません",
  },
  正在获取文件进度: {
    en: "Loading file progress",
    ja: "ファイルの進捗を取得中",
  },
  确认中: { en: "Finalizing", ja: "確定中" },
  传输中: { en: "Transferring", ja: "転送中" },
  源端已读完: { en: "Source read", ja: "転送元の読み取り完了" },
  等待重试: { en: "Waiting to retry", ja: "再試行待ち" },
  等待写入请求限速: {
    en: "Waiting for the request limit",
    ja: "リクエスト制限の待機中",
  },
  等待上传缓冲: {
    en: "Waiting for the upload buffer",
    ja: "アップロードバッファーの待機中",
  },
  "已从源端读取 {bytes}": {
    en: "{bytes} read from the source",
    ja: "転送元から {bytes} を読み取り済み",
  },
  "目标端已接收全部数据，正在完成分片上传或将文件同步到磁盘并发布。": {
    en: "The destination has received all data. The multipart upload is finishing or the file is being synced to disk and published.",
    ja: "転送先でデータをすべて受信しました。マルチパートアップロードの完了処理、またはファイルのディスクへの同期と公開を行っています。",
  },
  "进度按源端读取量计算，目标端可能尚未写完。": {
    en: "Progress counts bytes read from the source. The destination may still be writing.",
    ja: "進捗は転送元の読み取り量に基づきます。転送先への書き込みはまだ完了していない場合があります。",
  },
  进度说明: {
    en: "How progress is measured",
    ja: "進捗の計算方法",
  },
  "已发送但目标端尚未确认的数据也计入进度。请求失败后会扣除本次发送量。": {
    en: "Progress includes data sent but not yet confirmed by the destination. If a request fails, its bytes are deducted.",
    ja: "送信済みで転送先がまだ確認していないデータも進捗に含まれます。リクエストが失敗すると、その送信分を差し引きます。",
  },
  "数据已全部被目标端接收，正在完成分片上传，或把文件同步到磁盘并发布": {
    en: "The destination has received all data; the multipart upload is being completed, or the file is being synced and published",
    ja: "転送先がすべてのデータを受信しました。マルチパートアップロードを完了しているか、ファイルをディスクに同期して公開しています",
  },
  "该执行节点版本较旧，进度按读取源端计算，写入目标端可能仍在进行": {
    en: "This Agent is an older version; progress counts source reads, and writing to the destination may still be in progress",
    ja: "この実行ノードは旧バージョンのため、進捗は転送元の読み取り量で計算されており、転送先への書き込みは継続中の可能性があります",
  },
  "已传输为目标端已确认的字节，加上各请求本次尝试已交给网络的字节；请求失败时，该次尝试的字节会撤回。":
    {
      en: "Transferred bytes are those the destination has confirmed, plus the bytes the current attempt of each request has handed to the network; a failed attempt's bytes are withdrawn.",
      ja: "転送済みのバイト数は、転送先が確認したバイト数に、各リクエストの現在の試行がネットワークに渡したバイト数を加えた値です。失敗した試行のバイト数は差し引かれます。",
    },
  "发往目标端的速率（最近几秒的平均值），包含请求失败后重新发送的字节。": {
    en: "Rate of data sent to the destination, averaged over the last few seconds, including bytes sent again after a failed request.",
    ja: "転送先へ送信している速度（直近数秒の平均）です。失敗したリクエストの再送分を含みます。",
  },
  "执行节点版本较旧，速度和进度按读取源端计算": {
    en: "The Agents are older versions; speed and progress count source reads",
    ja: "実行ノードが旧バージョンのため、速度と進捗は転送元の読み取り量で計算されています",
  },
  "部分执行节点版本较旧，这些节点的速度和进度按读取源端计算": {
    en: "Some Agents are older versions; their speed and progress count source reads",
    ja: "一部の実行ノードは旧バージョンのため、それらのノードの速度と進捗は転送元の読み取り量で計算されています",
  },
  "执行节点版本较旧，速度按读取源端计算，进度只计已完成的对象": {
    en: "The Agents are older versions; speed counts source reads, and progress counts completed objects only",
    ja: "実行ノードが旧バージョンのため、速度は転送元の読み取り量で計算され、進捗は完了したオブジェクトのみを数えています",
  },
  "部分执行节点版本较旧，这些节点的速度按读取源端计算；进度只计已完成的对象": {
    en: "Some Agents are older versions; their speed counts source reads, and progress counts completed objects only",
    ja: "一部の実行ノードは旧バージョンのため、それらのノードの速度は転送元の読み取り量で計算されています。進捗は完了したオブジェクトのみを数えています",
  },
  "文件进度：{key}": {
    en: "File progress: {key}",
    ja: "ファイルの進捗：{key}",
  },
  "无法完整读取任务列表，请刷新后重试。": {
    en: "Could not load the complete task list. Refresh and try again.",
    ja: "タスク一覧をすべて読み込めませんでした。更新して再試行してください。",
  },
  批量重试失败任务: { en: "Retry failed tasks", ja: "失敗タスクの一括再試行" },
  "所有失败和部分失败的任务，不受异常记录筛选条件影响。": {
    en: "All failed and partially failed tasks, regardless of the exception filters.",
    ja: "例外一覧のフィルターに関係なく、失敗・一部失敗の全タスクが対象です。",
  },
  "重试失败和未完成的对象，保留已完成的传输进度。": {
    en: "Retry failed and unfinished objects, keeping completed progress.",
    ja: "転送済みの進捗を保持し、失敗または未完了のオブジェクトを再試行します。",
  },
  "正在读取全部任务…": {
    en: "Loading all tasks…",
    ja: "すべてのタスクを読み込み中…",
  },
  "已处理 {processed} / {total}": {
    en: "Processed {processed} / {total}",
    ja: "処理済み {processed} / {total}",
  },
  "没有需要重试的失败任务。": {
    en: "No failed tasks need retrying.",
    ja: "再試行が必要な失敗タスクはありません。",
  },
  失败任务: { en: "Failed tasks", ja: "失敗タスク" },
  选择全部失败任务: {
    en: "Select all failed tasks",
    ja: "すべての失敗タスクを選択",
  },
  "选择任务 #{id}": { en: "Select task #{id}", ja: "タスク #{id} を選択" },
  结果待确认: { en: "Result unconfirmed", ja: "結果未確認" },
  已提交: { en: "Submitted", ja: "送信済み" },
  失败任务分页: { en: "Failed task pages", ja: "失敗タスクのページ切り替え" },
  "重试全部（{count}）": {
    en: "Retry all ({count})",
    ja: "すべて再試行（{count}）",
  },
  "重试所选（{count}）": {
    en: "Retry selected ({count})",
    ja: "選択項目を再試行（{count}）",
  },
  "任务 ID 必须是正整数。": {
    en: "Task ID must be a positive integer.",
    ja: "タスク ID は正の整数を指定してください。",
  },
  正在读取任务: { en: "Loading tasks", ja: "タスクを読み込み中" },
  批量重试: { en: "Batch retry", ja: "一括再試行" },
  恢复任务: { en: "Recover tasks", ja: "タスクを再開" },
  恢复: { en: "Recover", ja: "再開" },
  "重试 {count} 个任务的失败项？": {
    en: "Retry failed items in {count} tasks?",
    ja: "{count} 件のタスクの失敗項目を再試行しますか？",
  },
  "重试失败或未完成的对象，已完成的对象不重复传输。": {
    en: "Retry failed or unfinished objects. Completed objects are not transferred again.",
    ja: "失敗または未完了のオブジェクトを再試行します。完了済みのオブジェクトは再転送しません。",
  },
  "失败任务重试失败或未完成的对象；已停止任务继续扫描和传输。已完成的对象不重复传输。":
    {
      en: "Retry failed or unfinished objects in failed tasks, and resume scanning and transfer in stopped tasks. Completed objects are not transferred again.",
      ja: "失敗したタスクは失敗または未完了のオブジェクトを再試行し、停止中のタスクはスキャンと転送を再開します。完了済みのオブジェクトは再転送しません。",
    },
  "任务 #{taskId} 的继续传输请求已受理。": {
    en: "Resume accepted for task #{taskId}.",
    ja: "タスク #{taskId} の転送再開を受け付けました。",
  },
  "继续传输已受理 {value1}，忽略 {value2}，失败 {value3}{value4}": {
    en: "Resume: {value1} accepted, {value2} ignored, {value3} failed{value4}",
    ja: "転送再開：受理 {value1}件、無視 {value2}件、失敗 {value3}件{value4}",
  },
  任务操作: { en: "Task actions", ja: "タスク操作" },
  所属任务: { en: "Task", ja: "対象タスク" },
  "任务 #{id}": { en: "Task #{id}", ja: "タスク #{id}" },
  重试失败项: { en: "Retry failed items", ja: "失敗した項目を再試行" },
  "查看异常及重试结果，导出记录。": {
    en: "Review exceptions and retry results, and export records.",
    ja: "例外と再試行の結果を確認し、記録をエクスポートします。",
  },
  重试节点: { en: "Retry node", ja: "再試行ノード" },
  重试未完成: { en: "Retry incomplete", ja: "再試行未完了" },
  重试结果: { en: "Retry result", ja: "再試行の結果" },
  重试结果时间: { en: "Retry result time", ja: "再試行の結果日時" },
  重试错误: { en: "Retry error", ja: "再試行のエラー" },
  重试原因: { en: "Retry reason", ja: "再試行の理由" },
  "源对象在扫描后已变化，重试会读取其当前版本": {
    en: "The source object changed after the scan; a retry copies its current version",
    ja: "スキャン後にソースオブジェクトが変更されました。再試行すると現在のバージョンをコピーします",
  },
  "该任务从 v4.0.x 转换而来，其失败对象不在异常记录中列出。请导出该任务的任务报告，在 file-results.csv 和 exception-details.csv 中查看。":
    {
      en: "This task was converted from v4.0.x; its failed objects are not listed in the exception records. Export its task report and see file-results.csv and exception-details.csv.",
      ja: "このタスクは v4.0.x から変換されたため、失敗したオブジェクトは例外記録に表示されません。タスクレポートをエクスポートし、file-results.csv と exception-details.csv で確認してください。",
    },
  "当前版本不会改用备用传输方式，因此不产生降级记录；从 v4.0.x 转换的任务的降级记录不在此列出。":
    {
      en: "This version does not switch to a fallback transfer method, so it records no fallback objects; fallback records of tasks converted from v4.0.x are not listed here.",
      ja: "このバージョンは代替の転送方式に切り替えないため、フォールバック記録は作成されません。v4.0.x から変換したタスクのフォールバック記録はここに表示されません。",
    },
  "源对象已在源端删除，已跳过": {
    en: "The source object was deleted at the source and was skipped",
    ja: "ソースオブジェクトはソース側で削除されたため、スキップしました",
  },
  "源端找不到旧版（v4.0.x）任务记录的该对象，重试时会重新检查源端": {
    en: "The source does not have this object recorded by the v4.0.x task; a retry checks the source again",
    ja: "v4.0.x のタスクが記録したこのオブジェクトが転送元に見つかりません。再試行すると転送元を再確認します",
  },
  "{node} 最后连接于 {time}": {
    en: "{node} last connected at {time}",
    ja: "{node} の最終接続: {time}",
  },
  "{node} 自 Master 启动（{time}）以来未连接": {
    en: "{node} has not connected since the Master started at {time}",
    ja: "{node} は Master の起動（{time}）以降接続していません",
  },
  "{node} 的最后连接时间未知": {
    en: "The last connection of {node} is unknown",
    ja: "{node} の最終接続日時は不明です",
  },
  "另有 {count} 个：{message}": {
    en: "{count} more: {message}",
    ja: "ほかに {count} 件: {message}",
  },
  "{count} 条：{message}": {
    en: "{count} records: {message}",
    ja: "{count} 件: {message}",
  },
  "可在“异常记录”中查看失败对象并重试。": {
    en: "Open Exceptions to see the failed objects and retry them.",
    ja: "「エラー記録」で失敗したオブジェクトを確認して再試行できます。",
  },
  未重试: { en: "Not retried", ja: "未再試行" },
  重试中: { en: "Retrying", ja: "再試行中" },
  已恢复: { en: "Recovered", ja: "復旧済み" },
  再次失败: { en: "Failed again", ja: "再失敗" },
  "重试 {count} 次": { en: "{count} retries", ja: "再試行 {count} 回" },
  任务已完成: { en: "Task completed", ja: "タスク完了" },
  "未响应节点：{value1}": {
    en: "Unresponsive nodes: {value1}",
    ja: "応答していないノード：{value1}",
  },
  "无法确认任务 #{id} 的当前状态，请刷新后重试。": {
    en: "Cannot confirm the current state of task #{id}. Refresh before trying again.",
    ja: "タスク #{id} の現在の状態を確認できません。更新後に再試行してください。",
  },
  "已选 {count} 项": { en: "{count} selected", ja: "{count} 件選択中" },
  "等 {count} 个任务": {
    en: " and others ({count} tasks)",
    ja: " ほか、計 {count} 件",
  },
  批量操作进度: { en: "Batch operation progress", ja: "一括操作の進捗" },
  "已处理 {done} / {total}": {
    en: "Processed {done} / {total}",
    ja: "処理済み {done} / {total}",
  },
  "已受理 {accepted}，忽略 {ignored}，失败 {failed}": {
    en: "Accepted {accepted}, ignored {ignored}, failed {failed}",
    ja: "受付済み {accepted}、対象外 {ignored}、失敗 {failed}",
  },
  "待确认 {uncertain}，未提交 {unsubmitted}": {
    en: "Unconfirmed {uncertain}, not submitted {unsubmitted}",
    ja: "結果未確認 {uncertain}、未送信 {unsubmitted}",
  },
  "部分结果待确认，请刷新任务状态。": {
    en: "Some results are unconfirmed. Refresh task status before trying again.",
    ja: "一部の結果は未確認です。タスクの状態を更新してください。",
  },
  "所选任务正在处理，请勿重复提交。": {
    en: "The selected tasks are being processed. Do not submit them again.",
    ja: "選択したタスクは処理中です。再送信しないでください。",
  },
  分页: { en: "Pagination", ja: "ページ切り替え" },
  任务分页: { en: "Task pagination", ja: "タスクのページ切り替え" },
  "第 {page} 页": { en: "Page {page}", ja: "{page} ページ" },
  跳至页码: { en: "Go to page", ja: "移動先ページ" },
  跳转: { en: "Go", ja: "移動" },
  "检查状态…": { en: "Checking status…", ja: "状態を確認中…" },
  状态暂不可用: { en: "Status unavailable", ja: "状態を取得できません" },
  "处理中…": {
    en: "Processing…",
    ja: "処理中…",
  },
  暂无可重试的对象: {
    en: "Nothing to retry yet",
    ja: "再試行できるオブジェクトはまだありません",
  },
  等待任务停止: {
    en: "Waiting for the task to stop",
    ja: "タスクの停止を待っています",
  },
  "任务状态已更新，请查看任务详情。": {
    en: "The task status has changed. Open the task for details.",
    ja: "タスクの状態が変わりました。詳細を確認してください。",
  },
  "任务 #{taskId} 的重试已受理。": {
    en: "Retry accepted for task #{taskId}.",
    ja: "タスク #{taskId} の再試行を受け付けました。",
  },
  "请求超时，请刷新后查看最新状态。": {
    en: "The request timed out. Refresh to check the latest status.",
    ja: "リクエストがタイムアウトしました。更新して最新の状態を確認してください。",
  },
  "传输已中断，等待恢复。": {
    en: "Transfer interrupted; waiting to resume.",
    ja: "転送が中断されました。再開を待っています。",
  },
  立即恢复: {
    en: "Resume now",
    ja: "今すぐ再開",
  },
  "正在检查恢复条件…": {
    en: "Checking recovery conditions…",
    ja: "再開条件を確認中…",
  },
  "节点并发已满，有空位后会自动恢复。": {
    en: "The node is at its concurrency limit. Recovery will start when a slot is available.",
    ja: "ノードの同時実行数が上限に達しています。空きができると自動的に再開します。",
  },
  "子任务已恢复。": {
    en: "Subtask resumed.",
    ja: "子タスクを再開しました。",
  },
  "子任务已在执行。": {
    en: "The subtask is already running.",
    ja: "子タスクはすでに実行中です。",
  },
  "尚未确认恢复结果，请刷新子任务状态。": {
    en: "Recovery has not been confirmed. Refresh the subtask status.",
    ja: "再開結果を確認できませんでした。子タスクの状態を更新してください。",
  },
  均衡分发: {
    en: "Balanced",
    ja: "均等配分",
  },
  单节点执行: {
    en: "Single node",
    ja: "単一ノード実行",
  },
  亲和分发: {
    en: "Affinity",
    ja: "アフィニティ配分",
  },
  "对象存储 → 对象存储": {
    en: "Object storage → Object storage",
    ja: "バケット → バケット",
  },
  跨存储桶或云平台迁移: {
    en: "Transfer between buckets or cloud providers",
    ja: "バケット間またはクラウド間の転送",
  },
  "对象存储 → 本地": {
    en: "Object storage → Local",
    ja: "オブジェクトストレージ → ローカル",
  },
  下载至执行节点或共享存储: {
    en: "Download to an agent or shared storage",
    ja: "実行ノードまたは共有ストレージにダウンロード",
  },
  "本地 → 对象存储": {
    en: "Local → Object storage",
    ja: "ローカル → オブジェクトストレージ",
  },
  上传本地文件或目录: {
    en: "Upload local files or directories",
    ja: "ローカルファイルまたはディレクトリをアップロード",
  },
  "{value1}源和目标不能是同一存储桶，请选择其他目标存储桶。": {
    en: "{value1}Source and destination must be different buckets.",
    ja: "{value1}転送元と転送先には別のバケットを指定してください。",
  },
  源: {
    en: "Source",
    ja: "転送元",
  },
  目标: {
    en: "Destination",
    ja: "転送先",
  },
  "{value1}存储连接": {
    en: "{value1} connection",
    ja: "{value1}接続",
  },
  "{value1}存储桶": {
    en: "{value1} bucket",
    ja: "{value1}バケット",
  },
  输入存储桶名称: {
    en: "Enter a bucket name",
    ja: "バケット名を入力",
  },
  正在获取存储桶列表: {
    en: "Fetching buckets",
    ja: "バケット一覧を取得中",
  },
  获取存储桶列表: {
    en: "Fetch buckets",
    ja: "バケット一覧を取得",
  },
  个可选: {
    en: "available",
    ja: "件選択可能",
  },
  "无法获取存储桶列表：": {
    en: "Unable to fetch buckets: ",
    ja: "バケット一覧を取得できません：",
  },
  "。如有对应存储桶的访问权限，可直接填写名称。": {
    en: ". You can enter the bucket name directly if you have access.",
    ja: "。アクセス権限がある場合は、バケット名を直接入力できます。",
  },
  "结束时间必须晚于开始时间。": {
    en: "End time must be later than start time.",
    ja: "終了時刻は開始時刻より後にしてください。",
  },
  "请选择源存储连接并填写源存储桶。": {
    en: "Select a source connection and enter a source bucket.",
    ja: "転送元の接続を選択し、バケット名を入力してください。",
  },
  "请选择目标存储连接并填写目标存储桶。": {
    en: "Select a destination connection and enter a destination bucket.",
    ja: "転送先の接続を選択し、バケット名を入力してください。",
  },
  "请填写源对象前缀或对象 Key。": {
    en: "Enter a source prefix or object key.",
    ja: "転送元のプレフィックスまたはオブジェクトキーを入力してください。",
  },
  "请至少选择一个执行节点。": {
    en: "Select at least one agent.",
    ja: "実行ノードを1つ以上選択してください。",
  },
  "所选执行节点不可用，请刷新节点列表或重新选择。": {
    en: "A selected agent is unavailable. Refresh the list or select another agent.",
    ja: "選択した実行ノードは利用できません。一覧を更新するか、別のノードを選択してください。",
  },
  "请填写每个执行节点及其本地绝对路径。": {
    en: "Specify each agent and its absolute local path.",
    ja: "各実行ノードとローカルの絶対パスを指定してください。",
  },
  "请输入执行节点上的绝对路径。": {
    en: "Enter an absolute path on the agent.",
    ja: "実行ノード上の絶対パスを入力してください。",
  },
  "同一个执行节点只能绑定一次。": {
    en: "Each agent can only be bound once.",
    ja: "同じ実行ノードは1回のみ指定できます。",
  },
  "请填写目标对象 Key 或目标前缀。": {
    en: "Enter a destination object key or prefix.",
    ja: "転送先のオブジェクトキーまたはプレフィックスを入力してください。",
  },
  "请填写任务数据或读取数据文件。": {
    en: "Enter task data or load a data file.",
    ja: "タスクデータを入力するか、ファイルを読み込んでください。",
  },
  "第 {value1} 行格式错误，请使用“源连接/源桶,目标连接/目标桶”。": {
    en: "Invalid row {value1}. Use source-connection/source-bucket,destination-connection/destination-bucket.",
    ja: "{value1}行目の形式が不正です。「転送元接続/転送元バケット,転送先接続/転送先バケット」の形式で入力してください。",
  },
  "第 {value1} 行的覆盖选项必须是 true 或 false。": {
    en: "The overwrite option in row {value1} must be true or false.",
    ja: "{value1}行目の上書き設定は true または false にしてください。",
  },
  "第 {value1} 行的分发模式必须是 affinity 或 balanced。": {
    en: "The distribution mode in row {value1} must be affinity or balanced.",
    ja: "{value1}行目の配分方式は affinity または balanced にしてください。",
  },
  "第 {value1} 行超过 5 列，其他配置请使用 JSON 格式。": {
    en: "Row {value1} has more than 5 columns. Use JSON for additional options.",
    ja: "{value1}行目は5列を超えています。追加の設定には JSON を使用してください。",
  },
  "JSON 格式无效，请检查括号、双引号和逗号。": {
    en: "Invalid JSON. Check brackets, double quotes, and commas.",
    ja: "JSON が不正です。括弧、二重引用符、カンマを確認してください。",
  },
  "任务数据必须是非空数组。": {
    en: "Task data must be a non-empty array.",
    ja: "タスクデータは空でない配列にしてください。",
  },
  "第 {value1} 项必须是任务对象。": {
    en: "Item {value1} must be a task object.",
    ja: "{value1}番目の項目はタスクオブジェクトにしてください。",
  },
  "第 {value1} 项：{value2}": {
    en: "Item {value1}: {value2}",
    ja: "{value1}番目の項目：{value2}",
  },
  "第 {value1} 项的 direction 必须为 OSS_TO_LOCAL 或 LOCAL_TO_OSS，并提供 sourceEndpoint 和 destinationEndpoint。":
    {
      en: "Item {value1}: direction must be OSS_TO_LOCAL or LOCAL_TO_OSS, with sourceEndpoint and destinationEndpoint.",
      ja: "{value1}番目の項目：direction は OSS_TO_LOCAL または LOCAL_TO_OSS とし、sourceEndpoint と destinationEndpoint を指定してください。",
    },
  "第 {value1} 项必须填写 sourceBucket 和 destBucket。": {
    en: "Item {value1} requires sourceBucket and destBucket.",
    ja: "{value1}番目の項目には sourceBucket と destBucket が必要です。",
  },
  "第 {value1} 项涉及本地路径，请选择“本地迁移请求”。": {
    en: "Item {value1} contains a local path. Select “Local transfer requests”.",
    ja: "{value1}番目の項目にローカルパスが含まれています。「ローカル転送リクエスト」を選択してください。",
  },
  "第 {value1} 项：": {
    en: "Item {value1}: ",
    ja: "{value1}番目の項目：",
  },
  "单文件上传请只保留一个执行节点。": {
    en: "Use a single agent for single-file uploads.",
    ja: "単一ファイルのアップロードには実行ノードを1つだけ指定してください。",
  },
  "源路径是目录。请选择“保留源文件名 / 相对路径”或“添加目标前缀”；指定对象 Key 仅适用于单文件。":
    {
      en: "The source is a directory. Select “Keep filename / relative path” or “Add destination prefix”. An exact key is only supported for a single file.",
      ja: "転送元はディレクトリです。「ファイル名 / 相対パスを維持」または「転送先プレフィックスを追加」を選択してください。キーの直接指定は単一ファイルのみ対応しています。",
    },
  任务配置无效: {
    en: "Invalid task configuration",
    ja: "タスク設定が不正です",
  },
  所有节点预检通过: {
    en: "All agents passed preflight",
    ja: "すべてのノードが事前チェックに合格しました",
  },
  "预检未通过：{reason}": {
    en: "Preflight failed: {reason}",
    ja: "事前チェックに失敗しました：{reason}",
  },
  "预检完成，存在未通过的节点。": {
    en: "Preflight finished. Some agents failed the check.",
    ja: "事前チェックが完了しました。一部のノードで失敗しました。",
  },
  "节点预检未通过，请检查节点和源路径。": {
    en: "Preflight failed. Check the agents and source paths.",
    ja: "事前チェックに失敗しました。実行ノードと転送元パスを確認してください。",
  },
  "指定目标对象 Key 时，各节点的源路径必须是可访问的单个文件。目录迁移请选择“添加目标前缀”或“保留源文件名 / 相对路径”。":
    {
      en: "An exact destination key requires an accessible single source file on each agent. For directories, select “Add destination prefix” or “Keep filename / relative path”.",
      ja: "転送先キーを直接指定する場合、各ノードの転送元はアクセス可能な単一ファイルである必要があります。ディレクトリの場合は「転送先プレフィックスを追加」または「ファイル名 / 相対パスを維持」を選択してください。",
    },
  "任务 #{value1} · {value2} · {value3} 个执行节点": {
    en: "Task #{value1} · {value2} · {value3} agents",
    ja: "タスク #{value1} · {value2} · 実行ノード {value3}台",
  },
  "部分任务可能已受理。重试前请核对任务列表，避免重复提交。": {
    en: "Some tasks may have been accepted. Check the task list before retrying to avoid duplicates.",
    ja: "一部のタスクは受理済みの可能性があります。重複を避けるため、再試行前にタスク一覧を確認してください。",
  },
  "已受理 {value1} 个": {
    en: "{value1} accepted",
    ja: "{value1}件受理",
  },
  服务端未确认受理数量: {
    en: "the server did not confirm the accepted count",
    ja: "受理件数をサーバーが確認できませんでした",
  },
  "任务 ID：{value1}。": {
    en: "Task IDs: {value1}. ",
    ja: "タスク ID：{value1}。",
  },
  提交结果待核对: {
    en: "Check submission results",
    ja: "送信結果を確認してください",
  },
  迁移任务已提交: {
    en: "Transfer tasks submitted",
    ja: "転送タスクを送信しました",
  },
  "部分任务未确认，请核对提交结果": {
    en: "Some tasks are unconfirmed. Check the submission results.",
    ja: "一部のタスクが未確認です。送信結果を確認してください。",
  },
  预检未完成: {
    en: "Preflight did not finish",
    ja: "事前チェックが完了しませんでした",
  },
  预检未通过: {
    en: "Preflight failed",
    ja: "事前チェックに失敗しました",
  },
  任务提交失败: {
    en: "Task submission failed",
    ja: "タスクの送信に失敗しました",
  },
  "服务端可能已受理部分任务。重试前请核对任务列表，避免重复提交。": {
    en: "The server may have accepted some tasks. Check the task list before retrying to avoid duplicates.",
    ja: "サーバーが一部のタスクを受理した可能性があります。重複を避けるため、再試行前にタスク一覧を確認してください。",
  },
  重试: {
    en: "Retry",
    ja: "再試行",
  },
  "无法获取节点信息：": {
    en: "Unable to load agents: ",
    ja: "実行ノードを取得できません：",
  },
  执行节点: {
    en: "Agents",
    ja: "実行ノード",
  },
  "移除执行节点 {value1}": {
    en: "Remove agent {value1}",
    ja: "実行ノード {value1} を削除",
  },
  可用: {
    en: "Available",
    ja: "利用可能",
  },
  不可用: {
    en: "Unavailable",
    ja: "利用不可",
  },
  "执行节点 IP": {
    en: "Agent IP",
    ja: "実行ノード IP",
  },
  "选择或输入执行节点 IP": {
    en: "Select or enter an agent IP",
    ja: "実行ノード IP を選択または入力",
  },
  源文件或目录绝对路径: {
    en: "Absolute source file or directory path",
    ja: "転送元ファイルまたはディレクトリの絶対パス",
  },
  目标目录绝对路径: {
    en: "Absolute destination directory path",
    ja: "転送先ディレクトリの絶対パス",
  },
  "节点不可达或不支持本地迁移，请检查节点状态。": {
    en: "The agent is unreachable or does not support local transfers. Check its status.",
    ja: "実行ノードに接続できないか、ローカル転送に対応していません。ノードの状態を確認してください。",
  },
  添加共享存储节点: {
    en: "Add shared-storage agent",
    ja: "共有ストレージの実行ノードを追加",
  },
  "目标相对路径（可选）": {
    en: "Destination relative path (optional)",
    ja: "転送先の相対パス（任意）",
  },
  "指定单个对象在目标目录内的文件名或相对路径。": {
    en: "Filename or relative path for a single object within the destination directory.",
    ja: "単一オブジェクトの転送先ディレクトリ内のファイル名または相対パスを指定します。",
  },
  迁移源: {
    en: "Source",
    ja: "転送元",
  },
  迁移范围: {
    en: "Transfer scope",
    ja: "転送範囲",
  },
  整个存储桶: {
    en: "Entire bucket",
    ja: "バケット全体",
  },
  按对象前缀筛选: {
    en: "Filter by object prefix",
    ja: "オブジェクトプレフィックスで絞り込み",
  },
  单个对象: {
    en: "Single object",
    ja: "単一オブジェクト",
  },
  "源对象 Key": {
    en: "Source object key",
    ja: "転送元オブジェクトキー",
  },
  源对象前缀: {
    en: "Source object prefix",
    ja: "転送元オブジェクトプレフィックス",
  },
  "填写完整对象 Key，区分大小写。": {
    en: "Enter the full object key. Keys are case-sensitive.",
    ja: "完全なオブジェクトキーを入力してください。大文字と小文字を区別します。",
  },
  "仅迁移 Key 以此前缀开头的对象，区分大小写。": {
    en: "Transfer only objects whose keys start with this prefix. Case-sensitive.",
    ja: "このプレフィックスで始まるキーのオブジェクトのみ転送します。大文字と小文字を区別します。",
  },
  迁移目标: {
    en: "Destination",
    ja: "転送先",
  },
  目标文件命名: { en: "File naming", ja: "ファイルの命名" },
  保留原路径: { en: "Keep original path", ja: "元のパスを維持" },
  指定目标文件: { en: "Specify file path", ja: "ファイルパスを指定" },
  "请填写目标目录内的相对路径，不能包含 .. 或反斜杠。": {
    en: "Use a relative path inside the destination. Avoid .. and backslashes.",
    ja: "転送先からの相対パスを入力してください。.. とバックスラッシュは使用できません。",
  },
  "目标命名与 targetRelativePath 冲突。": {
    en: "Target naming conflicts with targetRelativePath.",
    ja: "転送先の命名規則と targetRelativePath が一致しません。",
  },
  目标对象命名: {
    en: "Destination object naming",
    ja: "転送先オブジェクトの命名",
  },
  "保留源文件名 / 相对路径": {
    en: "Keep filename / relative path",
    ja: "ファイル名 / 相対パスを維持",
  },
  添加目标前缀: {
    en: "Add destination prefix",
    ja: "転送先プレフィックスを追加",
  },
  "指定单文件目标 Key": {
    en: "Set destination key for a single file",
    ja: "単一ファイルの転送先キーを指定",
  },
  "目标对象 Key": {
    en: "Destination object key",
    ja: "転送先オブジェクトキー",
  },
  目标对象前缀: {
    en: "Destination object prefix",
    ja: "転送先オブジェクトプレフィックス",
  },
  创建迁移: {
    en: "Create transfer",
    ja: "転送を作成",
  },
  查看迁移任务: {
    en: "View transfers",
    ja: "転送タスクを表示",
  },
  创建方式: {
    en: "Creation method",
    ja: "作成方法",
  },
  配置迁移: {
    en: "Configure transfer",
    ja: "転送を設定",
  },
  批量导入: {
    en: "Batch import",
    ja: "一括インポート",
  },
  "已恢复当前标签页的草稿。预检结果未保存。": {
    en: "Draft restored for this tab. Preflight results were not saved.",
    ja: "このタブの下書きを復元しました。事前チェックの結果は保存されていません。",
  },
  "无法加载存储连接：": {
    en: "Unable to load storage connections: ",
    ja: "ストレージ接続を読み込めません：",
  },
  添加连接: {
    en: "Add connection",
    ja: "接続を追加",
  },
  "创建任务前需添加存储连接。": {
    en: "Add a storage connection before creating a task.",
    ja: "タスクを作成する前にストレージ接続を追加してください。",
  },
  迁移选项: {
    en: "Transfer options",
    ja: "転送オプション",
  },
  "冲突处理、节点分发、时间与带宽": {
    en: "Conflicts, distribution, time range, and bandwidth",
    ja: "競合処理、ノード配分、時間範囲、帯域幅",
  },
  暂无可用节点: {
    en: "No agents available",
    ja: "利用可能な実行ノードがありません",
  },
  " · 不可用": {
    en: " · Unavailable",
    ja: " · 利用不可",
  },
  节点列表加载失败: {
    en: "Unable to load agents",
    ja: "実行ノードを読み込めません",
  },
  请至少选择一个执行节点: {
    en: "Select at least one agent",
    ja: "実行ノードを1つ以上選択してください",
  },
  "所选节点不可用，请重新选择": {
    en: "A selected agent is unavailable. Select another agent.",
    ja: "選択した実行ノードは利用できません。別のノードを選択してください",
  },
  刷新执行节点: {
    en: "Refresh agents",
    ja: "実行ノードを更新",
  },
  目标已存在时: {
    en: "If the destination exists",
    ja: "転送先が存在する場合",
  },
  "目标已有同名对象或文件时直接跳过，不比较大小或内容；源端修改过的对象不会更新。":
    {
      en: "Objects or files that already exist at the destination are skipped without comparing size or content, so objects changed at the source are not updated.",
      ja: "転送先に同名のオブジェクトまたはファイルがあればスキップします。サイズや内容は比較しないため、転送元で変更されたオブジェクトは更新されません。",
    },
  "覆盖会替换目标同名对象或文件，所有对象都会重新传输。": {
    en: "Overwrite replaces objects or files with the same name at the destination; every object is transferred again.",
    ja: "転送先の同名オブジェクトまたはファイルを置き換えます。すべてのオブジェクトを再転送します。",
  },
  "目标不存在、大小不同、MD5 ETag 不同，或源端修改时间晚于目标时覆盖，其余跳过。不读取对象内容，分片上传的 ETag 不参与比较。":
    {
      en: "Copies when the destination is missing, and overwrites when the size or MD5 ETag differs or the source was modified after the destination; skips the rest. Content is never read, and multipart-upload ETags are not compared.",
      ja: "転送先がない場合はコピーし、サイズまたは MD5 ETag が異なる場合、または転送元の更新日時が転送先より新しい場合は上書きします。それ以外はスキップします。内容は読み取らず、マルチパートアップロードの ETag は比較しません。",
    },
  "大小不同、MD5 ETag 不同或源端较新时覆盖。分片对象参考上次同步记录。缺少指纹时可能漏掉同大小改写。":
    {
      en: "Overwrites when sizes or MD5 ETags differ or the source is newer. Multipart checks use the last sync record. Without fingerprints, same-size updates may be missed.",
      ja: "サイズや MD5 ETag が異なるか、転送元の方が新しい場合に上書きします。マルチパートでは前回の同期記録も参照します。識別情報がない場合、同じサイズの変更を見逃すことがあります。",
    },
  覆盖有变化的对象: {
    en: "Overwrite changed objects",
    ja: "変更されたオブジェクトを上書き",
  },
  "同名对象未比较大小或内容，目标端可能仍是旧版本。": {
    en: "Objects with matching names were skipped without comparing size or content. The destination may have older versions.",
    ja: "同名のオブジェクトはサイズや内容を比較せずにスキップしました。転送先に古いバージョンが残っている場合があります。",
  },
  跳过规则: {
    en: "Skip rules",
    ja: "スキップの条件",
  },
  "如需更新，请用“覆盖有变化的对象”重新创建任务。扫描后在源端删除的对象也会跳过，报告中标记为 SOURCE_DELETED。":
    {
      en: "To update changed objects, create a new task with “Overwrite changed objects”. Objects deleted at the source after the scan are also skipped and marked SOURCE_DELETED in the report.",
      ja: "更新するには「変更されたオブジェクトを上書き」でタスクを作り直してください。スキャン後に転送元で削除されたオブジェクトもスキップされ、レポートに SOURCE_DELETED と記録されます。",
    },
  跳过同名对象或文件: {
    en: "Skip existing objects or files",
    ja: "同名の項目をスキップ",
  },
  覆盖同名对象或文件: {
    en: "Overwrite existing objects or files",
    ja: "同名の項目を上書き",
  },
  分段下载: {
    en: "Ranged download",
    ja: "範囲分割ダウンロード",
  },
  "自动（默认）": {
    en: "Auto (default)",
    ja: "自動（既定）",
  },
  自动: {
    en: "Auto",
    ja: "自動",
  },
  停用: {
    en: "Off",
    ja: "オフ",
  },
  "提交 {value1} 个任务，{value2}。{value3}{start}": {
    en: "Submitted {value1}, {value2}. {value3}{start}",
    ja: "送信 {value1} 件、{value2}。{value3}{start}",
  },
  "任务将自动执行。": {
    en: "Accepted tasks start automatically.",
    ja: "受理されたタスクは自動で開始します。",
  },
  检查执行节点和本地路径: {
    en: "Check agents and local paths",
    ja: "実行ノードとローカルパスを確認",
  },
  "草稿仅保存在当前标签页。重置将清空表单。": {
    en: "Drafts are saved only in this tab. Reset clears the form.",
    ja: "下書きはこのタブにのみ保存されます。リセットすると入力内容が消去されます。",
  },
  "仅在已绑定的节点上执行。": {
    en: "Only the selected agent will run this task.",
    ja: "選択したノードでのみ実行します。",
  },
  "优先使用固定节点。": {
    en: "Prefer a fixed agent.",
    ja: "特定のノードを優先します。",
  },
  "由可用节点分担任务。": {
    en: "Distribute work across available agents.",
    ja: "利用可能なノードで処理を分担します。",
  },
  分发方式说明: {
    en: "Distribution details",
    ja: "割り当て方式の説明",
  },
  分段下载说明: {
    en: "Ranged download details",
    ja: "分割ダウンロードの説明",
  },
  "创建后不可更改。": {
    en: "Fixed when the task is created.",
    ja: "作成後は変更できません。",
  },
  "自动模式并行下载 128 MiB 及以上的对象。内存或 GET 并发受限时可停用。": {
    en: "Auto downloads objects of 128 MiB or more in parallel ranges. Turn it off if memory or concurrent GETs are limited.",
    ja: "自動では 128 MiB 以上のオブジェクトを並列でダウンロードします。メモリや同時 GET 数に制限がある場合はオフにできます。",
  },
  "各节点须挂载同一目录，路径可以不同。": {
    en: "All agents must mount the same directory. Mount paths may differ.",
    ja: "すべてのノードで同じディレクトリをマウントしてください。パスは異なっていても構いません。",
  },
  "下载目标必须可写，跳过校验仍会检查写入权限。": {
    en: "The destination must be writable. Skipping this check still leaves the write check in place.",
    ja: "ダウンロード先には書き込み権限が必要です。検証を省略しても書き込み権限は確認します。",
  },
  "只读源目录会自动抽样比对，通常无需跳过。": {
    en: "Read-only sources use file sampling, so you usually don’t need to skip this check.",
    ja: "読み取り専用の転送元は自動でサンプルを比較するため、通常は検証を省略する必要はありません。",
  },
  共享目录校验方式: {
    en: "How the shared directory is checked",
    ja: "共有ディレクトリの検証方法",
  },
  "各节点依次写入测试文件，由所有节点读取后删除。": {
    en: "Each agent takes a turn writing a test file. All agents read it before it is removed.",
    ja: "各ノードが順番にテストファイルを書き込み、全ノードが読み取った後に削除します。",
  },
  "一个节点写入测试文件，所有节点读取后删除。若各节点都因只读、无写入权限或空间不足而无法写入，改为抽查最多 16 个文件的大小及首尾各 64 KiB。内容相同的不同副本也可能通过。":
    {
      en: "One agent writes a test file. All agents read it before it is removed. If every write fails due to read-only storage, permissions or lack of space, the check compares the size and first and last 64 KiB of up to 16 files. Separate copies with identical content can also pass.",
      ja: "1 台のノードがテストファイルを書き込み、全ノードが読み取った後に削除します。全ノードで読み取り専用、権限不足、容量不足のいずれかで書き込めない場合、最大 16 ファイルのサイズと先頭・末尾各 64 KiB を比較します。内容が同じ別のコピーでも検証に合格することがあります。",
    },
  "已跳过共享目录校验。": {
    en: "Shared directory check skipped.",
    ja: "共有ディレクトリの検証を省略しました。",
  },
  "已跳过新节点的共享目录校验。": {
    en: "Shared directory check skipped for new agents.",
    ja: "新しいノードの共有ディレクトリの検証を省略しました。",
  },
  "若挂载的目录不同，下载文件会分散到各节点。即使任务显示成功，文件也可能不全。":
    {
      en: "If agents mount different directories, downloads are split across agents. Files may be missing even if the task reports success.",
      ja: "マウント先が異なると、ダウンロードしたファイルが各ノードに分散します。タスクが成功してもファイルがそろわない場合があります。",
    },
  "若挂载的目录不同，即使任务显示成功，也可能漏传文件或上传错误的副本。": {
    en: "If agents mount different directories, files may be missing or uploaded from the wrong copy even if the task reports success.",
    ja: "マウント先が異なると、タスクが成功してもファイルが抜けたり、誤ったコピーがアップロードされたりする場合があります。",
  },
  "每个节点只检查自己目录中的同名文件。": {
    en: "Each agent checks for existing files only in its own directory.",
    ja: "各ノードは自分のディレクトリ内でのみ同名ファイルを確認します。",
  },
  "新节点接管失联节点的任务时也会跳过校验。": {
    en: "New agents also skip the check when taking over from an offline agent.",
    ja: "新しいノードがオフラインのノードから処理を引き継ぐ際も検証を省略します。",
  },
  "其他节点在运行期间仍会校验共享目录。": {
    en: "Other agents still check the shared directory during transfer.",
    ja: "他のノードは実行中も共有ディレクトリを検証します。",
  },
  "节点失联后，自动接管时也会跳过校验。后续新增节点默认校验。": {
    en: "Automatic takeover also skips the check. Agents added later are checked by default.",
    ja: "自動引き継ぎ時も検証を省略します。後から追加するノードは既定で検証します。",
  },
  共享目录未校验: {
    en: "Shared directory not checked",
    ja: "共有ディレクトリは未検証",
  },
  "新节点仍会与在线节点校验共享目录。": {
    en: "New agents are still checked against the online members.",
    ja: "新しいノードはオンラインの既存ノードと共有ディレクトリを照合します。",
  },
  "上次提交跳过了共享目录校验，可能已受理。请先核对任务列表。原样重试时需再次勾选跳过，才能沿用原请求 ID。":
    {
      en: "The last submission skipped the shared directory check and may have been accepted. Check the task list first. To reuse the request ID, retry with the same settings and select Skip again.",
      ja: "前回は共有ディレクトリの検証を省略し、すでに受理された可能性があります。まずタスク一覧を確認してください。同じリクエスト ID で再試行するには、設定を変えずに再度「検証を省略」を選択してください。",
    },
  "从 startKey 之后重新扫描指定范围，不从断点继续。已有对象按冲突策略处理。workerNode 留空时自动分配。":
    {
      en: "Each range is rescanned after startKey. Checkpoints are ignored. Existing objects follow the conflict policy. Leave workerNode blank for automatic assignment.",
      ja: "startKey の直後から指定範囲を再スキャンします。チェックポイントは使いません。既存オブジェクトには競合ポリシーを適用します。workerNode が空の場合は自動で割り当てます。",
    },
  "第 {rows} 项的 marker 将被忽略，扫描从 startKey 之后重新开始。": {
    en: "Rows {rows} ignore marker and restart the scan after startKey.",
    ja: "{rows} 件目の marker は無視され、startKey の直後から再スキャンします。",
  },
  "每行一个任务，格式为“源连接/源桶,目标连接/目标桶,修改时间晚于,是否覆盖,分发模式”。后三项可留空。前缀、修改时间上限、目标命名和限速请用 JSON。":
    {
      en: "One task per line in the format “source connection/bucket,destination connection/bucket,modified after,overwrite,distribution”. The last three fields are optional. Use JSON for prefixes, end dates, key mapping or rate limits.",
      ja: "1 行に 1 タスクを「転送元接続/バケット,転送先接続/バケット,更新日時の下限,上書き,分散方式」の形式で入力します。末尾 3 項目は省略できます。プレフィックス、更新日時の上限、キーの変換、速度制限には JSON を使用してください。",
    },
  "第 {rows} 项跳过了共享目录校验，自动接管时也不校验。若节点挂载不同目录，可能漏传、上传错误的副本或将下载文件分散到各节点，任务仍可能显示成功。后续新增节点默认校验。":
    {
      en: "Rows {rows} skip the shared directory check, including during automatic takeover. With different mounts, uploads may miss files or use the wrong copy, and downloads may be split across agents even if the task reports success. Agents added later are checked by default.",
      ja: "{rows} 件目は自動引き継ぎ時も含めて共有ディレクトリの検証を省略します。マウント先が異なると、タスクが成功してもファイルの転送漏れ、誤ったコピーのアップロード、ダウンロード先の分散が起こり得ます。後から追加するノードは既定で検証します。",
    },
  "跳过共享目录校验（不推荐）": {
    en: "Skip the shared directory check (not recommended)",
    ja: "共有ディレクトリの検証を省略（非推奨）",
  },
  "跳过共享目录校验？": {
    en: "Skip the shared directory check?",
    ja: "共有ディレクトリの検証を省略しますか？",
  },
  我已确认所有执行节点挂载的是同一份存储: {
    en: "I have confirmed that every execution node mounts the same storage",
    ja: "すべての実行ノードが同じストレージをマウントしていることを確認しました",
  },
  跳过校验: {
    en: "Skip the check",
    ja: "検証を省略",
  },
  " · 已跳过共享目录校验": {
    en: " · Shared directory check skipped",
    ja: " · 共有ディレクトリの検証を省略",
  },
  此任务跳过了共享目录校验: {
    en: "This task skipped the shared directory check",
    ja: "このタスクは共有ディレクトリの検証を省略しました",
  },
  共享目录校验: {
    en: "Shared directory check",
    ja: "共有ディレクトリの検証",
  },
  "路径预检通过，共享目录未校验": {
    en: "Paths passed the precheck; the shared directory was not checked",
    ja: "パスの事前チェックに成功しました。共有ディレクトリは検証していません",
  },
  未校验: {
    en: "Not checked",
    ja: "未検証",
  },
  "路径预检通过，未检查目录是否可写": {
    en: "Paths passed the precheck; writing to the directory was not checked",
    ja: "パスの事前チェックに成功しました。ディレクトリへの書き込みは確認していません",
  },
  未检查写入: {
    en: "Write not checked",
    ja: "書き込み未確認",
  },
  "skipSharedCheck：设为 true 跳过多节点共享目录校验，须同时设置 skipSharedCheckAcknowledged:true，表示已确认所有执行节点挂载的是同一份存储；后果同“配置迁移”中的“跳过共享目录校验（不推荐）”。":
    {
      en: "skipSharedCheck: true skips the multi-node shared directory check and requires skipSharedCheckAcknowledged:true, confirming that every execution node mounts the same storage; the consequences are those of “Skip the shared directory check (not recommended)” under “Configure transfer”.",
      ja: "skipSharedCheck: true にすると複数ノードの共有ディレクトリ検証を省略します。すべての実行ノードが同じストレージをマウントしていることの確認として skipSharedCheckAcknowledged:true も必要です。影響は「転送を設定」の「共有ディレクトリの検証を省略（非推奨）」と同じです。",
    },
  我已确认新节点挂载的是同一份存储: {
    en: "I have confirmed that the new nodes mount the same storage",
    ja: "新しいノードが同じストレージをマウントしていることを確認しました",
  },
  "跳过新节点的共享目录校验？": {
    en: "Skip the shared directory check for the new nodes?",
    ja: "新しいノードの共有ディレクトリの検証を省略しますか？",
  },
  "跳过新节点的共享目录校验（不推荐）": {
    en: "Skip the shared directory check for the new nodes (not recommended)",
    ja: "新しいノードの共有ディレクトリの検証を省略（非推奨）",
  },
  "本次添加的节点同样不校验共享目录。": {
    en: "The nodes added now are not checked either.",
    ja: "今回追加するノードも共有ディレクトリを検証しません。",
  },
  "已跳过共享目录校验，未验证新节点挂载的是同一份存储": {
    en: "Shared directory check skipped; the new nodes were not verified to mount the same storage",
    ja: "共有ディレクトリの検証を省略しました。新しいノードが同じストレージをマウントしているかは確認していません",
  },
  "此任务跳过了共享目录校验；本次添加的节点已通过校验": {
    en: "This task skipped the shared directory check; the nodes added now passed it",
    ja: "このタスクは共有ディレクトリの検証を省略していますが、今回追加するノードは検証に合格しました",
  },
  "写入检查目录：{directory}": {
    en: "Write check directory: {directory}",
    ja: "書き込み確認ディレクトリ：{directory}",
  },
  "Agent 运行 UID：{uid}": {
    en: "Agent UID: {uid}",
    ja: "Agent の実行 UID：{uid}",
  },
  "可用空间：{size}": {
    en: "Free space: {size}",
    ja: "空き容量：{size}",
  },
  "如需放弃此次加入，可点击“取消加入”。": {
    en: "To give up this join, select “Cancel joining”.",
    ja: "この参加をやめる場合は「参加を取り消す」を選択してください。",
  },
  "若挂载不同，即使任务成功，也可能漏传文件或上传错误的副本。": {
    en: "If nodes mount different storage, a successful upload can still miss files or use the wrong copies.",
    ja: "各ノードのマウント先が異なると、タスクが成功してもファイルの転送漏れや誤ったコピーのアップロードが起こることがあります。",
  },
  "若挂载不同，下载的文件可能分散到多个目录。即使任务成功，单个目录也可能缺少文件。":
    {
      en: "Different mounts can split downloads across directories. Even if the task succeeds, files may be missing from each directory.",
      ja: "各ノードのマウント先が異なると、ダウンロード先が分散し、タスクが成功しても各ディレクトリにすべてのファイルが揃わない場合があります。",
    },
  校验范围: {
    en: "Which nodes are checked",
    ja: "確認対象のノード",
  },
  "每个节点只在自己的目录检查同名文件。": {
    en: "Each node checks for existing files only in its own directory.",
    ja: "各ノードは自分のディレクトリでのみ同名ファイルを確認します。",
  },
  "新增节点默认会预检。创建时跳过校验，所有节点在运行和接管时都不再校验。仅在添加节点时跳过，则只影响本次新增节点。":
    {
      en: "New nodes are checked by default during preflight. During transfers and takeovers, skipping the check at task creation applies to every node. Skipping it when adding nodes applies only to those nodes.",
      ja: "新しいノードは既定で事前チェックを受けます。転送時や引き継ぎ時は、タスク作成時に確認をスキップした場合は全ノードが対象外となり、ノード追加時にスキップした場合はそのときに追加したノードだけが対象外となります。",
    },
  "请先升级执行节点 {node}，才能运行已跳过共享目录校验的任务": {
    en: "Upgrade Agent {node} to run a task whose shared directory check was skipped",
    ja: "共有ディレクトリの検証を省略したタスクを実行するには Agent {node} を更新してください",
  },
  "无法确认执行节点 {node} 看到的源目录与其他节点相同：{reason}": {
    en: "Cannot confirm that Agent {node} sees the same source directory as the other nodes: {reason}",
    ja: "Agent {node} から見えるソースディレクトリが他のノードと同じであることを確認できません：{reason}",
  },
  "路径检查通过，共享目录未校验": {
    en: "Paths passed; the shared directory was not checked",
    ja: "パスの確認に成功しました。共有ディレクトリは検証していません",
  },
  " · 分段下载已停用": {
    en: " · Ranged download off",
    ja: " · 範囲分割ダウンロード：オフ",
  },
  "rangedDownload 必须是 auto 或 off。": {
    en: "rangedDownload must be auto or off.",
    ja: "rangedDownload は auto または off にしてください。",
  },
  "仅目标为本地目录（OSS_TO_LOCAL）的任务可以设置 rangedDownload: off。": {
    en: "rangedDownload: off is only allowed for tasks whose destination is a local directory (OSS_TO_LOCAL).",
    ja: "rangedDownload: off は、転送先がローカルディレクトリ（OSS_TO_LOCAL）のタスクでのみ指定できます。",
  },
  节点分发方式: {
    en: "Distribution mode",
    ja: "ノード配分方式",
  },
  "修改时间晚于（可选）": {
    en: "Modified after (optional)",
    ja: "更新日時の下限（任意）",
  },
  "时间按服务端时区解释。": {
    en: "Times use the server time zone.",
    ja: "時刻にはサーバーのタイムゾーンを使用します。",
  },
  "修改时间早于（可选）": {
    en: "Modified before (optional)",
    ja: "更新日時の上限（任意）",
  },
  导入类型: {
    en: "Import type",
    ja: "インポートの種類",
  },
  "OSS 存储桶迁移": {
    en: "OSS bucket transfers",
    ja: "OSS バケット転送",
  },
  "OSS 子任务恢复 / 导入": {
    en: "OSS subtask restore / import",
    ja: "OSS 子タスクの復元 / インポート",
  },
  本地迁移请求: {
    en: "Local transfer requests",
    ja: "ローカル転送リクエスト",
  },
  数据格式: {
    en: "Data format",
    ja: "データ形式",
  },
  "JSON 数组": {
    en: "JSON array",
    ja: "JSON 配列",
  },
  逗号分隔文本: {
    en: "Comma-separated text",
    ja: "カンマ区切りテキスト",
  },
  任务数据: {
    en: "Task data",
    ja: "タスクデータ",
  },
  读取数据文件: {
    en: "Load data file",
    ja: "データファイルを読み込む",
  },
  填入示例: {
    en: "Insert example",
    ja: "例を入力",
  },
  字段说明: {
    en: "Field reference",
    ja: "フィールドの説明",
  },
  "direction：OSS_TO_LOCAL 或 LOCAL_TO_OSS；sourceEndpoint / destinationEndpoint：OSS 端提供 type、s3Alias、bucket 和可选 objectKey / prefix；LOCAL 端提供 type、nodeBindings，多节点绑定必须访问同一份共享数据。LOCAL_TO_OSS 按节点数自动分发，单文件仅支持一个节点。可选 conflictPolicy、dateAfter、dateBefore、targetRelativePath；OSS_TO_LOCAL 可选 distributionMode 和 rangedDownload（auto 或 off，默认 auto）。taskBandwidthLimitMbps：任务带宽上限，单位 Mbps，0.1–1,000,000；省略或 null 表示仅使用节点限速。":
    {
      en: "direction: OSS_TO_LOCAL or LOCAL_TO_OSS. sourceEndpoint / destinationEndpoint: the OSS endpoint requires type, s3Alias, bucket, and optionally objectKey / prefix; the LOCAL endpoint requires type and nodeBindings. Multiple agents must access the same shared data. LOCAL_TO_OSS distributes work based on agent count; single files support one agent only. Optional: conflictPolicy, dateAfter, dateBefore, targetRelativePath; OSS_TO_LOCAL also supports distributionMode and rangedDownload (auto or off; default auto). taskBandwidthLimitMbps: task-wide limit in Mbps, 0.1–1,000,000. Omit or use null to apply only agent limits.",
      ja: "direction：OSS_TO_LOCAL または LOCAL_TO_OSS。sourceEndpoint / destinationEndpoint：OSS 側には type、s3Alias、bucket と任意の objectKey / prefix、LOCAL 側には type と nodeBindings を指定します。複数ノードは同じ共有データにアクセスする必要があります。LOCAL_TO_OSS はノード数に応じて自動配分され、単一ファイルは1ノードのみ対応します。任意項目：conflictPolicy、dateAfter、dateBefore、targetRelativePath。OSS_TO_LOCAL は distributionMode と rangedDownload（auto または off、既定は auto）も指定できます。taskBandwidthLimitMbps：タスク全体の帯域幅上限（Mbps、0.1–1,000,000）。省略または null の場合はノードの制限のみ適用します。",
    },
  "sourceS3Alias / destS3Alias：连接名称；sourceBucket / destBucket：存储桶；prefix：源前缀筛选，objectKey：单个源对象，二者互斥。{value1}keyMapping 省略或 null 保留完整源 Key；mode 可选 PRESERVE、ADD_PREFIX（targetPrefix）、REPLACE_PREFIX（sourcePrefix 与源筛选前缀一致，targetPrefix 可为空）、EXACT_KEY（仅单对象，targetKey）。ADD_PREFIX 末尾缺少 / 时补一个；REPLACE_PREFIX 字面替换且不补 /；所有 Key 和前缀均保留空格与斜杠。dateAfter / dateBefore：修改时间范围，格式 YYYY-MM-DDTHH:mm:ss；overwrite：是否覆盖；distributionMode：affinity 或 balanced。taskBandwidthLimitMbps：任务带宽上限，单位 Mbps，0.1–1,000,000；省略或 null 表示仅使用节点限速。":
    {
      en: "sourceS3Alias / destS3Alias: connection names; sourceBucket / destBucket: buckets. prefix filters the source; objectKey selects a single source object. These are mutually exclusive. {value1}Omit keyMapping or set null to keep the full source key. Modes: PRESERVE, ADD_PREFIX (targetPrefix), REPLACE_PREFIX (sourcePrefix must equal the source filter; targetPrefix may be empty), EXACT_KEY (single object only; targetKey). ADD_PREFIX appends / when missing; REPLACE_PREFIX uses literal replacement without adding /. Keys and prefixes retain spaces and slashes. dateAfter / dateBefore: modification time range, YYYY-MM-DDTHH:mm:ss. overwrite: overwrite existing objects. distributionMode: affinity or balanced. taskBandwidthLimitMbps: task-wide limit in Mbps, 0.1–1,000,000; omit or use null to apply only agent limits.",
      ja: "sourceS3Alias / destS3Alias：接続名。sourceBucket / destBucket：バケット。prefix は転送元の絞り込み、objectKey は単一オブジェクトの選択に使用し、同時指定はできません。{value1}keyMapping を省略または null にすると、完全な転送元キーを維持します。mode：PRESERVE、ADD_PREFIX（targetPrefix）、REPLACE_PREFIX（sourcePrefix は転送元の絞り込みと一致、targetPrefix は空でも可）、EXACT_KEY（単一オブジェクトのみ、targetKey）。ADD_PREFIX は末尾に / がなければ追加します。REPLACE_PREFIX は文字列をそのまま置換し、/ は追加しません。キーとプレフィックスの空白とスラッシュは保持します。dateAfter / dateBefore：更新日時の範囲（YYYY-MM-DDTHH:mm:ss）。overwrite：上書き。distributionMode：affinity または balanced。taskBandwidthLimitMbps：タスク全体の上限（Mbps、0.1–1,000,000）。省略または null の場合はノードの制限のみ適用します。",
    },
  "子任务也支持 sourceEndpoint.objectKey；使用 sourceEndpoint.prefix 时须设置 sourceEndpoint.prefixFilterEnabled:true，与顶层字段重复时值必须一致。可选 startKey、endKey、workerNode；marker 不会被使用。":
    {
      en: "Subtasks also support sourceEndpoint.objectKey. sourceEndpoint.prefix requires sourceEndpoint.prefixFilterEnabled:true; duplicate top-level values must match. Optional: startKey, endKey, workerNode; a marker is not used. ",
      ja: "子タスクは sourceEndpoint.objectKey も指定できます。sourceEndpoint.prefix を使用する場合は sourceEndpoint.prefixFilterEnabled:true が必要です。トップレベルの値と重複する場合は一致させてください。任意項目：startKey、endKey、workerNode。marker は使用されません。",
    },
  "存储桶迁移会按源范围生成子任务。": {
    en: "Bucket transfers generate subtasks for the selected source scope. ",
    ja: "バケット転送では転送元の範囲に応じて子タスクが生成されます。",
  },
  节点预检通过: {
    en: "Agent preflight passed",
    ja: "ノードの事前チェックに合格",
  },
  节点预检未通过: {
    en: "Agent preflight failed",
    ja: "ノードの事前チェックに失敗",
  },
  通过: {
    en: "Passed",
    ja: "合格",
  },
  "个节点配置。修改配置后需重新预检。": {
    en: "agent configurations. Run preflight again after changing the configuration.",
    ja: "件のノード設定。設定を変更した場合は事前チェックを再実行してください。",
  },
  预检失败: {
    en: "Preflight failed",
    ja: "事前チェックに失敗",
  },
  将创建目录: {
    en: "Directory will be created",
    ja: "ディレクトリを作成予定",
  },
  "通过{value1}": {
    en: "Passed{value1}",
    ja: "合格{value1}",
  },
  文件: {
    en: "File",
    ja: "ファイル",
  },
  目录: {
    en: "Directory",
    ja: "ディレクトリ",
  },
  未通过: {
    en: "Failed",
    ja: "不合格",
  },
  查看任务: {
    en: "View task",
    ja: "タスクを表示",
  },
  "查看任务 #": {
    en: "View task #",
    ja: "タスクを表示 #",
  },
  批量创建迁移任务: {
    en: "Create transfers in batch",
    ja: "転送タスクを一括作成",
  },
  "提交前请核对存储连接和迁移路径。": {
    en: "Check storage connections and paths before submitting.",
    ja: "送信前にストレージ接続と転送パスを確認してください。",
  },
  " · 上限 {value1}": {
    en: " · Limit {value1}",
    ja: " · 上限 {value1}",
  },
  重置草稿: {
    en: "Reset draft",
    ja: "下書きをリセット",
  },
  "请先通过预检，再创建任务。": {
    en: "Run preflight and resolve any errors before creating tasks.",
    ja: "事前チェックに合格してからタスクを作成してください。",
  },
  正在预检: {
    en: "Checking",
    ja: "チェック中",
  },
  运行预检: {
    en: "Run preflight",
    ja: "事前チェックを実行",
  },
  继续配置任务: {
    en: "Continue configuration",
    ja: "設定を続ける",
  },
  正在提交: {
    en: "Submitting",
    ja: "送信中",
  },
  创建迁移任务: {
    en: "Create transfer task",
    ja: "転送タスクを作成",
  },
  导入任务: {
    en: "Import tasks",
    ja: "タスクをインポート",
  },
  扫描中: {
    en: "Scanning",
    ja: "スキャン中",
  },
  "OSS → 本地": {
    en: "OSS → Local",
    ja: "OSS → ローカル",
  },
  "本地 → OSS": {
    en: "Local → OSS",
    ja: "ローカル → OSS",
  },
  等待分配: {
    en: "Awaiting assignment",
    ja: "割り当て待ち",
  },
  本地文件系统: {
    en: "Local file system",
    ja: "ローカルファイルシステム",
  },
  迁移任务: {
    en: "Transfers",
    ja: "転送タスク",
  },
  "{value1} 个待执行": {
    en: "{value1} pending",
    ja: "{value1}件待機中",
  },
  执行中任务: {
    en: "Active tasks",
    ja: "実行中のタスク",
  },
  含运行中和扫描完成的任务: {
    en: "Includes running tasks and tasks that finished scanning",
    ja: "実行中およびスキャン完了のタスクを含む",
  },
  已迁移数据: {
    en: "Data transferred",
    ja: "転送済みデータ",
  },
  "{value1} 个对象已传输": {
    en: "{value1} objects transferred",
    ja: "{value1}件のオブジェクトを転送済み",
  },
  失败对象: {
    en: "Failed objects",
    ja: "失敗オブジェクト",
  },
  "{value1} 个失败或部分失败任务": {
    en: "{value1} failed or partially failed tasks",
    ja: "{value1}件の失敗または一部失敗タスク",
  },
  等待服务响应: {
    en: "Waiting for server response",
    ja: "サーバーの応答を待機中",
  },
  "任务 #{value1}：{value2}": {
    en: "Task #{value1}: {value2}",
    ja: "タスク #{value1}：{value2}",
  },
  "报告下载已请求，请查看浏览器下载列表。": {
    en: "Report requested. Check your browser downloads.",
    ja: "レポートを要求しました。ブラウザーのダウンロード一覧を確認してください。",
  },
  "报告下载失败，请重试。": {
    en: "Report download failed. Please retry.",
    ja: "レポートのダウンロードに失敗しました。再試行してください。",
  },
  "迁移任务 #": {
    en: "Transfer #",
    ja: "転送タスク #",
  },
  关闭详情: {
    en: "Close details",
    ja: "詳細を閉じる",
  },
  刷新: {
    en: "Refresh",
    ja: "更新",
  },
  "当前列表中未找到此任务，请刷新任务状态。": {
    en: "This task is not in the current list. Refresh task status.",
    ja: "このタスクは現在の一覧にありません。状態を更新してください。",
  },
  任务详情: {
    en: "Task details",
    ja: "タスク詳細",
  },
  启动: {
    en: "Start",
    ja: "開始",
  },
  启动任务: {
    en: "Start task",
    ja: "タスクを開始",
  },
  停止: {
    en: "Stop",
    ja: "停止",
  },
  停止任务: {
    en: "Stop task",
    ja: "タスクを停止",
  },
  继续传输: {
    en: "Resume",
    ja: "再開",
  },
  删除: {
    en: "Delete",
    ja: "削除",
  },
  删除任务: {
    en: "Delete task",
    ja: "タスクを削除",
  },
  "任务信息不完整，请刷新或检查执行节点。": {
    en: "Task data is incomplete. Refresh or check the agents.",
    ja: "タスク情報が不完全です。更新するか実行ノードを確認してください。",
  },
  来源: {
    en: "Source",
    ja: "転送元",
  },
  传输统计: {
    en: "Transfer statistics",
    ja: "転送統計",
  },
  已发现: {
    en: "Found",
    ja: "発見済み",
  },
  已迁移: {
    en: "Transferred",
    ja: "転送済み",
  },
  已跳过: {
    en: "Skipped",
    ja: "スキップ済み",
  },
  正在准备下载: {
    en: "Preparing download",
    ja: "ダウンロードを準備中",
  },
  导出报告: { en: "Export report", ja: "レポート出力" },
  导出任务报告: {
    en: "Export task report",
    ja: "タスクレポートをエクスポート",
  },
  "节点状态恢复后可导出报告。": {
    en: "Reports are available once agent status recovers.",
    ja: "ノードの状態が復旧するとレポートをエクスポートできます。",
  },
  "停止或结束后可导出报告。": {
    en: "Reports are available after the task stops or finishes.",
    ja: "タスクが停止または終了するとレポートをエクスポートできます。",
  },
  查看失败对象: {
    en: "View failed objects",
    ja: "失敗オブジェクトを表示",
  },
  查看异常记录: {
    en: "View exceptions",
    ja: "エラー記録を表示",
  },
  执行信息: {
    en: "Execution",
    ja: "実行情報",
  },
  "共享存储 ID": {
    en: "Shared storage ID",
    ja: "共有ストレージ ID",
  },
  当前速度: {
    en: "Current speed",
    ja: "現在の速度",
  },
  平均速度: {
    en: "Average speed",
    ja: "平均速度",
  },
  创建时间: {
    en: "Created",
    ja: "作成日時",
  },
  开始时间: {
    en: "Started",
    ja: "開始日時",
  },
  结束时间: {
    en: "Finished",
    ja: "終了日時",
  },
  耗时: {
    en: "Elapsed",
    ja: "経過時間",
  },
  "起始 Key": {
    en: "Start key",
    ja: "開始キー",
  },
  "结束 Key": {
    en: "End key",
    ja: "終了キー",
  },
  源前缀: {
    en: "Source prefix",
    ja: "転送元プレフィックス",
  },
  目标命名: {
    en: "Destination naming",
    ja: "転送先の命名",
  },
  目标前缀: {
    en: "Destination prefix",
    ja: "転送先プレフィックス",
  },
  "Key 映射": {
    en: "Key mapping",
    ja: "キーマッピング",
  },
  "Key 示例": {
    en: "Key example",
    ja: "キーの例",
  },
  修改时间晚于: {
    en: "Modified after",
    ja: "更新日時の下限",
  },
  修改时间早于: {
    en: "Modified before",
    ja: "更新日時の上限",
  },
  冲突策略: {
    en: "Conflict policy",
    ja: "競合ポリシー",
  },
  时间: {
    en: "Time",
    ja: "時刻",
  },
  子任务: {
    en: "Subtasks",
    ja: "子タスク",
  },
  "正在加载子任务…": {
    en: "Loading subtasks…",
    ja: "子タスクを読み込み中…",
  },
  此范围暂无子任务: {
    en: "No subtasks in this range",
    ja: "この範囲に子タスクはありません",
  },
  尚未生成子任务: {
    en: "No subtasks created yet",
    ja: "子タスクはまだ生成されていません",
  },
  "查看子任务 {value1}-{value2}": {
    en: "View subtask {value1}-{value2}",
    ja: "子タスク {value1}-{value2} を表示",
  },
  "子任务 #": {
    en: "Subtask #",
    ja: "子タスク #",
  },
  "· 失败": {
    en: "· Failed",
    ja: "· 失敗",
  },
  下一页子任务: {
    en: "Next subtasks",
    ja: "次の子タスク",
  },
  上一页子任务: {
    en: "Previous subtasks",
    ja: "前の子タスク",
  },
  加载失败: {
    en: "Unable to load",
    ja: "読み込みに失敗",
  },
  "{value1}已受理 {value2}，忽略 {value3}，失败 {value4}{value5}": {
    en: "{value1}: {value2} accepted, {value3} ignored, {value4} failed{value5}",
    ja: "{value1}：受理 {value2}件、無視 {value3}件、失敗 {value4}件{value5}",
  },
  本地执行项: {
    en: "Local execution items",
    ja: "ローカル実行項目",
  },
  执行项: {
    en: "Execution items",
    ja: "実行項目",
  },
  "；未响应节点：{value1}": {
    en: "; unresponsive agents: {value1}",
    ja: "；未応答ノード：{value1}",
  },
  "部分请求未完成：{value1}": {
    en: "Some requests did not complete: {value1}",
    ja: "一部のリクエストが完了していません：{value1}",
  },
  "部分操作未完成，详见列表上方的结果。": {
    en: "Some actions did not complete. See the results above the list.",
    ja: "一部の操作が完了していません。一覧上部の結果を確認してください。",
  },
  "{value1}请求已提交{value2}。请以刷新后的任务状态为准。": {
    en: "{value1} requested{value2}. Refresh task status to confirm.",
    ja: "{value1}を要求しました{value2}。タスクの状態を更新して確認してください。",
  },
  "{value1} 已迁移": {
    en: "{value1} transferred",
    ja: "{value1}件転送済み",
  },
  统计更新中: {
    en: "Updating statistics",
    ja: "統計を更新中",
  },
  待扫描: {
    en: "Waiting to scan",
    ja: "スキャン待ち",
  },
  扫描未完成: {
    en: "Scan incomplete",
    ja: "スキャン未完了",
  },
  迁移概览: {
    en: "Transfer overview",
    ja: "転送の概要",
  },
  刷新任务: {
    en: "Refresh tasks",
    ja: "タスクを更新",
  },
  加载中: {
    en: "Loading",
    ja: "読み込み中",
  },
  加载更早任务: {
    en: "Load older tasks",
    ja: "以前のタスクを読み込む",
  },
  已加载: {
    en: "Loaded",
    ja: "読み込み済み",
  },
  "个任务。统计仅包含最近一页。": {
    en: "tasks. Statistics cover only the most recent page.",
    ja: "件。統計には直近のページのみ含まれます。",
  },
  "部分节点状态不可用，任务统计可能不完整。": {
    en: "Some agent status data is unavailable. Statistics may be incomplete.",
    ja: "一部のノード状態を取得できません。統計が不完全な可能性があります。",
  },
  查看节点: {
    en: "View agents",
    ja: "実行ノードを表示",
  },
  存储连接: {
    en: "Storage connections",
    ja: "ストレージ接続",
  },
  筛选条件: { en: "Filters", ja: "フィルター" },
  管理存储连接: {
    en: "Manage connections",
    ja: "接続を管理",
  },
  最近任务: {
    en: "Recent tasks",
    ja: "最近のタスク",
  },
  全部任务: {
    en: "All tasks",
    ja: "すべてのタスク",
  },
  查看全部: {
    en: "View all",
    ja: "すべて表示",
  },
  "搜索任务、存储桶或路径": {
    en: "Search tasks, buckets, or paths",
    ja: "タスク、バケット、パスを検索",
  },
  搜索任务: {
    en: "Search tasks",
    ja: "タスクを検索",
  },
  任务状态: {
    en: "Task status",
    ja: "タスクの状態",
  },
  全部状态: {
    en: "All statuses",
    ja: "すべての状態",
  },
  传输方向: {
    en: "Transfer direction",
    ja: "転送方向",
  },
  全部方向: {
    en: "All directions",
    ja: "すべての方向",
  },
  "IP 地址": {
    en: "IP address",
    ja: "IP アドレス",
  },
  已选: {
    en: "Selected",
    ja: "選択済み",
  },
  "选择全部 {value1} 个结果": {
    en: "Select all {value1} results",
    ja: "全 {value1}件を選択",
  },
  "{value1}选中任务": {
    en: "{value1} selected tasks",
    ja: "選択したタスクを{value1}",
  },
  "请选择待启动的 OSS→OSS 任务": {
    en: "Select pending OSS → OSS tasks",
    ja: "待機中の OSS → OSS タスクを選択してください",
  },
  请选择待启动或运行中的任务: {
    en: "Select pending or running tasks",
    ja: "待機中または実行中のタスクを選択してください",
  },
  请选择已停止或失败的任务: {
    en: "Select stopped or failed tasks",
    ja: "停止または失敗したタスクを選択してください",
  },
  请选择未在运行的任务: {
    en: "Select tasks that are not running",
    ja: "実行中でないタスクを選択してください",
  },
  "导出 JSON": {
    en: "Export JSON",
    ja: "JSON をエクスポート",
  },
  取消选择: {
    en: "Clear selection",
    ja: "選択を解除",
  },
  没有匹配的任务: {
    en: "No matching tasks",
    ja: "一致するタスクはありません",
  },
  任务加载失败: {
    en: "Unable to load tasks",
    ja: "タスクを読み込めません",
  },
  暂无迁移任务: {
    en: "No transfer tasks",
    ja: "転送タスクはありません",
  },
  "请调整筛选条件或搜索关键词。": {
    en: "Adjust filters or search terms.",
    ja: "フィルターまたは検索語を変更してください。",
  },
  "请检查连接后重试。": {
    en: "Check the connection and retry.",
    ja: "接続を確認して再試行してください。",
  },
  "配置存储连接后创建迁移任务。": {
    en: "Configure a storage connection, then create a transfer task.",
    ja: "ストレージ接続を設定してから転送タスクを作成してください。",
  },
  迁移任务列表: {
    en: "Transfer task list",
    ja: "転送タスク一覧",
  },
  选择当前页任务: {
    en: "Select tasks on this page",
    ja: "このページのタスクを選択",
  },
  任务: {
    en: "Task",
    ja: "タスク",
  },
  "来源 / 目标": {
    en: "Source / Destination",
    ja: "転送元 / 転送先",
  },
  "已处理 / 已发现": {
    en: "Processed / Found",
    ja: "処理済み / 発見済み",
  },
  "已迁移 {transferred} · 已跳过 {skipped}": {
    en: "Transferred {transferred} · Skipped {skipped}",
    ja: "転送済み {transferred} · スキップ {skipped}",
  },
  "已迁移 {transferred} 个对象 · 已跳过 {skipped} 个对象": {
    en: "Transferred {transferred} objects · Skipped {skipped} objects",
    ja: "転送済み {transferred} 件 · スキップ {skipped} 件",
  },
  "已迁移 {transferred} · 已跳过 {skipped} · 失败 {failed}": {
    en: "Transferred {transferred} · Skipped {skipped} · Failed {failed}",
    ja: "転送済み {transferred} · スキップ {skipped} · 失敗 {failed}",
  },
  状态: {
    en: "Status",
    ja: "状態",
  },
  失败: {
    en: "Failed",
    ja: "失敗",
  },
  "选择任务 {value1}": {
    en: "Select task {value1}",
    ja: "タスク {value1} を選択",
  },
  查看详情: {
    en: "View details",
    ja: "詳細を表示",
  },
  "查看任务 {value1}": {
    en: "View task {value1}",
    ja: "タスク {value1} を表示",
  },
  每页: {
    en: "Rows per page",
    ja: "ページあたりの件数",
  },
  下一页: {
    en: "Next page",
    ja: "次のページ",
  },
  上一页: {
    en: "Previous page",
    ja: "前のページ",
  },
  "最近创建的 5 个任务": {
    en: "5 most recently created tasks",
    ja: "直近に作成された5件のタスク",
  },
  "共 {value1} 个任务": {
    en: "{value1} tasks",
    ja: "全 {value1}件のタスク",
  },
  "个任务？": {
    en: "tasks?",
    ja: "件のタスク？",
  },
  "任务记录将移至回收站，不会删除源或目标存储中的对象。": {
    en: "Task records will move to the recycle bin. Source and destination objects will not be deleted.",
    ja: "タスクの記録をゴミ箱に移動します。転送元・転送先のオブジェクトは削除されません。",
  },
  "已完成的对象会保留。继续任务时，未传完的对象将从头传输。": {
    en: "Completed objects are kept. Incomplete objects restart from the beginning when you resume.",
    ja: "転送済みのオブジェクトは保持されます。再開時、未完了のオブジェクトは最初から転送し直します。",
  },
  "正在传输 {count} 个对象，节点上报进度为 {bytes}。": {
    en: "Transferring {count} objects. Nodes report {bytes} of progress.",
    ja: "{count} 個のオブジェクトを転送中です。ノードが報告した進捗は {bytes} です。",
  },
  "正在传输 {count} 个对象，已发送 {bytes}。": {
    en: "Transferring {count} objects. {bytes} sent.",
    ja: "{count} 個のオブジェクトを転送中です。{bytes} を送信済みです。",
  },
  "继续扫描和传输未完成的对象。已完成的对象不会重复传输，停止时正在传输的对象从头传输。":
    {
      en: "Resume scanning and transfer unfinished objects. Completed objects are not transferred again; objects that were in transfer at the stop start over from the beginning.",
      ja: "スキャンを再開し、未完了のオブジェクトを転送します。完了したオブジェクトは再転送しません。停止時に転送中だったオブジェクトは最初から転送し直します。",
    },
  "任务将开始传输，请确认来源和目标配置。": {
    en: "Tasks will start transferring. Confirm the source and destination settings.",
    ja: "転送を開始します。転送元と転送先の設定を確認してください。",
  },
  "任务：": {
    en: "Tasks: ",
    ja: "タスク：",
  },
  取消: {
    en: "Cancel",
    ja: "キャンセル",
  },
  "提交中…": {
    en: "Submitting…",
    ja: "送信中…",
  },
  "确认{value1}": {
    en: "Confirm {value1}",
    ja: "{value1}を確定",
  },
  降级迁移记录: {
    en: "Fallback transfers",
    ja: "フォールバック転送記録",
  },
  降级传输: { en: "Fallbacks", ja: "代替転送" },
  本地失败: { en: "Local", ja: "ローカル" },
  本地迁移失败: {
    en: "Local transfer failures",
    ja: "ローカル転送の失敗",
  },
  "任务 ID 必须是非负整数。": {
    en: "Task ID must be a non-negative integer.",
    ja: "タスク ID は0以上の整数にしてください。",
  },
  "部分节点未能清除记录，请刷新后重试。": {
    en: "Some agents could not clear records. Refresh and retry.",
    ja: "一部のノードで記録を削除できませんでした。更新して再試行してください。",
  },
  "清除请求已提交，正在刷新各节点记录。": {
    en: "Clear request submitted. Refreshing agent records.",
    ja: "削除を要求しました。各ノードの記録を更新中です。",
  },
  "（未完成节点：{value1}）": {
    en: " (incomplete agents: {value1})",
    ja: "（未完了ノード：{value1}）",
  },
  "重试已受理 {value1}，忽略 {value2}，失败 {value3}{value4}": {
    en: "Retry: {value1} accepted, {value2} ignored, {value3} failed{value4}",
    ja: "再試行：受理 {value1}件、無視 {value2}件、失敗 {value3}件{value4}",
  },
  "；不可达节点：{value1}": {
    en: "; unreachable agents: {value1}",
    ja: "；接続できないノード：{value1}",
  },
  未知: {
    en: "Unknown",
    ja: "不明",
  },
  异常记录: {
    en: "Exceptions",
    ja: "エラー記録",
  },
  "查看失败对象和降级记录，导出异常明细。": {
    en: "Review failed objects and fallback transfers; export exception records.",
    ja: "失敗オブジェクトとフォールバック転送の確認、エラー記録のエクスポート。",
  },
  异常记录类型: {
    en: "Exception type",
    ja: "エラー記録の種類",
  },
  "任务 ID": {
    en: "Task ID",
    ja: "タスク ID",
  },
  全部节点: {
    en: "All agents",
    ja: "すべての実行ノード",
  },
  迁移方向: {
    en: "Transfer direction",
    ja: "転送方向",
  },
  "端点 / 路径": {
    en: "Endpoint / Path",
    ja: "エンドポイント / パス",
  },
  源存储桶: {
    en: "Source bucket",
    ja: "転送元バケット",
  },
  目标存储桶: {
    en: "Destination bucket",
    ja: "転送先バケット",
  },
  每节点读取上限: {
    en: "Records per agent",
    ja: "ノードあたりの取得上限",
  },
  条: {
    en: "records",
    ja: "件",
  },
  应用筛选: {
    en: "Apply filters",
    ja: "絞り込む",
  },
  重置: {
    en: "Reset",
    ja: "リセット",
  },
  "节点清单读取失败，无法确认结果是否覆盖全部节点。": {
    en: "Unable to load the agent list. Results may not cover all agents.",
    ja: "ノード一覧を読み込めません。すべてのノードの結果が含まれるか確認できません。",
  },
  "部分节点未返回数据，当前结果不完整。": {
    en: "Some agents did not return data. Results are incomplete.",
    ja: "一部のノードからデータが返されませんでした。結果は不完全です。",
  },
  "不可达节点：{value1}": {
    en: "Unreachable agents: {value1}",
    ja: "接続できないノード：{value1}",
  },
  共查询到: {
    en: "Found",
    ja: "検索結果",
  },
  "条记录，当前加载": {
    en: "records; loaded",
    ja: "件、読み込み済み",
  },
  "条。可提高每节点读取上限或缩小筛选范围。": {
    en: "records. Increase the per-agent limit or narrow the filters.",
    ja: "件。ノードあたりの取得上限を増やすか、フィルターで絞り込んでください。",
  },
  "降级记录表示对象曾切换到备用传输方式。请查看对应任务状态确认结果。": {
    en: "Fallback records indicate that an object used an alternate transfer method. Check its task status for the outcome.",
    ja: "フォールバック記録は、オブジェクトの転送方法が代替方式に切り替わったことを示します。結果は対応するタスクの状態で確認してください。",
  },
  "{value1} 条记录{value2}": {
    en: "{value1} records{value2}",
    ja: "{value1}件の記録{value2}",
  },
  " · 已加载 {value1} 条": {
    en: " · {value1} loaded",
    ja: " · {value1}件読み込み済み",
  },
  读取失败: {
    en: "Unable to read",
    ja: "取得に失敗",
  },
  正在读取记录: {
    en: "Loading records",
    ja: "記録を読み込み中",
  },
  导出当前页: {
    en: "Export current page",
    ja: "現在のページをエクスポート",
  },
  导出已加载记录: {
    en: "Export loaded records",
    ja: "読み込み済みをエクスポート",
  },
  导出全部本地任务报告: {
    en: "Report for all local tasks",
    ja: "全ローカルタスクのレポート",
  },
  清除全部记录: {
    en: "Clear all records",
    ja: "すべての記録を削除",
  },
  "对象 / 路径": {
    en: "Object / Path",
    ja: "オブジェクト / パス",
  },
  任务与节点: {
    en: "Task and agent",
    ja: "タスクと実行ノード",
  },
  原因: {
    en: "Reason",
    ja: "原因",
  },
  记录时间: {
    en: "Recorded",
    ja: "記録日時",
  },
  操作: {
    en: "Action",
    ja: "操作",
  },
  "目标：": {
    en: "Destination: ",
    ja: "転送先：",
  },
  调度阶段: {
    en: "Scheduling",
    ja: "スケジューリング段階",
  },
  未提供原因: {
    en: "No reason provided",
    ja: "原因は記録されていません",
  },
  详情: {
    en: "Details",
    ja: "詳細",
  },
  重试任务: {
    en: "Retry task",
    ja: "タスクを再試行",
  },
  当前页无记录: {
    en: "No records on this page",
    ja: "このページに記録はありません",
  },
  暂无匹配记录: {
    en: "No matching records",
    ja: "一致する記録はありません",
  },
  "每个节点最多返回 1,000 条本地失败记录。请按任务或节点缩小筛选范围。": {
    en: "Each agent returns up to 1,000 local failure records. Filter by task or agent to narrow the results.",
    ja: "各ノードから最大1,000件のローカル失敗記録を取得します。タスクまたはノードで絞り込んでください。",
  },
  第一页: {
    en: "First page",
    ja: "最初のページ",
  },
  最后一页: {
    en: "Last page",
    ja: "最後のページ",
  },
  "报告包含全部本地任务，不受筛选影响。全部结束或停止后可导出，超过 1 万个请按任务导出。":
    {
      en: "The report includes all local tasks, regardless of filters. Export once all have finished or stopped. For more than 10,000 tasks, export individual reports.",
      ja: "フィルターに関係なく全ローカルタスクが対象です。すべて終了または停止してから出力してください。1万件を超える場合はタスクごとに出力してください。",
    },
  检查报告完整性: {
    en: "Check report completeness",
    ja: "レポートの完全性を確認",
  },
  "查看 report-metadata.json 的 complete 字段。报告不完整时，文件会列出原因，例如节点不可达或仍有对象未处理。":
    {
      en: "Check the complete field in report-metadata.json. If the report is incomplete, the file lists the reasons, such as unreachable agents or unprocessed objects.",
      ja: "report-metadata.json の complete を確認してください。レポートが不完全な場合は、接続できないノードや未処理のオブジェクトなどの理由も記載されます。",
    },
  清除全部: {
    en: "Clear all",
    ja: "すべて削除",
  },
  降级: {
    en: "fallback",
    ja: "フォールバック",
  },
  "记录？": {
    en: "records?",
    ja: "記録？",
  },
  "清除所有执行节点的记录，不受当前筛选条件限制。": {
    en: "Clear records on all agents, regardless of the current filters.",
    ja: "現在のフィルターに関係なく、すべての実行ノードの記録を削除します。",
  },
  "记录清除后无法恢复。": {
    en: "Cleared records cannot be restored.",
    ja: "削除した記録は復元できません。",
  },
  "清除范围也包括本地迁移产生的失败对象。": {
    en: "This also includes failed objects from local transfers.",
    ja: "ローカル転送で発生した失敗オブジェクトも削除対象に含まれます。",
  },
  "仅删除异常记录，不会重试迁移任务。请先导出需保留的记录。": {
    en: "Only exception records are deleted; tasks are not retried. Export any records you need first.",
    ja: "エラー記録のみ削除します。タスクは再試行しません。必要な記録は先にエクスポートしてください。",
  },
  确认清除全部: {
    en: "Confirm clear all",
    ja: "すべて削除する",
  },
  异常详情: {
    en: "Exception details",
    ja: "例外の詳細",
  },
  源存储连接: {
    en: "Source connection",
    ja: "転送元ストレージ接続",
  },
  目标存储连接: {
    en: "Destination connection",
    ja: "転送先ストレージ接続",
  },
  "逻辑 Key": {
    en: "Logical key",
    ja: "論理キー",
  },
  原因代码: {
    en: "Reason code",
    ja: "理由コード",
  },
  观测时间: {
    en: "Observed",
    ja: "観測日時",
  },
  目标已写入: {
    en: "Destination written",
    ja: "転送先への書き込み済み",
  },
  是: {
    en: "Yes",
    ja: "はい",
  },
  否: {
    en: "No",
    ja: "いいえ",
  },
  "子任务 ID": {
    en: "Subtask ID",
    ja: "子タスク ID",
  },
  本地路径: {
    en: "Local path",
    ja: "ローカルパス",
  },
  错误信息: {
    en: "Error message",
    ja: "エラーメッセージ",
  },
  错误代码: {
    en: "Error code",
    ja: "エラーコード",
  },
  "对象大小（字节）": {
    en: "Object size (bytes)",
    ja: "オブジェクトサイズ（バイト）",
  },
  失败阶段: {
    en: "Failure stage",
    ja: "失敗段階",
  },
  重试次数: {
    en: "Retry count",
    ja: "再試行回数",
  },
  时间戳: {
    en: "Timestamp",
    ja: "タイムスタンプ",
  },
  临时文件路径: {
    en: "Temporary file path",
    ja: "一時ファイルのパス",
  },
  "存储 ID": {
    en: "Storage ID",
    ja: "ストレージ ID",
  },
  关闭: {
    en: "Close",
    ja: "閉じる",
  },
  未记录: {
    en: "Not recorded",
    ja: "記録なし",
  },
  "HTTP 方法": {
    en: "HTTP method",
    ja: "HTTP メソッド",
  },
  "对象 Key": {
    en: "Object key",
    ja: "オブジェクトキー",
  },
  分片编号: {
    en: "Part number",
    ja: "パート番号",
  },
  尝试次数: {
    en: "Attempts",
    ja: "試行回数",
  },
  "HTTP 状态码": {
    en: "HTTP status code",
    ja: "HTTP ステータスコード",
  },
  错误码: {
    en: "Error code",
    ja: "エラーコード",
  },
  "请求 ID": {
    en: "Request ID",
    ja: "リクエスト ID",
  },
  "扩展请求 ID": {
    en: "Extended request ID",
    ja: "拡張リクエスト ID",
  },
  处理阶段: {
    en: "Handling stage",
    ja: "処理段階",
  },
  "后续记录未更新：{value1}": {
    en: "Unable to update subsequent records: {value1}",
    ja: "後続の記録を更新できません：{value1}",
  },
  返回执行节点: {
    en: "Back to agents",
    ja: "実行ノードに戻る",
  },
  调节详情: {
    en: "Adjustment details",
    ja: "調整の詳細",
  },
  刷新调节详情: {
    en: "Refresh adjustment details",
    ja: "調整の詳細を更新",
  },
  "缺少节点或事件 ID。": {
    en: "Agent or event ID is missing.",
    ja: "ノードまたはイベント ID が指定されていません。",
  },
  "本轮部分记录未保存，以下详情不完整。": {
    en: "Some records from this adjustment were not saved. Details are incomplete.",
    ja: "この調整の一部の記録が保存されていません。以下の詳細は不完全です。",
  },
  "节点已重启，以下为历史记录，无法据此判断当前恢复状态。": {
    en: "The agent has restarted. These historical records do not reflect its current recovery status.",
    ja: "ノードは再起動されています。以下は過去の記録であり、現在の回復状態を判断することはできません。",
  },
  "自动刷新已暂停，以下为最近一次读取结果。": {
    en: "Auto-refresh is paused. Showing the last retrieved data.",
    ja: "自動更新は一時停止中です。最後に取得した結果を表示しています。",
  },
  "该节点曾收到 OSS 限流响应（HTTP 503、429 或 SlowDown 等），已自动调整请求上限，最近读取时尚未恢复到目标。":
    {
      en: "This agent received storage throttling responses (HTTP 503, 429, SlowDown or similar) and automatically reduced its request limits. The last reading was still below the target.",
      ja: "このノードで OSS のスロットリング応答（HTTP 503、429、SlowDown など）を受信し、リクエスト上限を自動的に引き下げました。直近の取得時点では目標値まで回復していません。",
    },
  "本轮调节已结束。": {
    en: "This adjustment has ended.",
    ja: "この調整は終了しました。",
  },
  手动调整: {
    en: "Manual adjustment",
    ja: "手動調整",
  },
  触发本次降速的请求: {
    en: "Request that triggered the reduction",
    ja: "上限引き下げの契機となったリクエスト",
  },
  调整时间: {
    en: "Adjusted at",
    ja: "調整日時",
  },
  触发时间: {
    en: "Triggered at",
    ja: "発生日時",
  },
  "事件 ID": {
    en: "Event ID",
    ja: "イベント ID",
  },
  "仅记录到迁移处理阶段，未确定具体 HTTP 请求。": {
    en: "Only the transfer handling stage was recorded; the specific HTTP request is unknown.",
    ja: "転送の処理段階のみ記録されており、具体的な HTTP リクエストは特定されていません。",
  },
  "未记录触发请求详情。": {
    en: "Trigger request details were not recorded.",
    ja: "契機となったリクエストの詳細は記録されていません。",
  },
  触发条件: {
    en: "Trigger conditions",
    ja: "発動条件",
  },
  "节点 503 计数 / 阈值": {
    en: "Agent 503 count / threshold",
    ja: "ノードの503回数 / しきい値",
  },
  "限流响应 / 该类请求": {
    en: "Throttling responses / requests of this type",
    ja: "スロットリング応答 / この種類のリクエスト",
  },
  "{value1} / {value2}（{value3} 秒内）": {
    en: "{value1} / {value2} (within {value3} s)",
    ja: "{value1} / {value2}（{value3} 秒以内）",
  },
  降速条件: {
    en: "Reduction rule",
    ja: "引き下げ条件",
  },
  "至少 {value1} 次，且不低于该类请求的 {value2}%": {
    en: "At least {value1}, and at least {value2}% of requests of this type",
    ja: "{value1} 件以上、かつこの種類のリクエストの {value2}% 以上",
  },
  降速前单秒峰值: {
    en: "Peak one-second rate before reduction",
    ja: "引き下げ前の 1 秒間の最大レート",
  },
  降速方式: {
    en: "How the limit was lowered",
    ja: "引き下げ方法",
  },
  "降为原运行上限与降速前单秒峰值中较低者的 {value1}%": {
    en: "To {value1}% of the lower of the previous running limit and the peak one-second rate before reduction",
    ja: "以前の実行上限と引き下げ前の 1 秒間の最大レートのうち低い方の {value1}% に引き下げ",
  },
  "降为原运行上限的 {value1}%": {
    en: "To {value1}% of the previous running limit",
    ja: "以前の実行上限の {value1}% に引き下げ",
  },
  本次降幅: {
    en: "This reduction",
    ja: "今回の引き下げ",
  },
  "{change}（下降 {value1}%）": {
    en: "{change} (down {value1}%)",
    ja: "{change}（{value1}% 減）",
  },
  调整原因: {
    en: "Reason",
    ja: "調整の理由",
  },
  按新目标逐步提升: {
    en: "Rising to the new target",
    ja: "新しい目標へ段階的に引き上げ中",
  },
  逐步提升: {
    en: "Rising step",
    ja: "段階的な引き上げ",
  },
  已达到新目标: {
    en: "New target reached",
    ja: "新しい目標に到達",
  },
  "目标已调高（如修改 service.json 后重启），运行上限逐步提升；仍低于目标。未出现限流。":
    {
      en: "The target was raised (for example in service.json before a restart); the running limit rises in steps and is still below the target. No throttling occurred.",
      ja: "目標が引き上げられたため（例: service.json を変更して再起動）、実行上限を段階的に引き上げています。まだ目標を下回っています。スロットリングは発生していません。",
    },
  "运行上限已达到调高后的目标。": {
    en: "The running limit reached the raised target.",
    ja: "実行上限が引き上げ後の目標に到達しました。",
  },
  降速下限: {
    en: "Minimum limit",
    ja: "下限値",
  },
  "{value1} 次/秒（目标更低时保持目标）": {
    en: "{value1} requests/s (lower targets are preserved)",
    ja: "{value1}リクエスト/秒（目標値がさらに低い場合はその値を維持）",
  },
  恢复间隔: {
    en: "Recovery interval",
    ja: "回復間隔",
  },
  "{value1} 秒": {
    en: "{value1} seconds",
    ja: "{value1}秒",
  },
  每次恢复幅度: {
    en: "Increase per step",
    ja: "1回あたりの引き上げ率",
  },
  调整记录: {
    en: "Adjustment history",
    ja: "調整履歴",
  },
  定时恢复: {
    en: "Scheduled recovery",
    ja: "定期的な回復",
  },
  "正在加载…": {
    en: "Loading…",
    ja: "読み込み中…",
  },
  加载更多: {
    en: "Load more",
    ja: "さらに読み込む",
  },
  "保留原 Key": {
    en: "Keep original key",
    ja: "元のキーを維持",
  },
  替换源前缀: {
    en: "Replace source prefix",
    ja: "転送元プレフィックスを置換",
  },
  "指定目标 Key": {
    en: "Set destination key",
    ja: "転送先キーを指定",
  },
  "目标命名方式与迁移范围不匹配，请重新选择。": {
    en: "The naming rule does not match the transfer scope. Select another rule.",
    ja: "命名方式が転送範囲と一致しません。再選択してください。",
  },
  "请填写目标对象 Key。": {
    en: "Enter a destination object key.",
    ja: "転送先オブジェクトキーを入力してください。",
  },
  "请填写目标对象前缀。": {
    en: "Enter a destination object prefix.",
    ja: "転送先オブジェクトプレフィックスを入力してください。",
  },
  "替换源前缀需要填写源对象前缀。": {
    en: "Replacing the source prefix requires a source object prefix.",
    ja: "転送元プレフィックスの置換には転送元オブジェクトプレフィックスが必要です。",
  },
  "{value1} 必须是字符串。": {
    en: "{value1} must be a string.",
    ja: "{value1} は文字列にしてください。",
  },
  "prefix 与 sourceEndpoint.prefix 必须完全一致。": {
    en: "prefix must exactly match sourceEndpoint.prefix.",
    ja: "prefix は sourceEndpoint.prefix と完全に一致させてください。",
  },
  "objectKey 与 sourceEndpoint.objectKey 必须完全一致。": {
    en: "objectKey must exactly match sourceEndpoint.objectKey.",
    ja: "objectKey は sourceEndpoint.objectKey と完全に一致させてください。",
  },
  "子任务的 sourceEndpoint.prefix 需同时设置 prefixFilterEnabled:true，或改用顶层 prefix。":
    {
      en: "A subtask using sourceEndpoint.prefix must also set prefixFilterEnabled:true, or use the top-level prefix.",
      ja: "子タスクで sourceEndpoint.prefix を使用する場合は prefixFilterEnabled:true も設定するか、トップレベルの prefix を使用してください。",
    },
  "objectKey 与 prefix 不能同时填写。": {
    en: "objectKey and prefix are mutually exclusive.",
    ja: "objectKey と prefix は同時に指定できません。",
  },
  "keyMapping 必须是对象。": {
    en: "keyMapping must be an object.",
    ja: "keyMapping はオブジェクトにしてください。",
  },
  "keyMapping.mode 与迁移范围不匹配或不受支持。": {
    en: "keyMapping.mode is unsupported or does not match the transfer scope.",
    ja: "keyMapping.mode は未対応か、転送範囲と一致しません。",
  },
  "ADD_PREFIX 需要非空 targetPrefix。": {
    en: "ADD_PREFIX requires a non-empty targetPrefix.",
    ja: "ADD_PREFIX には空でない targetPrefix が必要です。",
  },
  "EXACT_KEY 需要单个源 objectKey 和非空 targetKey。": {
    en: "EXACT_KEY requires a single source objectKey and a non-empty targetKey.",
    ja: "EXACT_KEY には単一の転送元 objectKey と空でない targetKey が必要です。",
  },
  "REPLACE_PREFIX 的 sourcePrefix 必须与源 prefix 完全一致。": {
    en: "REPLACE_PREFIX sourcePrefix must exactly match the source prefix.",
    ja: "REPLACE_PREFIX の sourcePrefix は転送元の prefix と完全に一致させてください。",
  },
  "{value1} 不使用 {value2}，请移除此字段。": {
    en: "{value1} does not use {value2}. Remove this field.",
    ja: "{value1} では {value2} を使用しません。このフィールドを削除してください。",
  },
  不限速: {
    en: "Unlimited",
    ja: "制限なし",
  },
  带宽: {
    en: "Bandwidth",
    ja: "帯域幅",
  },
  "{value1} 自动调节后，上限已手动更新。": {
    en: "{value1}: limits were updated manually after automatic adjustment.",
    ja: "{value1}：自動調整後に上限が手動で更新されました。",
  },
  "{value1} 已恢复到目标上限。": {
    en: "{value1}: restored to the target limit.",
    ja: "{value1}：目標の上限まで回復しました。",
  },
  "{value1} 正在恢复请求上限。": {
    en: "{value1}: restoring request limits.",
    ja: "{value1}：リクエスト上限を回復中です。",
  },
  "{value1} 可能遭遇存储服务限速，已自动降低请求上限。": {
    en: "{value1}: possible storage throttling; request limits were reduced automatically.",
    ja: "{value1}：ストレージ側で制限された可能性があるため、リクエスト上限を自動的に引き下げました。",
  },
  "带宽上限需为 0.1–1,000,000 Mbps，或留空。": {
    en: "Bandwidth must be 0.1–1,000,000 Mbps, or left empty.",
    ja: "帯域幅上限は 0.1–1,000,000 Mbps にするか、空欄にしてください。",
  },
  "报告下载票据无效，请重试。": {
    en: "Invalid report download ticket. Please retry.",
    ja: "レポートのダウンロードチケットが無効です。再試行してください。",
  },
  任务报告下载: {
    en: "Task report download",
    ja: "タスクレポートのダウンロード",
  },
  "服务未返回报告文件，请重试。": {
    en: "The server did not return a report file. Please retry.",
    ja: "サーバーからレポートファイルが返されませんでした。再試行してください。",
  },
  "无法读取报告下载结果，请检查浏览器下载列表或重试。": {
    en: "Unable to read the download result. Check your browser downloads or retry.",
    ja: "ダウンロード結果を確認できません。ブラウザーのダウンロード一覧を確認するか、再試行してください。",
  },
  每节点: {
    en: "per agent",
    ja: "ノードごと",
  },
  任务总计: {
    en: "task total",
    ja: "タスク全体",
  },
  "请求上限（{value1}）": {
    en: "Request limit ({value1})",
    ja: "リクエスト上限（{value1}）",
  },
  "{value1} 次/秒": {
    en: "{value1} requests/s",
    ja: "{value1}リクエスト/秒",
  },
  "带宽上限（{value1}）": {
    en: "Bandwidth limit ({value1})",
    ja: "帯域幅上限（{value1}）",
  },
  "{operation} {count} 个任务？": {
    en: "{operation} {count} tasks?",
    ja: "{count}件のタスクを{operation}しますか？",
  },
  "LIST 请求还受扫描节点的 LIST 上限约束，上表未计入。": {
    en: "LIST requests are also bounded by the LIST limit of the node that scans, which this table does not include.",
    ja: "LIST リクエストはスキャンするノードの LIST 上限にも制限されます。この表には含まれていません。",
  },
  "以下统计仅包含最近 {count} 个任务，更早的任务未计入。": {
    en: "The statistics below cover only the {count} most recent tasks; earlier tasks are not counted.",
    ja: "以下の統計には直近の {count} 件のタスクのみが含まれ、それより前のタスクは含まれません。",
  },
  "已加载 {count} 个任务。统计仅包含最近一页。": {
    en: "Loaded {count} tasks. Statistics cover only the most recent page.",
    ja: "{count}件のタスクを読み込みました。統計には直近のページのみ含まれます。",
  },
  "{count} 个可选": {
    en: "{count} available",
    ja: "{count}件選択可能",
  },
  "无法获取存储桶列表：{error}。如有对应存储桶的访问权限，可直接填写名称。": {
    en: "Unable to fetch buckets: {error}. You can enter a bucket name directly if you have access.",
    ja: "バケット一覧を取得できません：{error}。アクセス権限がある場合は、バケット名を直接入力できます。",
  },
  "通过 {passed} / {total} 个节点配置。修改配置后需重新预检。": {
    en: "{passed} / {total} agents passed. Run preflight again after changing the configuration.",
    ja: "{total}台中{passed}台のノードが合格しました。設定を変更した場合は事前チェックを再実行してください。",
  },
  "{count} 条": {
    en: "{count} records",
    ja: "{count}件",
  },
  "共查询到 {total} 条记录，当前加载 {loaded} 条。可提高每节点读取上限或缩小筛选范围。":
    {
      en: "Found {total} records; loaded {loaded}. Increase the per-agent limit or narrow the filters.",
      ja: "全{total}件中{loaded}件を読み込みました。ノードあたりの取得上限を増やすか、フィルターで絞り込んでください。",
    },
  "清除全部降级记录？": {
    en: "Clear all fallback records?",
    ja: "フォールバック記録をすべて削除しますか？",
  },
  "清除全部失败记录？": {
    en: "Clear all failure records?",
    ja: "失敗記録をすべて削除しますか？",
  },

  "已迁移 {transferred} · 失败 {failed}": {
    en: "Transferred {transferred} · Failed {failed}",
    ja: "転送済み {transferred} · 失敗 {failed}",
  },
  "执行节点 {index}": {
    en: "Execution node {index}",
    ja: "実行ノード {index}",
  },
  "部分节点未返回数据，当前结果不完整。不可达节点：{nodes}": {
    en: "Some agents did not return data. Results are incomplete. Unreachable agents: {nodes}",
    ja: "一部のノードからデータが返されませんでした。結果は不完全です。接続できないノード：{nodes}",
  },
  "执行节点 {nodes} 离线，其未完成子任务的失败记录可能尚未上报，当前结果可能不完整。":
    {
      en: "Offline agents with unfinished subtasks: {nodes}. Failures of those subtasks may not be reported yet, so these results may be incomplete.",
      ja: "ノード {nodes} はオフラインです。未完了のサブタスクの失敗記録がまだ報告されていない可能性があり、結果は不完全な場合があります。",
    },
  "记录清除后无法恢复。清除范围也包括本地迁移产生的失败对象。仅删除异常记录，不会重试迁移任务。请先导出需保留的记录。":
    {
      en: "Cleared records cannot be restored. This includes failed objects from local transfers. Only exception records are deleted; tasks are not retried. Export any records you need first.",
      ja: "削除した記録は復元できません。ローカル転送の失敗オブジェクトも対象に含まれます。エラー記録のみ削除し、タスクは再試行しません。必要な記録は先にエクスポートしてください。",
    },
  "记录清除后无法恢复。仅删除异常记录，不会重试迁移任务。请先导出需保留的记录。":
    {
      en: "Cleared records cannot be restored. Only exception records are deleted; tasks are not retried. Export any records you need first.",
      ja: "削除した記録は復元できません。エラー記録のみ削除し、タスクは再試行しません。必要な記録は先にエクスポートしてください。",
    },
  "QPS 必须为 0 或 0.000001–1,000,000,000 之间的数值。": {
    en: "QPS must be 0 or between 0.000001 and 1,000,000,000.",
    ja: "QPS は 0、または 0.000001〜1,000,000,000 の範囲で指定してください。",
  },
  "requestLimits 必须是对象。": {
    en: "requestLimits must be an object.",
    ja: "requestLimits はオブジェクトで指定してください。",
  },
  "requestLimits.scope 必须为 CLUSTER 或 PER_NODE。": {
    en: "requestLimits.scope must be CLUSTER or PER_NODE.",
    ja: "requestLimits.scope は CLUSTER または PER_NODE を指定してください。",
  },
  选择执行节点: { en: "Select an execution node", ja: "実行ノードを選択" },
  "冲突处理、节点分发、时间与限速": {
    en: "Conflicts, node distribution, dates and limits",
    ja: "競合処理、ノード割り当て、日時と速度制限",
  },
  任务限速: { en: "Task limits", ja: "タスクの速度制限" },
  所有执行节点合计: {
    en: "Shared across execution nodes",
    ja: "全実行ノードの合計",
  },
  "任务限速已更新。": {
    en: "Task limits updated.",
    ja: "タスクの速度制限を更新しました。",
  },
  "已核对：任务限速已生效。": {
    en: "Verified: task limits are in effect.",
    ja: "確認済み：タスクの速度制限が適用されています。",
  },
  子任务筛选: { en: "Filter subtasks", ja: "サブタスクの絞り込み" },
  进行中: { en: "Active", ja: "進行中" },
  从头查看子任务: {
    en: "Show subtasks from the start",
    ja: "最初のサブタスクから表示",
  },
  暂无进行中的子任务: {
    en: "No active subtasks",
    ja: "進行中のサブタスクはありません",
  },
  向下滚动加载更多: {
    en: "Scroll down to load more",
    ja: "下にスクロールして続きを表示",
  },
  滚动到顶部: { en: "Scroll to top", ja: "先頭へ移動" },
  滚动到底部: { en: "Scroll to bottom", ja: "末尾へ移動" },
  "已加载全部 {count} 个子任务": {
    en: "All {count} subtasks loaded",
    ja: "全 {count} 件のサブタスクを表示中",
  },
  全部: { en: "All", ja: "すべて" },
  管理: { en: "Manage", ja: "管理" },
  比对结果保留规则: { en: "Comparison retention", ja: "比較結果の保存期限" },
  预计剩余: { en: "Time left", ja: "残り時間" },
  "剩余约 {duration}": { en: "~{duration} left", ja: "残り約 {duration}" },
  "{n} 秒": { en: "{n} s", ja: "{n} 秒" },
  "{n} 分钟": { en: "{n} min", ja: "{n} 分" },
  "{n} 小时": { en: "{n} h", ja: "{n} 時間" },
  "{n} 天": { en: "{n} d", ja: "{n} 日" },
  平均时长: { en: "Averaging period", ja: "平均間隔" },
  时间范围: { en: "Time range", ja: "期間" },
  "1 分钟均值": { en: "1 min avg", ja: "1 分平均" },
  "{n} 秒均值": { en: "{n} s avg", ja: "{n} 秒平均" },
  "最近 {n} 分钟": { en: "Last {n} min", ja: "直近 {n} 分" },
  "最近 {n} 小时": { en: "Last {n} h", ja: "直近 {n} 時間" },
  传输趋势: { en: "Transfer trends", ja: "転送の推移" },
  传输速度: { en: "Speed", ja: "転送速度" },
  已迁移对象: { en: "Copied", ja: "転送済み" },
  "{n} 个": { en: "{n}", ja: "{n} 件" },
  "{n} 次/秒": { en: "{n} req/s", ja: "{n} 回/秒" },
  请求速率: { en: "Request rate", ja: "リクエストレート" },
  不限: { en: "unlimited", ja: "無制限" },
  "次/秒": { en: "req/s", ja: "回/秒" },
  实时: { en: "Current", ja: "現在" },
  任务上限: { en: "Task limit", ja: "タスク上限" },
  生效上限: { en: "Effective limit", ja: "実効上限" },
  "执行节点信息无效，请重试。": {
    en: "Invalid execution node information. Try again.",
    ja: "実行ノード情報が無効です。再試行してください。",
  },
  加入中: { en: "Joining", ja: "参加中" },
  已失联: { en: "Disconnected", ja: "接続断" },
  "预检失败，请重试。": {
    en: "Preflight check failed. Try again.",
    ja: "事前チェックに失敗しました。再試行してください。",
  },
  "执行节点变更已提交。": {
    en: "Execution node change submitted.",
    ja: "実行ノードの変更を送信しました。",
  },
  "提交失败，请重试。": {
    en: "Submission failed. Try again.",
    ja: "送信に失敗しました。再試行してください。",
  },
  "正在完成握手与检查，加入后开始分配任务": {
    en: "Completing handshake and checks; work is assigned after it joins",
    ja: "ハンドシェイクとチェックを実行中です。参加後に作業が割り当てられます",
  },
  "{node} 的本地绝对路径": {
    en: "Absolute local path on {node}",
    ja: "{node} のローカル絶対パス",
  },
  预检通过: { en: "Preflight passed", ja: "事前チェックに合格しました" },
  与任务其他节点指向同一共享目录: {
    en: "Must point to the same shared directory as the task's other nodes",
    ja: "タスクの他のノードと同じ共有ディレクトリを指定してください",
  },
  "任务 #{id} 执行节点": {
    en: "Task #{id} execution nodes",
    ja: "タスク #{id} の実行ノード",
  },
  "读取执行节点…": {
    en: "Loading execution nodes…",
    ja: "実行ノードを読み込み中…",
  },
  "无法读取执行节点：{error}": {
    en: "Unable to load execution nodes: {error}",
    ja: "実行ノードを読み込めません: {error}",
  },
  当前任务不可调整执行节点: {
    en: "Execution nodes of this task cannot be changed",
    ja: "このタスクの実行ノードは変更できません",
  },
  当前节点: { en: "Current nodes", ja: "現在のノード" },
  "没有可添加的在线 Agent": {
    en: "No online Agents available to add",
    ja: "追加できるオンラインの Agent はありません",
  },
  暂不可添加: { en: "Cannot be added now", ja: "現在は追加できません" },
  至少保留一个执行节点: {
    en: "Keep at least one execution node",
    ja: "実行ノードを少なくとも 1 つ残してください",
  },
  预检: { en: "Preflight", ja: "事前チェック" },
  "请确认以下执行节点变更：": {
    en: "Confirm the following execution node change:",
    ja: "次の実行ノードの変更を確認してください:",
  },
  "变更将立即开始生效。": {
    en: "The change takes effect immediately.",
    ja: "変更はすぐに有効になります。",
  },
  "变更将在任务继续运行时生效。": {
    en: "The change takes effect when the task resumes.",
    ja: "変更はタスクの再開時に有効になります。",
  },
  平滑移出中: { en: "Leaving gracefully", ja: "段階的に除外中" },
  立即移出中: { en: "Removing now", ja: "即時除外中" },
  移出中: { en: "Leaving", ja: "除外中" },
  将移出: { en: "Will be removed", ja: "除外予定" },
  将保留: { en: "Will be kept", ja: "維持予定" },
  将添加: { en: "Will be added", ja: "追加予定" },
  撤销: { en: "Undo", ja: "元に戻す" },
  "撤销移出 {node}": {
    en: "Undo removing {node}",
    ja: "{node} の除外を元に戻す",
  },
  "撤销保留 {node}": {
    en: "Undo keeping {node}",
    ja: "{node} の維持を元に戻す",
  },
  "撤销添加 {node}": {
    en: "Undo adding {node}",
    ja: "{node} の追加を元に戻す",
  },
  保留: { en: "Keep", ja: "維持" },
  "保留 {node}": { en: "Keep {node}", ja: "{node} を維持" },
  改为立即移出: { en: "Remove now instead", ja: "すぐに除外に切り替え" },
  "改为立即移出 {node}": {
    en: "Remove {node} now instead",
    ja: "{node} をすぐに除外に切り替え",
  },
  取消加入: { en: "Cancel joining", ja: "参加を取り消す" },
  "取消加入 {node}": {
    en: "Cancel joining {node}",
    ja: "{node} の参加を取り消す",
  },
  移出: { en: "Remove", ja: "除外" },
  "移出 {node}": { en: "Remove {node}", ja: "{node} を除外" },
  待完成或移交: { en: "To finish or hand off", ja: "完了または引き継ぎ待ち" },
  带宽份额: { en: "Bandwidth share", ja: "帯域幅の割り当て" },
  请求份额: { en: "Request share", ja: "リクエストの割り当て" },
  需求: { en: "Demand", ja: "需要" },
  "按需（忙）": { en: "On demand (busy)", ja: "需要に応じて（ビジー）" },
  "空闲（已释放）": { en: "Idle (released)", ja: "アイドル（解放済み）" },
  等待任务节点确认降低后的带宽份额: {
    en: "Waiting for task nodes to apply their reduced bandwidth share",
    ja: "タスクノードが削減後の帯域幅の割り当てを適用するのを待っています",
  },
  "调整中：等待节点确认降额": {
    en: "Adjusting: waiting for the node to confirm its reduction",
    ja: "調整中：ノードによる削減の確認待ち",
  },
  扫描节点: { en: "Scanner node", ja: "スキャンノード" },
  "添加 Agent": { en: "Add Agent", ja: "Agent を追加" },
  "Agent 上线并完成注册后会出现在这里。": {
    en: "Agents appear here once they are online and registered.",
    ja: "Agent がオンラインになり登録されると、ここに表示されます。",
  },
  "在线 Agent 暂不满足加入条件，可在列表中查看原因。": {
    en: "No online Agent can join yet; open the list to see why.",
    ja: "参加条件を満たすオンラインの Agent はまだありません。理由は一覧で確認できます。",
  },
  "所有可添加的 Agent 都已选择。": {
    en: "Every Agent that can be added is selected.",
    ja: "追加できる Agent はすべて選択済みです。",
  },
  "{count} 个在线 Agent 可添加。": {
    en: "Online Agents that can be added: {count}",
    ja: "追加できるオンラインの Agent: {count}",
  },
  移出方式: { en: "Removal mode", ja: "除外方法" },
  "平滑移出（推荐）": {
    en: "Remove gracefully (recommended)",
    ja: "段階的に除外（推奨）",
  },
  平滑移出: { en: "Remove gracefully", ja: "段階的に除外" },
  立即移出: { en: "Remove now", ja: "すぐに除外" },
  正在传输的子任务完成后离开: {
    en: "Leaves after its running subtasks finish",
    ja: "実行中のサブタスクが完了してから離脱します",
  },
  正在传输的子任务转给其他节点继续: {
    en: "Running subtasks continue on other nodes",
    ja: "実行中のサブタスクは他のノードで続行されます",
  },
  当前任务不支持立即移出: {
    en: "This task does not support immediate removal",
    ja: "このタスクはすぐに除外できません",
  },
  "添加 {count} 个节点": {
    en: "Add {count} nodes",
    ja: "{count} 個のノードを追加",
  },
  "移出 {count} 个节点": {
    en: "Remove {count} nodes",
    ja: "{count} 個のノードを除外",
  },
  "保留 {count} 个节点": {
    en: "Keep {count} nodes",
    ja: "{count} 個のノードを維持",
  },
  提交变更: { en: "Submit change", ja: "変更を送信" },
  预览变更: { en: "Review change", ja: "変更を確認" },
  选择要添加或移出的节点: {
    en: "Choose nodes to add or remove",
    ja: "追加または除外するノードを選択してください",
  },
  填写新节点的本地绝对路径后才能继续: {
    en: "Enter the absolute local path for each new node to continue",
    ja: "続行するには、新しいノードのローカル絶対パスを入力してください",
  },
  "正在预检…": { en: "Running preflight check…", ja: "事前チェック中…" },
  预检通过后才能继续: {
    en: "Pass the preflight check to continue",
    ja: "続行するには事前チェックに合格してください",
  },
  "待提交：{changes}": { en: "Pending: {changes}", ja: "未送信: {changes}" },
  "上一次节点变更仍在进行中。完成前只能取消加入中的节点、保留正在移出的节点，或把平滑移出改为立即移出。":
    {
      en: "A previous node change is still in progress. Until it finishes you can only cancel a joining node, keep a leaving node, or switch a graceful removal to remove now.",
      ja: "前回のノード変更がまだ進行中です。完了するまでは、参加中のノードの取り消し、除外中のノードの維持、または段階的な除外からすぐに除外への切り替えのみ行えます。",
    },
  添加: { en: "Add", ja: "追加" },
  "保留（取消移出）": {
    en: "Keep (cancel removal)",
    ja: "維持（除外を取り消す）",
  },
  "移出（{mode}）": { en: "Remove ({mode})", ja: "除外（{mode}）" },
  返回修改: { en: "Back to edit", ja: "編集に戻る" },
  // Scan state and removal progress in the node dialog.
  扫描已完成: { en: "Scan complete", ja: "スキャン完了" },
  "正在移交扫描，从 Master 保存的断点继续": {
    en: "Handing over the scan; it continues from the Master's checkpoint",
    ja: "スキャンを引き継ぎ中です。Master が保存したチェックポイントから続行します",
  },
  "原扫描节点已退出，其他节点将从 Master 保存的断点接管扫描": {
    en: "The scanning node has left; another node takes over the scan from the Master's checkpoint",
    ja: "スキャンノードが離脱しました。別のノードが Master のチェックポイントからスキャンを引き継ぎます",
  },
  "节点离线，执行租约到期后离开，其任务由其他节点继续": {
    en: "Offline; it leaves when its execution lease expires and its work continues on the other nodes",
    ja: "オフラインです。実行リースの期限切れ後に離脱し、作業は他のノードで続行されます",
  },
  "其余节点版本较旧，无法接续此扫描；任一节点升级后自动继续": {
    en: "The remaining nodes are too old to continue this scan; it continues once one is upgraded",
    ja: "残りのノードはバージョンが古いため、このスキャンを引き継げません。いずれかのノードをアップグレードすると自動的に続行します",
  },
  扫描进度: { en: "Scan progress", ja: "スキャンの進捗" },
  平均查询耗时: { en: "Mean lookup time", ja: "平均照会時間" },
  "{ms} 毫秒": { en: "{ms} ms", ja: "{ms} ミリ秒" },
  扫描重启后从零计: {
    en: "Counted from zero after a scan restart",
    ja: "スキャンが再開されると 0 から数え直します",
  },
  "正在读取名称，已读取 {n} 个": {
    en: "Reading names: {n} read",
    ja: "名前を読み取り中：{n} 件",
  },
  "正在读取名称，已读取 {n} 个，用时 {d}": {
    en: "Reading names: {n} read in {d}",
    ja: "名前を読み取り中：{n} 件、{d} 経過",
  },
  "边读边检查：已读取 {n}，已检查 {x}": {
    en: "Reading and examining: {n} read, {x} examined",
    ja: "読み取りながら確認中：読み取り {n} 件、確認 {x} 件",
  },
  "边读边检查：已读取 {n}，已检查 {x}，用时 {d}": {
    en: "Reading and examining: {n} read, {x} examined, {d} elapsed",
    ja: "読み取りながら確認中：読み取り {n} 件、確認 {x} 件、{d} 経過",
  },
  "已检查 {examined} 项": {
    en: "{examined} entries examined",
    ja: "{examined} 件を確認",
  },
  "当前目录：{path}，{detail}": {
    en: "Current directory: {path}, {detail}",
    ja: "現在のディレクトリ：{path}、{detail}",
  },
  当前目录: { en: "Current directory", ja: "現在のディレクトリ" },
  已检查条目: { en: "Entries examined", ja: "確認したエントリ" },
  "第 {x} 项，共 {y} 项": { en: "Entry {x} of {y}", ja: "{y} 件中 {x} 件目" },
  "截至 {time}（{age}前）": {
    en: "As of {time} ({age} ago)",
    ja: "{time} 時点（{age}前）",
  },
  源目录: { en: "Source directory", ja: "転送元ディレクトリ" },
  "此前已发现 {n} 项，未重复检查": {
    en: "Skipped {n} entries found earlier",
    ja: "発見済みの {n} 件は再確認を省略しました",
  },
  "其中 {n} 项此前已发现，未再次检查": {
    en: "Already found and not examined again: {n}",
    ja: "うち {n} 件は発見済みのため、再確認していません",
  },
  "{n} 项在检查前已被删除，已跳过": {
    en: "Deleted before examination and skipped: {n}",
    ja: "{n} 件は確認前に削除されていたため、スキップしました",
  },
  "源端请求已等待 {d}": {
    en: "A source request has been waiting for {d}",
    ja: "転送元へのリクエストが {d} 応答待ちです",
  },
  本地文件操作已达限速: {
    en: "Local file operations are rate-limited",
    ja: "ローカルファイル操作の制限に達しました",
  },
  "源存储已有 {d} 未响应": {
    en: "The source storage has not responded for {d}",
    ja: "転送元ストレージから {d} 応答がありません",
  },
  正在等待本节点的本地文件操作限制: {
    en: "Waiting for this node's local file operation limit",
    ja: "このノードのローカルファイル操作の上限を待っています",
  },
  正在保存扫描结果: {
    en: "Saving scan results",
    ja: "スキャン結果を保存しています",
  },
  "{d}内无新进展": {
    en: "No progress for {d}",
    ja: "{d} 進捗がありません",
  },
  "已有 {d} 没有新进展": {
    en: "No progress for {d}",
    ja: "{d} 進捗がありません",
  },
  "扫描节点版本较旧，不提供实时扫描进度": {
    en: "The scanning node is too old to report live scan progress",
    ja: "スキャンノードのバージョンが古いため、リアルタイムのスキャンの進捗を表示できません",
  },
  "原始错误：{detail}": {
    en: "Original error: {detail}",
    ja: "元のエラー：{detail}",
  },
  "无法解析主机名 {host}。如果它是“存储桶名.Endpoint 主机名”，说明连接使用了 Virtual-hosted 寻址，自建 S3（MinIO、SeaweedFS、Ceph 等）请把存储连接的寻址方式改为 Path-style；否则请检查 Endpoint 地址和执行节点的 DNS 设置。":
    {
      en: 'The host name {host} cannot be resolved. If it is "bucket.endpoint host", the connection uses virtual-hosted addressing: for self-hosted S3 (MinIO, SeaweedFS, Ceph) set the storage connection\'s addressing to Path-style. Otherwise check the endpoint address and the DNS settings of the execution node.',
      ja: "ホスト名 {host} を解決できません。「バケット名.エンドポイントのホスト名」の形式であれば、接続は仮想ホスト形式を使用しています。セルフホストの S3（MinIO、SeaweedFS、Ceph など）では、ストレージ接続のアドレス指定を Path-style にしてください。それ以外の場合は、エンドポイントのアドレスと実行ノードの DNS 設定を確認してください。",
    },
  "{host} 关闭了连接（EOF）。请检查 Endpoint 地址、端口和协议（http 或 https）；自建 S3 请确认存储连接的寻址方式为 Path-style。":
    {
      en: "{host} closed the connection (EOF). Check the endpoint address, port and protocol (http or https); for self-hosted S3, make sure the storage connection uses path-style addressing.",
      ja: "{host} が接続を閉じました（EOF）。エンドポイントのアドレス、ポート、プロトコル（http または https）を確認してください。セルフホストの S3 では、ストレージ接続のアドレス指定が Path-style であることを確認してください。",
    },
  "{host} 拒绝了连接，请检查 Endpoint 地址和端口，并确认存储服务已启动。": {
    en: "{host} refused the connection. Check the endpoint address and port, and that the storage service is running.",
    ja: "{host} が接続を拒否しました。エンドポイントのアドレスとポート、ストレージサービスが起動していることを確認してください。",
  },
  "与 {host} 的连接被重置，请检查 Endpoint 协议（http 或 https）、端口以及代理或防火墙。":
    {
      en: "The connection to {host} was reset. Check the endpoint protocol (http or https), the port, and any proxy or firewall.",
      ja: "{host} との接続がリセットされました。エンドポイントのプロトコル（http または https）、ポート、プロキシやファイアウォールを確認してください。",
    },
  "连接 {host} 超时，请检查执行节点到 Endpoint 的网络和防火墙。": {
    en: "The connection to {host} timed out. Check the network and firewall between the execution node and the endpoint.",
    ja: "{host} への接続がタイムアウトしました。実行ノードとエンドポイントの間のネットワークとファイアウォールを確認してください。",
  },
  "无法验证 {host} 的 TLS 证书，请使用执行节点信任的证书，或确认 Endpoint 是否应使用 http。":
    {
      en: "The TLS certificate of {host} cannot be verified. Use a certificate the execution node trusts, or check whether the endpoint should use http.",
      ja: "{host} の TLS 証明書を検証できません。実行ノードが信頼する証明書を使用するか、エンドポイントで http を使うべきか確認してください。",
    },
  "访问被拒绝：凭据没有执行此操作的权限，请检查存储桶权限。": {
    en: "Access denied: the credentials lack permission for this operation. Check the bucket permissions.",
    ja: "アクセスが拒否されました。認証情報にこの操作の権限がありません。バケットの権限を確認してください。",
  },
  "存储桶需要通过 Endpoint {endpoint} 访问，这通常是该存储桶所在地域的 Endpoint。如需迁移此存储桶，请使用该 Endpoint 创建存储连接。":
    {
      en: "The bucket must be accessed through endpoint {endpoint}, usually the endpoint of the region the bucket is in. To migrate this bucket, create a storage connection with that endpoint.",
      ja: "このバケットにはエンドポイント {endpoint} でアクセスする必要があります。通常はバケットのあるリージョンのエンドポイントです。このバケットを転送するには、このエンドポイントでストレージ接続を作成してください。",
    },
  "存储桶需要通过另一个 Endpoint 访问，通常是该存储桶所在地域的 Endpoint。如需迁移此存储桶，请使用该地域的 Endpoint 创建存储连接。":
    {
      en: "The bucket must be accessed through another endpoint, usually the endpoint of the region the bucket is in. To migrate this bucket, create a storage connection with that region's endpoint.",
      ja: "このバケットには別のエンドポイント（通常はバケットのあるリージョンのエンドポイント）でアクセスする必要があります。このバケットを転送するには、そのリージョンのエンドポイントでストレージ接続を作成してください。",
    },
  "存储桶不存在，请检查存储桶名称和 Endpoint。": {
    en: "The bucket does not exist. Check the bucket name and the endpoint.",
    ja: "バケットが存在しません。バケット名とエンドポイントを確認してください。",
  },
  "Access Key 不存在，请检查存储连接的 Access Key。": {
    en: "The Access Key does not exist. Check the storage connection's Access Key.",
    ja: "Access Key が存在しません。ストレージ接続の Access Key を確認してください。",
  },
  "签名不匹配，请检查存储连接的 Secret Key 和签名版本。": {
    en: "Signature mismatch. Check the storage connection's Secret Key and signature version.",
    ja: "署名が一致しません。ストレージ接続の Secret Key と署名バージョンを確認してください。",
  },
  // Live progress from some nodes only (liveProgress PARTIAL).
  "执行节点 {nodes} 暂未上报实时进度：已迁移数据不含其正在传输的部分，速度暂时未知。":
    {
      en: "No live progress from {nodes}: the data transferred leaves out what is in flight there, and the speed is unknown for now.",
      ja: "ノード {nodes} からリアルタイムの進捗が届いていません。転送済みデータには、そのノードが転送中の分は含まれず、速度は現在不明です。",
    },
  "执行节点 {nodes} 未响应，其文件进度暂未更新": {
    en: "No reply from {nodes}; file progress there is not up to date",
    ja: "ノード {nodes} が応答しないため、そのファイルの進捗は更新されていません",
  },
  // Causes of failed objects (objectErrorSummary in src/lib/storageErrors.ts).
  "源对象为归档存储，需先解冻再重试。": {
    en: "The source object is archived. Restore it before retrying.",
    ja: "転送元オブジェクトはアーカイブされています。復元してから再試行してください。",
  },
  "存储服务持续限流，请调低任务的请求上限后重试。": {
    en: "The storage service kept throttling requests. Lower the task's request limits, then retry.",
    ja: "ストレージサービスがリクエストを制限し続けました。タスクのリクエスト上限を下げてから再試行してください。",
  },
  "{host} 在传输中关闭了连接（EOF）。可在存储恢复后重试失败对象；若反复出现，请检查存储前端代理或负载均衡的超时设置。":
    {
      en: "{host} closed the connection during the transfer (EOF). Retry the failed objects once the storage is available; if this keeps happening, check the timeouts of any proxy or load balancer in front of the storage.",
      ja: "{host} が転送中に接続を閉じました（EOF）。ストレージの復旧後に失敗したオブジェクトを再試行してください。繰り返し発生する場合は、ストレージの前段にあるプロキシやロードバランサーのタイムアウト設定を確認してください。",
    },
  "与 {host} 的连接在传输中被重置。可在存储恢复后重试失败对象；若反复出现，请检查存储前端代理、负载均衡或防火墙的设置。":
    {
      en: "The connection to {host} was reset during the transfer. Retry the failed objects once the storage is available; if this keeps happening, check any proxy, load balancer or firewall in front of the storage.",
      ja: "{host} との接続が転送中にリセットされました。ストレージの復旧後に失敗したオブジェクトを再試行してください。繰り返し発生する場合は、ストレージの前段にあるプロキシ、ロードバランサー、ファイアウォールの設定を確認してください。",
    },
  // Runtime messages from the Master (src/lib/runtimeMessages.ts).
  "错误详情：{detail}": { en: "Details: {detail}", ja: "詳細：{detail}" },
  "节点离线，重新连接并完成或移交其任务后离开": {
    en: "Offline; it leaves after it reconnects and finishes or hands off its work",
    ja: "オフラインです。再接続して作業を完了または引き渡した後に離脱します",
  },
  "等待不可用节点 {node} 的执行租约到期": {
    en: "Waiting for the execution lease of unavailable node {node} to expire",
    ja: "利用できないノード {node} の実行リースの期限切れを待っています",
  },
  "执行节点 {node} 暂时没有空位接收更多未完成的子任务（已停止任务的子任务在删除前也计入），有空位后继续下发":
    {
      en: "Agent {node} has no room for more unfinished child tasks for now (stopped tasks count until deleted); more work is sent as room frees",
      ja: "Agent {node} には、未完了のサブタスクを受け入れる空きが今はありません（停止したタスクのサブタスクも削除するまで数えます）。空きができると続きを配布します",
    },
  "等待扫描节点 {node} 重新连接；已分配的子任务仍保留在原节点": {
    en: "Waiting for scanning node {node} to reconnect; assigned subtasks stay on their nodes",
    ja: "スキャンノード {node} の再接続を待っています。割り当て済みのサブタスクは元のノードに残ります",
  },
  "等待升级后的执行节点接续扫描；其余节点版本较旧，无法接续此扫描": {
    en: "Waiting for an upgraded Agent to continue the scan; the remaining nodes are too old to resume it",
    ja: "アップグレードされた実行ノードがスキャンを引き継ぐのを待っています。残りのノードはバージョンが古いため、このスキャンを引き継げません",
  },
  "等待扫描节点 {node} 恢复可用；已分配的子任务仍保留在原节点": {
    en: "Waiting for scanning node {node} to become available; assigned subtasks stay on their nodes",
    ja: "スキャンノード {node} が利用可能になるのを待っています。割り当て済みのサブタスクは元のノードに残ります",
  },
  等待不可用节点的执行租约到期: {
    en: "Waiting for an unavailable node's execution lease to expire",
    ja: "利用できないノードの実行リースの期限切れを待っています",
  },
  "等待扫描节点重新连接；已分配的子任务仍保留在原节点": {
    en: "Waiting for the scanning node to reconnect; assigned subtasks stay on their nodes",
    ja: "スキャンノードの再接続を待っています。割り当て済みのサブタスクは元のノードに残ります",
  },
  等待所有任务节点确认恢复: {
    en: "Waiting for all task nodes to confirm the resume",
    ja: "すべてのタスクノードによる再開の確認を待っています",
  },
  该节点已永久退出此任务: {
    en: "This node has permanently left the task",
    ja: "このノードはタスクから完全に離脱しました",
  },
  该节点在此任务中的执行权已收回: {
    en: "This node's authority for the task has been revoked",
    ja: "このノードのタスク実行権は取り消されました",
  },
  "节点的执行租约已过期，正在重新授权": {
    en: "The node's execution lease expired; granting a new one",
    ja: "ノードの実行リースが期限切れになりました。再付与しています",
  },
  "执行节点 {node} 不可用，已分配的工作仍保留在该节点：{reason}": {
    en: "Agent {node} is unavailable; its assigned work stays on it: {reason}",
    ja: "Agent {node} を利用できません。割り当て済みの作業はこのノードに残ります：{reason}",
  },
  "执行节点 {node} 正在更新，已分配的工作仍保留在该节点": {
    en: "Agent {node} is updating; its assigned work stays on it",
    ja: "Agent {node} は更新中です。割り当て済みの作業はこのノードに残ります",
  },
  "无法隔离待移出的执行节点 {node}：{reason}": {
    en: "Agent {node} could not be fenced for removal: {reason}",
    ja: "除外する Agent {node} を隔離できません：{reason}",
  },
  "执行节点 {node} 的限速未生效：{reason}": {
    en: "Agent {node} did not apply the task limits: {reason}",
    ja: "Agent {node} にタスクの制限が適用されていません：{reason}",
  },
  "执行节点 {node} 无法验证原共享目录：{reason}": {
    en: "Agent {node} cannot verify the original shared directory: {reason}",
    ja: "Agent {node} は元の共有ディレクトリを検証できません：{reason}",
  },
  等待所有任务节点验证共享目录: {
    en: "Waiting for every task node to verify the shared directory",
    ja: "すべてのタスクノードによる共有ディレクトリの検証を待っています",
  },
  原共享目录尚未验证: {
    en: "The original shared directory has not been verified",
    ja: "元の共有ディレクトリはまだ検証されていません",
  },
  没有可用于验证共享目录的节点: {
    en: "No node is available to verify the shared directory",
    ja: "共有ディレクトリを検証できるノードがありません",
  },
  "Master 正在停止": {
    en: "The Master is stopping",
    ja: "Master を停止しています",
  },
  请求超时: {
    en: "The request timed out",
    ja: "リクエストがタイムアウトしました",
  },
  请求已取消: {
    en: "The request was cancelled",
    ja: "リクエストはキャンセルされました",
  },
  "时间按服务端时区（{zone}）解释。": {
    en: "Times use the server time zone ({zone}).",
    ja: "時刻はサーバーのタイムゾーン（{zone}）で解釈します。",
  },
  // A time filter at the offset the Master read it in (src/lib/filterTime.ts).
  "{time}（{zone}）": {
    en: "{time} ({zone})",
    ja: "{time}（{zone}）",
  },
  "对象存储之间迁移失败的对象。": {
    en: "Objects that failed to transfer between object storages.",
    ja: "オブジェクトストレージ間で転送に失敗したオブジェクト。",
  },
  "与执行节点本地目录之间迁移失败的文件。": {
    en: "Files that failed to transfer to or from an execution node's local directory.",
    ja: "実行ノードのローカルディレクトリとの間で転送に失敗したファイル。",
  },
  处理状态: {
    en: "Resolution",
    ja: "対応状況",
  },
  未解决: {
    en: "Unresolved",
    ja: "未解決",
  },
  "已解决（已恢复或已跳过）": {
    en: "Resolved (recovered or skipped)",
    ja: "解決済み（回復またはスキップ）",
  },
  "另 {count} 个节点": {
    en: "{count} more nodes",
    ja: "ほか {count} 台のノード",
  },
  比对: { en: "Compare", ja: "比較" },
  上次比对: { en: "Last comparison", ja: "前回の比較" },
  "开始于 {time}": { en: "Started {time}", ja: "開始 {time}" },
  "仅核对源对象，不含目标端多出的对象。": {
    en: "Source only. Extra destination objects are excluded.",
    ja: "転送先だけのオブジェクトは対象外です。",
  },
  "{objects} 个源对象 · {targets} 个目标": {
    en: "Source objects ({objects}) · Destinations ({targets})",
    ja: "転送元 {objects} 件 · 転送先 {targets} 件",
  },
  "仅比较大小，可能漏掉同大小的内容改动。": {
    en: "Size-only checks can miss changes to files of the same size.",
    ja: "サイズだけの比較では、同じサイズの内容変更を検出できません。",
  },
  比对源和目标: {
    en: "Compare source and target",
    ja: "転送元と転送先を比較",
  },
  "先添加执行节点和存储连接，再创建迁移任务。": {
    en: "Add an execution node and storage connections, then create a migration task.",
    ja: "実行ノードとストレージ接続を追加してから、移行タスクを作成してください。",
  },
  开始使用: {
    en: "Getting started",
    ja: "はじめに",
  },
  // Task limits saved while some of the task's nodes are not connected.
  "任务限速已保存；未连接的执行节点重新连接后自动应用。": {
    en: "Task limits saved; nodes that are not connected apply them when they reconnect.",
    ja: "タスクの速度制限を保存しました。接続されていない実行ノードは、再接続すると自動で適用します。",
  },
  "未连接的执行节点会在重新连接后自动应用此限速：{nodes}": {
    en: "Nodes that are not connected apply these limits when they reconnect: {nodes}",
    ja: "接続されていない実行ノードは、再接続すると自動でこの速度制限を適用します: {nodes}",
  },
};
