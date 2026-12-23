export const comparisonMessages: Record<string, { en: string; ja: string }> = {
  查看进度: { en: "View progress", ja: "進捗を表示" },
  重新比对: { en: "Compare again", ja: "再比較" },
  有差异: { en: "Differences", ja: "差分あり" },
  批量比对: { en: "Batch comparison", ja: "一括比較" },
  "{tasks} 个任务 · {targets} 个目标": {
    en: "Tasks ({tasks}) · Destinations ({targets})",
    ja: "タスク {tasks} 件 · 転送先 {targets} 件",
  },
  "跳过 {ids} · {reason}": {
    en: "Skipped {ids} · {reason}",
    ja: "{ids} をスキップ · {reason}",
  },
  无在线执行节点: {
    en: "No online nodes",
    ja: "オンラインの実行ノードがありません",
  },
  任务未完成: { en: "Task incomplete", ja: "タスク未完了" },
  补传清单不完整或仍在变更: {
    en: "Recovery assignments are incomplete or changing",
    ja: "再転送先の割り当てが不完全か、変更中です",
  },
  暂不支持比对: { en: "Comparison unavailable", ja: "比較対象外" },
  节点离线: { en: "Node offline", ja: "ノードがオフラインです" },
  "{n} 个目标": { en: "Destinations ({n})", ja: "転送先 {n} 件" },
  "请在比对历史中核对提交结果。": {
    en: "Check comparison history to see if the batch started.",
    ja: "一括比較の開始状況を比較履歴で確認してください。",
  },
  更多设置: { en: "More options", ja: "詳細設定" },
  默认: { en: "Default", ja: "既定値" },
  批量记录: { en: "Batches", ja: "一括比較の履歴" },
  "已结束 {done} / {total}": {
    en: "Finished {done} / {total}",
    ja: "終了 {done} / {total}",
  },
  取消排队: { en: "Cancel queued checks", ja: "待機中の比較をキャンセル" },
  显示全部: { en: "Show all", ja: "すべて表示" },
  "仅看差异和未核对项（{count}）": {
    en: "Differences and unverified ({count})",
    ja: "差異・未確認のみ（{count}）",
  },
  "尚未开始的比对将取消，已开始的比对会继续。": {
    en: "Pending comparisons will be canceled. Running comparisons will continue.",
    ja: "待機中の比較をキャンセルします。実行中の比較は続行されます。",
  },
  返回: { en: "Back", ja: "戻る" },
  "任务 #{id} · 原目标": {
    en: "Task #{id} · Original destination",
    ja: "タスク #{id} · 元の転送先",
  },
  "任务 #{id} · 补传 #{target}": {
    en: "Task #{id} · Recovery #{target}",
    ja: "タスク #{id} · 再転送 #{target}",
  },
  "任务 #{id} · 共享目录": {
    en: "Task #{id} · Shared directory",
    ja: "タスク #{id} · 共有ディレクトリ",
  },
  "任务 #{id} · {n} 个目标": {
    en: "Task #{id} · Destinations ({n})",
    ja: "タスク #{id} · 転送先 {n} 件",
  },
  比对全部目标: { en: "Compare all destinations", ja: "すべての転送先を比較" },
  "未验证共享目录。请手动选择节点，结果仅代表该节点可见的文件。": {
    en: "Shared storage was not verified. Select a node. Only files visible to that node are checked.",
    ja: "共有ディレクトリを検証していません。ノードを選んでください。そのノードから見えるファイルだけを比較します。",
  },
  "节点离线，无法确认比对结果。": {
    en: "Node offline. Results unverified.",
    ja: "ノードがオフラインのため未確認です。",
  },
  "请升级执行节点后重试。": {
    en: "Upgrade the node and retry.",
    ja: "実行ノードを更新して再試行してください。",
  },
  "节点正在执行其他比对。": {
    en: "This node is running another comparison.",
    ja: "このノードで別の比較を実行中です。",
  },
  "补传分配已变化，请刷新。": {
    en: "Recovery assignments changed. Refresh to continue.",
    ja: "再転送の割り当てが変わりました。再読み込みしてください。",
  },
  "请检查存储连接。": {
    en: "Check the storage connection.",
    ja: "ストレージ接続を確認してください。",
  },
  "未核对全部分配对象，请查看结果。": {
    en: "Some assigned objects could not be verified. Review the results.",
    ja: "一部の割り当て済みオブジェクトを確認できません。結果を確認してください。",
  },
  "结果仅代表当前节点。": {
    en: "Results cover this node only.",
    ja: "結果はこのノードに限られます。",
  },
  "比对已中止。": { en: "Comparison stopped.", ja: "比較を中止しました。" },
  "节点未返回结果，请核对状态。": {
    en: "The node did not respond. Check its status.",
    ja: "ノードが応答しません。状態を確認してください。",
  },
  "无法读取比对结果。": {
    en: "Comparison results are unavailable.",
    ja: "比較結果を取得できません。",
  },
  等待比对: { en: "Queued", ja: "比較待ち" },
  比对中: { en: "Comparing", ja: "比較中" },
  仅当前节点: { en: "This node only", ja: "このノードのみ" },
  未核对: { en: "Unverified", ja: "未確認" },
  "{n} 个差异": { en: "Differences ({n})", ja: "差異 {n} 件" },
  大小一致: { en: "Sizes match", ja: "サイズ一致" },
  元数据一致: { en: "Metadata matches", ja: "メタデータ一致" },
  内容一致: { en: "Content matches", ja: "内容一致" },
  原目标: { en: "Original", ja: "元の転送先" },
  "补传 #{id}": { en: "Recovery #{id}", ja: "再転送 #{id}" },
  查看结果: { en: "View results", ja: "結果を表示" },
  核对状态: { en: "Check status", ja: "状態を確認" },
  刷新节点: { en: "Refresh nodes", ja: "ノードを更新" },
  "SHA-256 会读取两端内容，可能产生流量费用。": {
    en: "SHA-256 reads data on both sides. Transfer fees may apply.",
    ja: "SHA-256 は両側のデータを読み取るため、通信料金が発生する場合があります。",
  },
  "URL 和对应 Key": { en: "URLs and keys", ja: "URL と対応するキー" },
  "URL 清单（{count} 条）": {
    en: "URL list ({count})",
    ja: "URL リスト（{count} 件）",
  },
  "{count} 条筛选条件": {
    en: "Filters ({count})",
    ja: "フィルター {count} 件",
  },
  仅比较大小: { en: "Size only", ja: "サイズのみ" },
  存储桶: { en: "Bucket", ja: "バケット" },
  "大小一致，未校验内容。": {
    en: "Sizes match. Content was not checked.",
    ja: "サイズは一致しています。内容は未検証です。",
  },
  "仅限公开地址，请勿填写凭据或签名链接。": {
    en: "Use public URLs without credentials or signatures.",
    ja: "認証情報や署名を含まない公開 URL を指定してください。",
  },
  "元数据一致不代表内容一致。": {
    en: "Matching metadata does not guarantee identical content.",
    ja: "メタデータが同じでも内容が異なる場合があります。",
  },
  单向比对说明: { en: "About one-way comparison", ja: "一方向比較について" },
  "只检查源端对象，不报告仅存在于目标端的对象。": {
    en: "Only check objects from the source. Omit destination-only objects from the results.",
    ja: "転送元にあるオブジェクトだけを比較し、転送先にのみあるオブジェクトは報告しません。",
  },
  "大小相同的文件，内容也可能不同。": {
    en: "Equal sizes can hide content changes.",
    ja: "同じサイズでも内容は異なり得ます。",
  },
  "并发 {count}": { en: "Concurrency {count}", ja: "並列数 {count}" },
  "并发数、对象筛选": {
    en: "Concurrency and filters",
    ja: "並列数とフィルター",
  },
  "并发数须为 1 至 64 的整数。": {
    en: "Enter a whole number from 1 to 64.",
    ja: "並列数は 1～64 の整数で指定してください。",
  },
  忽略目标端多出的对象: {
    en: "Ignore extra destination objects",
    ja: "転送先だけにあるオブジェクトを無視",
  },
  执行节点上的绝对路径: {
    en: "Absolute path on the Agent",
    ja: "実行ノード上の絶対パス",
  },
  "按相对路径和字节数比对。需要确认内容时请选择 SHA-256。": {
    en: "Compares relative paths and byte counts. Choose SHA-256 to verify the content.",
    ja: "相対パスとバイト数を比較します。内容の確認には SHA-256 を選択してください。",
  },
  "暂无在线执行节点。": {
    en: "No Agents are online.",
    ja: "オンラインの実行ノードがありません。",
  },
  更多选项: { en: "More options", ja: "その他の設定" },
  比对并发数: { en: "Concurrent checks", ja: "比較の並列数" },
  比对说明: { en: "About this method", ja: "比較方式について" },
  "没有符合比对条件的对象。": {
    en: "No objects matched the comparison criteria.",
    ja: "比較条件に一致するオブジェクトはありません。",
  },
  源相对路径: { en: "Source relative path", ja: "転送元の相対パス" },
  源端: { en: "Source", ja: "転送元" },
  "目录 / 前缀": {
    en: "Directory / prefix",
    ja: "ディレクトリ / プレフィックス",
  },
  目标目录: { en: "Destination directory", ja: "転送先ディレクトリ" },
  目标端: { en: "Destination", ja: "転送先" },
  "请选择在线的执行节点。": {
    en: "Choose an online Agent.",
    ja: "オンラインの実行ノードを選択してください。",
  },
  "连接名称/存储桶": { en: "connection/bucket", ja: "接続名/バケット" },

  "没有符合任务筛选条件的对象。": {
    en: "No objects matched the task filters.",
    ja: "タスクの条件に一致するオブジェクトはありません。",
  },
  "任务 #{id} · 对象筛选": {
    en: "Task #{id} · Object filters",
    ja: "タスク #{id} · オブジェクトフィルター",
  },
  元数据: { en: "Metadata", ja: "メタデータ" },
  结果: { en: "Result", ja: "結果" },
  "加载中…": { en: "Loading…", ja: "読み込み中…" },
  删除比对结果: { en: "Delete comparison results", ja: "比較結果を削除" },
  "比对存储桶或对象，管理回收站和软件更新。": {
    en: "Compare buckets or objects, manage deleted tasks and software updates.",
    ja: "バケットやオブジェクトの比較、削除済みタスク、ソフトウェア更新を管理します。",
  },
  比对范围: {
    en: "Comparison scope",
    ja: "比較範囲",
  },
  "存储桶 / 前缀": {
    en: "Bucket / prefix",
    ja: "バケット / プレフィックス",
  },
  单个对象: {
    en: "Single object",
    ja: "単一オブジェクト",
  },
  比对方式: {
    en: "Comparison method",
    ja: "比較方式",
  },
  "元数据（不读取内容）": {
    en: "Metadata (does not read content)",
    ja: "メタデータ（内容を読み取らない）",
  },
  "比较大小、Content-Type、Content-Encoding、Content-Disposition、Cache-Control 和自定义元数据，不读取对象内容。元数据一致不代表内容一致：两端 ETag 都是普通 MD5 形式且不同时，结果标为“ETag 不同”。需要确认内容时使用内容 SHA-256 模式。":
    {
      en: "Compares size, Content-Type, Content-Encoding, Content-Disposition, Cache-Control and custom metadata without reading object content. Matching metadata does not mean matching content: when both ETags are plain MD5 values and differ, the result is “ETag differs”. Use content SHA-256 mode to confirm the content.",
      ja: "サイズ、Content-Type、Content-Encoding、Content-Disposition、Cache-Control、カスタムメタデータを比較し、オブジェクトの内容は読み取りません。メタデータが一致しても内容が一致するとは限りません。両側の ETag がどちらも通常の MD5 形式で異なる場合、結果は「ETag 不一致」になります。内容を確認するには内容 SHA-256 方式を使用してください。",
    },
  已取消: { en: "Canceled", ja: "キャンセル済み" },
  节点不可用: { en: "Node unavailable", ja: "ノード利用不可" },
  "ETag 不同": { en: "ETag differs", ja: "ETag 不一致" },
  大小: { en: "Size", ja: "サイズ" },
  "不同：{reasons}": { en: "Differs: {reasons}", ja: "相違：{reasons}" },
  全部差异: { en: "All differences", ja: "すべての差分" },
  已保存差异: { en: "Stored differences", ja: "保存済みの差分" },
  "导出已保存的差异（ZIP）": {
    en: "Export stored differences (ZIP)",
    ja: "保存済みの差分をエクスポート（ZIP）",
  },
  "已保存的差异中没有符合条件的记录；截断之后的差异只计数，未保存明细。": {
    en: "No stored difference matches. Differences after the truncation are counted but not stored.",
    ja: "保存済みの差分に該当する記録はありません。切り捨て以降の差分は件数のみで、詳細は保存されていません。",
  },
  "该结果来自 4.1.40 及更早版本的执行节点，统计可能不准确：在 LIST 时间精确到毫秒的存储上，“比对期间已变化”可能是误报，也可能包含真正缺失的对象；单个对象的比对中，“两端均不存在”计为“读取失败”；最多保存 1 万条差异。请在 4.1.41 或更高版本的节点上重新比对。":
    {
      en: "This result comes from an execution node of version 4.1.40 or earlier, and its counts may be wrong: on storage whose LIST times have millisecond precision, “Changed during comparison” can be a false alarm and can also include objects that are really missing; a single-object comparison counts “Missing on both sides” as “Read failed”; at most 10,000 differences are kept. Compare again on a node of version 4.1.41 or later.",
      ja: "この結果は 4.1.40 以前のバージョンの実行ノードによるもので、集計が正しくない可能性があります。LIST の時刻がミリ秒精度のストレージでは、「比較中に変更」は誤検知の可能性があり、実際に欠落しているオブジェクトも含まれることがあります。単一オブジェクトの比較では「両側に存在しない」が「読み取り失敗」に数えられます。保存される差分は最大 10,000 件です。4.1.41 以降のバージョンのノードで再度比較してください。",
    },
  按结果筛选: { en: "Filter by result", ja: "結果で絞り込み" },
  "{days} 天 {hours} 小时": {
    en: "{days} d {hours} h",
    ja: "{days} 日 {hours} 時間",
  },
  "{hours} 小时 {minutes} 分": {
    en: "{hours} h {minutes} min",
    ja: "{hours} 時間 {minutes} 分",
  },
  "{minutes} 分 {seconds} 秒": {
    en: "{minutes} min {seconds} s",
    ja: "{minutes} 分 {seconds} 秒",
  },
  "{seconds} 秒": { en: "{seconds} s", ja: "{seconds} 秒" },
  "< 1 秒": { en: "< 1 s", ja: "1 秒未満" },
  "已检查 {count}，平均 {rate} 个/秒，已用 {elapsed}": {
    en: "Checked {count}, {rate} objects/s on average, elapsed {elapsed}",
    ja: "確認済み {count}、平均 {rate} 件/秒、経過 {elapsed}",
  },
  "已有 {duration}没有新的比对结果，执行节点可能正在等待存储响应或重试。": {
    en: "No new comparison results for {duration}; the node may be waiting for the storage to respond, or retrying.",
    ja: "{duration}の間、新しい比較結果がありません。ノードはストレージの応答を待っているか、再試行している可能性があります。",
  },
  "已检查 {count}，{rate} 个/秒，已用 {elapsed}，已读取 {bytes}": {
    en: "Checked {count}, {rate} objects/s, elapsed {elapsed}, read {bytes}",
    ja: "確認済み {count}、{rate} 件/秒、経過 {elapsed}、読み取り {bytes}",
  },
  "该节点版本最多保存前 {count} 条差异，其余差异只计数。升级该节点后重新比对可保存全部差异。":
    {
      en: "This node's version stores only the first {count} differences; later differences are only counted. Upgrade the node and compare again to store every difference.",
      ja: "このノードのバージョンは先頭 {count} 件の差分のみ保存し、以降の差分は件数のみ集計します。すべての差分を保存するには、ノードを更新してから再度比較してください。",
    },
  "差异明细超过节点的比对结果存储预算，之后的差异只计数未保存。最后保存的 Key：{key}":
    {
      en: "The difference details exceeded the node's storage budget for comparison results; later differences are counted but not stored. Last stored key: {key}",
      ja: "差分の明細がノードの比較結果用ストレージ予算を超えたため、以降の差分は件数のみ集計し、保存していません。最後に保存した Key：{key}",
    },
  "节点磁盘剩余空间不足，之后的差异只计数未保存。最后保存的 Key：{key}": {
    en: "The node is low on free disk space; later differences are counted but not stored. Last stored key: {key}",
    ja: "ノードのディスク空き容量が不足しているため、以降の差分は件数のみ集計し、保存していません。最後に保存した Key：{key}",
  },
  "部分差异明细未保存，之后的差异只计数。最后保存的 Key：{key}": {
    en: "Some difference details were not stored; later differences are only counted. Last stored key: {key}",
    ja: "一部の差分の明細を保存していません。以降の差分は件数のみ集計します。最後に保存した Key：{key}",
  },
  比对历史: { en: "Comparison history", ja: "比較履歴" },
  比对历史分页: {
    en: "Comparison history pages",
    ja: "比較履歴のページ切り替え",
  },
  "{count} 个节点暂时无法连接，这些节点上的比对未列出最新状态。": {
    en: "Cannot reach {count} nodes right now; comparisons there do not show their latest status.",
    ja: "{count} 台のノードに一時的に接続できません。これらのノードの比較は最新の状態を表示していません。",
  },
  "部分节点暂时无法连接，比对列表可能不完整。": {
    en: "Some nodes cannot be reached right now; the comparison list may be incomplete.",
    ja: "一部のノードに一時的に接続できません。比較の一覧が不完全な可能性があります。",
  },
  暂无比对记录: { en: "No comparisons yet", ja: "比較の記録はありません" },
  "源 → 目标": { en: "Source → target", ja: "転送元 → 転送先" },
  差异: { en: "Differences", ja: "差分" },
  "比对结果保存在执行节点上，默认最多保留 30 天；每个节点的比对结果默认最多占用 2 GiB，且最多保留 500 个比对，超出任一限制时先删除最早结束的比对。":
    {
      en: "Results are kept on the node that ran the comparison, for at most 30 days by default. Each node keeps at most 2 GiB of comparison results by default and at most 500 comparisons; beyond either limit, the comparisons that ended earliest are deleted first.",
      ja: "比較結果は実行ノードに保存され、既定で最長 30 日間保持されます。各ノードの比較結果は既定で最大 2 GiB、比較は最大 500 件までです。いずれかを超えると、終了が最も早い比較から削除します。",
    },
  比对结果: { en: "Comparison results", ja: "比較結果" },
  "执行节点暂时无法连接，节点恢复后将自动加载比对结果。": {
    en: "The node that ran this comparison cannot be reached right now. The results load automatically once the node is back.",
    ja: "実行ノードに一時的に接続できません。ノードが復旧すると比較結果を自動的に読み込みます。",
  },
  "比对 ID": { en: "Comparison ID", ja: "比較 ID" },
  "比对结果不存在或已被删除。": {
    en: "The comparison results do not exist or have been deleted.",
    ja: "比較結果が存在しないか、削除されています。",
  },
  继续比对: { en: "Resume comparison", ja: "比較を再開" },
  "从已比对到的位置继续，已统计的结果保留。": {
    en: "Continues after the last compared object; results counted so far are kept.",
    ja: "比較済みの位置から再開し、集計済みの結果は保持します。",
  },
  "导出 ZIP": { en: "Export ZIP", ja: "ZIP をエクスポート" },
  "导出结果（ZIP）": {
    en: "Export results (ZIP)",
    ja: "結果をエクスポート（ZIP）",
  },
  "比对期间有写入时，结果可能变化。": {
    en: "Writes during comparison can affect the results.",
    ja: "比較中に書き込みがあると、結果が変わることがあります。",
  },
  比对结果导出: {
    en: "Comparison results export",
    ja: "比較結果のエクスポート",
  },
  "导出已请求，请查看浏览器下载列表。": {
    en: "Export requested. Check your browser downloads.",
    ja: "エクスポートを要求しました。ブラウザーのダウンロード一覧を確認してください。",
  },
  "比对结果导出失败：{message}": {
    en: "Comparison export failed: {message}",
    ja: "比較結果のエクスポートに失敗しました：{message}",
  },
  "导出票据无效，请重试。": {
    en: "Invalid export ticket. Please retry.",
    ja: "エクスポートのチケットが無効です。再試行してください。",
  },
  "导出失败，请重试。": {
    en: "Export failed. Please retry.",
    ja: "エクスポートに失敗しました。再試行してください。",
  },
  "服务未返回导出文件，请重试。": {
    en: "The server did not return an export file. Please retry.",
    ja: "サーバーからエクスポートファイルが返されませんでした。再試行してください。",
  },
  "无法读取导出结果，请检查浏览器下载列表或重试。": {
    en: "Unable to read the export result. Check your browser downloads or retry.",
    ja: "エクスポート結果を確認できません。ブラウザーのダウンロード一覧を確認するか、再試行してください。",
  },
  "删除比对结果？": {
    en: "Delete comparison results?",
    ja: "比較結果を削除しますか？",
  },
  "将从执行节点删除这次比对的统计和差异明细，无法恢复。源端和目标端的对象不受影响。":
    {
      en: "Deletes this comparison's counts and difference details from its node. This cannot be undone. Objects in the source and target are not affected.",
      ja: "この比較の集計と差分の明細を実行ノードから削除します。元に戻すことはできません。転送元と転送先のオブジェクトには影響しません。",
    },
  "比对结果已删除。": {
    en: "Comparison results deleted.",
    ja: "比較結果を削除しました。",
  },
  差异明细: { en: "Difference details", ja: "差分の明細" },
  差异明细分页: { en: "Difference pages", ja: "差分の明細のページ切り替え" },
  "正在查找符合条件的差异…": {
    en: "Searching for matching differences…",
    ja: "条件に一致する差分を検索しています…",
  },
  "已查找到第 {number} 条，暂未找到符合条件的差异。": {
    en: "Searched through difference {number} without finding a match yet.",
    ja: "{number} 件目まで検索しましたが、条件に一致する差分はまだ見つかっていません。",
  },
  继续查找: { en: "Keep searching", ja: "検索を続ける" },
  "没有符合条件的差异。": {
    en: "No matching differences.",
    ja: "条件に一致する差分はありません。",
  },
  "暂无已保存的差异明细。": {
    en: "No difference details are stored yet.",
    ja: "保存された差分の明細はまだありません。",
  },
  "暂未发现差异。": {
    en: "No differences found so far.",
    ja: "現在までに差分は見つかっていません。",
  },
  "未发现差异。": {
    en: "No differences found.",
    ja: "差分は見つかりませんでした。",
  },
  "没有找到任何对象。请检查两端的存储桶和前缀：Key 区分大小写，通常不以 / 开头。":
    {
      en: "No object was found. Check the bucket and prefix on both sides: keys are case-sensitive and usually do not start with /.",
      ja: "オブジェクトが見つかりませんでした。両側のバケットとプレフィックスを確認してください。Key は大文字と小文字を区別し、通常 / で始まりません。",
    },
  "比对未完成：已检查的 {count} 个对象中暂未发现差异。": {
    en: "The comparison did not finish: no differences so far among the {count} objects checked.",
    ja: "比較は完了していません。確認済みの {count} 個のオブジェクトには、これまで差分はありません。",
  },
  "比对未完成，尚未检查任何对象。": {
    en: "The comparison did not finish and has checked no object.",
    ja: "比較は完了しておらず、確認したオブジェクトはありません。",
  },
  未找到对象: { en: "No objects found", ja: "オブジェクトなし" },
  "首尾有空白字符。Key 按原样匹配，空白也会参与匹配。": {
    en: "Starts or ends with a space. Keys are matched exactly, spaces included.",
    ja: "先頭または末尾に空白があります。Key はそのまま照合され、空白も照合の対象です。",
  },
  "以 / 开头。对象 Key 通常不以 / 开头。": {
    en: "Starts with /. Object keys usually do not start with /.",
    ja: "/ で始まっています。オブジェクトの Key は通常 / で始まりません。",
  },
  "内容 SHA-256（流式）": {
    en: "Content SHA-256 (streaming)",
    ja: "内容 SHA-256（ストリーム）",
  },
  源前缀: {
    en: "Source prefix",
    ja: "転送元プレフィックス",
  },
  "Bucket 填写连接名称/bucket。前缀留空比对整个存储桶，两端按去掉前缀后的 Key 对应。":
    {
      en: "Enter connection-name/bucket. Empty prefixes compare the entire bucket; keys are matched after removing each prefix.",
      ja: "Bucket は接続名/bucket で指定します。プレフィックスが空の場合はバケット全体を比較し、それぞれのプレフィックスを除いた Key で対応付けます。",
    },
  "完整读取两端对象流并计算 SHA-256，不保存对象文件到本地磁盘。会产生读取流量；大对象需要更多时间。":
    {
      en: "Streams both complete objects into SHA-256 without saving object files to disk. This uses read traffic; larger objects take longer.",
      ja: "両側の内容を最後までストリームで読み、SHA-256 を計算します。ローカルファイルは作成しません。読み取り通信が発生し、大きなオブジェクトは時間がかかります。",
    },
  取消比对: {
    en: "Cancel comparison",
    ja: "比較をキャンセル",
  },
  正在比对: {
    en: "Comparing",
    ja: "比較中",
  },
  正在取消: {
    en: "Canceling",
    ja: "キャンセル中",
  },
  比对已中断: {
    en: "Comparison interrupted",
    ja: "比較が中断されました",
  },
  比对失败: {
    en: "Comparison failed",
    ja: "比較に失敗しました",
  },
  比对完成: {
    en: "Comparison completed",
    ja: "比較が完了しました",
  },
  一致: {
    en: "Match",
    ja: "一致",
  },
  不一致: {
    en: "Different",
    ja: "不一致",
  },
  目标缺失: {
    en: "Missing from target",
    ja: "転送先に存在しない",
  },
  目标多余: {
    en: "Only on target",
    ja: "転送先のみに存在",
  },
  比对期间已变化: {
    en: "Changed during comparison",
    ja: "比較中に変更",
  },
  读取失败: {
    en: "Read failed",
    ja: "読み取り失敗",
  },
  两端均不存在: {
    en: "Missing on both sides",
    ja: "両側に存在しない",
  },
  比对进度: {
    en: "Comparison progress",
    ja: "比較の進行状況",
  },
  已检查: {
    en: "Checked",
    ja: "確認済み",
  },
  源大小: {
    en: "Source size",
    ja: "転送元サイズ",
  },
  目标大小: {
    en: "Target size",
    ja: "転送先サイズ",
  },
  "下方仅列出差异和未能确认的对象。结果反映比对时的状态；持续写入的存储桶不提供同一时刻的快照。":
    {
      en: "Only differences and unconfirmed objects are listed below. Results reflect the time of comparison; a bucket being written to does not provide a single point-in-time snapshot.",
      ja: "差分と確認できなかったオブジェクトのみ表示します。結果は比較時の状態です。書き込み中のバケットでは、同一時点のスナップショットにはなりません。",
    },
  "Cannot read object metadata": {
    en: "Cannot read object metadata",
    ja: "オブジェクトのメタデータを読み取れません",
  },
  "Cannot read target metadata": {
    en: "Cannot read target metadata",
    ja: "転送先のメタデータを読み取れません",
  },
  "Cannot read source metadata": {
    en: "Cannot read source metadata",
    ja: "転送元のメタデータを読み取れません",
  },
  "Cannot read complete object content": {
    en: "Cannot read complete object content",
    ja: "オブジェクトの内容を最後まで読み取れません",
  },
  "Comparison could not finish; check storage access and retry.": {
    en: "Comparison could not finish; check storage access and retry.",
    ja: "比較を完了できませんでした。ストレージへの接続を確認し、再実行してください。",
  },
  "Cannot save comparison results": {
    en: "Cannot save comparison results",
    ja: "比較結果を保存できません",
  },
  "Comparison results are unavailable on this node": {
    en: "Comparison results are unavailable on this node",
    ja: "このノードでは比較結果を利用できません",
  },
  "已用 {elapsed}，已读取 {bytes}（平均 {byteRate}/秒）": {
    en: "Elapsed {elapsed}, read {bytes} ({byteRate}/s on average)",
    ja: "経過 {elapsed}、読み取り {bytes}（平均 {byteRate}/秒）",
  },
  "已检查 {count}，平均 {rate} 个/秒，已用 {elapsed}，已读取 {bytes}（平均 {byteRate}/秒）":
    {
      en: "Checked {count}, {rate} objects/s on average, elapsed {elapsed}, read {bytes} ({byteRate}/s on average)",
      ja: "確認済み {count}、平均 {rate} 件/秒、経過 {elapsed}、読み取り {bytes}（平均 {byteRate}/秒）",
    },
  "存储桶填写为“连接名称/存储桶”，如 production/photos。前缀留空比对整个存储桶，两端按去掉前缀后的 Key 对应。":
    {
      en: "Enter each bucket as connection-name/bucket, such as production/photos. Empty prefixes compare the entire bucket; keys are matched after removing each prefix.",
      ja: "バケットは「接続名/バケット」の形式で入力します（例：production/photos）。プレフィックスが空の場合はバケット全体を比較し、それぞれのプレフィックスを除いた Key で対応付けます。",
    },
  "已从检查点继续 {count} 次（如节点重启后）": {
    en: "Continued from its checkpoint {count} times (for example after a node restart)",
    ja: "チェックポイントから {count} 回再開（ノードの再起動後など）",
  },
  "导出全部差异（ZIP）": {
    en: "Export all differences (ZIP)",
    ja: "すべての差分をエクスポート（ZIP）",
  },
  "导出包含全部已保存的差异，不受当前筛选影响。": {
    en: "The export contains every stored difference, regardless of the current filter.",
    ja: "エクスポートには、現在の絞り込みに関係なく、保存済みのすべての差分が含まれます。",
  },
};
