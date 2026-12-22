package main

// Select translated help through the same router used for Chinese, including aliases.
func helpForLocale(args []string, locale cliLocale) string {
	source := helpFor(args)
	if translated, ok := cliHelpTranslations[source]; ok {
		if locale == localeEN {
			return translated[0]
		}
		if locale == localeJA {
			return translated[1]
		}
	}
	return source
}

var cliHelpTranslations = map[string][2]string{
	cliQueueHelp: {`oss-transfer-cli queue export <new-directory>
Export the queue component from a Linux, macOS or Windows amd64 or arm64 package.
Choose a new directory. Export leaves services and Master settings unchanged.
`, `oss-transfer-cli queue export <新規ディレクトリ>
Linux、macOS、Windows の amd64 または arm64 パッケージからキューを展開します。
未作成のディレクトリを指定してください。サービスの起動や Master の設定変更は行いません。
`},
	cliTaskNodesHelp: {`Change task execution nodes
Usage:
  oss-transfer-cli task nodes <ID>
  oss-transfer-cli task nodes <ID> [--add NODE ...] [--remove NODE ...] [--binding NODE=/absolute/path ...] [--now] [--skip-shared-check] [--yes]

Without --add or --remove, shows the current execution nodes, their state, the scanner,
pending subtasks, each node's bandwidth and QPS share, removed nodes and Agents that can be added.

Options
  --add NODE           Add an execution node; repeat or separate with commas
  --remove NODE        Remove an execution node; repeat or separate with commas
  --binding NODE=PATH  Local transfers need one shared directory for each added node
  --now                Remove now: running work is revoked and continues on the remaining nodes;
                       by default a node leaves after its current work finishes
  --skip-shared-check  Skip the shared directory check for the nodes being added (use with care);
                       --yes confirms. The consequences are those of task create
                       --skip-shared-check and are printed to standard error; the task then
                       records the skipped check
  --yes                Submit; without it the change and preflight results are only shown
  --request-id ID      Retry safely with the printed request ID when a result is unknown
  --expected-revision N  Reuse the printed membership revision when retrying

Notes
  The default removal assigns no new work, hands queued work to other nodes and leaves after running work finishes.
  Local transfers first check the new nodes' paths and the shared directory; nothing is submitted
  when the preflight fails. Even if the task skipped the shared directory check earlier, the nodes
  being added are checked unless this change adds --skip-shared-check and --yes.
  "The node change preflight did not pass" means the Master refused the change, for example an
  offline, outdated or updating node, or a membership someone else changed first; "The shared
  directory preflight did not pass" means a new node's path, the download directory write check or
  the shared directory check failed, and the per-node results say why.
  A node that stays joining shows why it has not joined yet; remove it with --remove to cancel the join.
  While nodes are joining or draining, you can only cancel a join, remove a draining node now, or add it back.
  If someone else changed the membership first, the Master rejects the change; review it again and resubmit.
  Stopped or failed tasks can be changed and apply on resume; completed and single-object/single-file tasks cannot.

Examples
  oss-transfer-cli task nodes 224
  oss-transfer-cli task nodes 224 --add 10.0.0.3 --yes
  oss-transfer-cli task nodes 224 --remove 10.0.0.2 --now --yes
  oss-transfer-cli task nodes 225 --add 10.0.0.3 --binding 10.0.0.3=/mnt/share --yes
`, `タスクの実行ノードの変更
使い方:
  oss-transfer-cli task nodes <ID>
  oss-transfer-cli task nodes <ID> [--add ノード ...] [--remove ノード ...] [--binding ノード=/絶対パス ...] [--now] [--skip-shared-check] [--yes]

--add と --remove を指定しない場合は、現在の実行ノード、状態、スキャンノード、未完了の子タスク、
ノードごとの帯域と QPS の割り当て、削除済みノード、追加可能な Agent を表示します。

オプション
  --add ノード          実行ノードを追加。複数回指定またはカンマ区切り
  --remove ノード       実行ノードを削除。複数回指定またはカンマ区切り
  --binding ノード=パス  ローカル転送では追加する各ノードに共有ディレクトリを 1 つ指定
  --now                 即時削除: 実行中の処理を取り消し、残りのノードで継続。
                        既定では実行中の処理の完了後に削除
  --skip-shared-check   追加するノードの共有ディレクトリ検証を省略（注意して使用）。--yes で確認します。
                        影響は task create --skip-shared-check と同じで、標準エラーに表示されます。
                        タスクには検証の省略が記録されます
  --yes                 送信を確定。指定しない場合は変更内容と事前チェック結果のみ表示
  --request-id ID       結果が未確認のとき、表示されたリクエスト ID で安全に再試行
  --expected-revision N  再試行時に表示されたメンバー版を指定

説明
  既定の削除では新しい処理を割り当てず、待機中の処理を他のノードへ渡し、実行中の処理の完了後に離脱します。
  ローカル転送では先に新しいノードのパスと共有ディレクトリを確認し、不合格の場合は送信しません。タスクが
  以前に共有ディレクトリの検証を省略していても、今回 --skip-shared-check と --yes を指定しない限り、
  追加するノードは検証されます。
  「実行ノード変更の事前チェックに合格しませんでした」は Master が変更を拒否したことを示します（ノードが
  オフライン、古い、更新中、または他の操作が先にメンバーを変更した場合など）。「共有ディレクトリの事前
  チェックに合格しませんでした」は新しいノードのパス、ダウンロード先の書き込み確認、または共有ディレクトリ
  の検証に合格しなかったことを示し、ノードごとの結果に理由が表示されます。
  参加中のままのノードには未参加の理由が表示されます。--remove でそのノードを指定すると参加を取り消せます。
  ノードの追加・削除が進行中は、追加の取り消し、削除中ノードの即時削除、または再追加による削除の取り消しのみ可能です。
  他の操作が先にメンバーを変更した場合、Master は変更を拒否します。再確認してから送信してください。
  停止・失敗したタスクも変更でき、再開時に反映されます。完了済みや単一オブジェクト/単一ファイルのタスクは変更できません。

例
  oss-transfer-cli task nodes 224
  oss-transfer-cli task nodes 224 --add 10.0.0.3 --yes
  oss-transfer-cli task nodes 224 --remove 10.0.0.2 --now --yes
  oss-transfer-cli task nodes 225 --add 10.0.0.3 --binding 10.0.0.3=/mnt/share --yes
`},
	cliUpdateHelp: {`Service updates
  oss-transfer-cli update status
  oss-transfer-cli update check
  oss-transfer-cli update master --yes
  oss-transfer-cli update master --version 4.1.21-beta.1 --allow-prerelease --yes
  oss-transfer-cli update agent --worker NODE --yes
  oss-transfer-cli update agents --all --yes

update check shows "current version → available version". update master checks for
a new version itself and, without --version, installs the latest stable release; it
reports and exits when the Master is already up to date.
Agents default to the Master's current version; --version selects another release.
Agents already on that version, running in a container or unable to update online are
skipped and listed with the reason. When the queue reaches an offline Agent, it waits up to
30 seconds for the Agent to reconnect and skips it otherwise. When no Agent can be updated,
nothing is queued.
Update checks offer stable releases only. A prerelease (beta/rc) is installed only
with an exact --version plus --allow-prerelease; Agents may follow a prerelease Master.
Follow queued updates with update status --watch 5. Acceptance is not completion.
The Master stops briefly while it updates; --watch keeps retrying meanwhile, for up to 30 minutes.
`, `サービス更新
  oss-transfer-cli update status
  oss-transfer-cli update check
  oss-transfer-cli update master --yes
  oss-transfer-cli update master --version 4.1.21-beta.1 --allow-prerelease --yes
  oss-transfer-cli update agent --worker ノード --yes
  oss-transfer-cli update agents --all --yes

update check は「現在のバージョン → 更新可能なバージョン」を表示します。update master は
新しいバージョンを自動で確認し、--version を省略すると最新の安定版に更新します。
Master がすでに最新の場合は、その旨を表示して終了します。
Agent は既定で Master の現在のバージョンに更新します。--version で変更できます。
すでにそのバージョンの Agent、コンテナで動作する Agent、オンライン更新できない Agent は
スキップされ、理由とともに表示されます。キューの順番がオフラインの Agent に来ると、
最大 30 秒再接続を待ち、再接続しなければスキップします。更新できる Agent がない場合は何も予定しません。
更新の確認では安定版のみを提示します。プレリリース（beta/rc）は --version で正確に
指定し --allow-prerelease を付けた場合のみインストールします。Master がプレリリースの
場合、Agent は同じバージョンに追従できます。
update status --watch 5 で結果を確認します。受付は更新完了を意味しません。
Master の更新中はサービスが一時的に停止しますが、--watch はその間、最長 30 分間再試行を続けます。
`},
	cliBackupHelp: {`Upgrade backups
  oss-transfer-cli backup list
  oss-transfer-cli backup prune master --yes
  oss-transfer-cli backup prune agent --worker NODE --yes

Removes only backups marked removable; recovery backups for failed upgrades remain.
`, `アップグレードのバックアップ
  oss-transfer-cli backup list
  oss-transfer-cli backup prune master --yes
  oss-transfer-cli backup prune agent --worker ノード --yes

削除可能なバックアップのみ削除し、失敗した更新の復元用バックアップは残します。
`},

	cliConfigHelp: {`Local preferences
Usage:
  oss-transfer-cli config get master
  oss-transfer-cli config set master https://transfer.example.com
  oss-transfer-cli config set master auto
  oss-transfer-cli config get language
  oss-transfer-cli config set language auto|zh|en|ja

Master is detected from the local installation. Save another URL once, or use auto to restore detection.
The default language follows the system locale. Save a language once for later commands; auto restores system selection.
--lang and OSS_TRANSFER_LANG override it for the current invocation; auto temporarily uses the system language.
`, `ローカル設定
使い方:
  oss-transfer-cli config get master
  oss-transfer-cli config set master https://transfer.example.com
  oss-transfer-cli config set master auto
  oss-transfer-cli config get language
  oss-transfer-cli config set language auto|zh|en|ja

Master はローカルインストールから検出します。別の URL を保存でき、auto で自動検出に戻せます。
既定はシステム言語です。一度保存すると以降のコマンドで使用し、auto で自動選択に戻します。
--lang と OSS_TRANSFER_LANG は今回の設定を上書きし、auto は一時的にシステム言語を使用します。
`},
	cliHelp: {`OSS Transfer CLI
Usage: oss-transfer-cli [global options] <command> [arguments]

Tasks
  task list                       List parent tasks, status and progress
  task show <ID>                  Show task details and the first child task page
  task children <ID>              Page through child tasks, starting at ID-1
  task recover-child <ID-N>       Try to resume a recoverable subtask now
  task create <direction> ...     Create an OSS migration, download or upload
  task import <type> <file>       Import tasks in bulk
  task stop|resume|start|retry <ID...>
  task delete <ID...>             Move records to trash
  task trash                      List deleted task records
  task restore <ID...>            Restore selected tasks from the trash
  task purge <ID...> --yes        Permanently remove selected trash records
  task bandwidth <ID> [Mbps|unlimited]
  task limits <ID> [--list-qps N --head-qps N --put-qps N]
  task nodes <ID> [--add NODE] [--remove NODE [--now]] [--yes]  Show or change execution nodes
  task report <ID> [--output file.zip]

Nodes and storage
  node list|show|details|network|add|invite|update|remove
  agent invite|invite-status|list|show|details|update|remove
  storage list|add|update|remove
  storage buckets|test <alias>

Limits and diagnostics
  limit list|set|history|adjustment
  exceptions list|export|clear <failed|fallback|local>
  update status|check
  update master|agent|agents ...
  backup list|prune ...
  object compare ...              Compare buckets, prefixes or objects
  object list|status|export|resume|cancel|delete  List, inspect, export or resume comparisons

Account
  login --username admin --password-stdin
  logout                          End the session for this service
  whoami                          Show login status
  change-password --old-password-env OLD --new-password-env NEW

Local preferences
  config get master               Show the current Master and address source
  config set master URL|auto      Save another Master or use automatic discovery
  config get language             Show the saved language
  config set language auto|zh|en|ja  Save a language; default: system locale
  queue export <new-directory>    Export the queue binary, receiver examples and checksums offline

Inventory tools
  diff-objects <source-dir> <sorted-target-manifest> <output-dir>
  count-lines <directory>
  import-inventory <source-alias/bucket> <target-alias/bucket> <manifest-dir> [--overwrite]

Global options
  --host <URL>                    Override the automatically detected cluster Master
  --lang auto|zh|en|ja             Override language for this invocation
  --json                          Structured JSON; one line per --watch refresh
  --verbose                       Write request paths and HTTP status to stderr
  --watch <seconds|5s>            Refresh read-only queries every 1–3600 seconds
  --version                       Show build version
  --help                          Show help; also: help <command group>

Examples
  oss-transfer-cli task list --compact --watch 5
  oss-transfer-cli task show 224 --child 224-1
  oss-transfer-cli task resume 224,225
  oss-transfer-cli task bandwidth 224 200
  oss-transfer-cli task report 224 --output task-224-report.zip
  oss-transfer-cli help task create

Select parent IDs explicitly: 224,225 or 224-226. Commands never default to all tasks.
New tasks start automatically. Acceptance or prechecks do not confirm completion.
Removing nodes/connections, purging tasks and clearing exceptions require --yes.
Exit codes: 0 success, 1 operation failed, 2 command error, 3 incomplete, 130 interrupted.
On an installed Master or Agent, the service owner or system administrator can use the local cluster without login. Other clusters require login.
OSS_TRANSFER_MASTER_SERVER sets the address. Use files or environment variables for credentials.
OSS_TRANSFER_CLI_CONFIG_DIR sets the configuration and session directory; use an absolute path.
Language follows the system, with English as fallback. Save a preference with config set language en; auto restores system selection.
--lang and OSS_TRANSFER_LANG override the saved preference. JSON keys, enums and user data remain unchanged.
Help groups: task, task create, task import, node, agent, storage, limit, exceptions, object, login, config, tools.
`, `OSS Transfer CLI
使い方: oss-transfer-cli [グローバルオプション] <コマンド> [引数]

タスク
  task list                       親タスク、状態、進捗を表示
  task show <ID>                  詳細と子タスクの最初のページを表示
  task children <ID>              子タスクをページ取得（ID-1 から）
  task recover-child <ID-N>       復旧待ちの子タスクの再開を試行
  task create <方向> ...          OSS 間転送、ダウンロード、アップロードを作成
  task import <種別> <ファイル>   タスクを一括インポート
  task stop|resume|start|retry <ID...>
  task delete <ID...>             記録をごみ箱に移動
  task trash                      ごみ箱の記録を表示
  task restore <ID...>            指定したタスクをごみ箱から復元
  task purge <ID...> --yes        指定したごみ箱の記録を完全削除
  task bandwidth <ID> [Mbps|unlimited]
  task limits <ID> [--list-qps N --head-qps N --put-qps N]
  task nodes <ID> [--add ノード] [--remove ノード [--now]] [--yes]  実行ノードを表示・変更
  task report <ID> [--output ファイル.zip]

ノードとストレージ
  node list|show|details|network|add|invite|update|remove
  agent invite|invite-status|list|show|details|update|remove
  storage list|add|update|remove
  storage buckets|test <接続名>

制限と診断
  limit list|set|history|adjustment
  exceptions list|export|clear <failed|fallback|local>
  update status|check
  update master|agent|agents ...
  backup list|prune ...
  object compare ...              バケット、プレフィックス、オブジェクトの比較
  object list|status|export|resume|cancel|delete  比較の一覧、確認、エクスポート、再開

アカウント
  login --username admin --password-stdin
  logout                          現在のサービスからログアウト
  whoami                          ログイン状態を表示
  change-password --old-password-env OLD --new-password-env NEW

ローカル設定
  config get master               Master のアドレスと設定元を表示
  config set master URL|auto      接続先を保存、または自動検出に戻す
  config get language             保存した言語を表示
  config set language auto|zh|en|ja  言語を保存（既定はシステム言語）
  queue export <新規ディレクトリ> キュー本体、受信設定の例とチェックサムをオフラインで展開

マニフェスト
  diff-objects <転送元ディレクトリ> <ソート済み転送先マニフェスト> <出力ディレクトリ>
  count-lines <ディレクトリ>
  import-inventory <転送元接続名/バケット> <転送先接続名/バケット> <マニフェストディレクトリ> [--overwrite]

グローバルオプション
  --host <URL>                    自動検出したクラスタの Master を一時的に変更
  --lang auto|zh|en|ja             今回の表示言語を指定
  --json                          JSON で出力。--watch 時は更新ごとに 1 行
  --verbose                       リクエストパスと HTTP 状態を標準エラーに出力
  --watch <秒|5s>                 読み取り専用の照会を 1～3600 秒ごとに更新
  --version                       ビルド情報を表示
  --help                          ヘルプを表示。help <コマンドグループ> も使用可能

例
  oss-transfer-cli task list --compact --watch 5
  oss-transfer-cli task show 224 --child 224-1
  oss-transfer-cli task resume 224,225
  oss-transfer-cli task bandwidth 224 200
  oss-transfer-cli task report 224 --output task-224-report.zip
  oss-transfer-cli help task create

Master または Agent の実行ユーザーやシステム管理者は、本機のクラスタをログインなしで利用できます。別クラスタには login が必要です。
親 ID は 224,225 や 224-226 のように明示してください。既定で全タスクを選択しません。
新規タスクは自動開始します。受理や事前チェックの成功は転送完了を示しません。
ノード・接続の削除、タスクの完全削除、例外記録のクリアには --yes が必要です。
終了コード: 0 成功、1 操作失敗、2 コマンドエラー、3 不完全な結果、130 中断。
OSS_TRANSFER_MASTER_SERVER で接続先を設定します。認証情報はファイルか環境変数を使用します。
OSS_TRANSFER_CLI_CONFIG_DIR は設定とセッションの保存先です。絶対パスで指定してください。
既定はシステム言語で、判定できない場合は英語です。config set language ja で保存し、auto で自動選択に戻します。
--lang と OSS_TRANSFER_LANG は保存した設定より優先されます。JSON のキー、列挙値、利用者のデータは変わりません。
ヘルプ: task、task create、task import、node、agent、setup、storage、limit、exceptions、object、login、config、tools。
`},
	cliTaskHelp: {`Task management
Usage: oss-transfer-cli task <subcommand> [arguments]

  list [--status STATUS] [--source BUCKET] [--dest BUCKET] [--worker NODE]
       [--direction oss-to-oss|oss-to-local|local-to-oss] [--search TEXT]
       [--limit 100] [--before-id ID] [--all]
       [--compact]                 Show progress, speed, ETA and failures
  show <ID> [--offset 0] [--limit 25]
  show <ID> --child ID-N [--node NODE]
  children <ID> [--active] [--order priority|id] [--cursor CURSOR] [--offset 0] [--limit 25]
  progress <ID> [--child ID-N] [--generation N]
  cleanup-status <ID...>
  retry --all --yes
  recover-child <ID-N>            Try to resume a subtask within the node's concurrency limit
  trash [--task-id ID] [--worker NODE] [--direction DIRECTION] [--search TEXT]
        [--limit 100] [--before-id ID] [--all]

  stop <ID...>                     Stop scanning and transfer; completed objects are kept,
                                   objects in transfer start over when the task continues
  resume|retry <ID...>             Resume stopped/failed tasks, retaining completed work
  retry <ID...>                    On a running task, retry only failed objects of finished
                                   subtasks, without interrupting the transfer
  start <ID...>                    Start pending tasks not started automatically
  delete <ID...>                   Move records to trash
  restore <ID...>                  Restore selected tasks from the trash
  purge <ID...> --yes              Permanently remove selected trash records
  limits <ID> [options]            Show or update request QPS and bandwidth
      --list-qps N --head-qps N --put-qps N --bandwidth-mbps N
      --list-qps covers both LIST operations and GET object reads.
      Use 0 or unlimited to remove a QPS limit; omitted fields stay unchanged.
  bandwidth <ID>                  Show the task bandwidth limit
  bandwidth <ID> <Mbps|unlimited>  Set/remove the task's additional limit
  report <ID> [--output file.zip]  Export an ended or stopped task's ZIP report
  nodes <ID>                       Show execution nodes, addable Agents and per-node shares
  nodes <ID> --add NODE --remove NODE [--now] [--yes]
      Change execution nodes; see help task nodes for details

  copy <ID> [--output task.json]   Save reusable settings
  events <ID> [--provider source] [--file events.json]  Submit an event from a file or standard input
  callback status <ID>              Show event callback status
  callback create <ID> [--provider source] [--rule-id name] [--master-url https://host]
  callback rotate <ID> --yes [--rule-id name] [--master-url https://host]
  callback disable <ID> --yes       Disable the callback and retain queued changes
      Providers include jdcloud, aws, aliyun, volcengine, tencent, huawei, baidu, ksyun, qiniu, minio,
      ceph, seaweedfs, s3, gcs, azure, cloudflare, backblaze, oracle, webhook
      The default is jdcloud. Only JD Cloud uses a rule ID. The URL and secret appear once.
      Rotation invalidates the old address immediately. Remove the bucket rule after disabling.
  create url-to-oss <list> <target-alias/bucket>   One public URL and key per line, separated by a tab
  create oss-to-oss <source-alias/bucket> <target-alias/bucket> [options]
  create oss-to-local <source-alias/bucket> --binding node=/target/path [options]
  create local-to-oss <target-alias/bucket> --binding node=/source/path [options]
  import buckets|tasks|local <file> [options]
  See help task create and help task import.

States: RUNNING, STOPPING, RESUMING, COMPLETED, PARTIAL_FAILED, FAILED, STOPPED.
Actions read selected parent IDs and submit in bounded batches; retry on a running task retries only failed objects of finished subtasks.
Child pages default to 25 results in status priority order. --active selects ongoing work; --cursor continues.
Use --order id or --offset for numbering order; --limit is 1–200.
list/trash accept --limit 1–10000; --before-id loads older records. list --all follows every page.
--child loads only the selected child. Use --node when the ID exists on multiple nodes.
--watch supports list/show/children/progress/cleanup-status/trash and bandwidth/limits without a new value.
report saves the ZIP and shows the object count of each result; an incomplete report lists the reasons and exits 3.
Deleting records does not delete source or target objects.
`, `タスク管理
使い方: oss-transfer-cli task <サブコマンド> [引数]

  list [--status 状態] [--source バケット] [--dest バケット] [--worker ノード]
       [--direction oss-to-oss|oss-to-local|local-to-oss] [--search 文字列]
       [--limit 100] [--before-id ID] [--all]
       [--compact]                 進捗、速度、残り時間、失敗数を表示
  show <ID> [--offset 0] [--limit 25]
  show <ID> --child ID-N [--node ノード]
  children <ID> [--active] [--order priority|id] [--cursor CURSOR] [--offset 0] [--limit 25]
  progress <ID> [--child ID-N] [--generation N]
  cleanup-status <ID...>
  retry --all --yes
  recover-child <ID-N>            ノードの同時実行数制限内で子タスクの再開を試行
  trash [--task-id ID] [--worker ノード] [--direction 方向] [--search 文字列]
        [--limit 100] [--before-id ID] [--all]

  stop <ID...>                     スキャンと転送を停止。完了したオブジェクトは保持し、
                                   転送中のオブジェクトは再開後に最初から転送し直します
  resume|retry <ID...>             完了済みの処理を保持して停止・失敗タスクを再開
  retry <ID...>                    実行中のタスクでは、終了した子タスクの失敗オブジェクトのみを
                                   転送を中断せずに再試行
  start <ID...>                    自動開始していない待機タスクを開始
  delete <ID...>                   記録をごみ箱に移動
  restore <ID...>                  指定したタスクをごみ箱から復元
  purge <ID...> --yes              ごみ箱の指定記録を完全削除
  limits <ID> [オプション]         リクエスト QPS と帯域幅を表示・変更
      --list-qps N --head-qps N --put-qps N --bandwidth-mbps N
      --list-qps は LIST 列挙と GET オブジェクト読み取りの両方に適用。
      QPS は 0 または unlimited で解除。未指定の項目は保持します。
  bandwidth <ID>                  タスクの帯域幅上限を表示
  bandwidth <ID> <Mbps|unlimited>  タスクの追加上限を設定・解除
  report <ID> [--output file.zip]  終了・停止したタスクの ZIP レポートを出力
  nodes <ID>                       実行ノード、追加可能な Agent、ノードごとの割り当てを表示
  nodes <ID> --add ノード --remove ノード [--now] [--yes]
      実行ノードを変更。詳細は help task nodes を参照

  copy <ID> [--output task.json]   再利用できる設定を保存
  events <ID> [--provider ソース] [--file events.json]  ファイルまたは標準入力から通知を 1 件送信
  callback status <ID>              イベントのコールバック状態を確認
  callback create <ID> [--provider ソース] [--rule-id 名前] [--master-url https://ホスト]
  callback rotate <ID> --yes [--rule-id 名前] [--master-url https://ホスト]
  callback disable <ID> --yes       受信済みのイベントを保持して無効化
      利用可能なソース  jdcloud, aws, aliyun, volcengine, tencent, huawei, baidu, ksyun, qiniu, minio,
      ceph, seaweedfs, s3, gcs, azure, cloudflare, backblaze, oracle, webhook
      既定は jdcloud です。ルール ID は JD Cloud 専用です。URL とシークレットは一度だけ表示されます。
      再発行すると旧アドレスはすぐに無効になります。停止後はバケットのルールを削除してください。
  create url-to-oss <リスト> <転送先接続名/バケット>   公開 URL とキーをタブ区切りで 1 行ずつ指定
  create oss-to-oss <転送元接続名/バケット> <転送先接続名/バケット> [オプション]
  create oss-to-local <転送元接続名/バケット> --binding ノード=/転送先パス [オプション]
  create local-to-oss <転送先接続名/バケット> --binding ノード=/転送元パス [オプション]
  import buckets|tasks|local <ファイル> [オプション]
  詳細は help task create と help task import を参照してください。

状態: RUNNING、STOPPING、RESUMING、COMPLETED、PARTIAL_FAILED、FAILED、STOPPED。
指定した親タスクを個別に確認し、分割して送信します。実行中のタスクの retry は、終了した子タスクの失敗オブジェクトのみを再試行します。
子タスクは状態の優先順で 25 件ずつ取得します。--active は進行中のみ、--cursor は続きの取得です。
--order id または --offset で番号順に表示します。--limit は 1～200 です。
list/trash の --limit は 1～10000、--before-id は古い記録、list --all は全ページを取得します。
--child は指定した子タスクのみ取得します。同じ ID が複数ノードにある場合は --node を指定してください。
--watch は list/show/children/trash と、新しい値を指定しない bandwidth/limits に対応します。
report は ZIP を保存し、結果ごとのオブジェクト数を表示します。レポートが不完全な場合は理由を示し、終了コード 3 で終了します。
記録を削除しても転送元や転送先のオブジェクトは削除されません。
`},
	cliTaskCreateHelp: {`Create a transfer task
  oss-transfer-cli task create url-to-oss <list> <target-alias/bucket>   One public URL and key per line, separated by a tab
  oss-transfer-cli task create oss-to-oss <source-alias/bucket> <target-alias/bucket> [options]
  oss-transfer-cli task create oss-to-local <source-alias/bucket> --binding node=/target/path [options]
  oss-transfer-cli task create local-to-oss <target-alias/bucket> --binding node=/source/path [options]

  --sync [--reconcile-minutes 15..43200]
      Sync from object storage with changed (default) or size. Source deletions leave the target intact.
      Without notifications, only scheduled checks run, every 1440 minutes by default.
  --conflict skip|overwrite|changed|size  Existing objects. One-time transfers default to skip.
      skip: skip existing objects or files without comparing content
      overwrite: overwrite existing objects or files
      size: overwrite only when sizes differ. Same-size edits are skipped.
      changed: Overwrite if sizes or MD5 ETags differ or the source is newer.
               The check uses metadata. Sync also checks the last multipart copy.
               Without a fingerprint, same-size edits can be missed.
  --overwrite                       Same as --conflict overwrite
  --distribution affinity|balanced  Default balanced
  --include / --exclude <glob>    Match a relative path. ** crosses directories.
  --include-regex / --exclude-regex <RE2 expression>
  --include-prefix / --exclude-prefix <relative prefix>
      Repeat as needed. Any include matches. Exclusions take precedence.
  --date-after YYYY-MM-DDTHH:mm:ss   Modified after this time
  --date-before YYYY-MM-DDTHH:mm:ss  Modified before this time; later than the start
      Times without a zone use the Master's time zone; RFC 3339 with an offset also works, e.g. 2026-11-01T00:00:00+08:00
  --bandwidth-mbps <value>           Additional task limit, 0.1–1000000 Mbps
  --list-qps/--head-qps/--put-qps <value>  Task request limits across all selected nodes
      --list-qps covers both LIST operations and GET object reads.
  --request-id <ID>                  Reuse an attempt; generated when omitted

OSS-to-OSS
  --node <node[,node...]>            Repeatable; default all available nodes
  --prefix <prefix>                 Select a prefix; conflicts with --object-key
  --object-key <key>                Transfer one object
  --mapping preserve               Keep original keys (default)
  --mapping add-prefix --target-prefix <prefix>
  --mapping replace-prefix --prefix <source-prefix> [--target-prefix <target-prefix>]
  --mapping exact-key --object-key <source-key> --target-key <target-key>

Local transfers
  --binding <node=absolute-path>     Bind paths per node; repeatable
  --validate-only                   Precheck nodes and paths without creating tasks
  --skip-shared-check --yes         Skip the multi-node shared directory check (use with care);
            --yes confirms. If the nodes do not mount the same storage, an upload can miss
            files or read them from the wrong copy, and a download leaves the files split
            across each node's own directory, none of them complete; the task report still
            shows success, and takeover is not checked either. Nodes added later with task
            nodes are still checked, unless you confirm skipping the check again then.
            With a single bound node there is nothing to check, and the option is ignored.
            An upload source that no node can write (no write permission, read-only or
            full storage) usually does not need it: the precheck then compares up to 16
            sampled files by size and their first and last 64 KiB. That is weaker than the
            test file, and separate copies holding identical files also pass.
  Download: --prefix <prefix> or --object-key <key>
            --mapping as above, with paths relative to the bound directory
            --target-relative-path <path> for a single-object download
            --ranged-download auto|off Default auto: inside one Agent, objects of 128 MiB or
                more are read as concurrent byte ranges and written to the file in order.
                off uses one sequential stream per object; choose it only when the target
                storage or network handles parallel range reads badly (memory-constrained
                Agents, storage that throttles concurrent GETs) or when support asks.
                Fixed for the task's lifetime, including resume, retry and node changes.
  Upload: --target-prefix <prefix> or --target-key <key>
          An exact target key requires one file on one node.
  Upload distribution follows the binding count; multiple nodes must bind the same logical directory.

Register connection aliases with storage first. Paths belong to execution nodes;
/data, C:\data and UNC paths are supported. Local transfers run prechecks before submission.
Accepted tasks start automatically; query task status for completion.
After a lost response, retry with identical arguments and the returned --request-id; no duplicate is created.
Use a new ID after changing arguments or for another task. Services before 4.1 do not deduplicate;
check the task list before retrying there. Creation is never retried automatically.
`, `転送タスクの作成
  oss-transfer-cli task create url-to-oss <リスト> <転送先接続名/バケット>   公開 URL とキーをタブ区切りで 1 行ずつ指定
  oss-transfer-cli task create oss-to-oss <転送元接続名/バケット> <転送先接続名/バケット> [オプション]
  oss-transfer-cli task create oss-to-local <転送元接続名/バケット> --binding ノード=/転送先パス [オプション]
  oss-transfer-cli task create local-to-oss <転送先接続名/バケット> --binding ノード=/転送元パス [オプション]

  --sync [--reconcile-minutes 15..43200]
      継続同期の転送元はオブジェクトストレージです。changed（既定）または size を選択します。
      転送元で削除しても転送先には残ります。通知がない場合は定期照合のみです（既定は 1440 分ごと）。
  --conflict skip|overwrite|changed|size  転送先が存在する場合の処理。単発の転送では skip が既定です。
      skip: 既存のオブジェクトまたはファイルをスキップ（内容は比較しません）
      overwrite: 既存のオブジェクトまたはファイルを上書き
      size: サイズが異なる場合のみ上書き。同じサイズの変更はスキップします。
      changed: サイズや MD5 ETag が異なるか、転送元の方が新しい場合に上書きします。
               内容は読み取らず、継続同期ではマルチパートの前回の同期記録も参照します。
               識別情報がない場合、同じサイズの変更を見逃すことがあります。
  --overwrite                       --conflict overwrite と同じ
  --distribution affinity|balanced  既定: balanced
  --include / --exclude <glob>    相対パスに一致。** はディレクトリをまたぎます。
  --include-regex / --exclude-regex <RE2 正規表現>
  --include-prefix / --exclude-prefix <相対パスのプレフィックス>
      複数指定可。いずれかの包含条件に一致すれば対象となり、除外条件が優先されます。
  --date-after YYYY-MM-DDTHH:mm:ss   更新日時の開始条件
  --date-before YYYY-MM-DDTHH:mm:ss  更新日時の終了条件。開始より後を指定
      タイムゾーンのない時刻は Master のタイムゾーンで解釈されます。オフセット付きの RFC 3339（例: 2026-11-01T00:00:00+08:00）も使えます
  --bandwidth-mbps <値>              タスクの追加上限。0.1～1000000 Mbps
  --list-qps/--head-qps/--put-qps <値>  選択した全ノード合計のタスクリクエスト上限
      --list-qps は LIST 列挙と GET オブジェクト読み取りの両方に適用。
  --request-id <ID>                  同じ作成試行の ID を使用。省略時は自動生成

OSS 間転送
  --node <ノード[,ノード...]>        複数回指定可能。既定は利用可能な全ノード
  --prefix <プレフィックス>          転送範囲。--object-key とは併用不可
  --object-key <Key>                単一オブジェクトを転送
  --mapping preserve               元の Key を保持（既定）
  --mapping add-prefix --target-prefix <プレフィックス>
  --mapping replace-prefix --prefix <転送元プレフィックス> [--target-prefix <転送先プレフィックス>]
  --mapping exact-key --object-key <転送元 Key> --target-key <転送先 Key>

ローカル転送
  --binding <ノード=絶対パス>        ノードごとのパス。複数回指定可能
  --validate-only                   作成せずにノードとパスを事前チェック
  --skip-shared-check --yes         複数ノードの共有ディレクトリ検証を省略（注意して使用）。--yes で確認します。
                    各ノードが同じストレージをマウントしていない場合、アップロードではファイルの
                    漏れや誤ったコピーからの読み取りが起き、ダウンロードではファイルが各ノードの
                    ディレクトリに分散してどれも完全になりません。タスクレポートは成功と表示され、
                    自動引き継ぎも検証されません。後から task nodes で追加するノードは、その時点で
                    改めて省略を確認しない限り検証されます。ノードが 1 つだけの場合は検証する対象が
                    ないため、このオプションは無視されます。
                    どのノードも書き込めない（書き込み権限なし、読み取り専用、容量不足）アップロード
                    元では通常は不要です。事前チェックは最大 16 個の抽出ファイルのサイズと先頭・末尾
                    64 KiB を比較します。テストファイルによる検証より弱く、同じファイルを持つ別の
                    コピーでも一致します。
  ダウンロード: --prefix <プレフィックス> または --object-key <Key>
                --mapping は上記と同様。転送先は指定ディレクトリからの相対パス
                --target-relative-path <パス> は単一オブジェクトのみ
                --ranged-download auto|off 既定: auto。1 つの Agent 内で 128 MiB 以上の
                    オブジェクトをバイト範囲ごとに並列取得し、ファイルへ順番に書き込みます。
                    off はオブジェクトごとに 1 本の順次ストリームで取得します。転送先の
                    ストレージやネットワークが並列の範囲取得に向かない場合（Agent のメモリ
                    不足、同時 GET を制限するストレージ）やサポートの指示時のみ使用します。
                    再開、再試行、ノード変更後もタスクの間は変わりません。
  アップロード: --target-prefix <プレフィックス> または --target-key <Key>
                単一 Key の指定は 1 ノード上の 1 ファイルに限ります。
  分配方式はノード数に従います。複数ノードには同じ論理ディレクトリを指定してください。

接続エイリアスは先に storage で登録してください。パスは実行ノード上のパスです。
/data、C:\data、UNC パスに対応します。ローカル転送は送信前に事前チェックを行います。
受理されたタスクは自動開始します。完了はタスク状態で確認してください。
応答を受信できなかった場合、同じ引数と返された --request-id で再試行でき、重複して作成されません。
引数を変えた場合や別タスクには新しい ID を使ってください。4.1 より前のサービスは重複排除に対応しないため、
再試行前に一覧を確認してください。作成リクエストは自動再試行されません。
`},
	cliTaskImportHelp: {`Bulk task import
Usage: oss-transfer-cli task import buckets|tasks|local <file> [options]

  buckets  Bucket migration requests: JSON array or headerless CSV
  tasks    OSS child task requests: JSON array
  local    Local transfer requests: JSON array; prechecked before submission

  --file <file>                 Alternative to the positional file argument
  --format json|csv             Inferred by extension; .csv/.txt use CSV
  --balanced                    Set distributionMode to balanced
  --validate-only               local only: precheck without creating tasks
  --request-id <ID>              Reuse this batch attempt; generated when omitted

CSV columns (no header; last three optional):
  source-alias/bucket,target-alias/bucket,dateAfter,overwrite,distributionMode
  source/photos,target/archive,2026-09-01T00:00:00,false,balanced

JSON uses WebUI API request fields. Example for buckets:
  [{"sourceS3Alias":"source","sourceBucket":"photos","destS3Alias":"target","destBucket":"archive","eligibleWorkerNodes":["10.0.0.2"],"distributionMode":"balanced"}]
local download rows (OSS_TO_LOCAL) may set "rangedDownload":"auto" or "off"; omitted means auto.
Same meaning as task create --ranged-download; other directions reject off.
local rows may set "skipSharedCheck":true to skip the multi-node shared directory check; they must
also set "skipSharedCheckAcknowledged":true to confirm that every execution node mounts the same
storage. The consequences are those of task create --skip-shared-check; import warns for each such row.
A marker in tasks rows is not used: each subtask scans its whole range after startKey and does not resume
from a checkpoint; objects that already exist at the destination are handled by the conflict policy.
Import warns for each row that sets a marker.

  oss-transfer-cli task import buckets ./buckets.csv
  oss-transfer-cli task import local ./local-requests.json --validate-only

Requests must form a non-empty array. The server still validates nodes, credentials and paths.
On partial acceptance or lost responses, retry with the original file, arguments and --request-id.
Do not remove/reorder rows or change arguments while reusing the ID. Prechecks do not use request IDs.
Services before 4.1 do not deduplicate; check the task list before retrying there. Creation is never retried automatically.
`, `タスクの一括インポート
使い方: oss-transfer-cli task import buckets|tasks|local <ファイル> [オプション]

  buckets  バケット移行。JSON 配列またはヘッダーなし CSV
  tasks    OSS 子タスク。JSON 配列
  local    ローカル転送。JSON 配列。送信前に事前チェック

  --file <ファイル>              位置引数の代わりにファイルを指定
  --format json|csv             拡張子から判定。.csv/.txt は CSV
  --balanced                    distributionMode を balanced に設定
  --validate-only               local のみ。作成せずに事前チェック
  --request-id <ID>              一括作成の試行 ID を使用。省略時は自動生成

CSV の列（ヘッダーなし、最後の 3 列は省略可能）:
  転送元接続名/バケット,転送先接続名/バケット,dateAfter,overwrite,distributionMode
  source/photos,target/archive,2026-09-01T00:00:00,false,balanced

JSON は WebUI API の項目を使用します。buckets の例:
  [{"sourceS3Alias":"source","sourceBucket":"photos","destS3Alias":"target","destBucket":"archive","eligibleWorkerNodes":["10.0.0.2"],"distributionMode":"balanced"}]
local のダウンロード行（OSS_TO_LOCAL）では "rangedDownload":"auto" または "off" を指定できます。
省略時は auto です。意味は task create --ranged-download と同じで、他の方向では off を指定できません。
local の行で "skipSharedCheck":true を指定すると複数ノードの共有ディレクトリ検証を省略します。
すべての実行ノードが同じストレージをマウントしていることの確認として "skipSharedCheckAcknowledged":true も
必要です。影響は task create --skip-shared-check と同じで、インポート時に該当する行ごとに警告します。
tasks の行の marker は使用されません。各子タスクは startKey より後の範囲全体をスキャンし、チェックポイントからは
再開しません。転送先に既にあるオブジェクトは競合ポリシーに従って処理します。marker を指定した行ごとに警告します。

  oss-transfer-cli task import buckets ./buckets.csv
  oss-transfer-cli task import local ./local-requests.json --validate-only

リクエストは空でない配列にしてください。サーバーでもノード、認証情報、パスを検証します。
一部受理や応答消失時は、元のファイル、引数、--request-id で再試行できます。
同じ ID で行の削除・並べ替え・引数変更はしないでください。事前チェックには ID を使いません。
4.1 より前のサービスは重複排除に対応しません。再試行前に一覧を確認してください。作成は自動再試行されません。
`},
	cliNodeHelp: {`Execution nodes
Usage: oss-transfer-cli node <subcommand> [arguments]

  list                            Node configuration and connection status
  show <node>                     Node runtime status
  details <node>                  Host, interface IPs and mounted directories
  network [--public-url URL] [--agent-url URL]
  add <node> [--label name] [--master-url URL]
  invite [--address node] [--label name] [--master-url URL]
  update <node> [--address new-address] [--label name]
  update <node> --child-concurrency 32 --object-concurrency 4
  update <node> --scan-concurrency 4
  update <node> --concurrency-mode adaptive  Adaptive mode, or manual for fixed limits
  update <node> --finalize-concurrency 12   1–128 concurrent finalizations, or auto
  remove <node> --yes              Remove the registration

  oss-transfer-cli node list --watch 5
  oss-transfer-cli node add 10.0.0.2 --label data-node
  oss-transfer-cli node update 10.0.0.2 --scan-concurrency 4
  oss-transfer-cli node remove 10.0.0.2 --yes

Use the Node ID column from node list to select a node in commands. Add nodes with agent invite; --address accepts a name, IPv4 or IPv6 and is generated when omitted.
Agent addresses cannot be edited after registration; join again when replacing a node.
node network retains legacy address settings. New invitations use the current CLI connection address; --master-url sets an address the Agent can reach.
The server checks identity, active tasks and Master restrictions. Unresponsive nodes are listed.
--child-concurrency (1–256, default 32) and --object-concurrency (objects per child task, 1–64, default 4) take effect at once. A product above 1024 requires an up-to-date Agent and a high enough open-file limit on the node.
--scan-concurrency sets how many scans can run at once (1–16, default 2); in the Scans column of node list, 1/2 means that 1 scan is running under a limit of 2. Lowering it does not interrupt running scans; new scans start only once fewer scans than the new limit are running. Agents running an older version keep a fixed scan concurrency of 2 until they are updated.
Removing a node makes the task reports (per-object results) and object comparison results stored on it unavailable; export them first with task report and object export if you need them.
Use --json for queue/raw rate data; use limit list for limits.
`, `実行ノード
使い方: oss-transfer-cli node <サブコマンド> [引数]

  list                            ノード設定と接続状態を表示
  show <ノード>                   稼働状態を表示
  details <ノード>                ホスト、インターフェース IP、マウントを表示
  network [--public-url URL] [--agent-url URL]
  add <ノード> [--label 名前] [--master-url URL]
  invite [--address ノード] [--label 名前] [--master-url URL]
  update <ノード> [--address 新アドレス] [--label 名前]
  update <ノード> --child-concurrency 32 --object-concurrency 4
  update <ノード> --scan-concurrency 4
  update <ノード> --concurrency-mode adaptive  自動調整、manual で手動に切り替え
  update <ノード> --finalize-concurrency 12   確定並列数 1–128、auto で自動設定
  remove <ノード> --yes            登録を解除

  oss-transfer-cli node list --watch 5
  oss-transfer-cli node add 10.0.0.2 --label data-node
  oss-transfer-cli node update 10.0.0.2 --scan-concurrency 4
  oss-transfer-cli node remove 10.0.0.2 --yes

コマンドのノード指定には node list の「ノード ID」列を使います。追加は agent invite を使い、--address は名前、IPv4、IPv6 に対応します。省略時は自動生成されます。
登録済み Agent のアドレスは直接変更できません。置き換え時は再参加してください。
node network は旧版のアドレス設定を保持します。新しい招待は CLI の接続先を使用します。Agent が接続できるアドレスは --master-url で指定できます。
サーバーが ID、実行中タスク、Master の制約を確認します。応答しないノードも表示します。
--child-concurrency（1–256、既定 32）と --object-concurrency（サブタスクごとのオブジェクト並列数、1–64、既定 4）はすぐに反映されます。両者の積が 1024 を超える場合は、古い Agent を先に更新し、ノードのオープンファイル数の上限も十分に確保してください。
--scan-concurrency は同時に実行できるスキャンの数です（1–16、既定値 2）。node list の「スキャン」列の 1/2 は、上限 2 のうち 1 件のスキャンが実行中であることを示します。値を下げても実行中のスキャンは中断されません。実行中のスキャンが新しい上限を下回ってから、新しいスキャンを開始します。古いバージョンの Agent はスキャン並列数が 2 に固定されており、アップグレードするまで変更できません。
ノードを削除すると、そのノードに保存されているタスクレポート（オブジェクトごとの結果）とオブジェクト比較の結果は取得できなくなります。必要な場合は先に task report と object export でエクスポートしてください。
キューや速度の生データは --json、上限は limit list で確認できます。
`},
	cliAgentHelp: {`Agent management
Usage: oss-transfer-cli agent <subcommand> [arguments]

  invite [--label name] [--address node] [--master-url URL]
  invite-status <invitation-ID>   Check whether the Agent has joined
  list                            List registered Agents
  show <node>                     Connection, queues, roots and limits
  details <node>                  Host, interface IPs and mounted directories
  update <node> [--label name] [--local-root path ...]
  update <node> --clear-local-roots
  update <node> --child-concurrency 32 --object-concurrency 4
  update <node> --scan-concurrency 4
  update <node> --concurrency-mode adaptive  Adaptive mode, or manual for fixed limits
  update <node> --finalize-concurrency 12   1–128 concurrent finalizations, or auto
  remove <node> --yes              Revoke registration

  oss-transfer-cli agent invite --address storage-node --label transfer-node
  oss-transfer-cli agent update storage-node --local-root /mnt/data --local-root /mnt/archive
  oss-transfer-cli agent update windows-node --local-root 'D:\data'
  oss-transfer-cli agent remove storage-node --yes

--master-url sets the address Agents use to reach Master; it defaults to the current CLI connection address.
Invitations expire after 30 minutes and can be used once. On the host to add, run one of the commands: the native installer for Linux, macOS or FreeBSD, the Windows PowerShell command, or the Docker command (also for Docker Desktop).
--local-root uses absolute paths on the Agent OS and replaces the existing root list.
--child-concurrency (1–256, default 32) and --object-concurrency (objects per child task, 1–64, default 4) take effect at once. A product above 1024 requires an up-to-date Agent and a high enough open-file limit on the node.
--scan-concurrency sets how many scans can run at once (1–16, default 2). Lowering it does not interrupt running scans; new scans start only once fewer scans than the new limit are running. Agents running an older version keep a fixed scan concurrency of 2 until they are updated.
Removing a node makes the task reports (per-object results) and object comparison results stored on it unavailable; export them first with task report and object export if you need them.
`, `Agent 管理
使い方: oss-transfer-cli agent <サブコマンド> [引数]

  invite [--label 名前] [--address ノード] [--master-url URL]
  invite-status <招待ID>          ノードの参加状況を確認
  list                            登録済み Agent を表示
  show <ノード>                   接続、キュー、ルート、制限を表示
  details <ノード>                ホスト、インターフェース IP、マウントを表示
  update <ノード> [--label 名前] [--local-root パス ...]
  update <ノード> --clear-local-roots
  update <ノード> --child-concurrency 32 --object-concurrency 4
  update <ノード> --scan-concurrency 4
  update <ノード> --concurrency-mode adaptive  自動調整、manual で手動に切り替え
  update <ノード> --finalize-concurrency 12   確定並列数 1–128、auto で自動設定
  remove <ノード> --yes            登録を解除

  oss-transfer-cli agent invite --address storage-node --label transfer-node
  oss-transfer-cli agent update storage-node --local-root /mnt/data --local-root /mnt/archive
  oss-transfer-cli agent update windows-node --local-root 'D:\data'
  oss-transfer-cli agent remove storage-node --yes

--master-url は Agent が接続する Master の URL です。省略時は CLI の接続先を使用します。
招待の有効期限は 30 分で、1 回のみ使用できます。追加するホストで、Linux / macOS / FreeBSD のネイティブインストールコマンド、Windows PowerShell コマンド、Docker コマンド（Docker Desktop でも可）のいずれかを実行してください。
--local-root は Agent の OS 上の絶対パスです。既存のルート一覧を置き換えます。
--child-concurrency（1–256、既定 32）と --object-concurrency（サブタスクごとのオブジェクト並列数、1–64、既定 4）はすぐに反映されます。両者の積が 1024 を超える場合は、古い Agent を先に更新し、ノードのオープンファイル数の上限も十分に確保してください。
--scan-concurrency は同時に実行できるスキャンの数です（1–16、既定値 2）。値を下げても実行中のスキャンは中断されません。実行中のスキャンが新しい上限を下回ってから、新しいスキャンを開始します。古いバージョンの Agent はスキャン並列数が 2 に固定されており、アップグレードするまで変更できません。
ノードを削除すると、そのノードに保存されているタスクレポート（オブジェクトごとの結果）とオブジェクト比較の結果は取得できなくなります。必要な場合は先に task report と object export でエクスポートしてください。
`},
	cliSetupHelp: {`First login
  oss-transfer-cli login
  oss-transfer-cli change-password

Use the admin password printed after installation, then change it.
setup status remains available for existing scripts. No setup step is needed.
`, `初回ログイン
  oss-transfer-cli login
  oss-transfer-cli change-password

インストール時に表示された admin の初期パスワードでログインし、変更してください。
`},
	cliStorageHelp: {`Storage connections
Usage: oss-transfer-cli storage <subcommand> [arguments]

  list                            List connections with masked credentials
  add <alias> --endpoint URL --access-key-env NAME --secret-key-env NAME
  update <alias> [fields]          Keep unspecified values
  remove <alias> --yes             Remove and sync to execution nodes
  buckets <alias> [--bucket NAME]  List buckets and check the connection
  test <alias> [--bucket NAME]     Check the connection: list buckets, then list objects in one bucket with the effective addressing
      With --bucket, checks each request a migration makes (list, HEAD, GET); exits 1 if a required one fails
      --write                       Also check writing: conditional PUT, read back, multipart upload; writes and deletes a test object.
                                    Aborting the multipart upload and deleting the test object are not needed to write; a failure only warns
      --prefix <prefix>             Prefix the write check writes below; a missing trailing "/" is added, as
                                    --mapping add-prefix adds a target prefix. For a key that may only write below a prefix,
                                    enter the migration's target prefix, for example backup/. Needs --write

  --endpoint <http[s]://host>      For example https://s3.example.com or http://10.0.0.5:9000
  --region <region>               S3 signing region
  --access-key-env <NAME>          Or --access-key-file <file>
  --secret-key-env <NAME>          Or --secret-key-file <file>
  --session-token-env <NAME>       Or --session-token-file <file>
  --clear-session-token           Remove the saved temporary credential token
  --validate true|false           Check the connection before saving; default true
  --v2-signer default|true|false   Signature version: default is V4, true is V2
  --path-style auto|true|false     Addressing; default auto

Addressing
  auto   Path-style when the endpoint has a port, or its host is an IP address,
         localhost, a name without a dot, or ends with .internal, .local or .lan;
         otherwise virtual-hosted. Self-hosted S3 (MinIO, SeaweedFS, Ceph) is
         usually path-style automatically; AWS, JD Cloud and other cloud
         domains stay virtual-hosted.
  true   Always path-style (http://endpoint/bucket/key)
  false  Always virtual-hosted (http://bucket.endpoint/key)

  oss-transfer-cli storage add source --endpoint https://oss.example.com --access-key-env OSS_ACCESS_KEY --secret-key-env OSS_SECRET_KEY
  oss-transfer-cli storage add minio --endpoint http://10.0.0.5:9000 --access-key-env MINIO_ACCESS_KEY --secret-key-env MINIO_SECRET_KEY
  oss-transfer-cli storage update source --path-style true
  oss-transfer-cli storage test source
  oss-transfer-cli storage test scoped --bucket only-bucket
  oss-transfer-cli storage test target --bucket backup --write
  oss-transfer-cli storage test team --bucket shared --write --prefix team-a/
  oss-transfer-cli storage remove source --yes

Credentials come from environment variables or files, not command-line values.
After a connection is saved or removed, nodes that have not synchronized yet are listed and the
command exits with status 3; those nodes synchronize before they next run a task or an object comparison.
After a connection is removed, every task that uses it, running or stopped, cannot continue until a connection with the same name is added again.
A connection check lists buckets (ListBuckets), then lists at most one object in one bucket (ListObjectsV2).
Keys limited to one bucket cannot list buckets: saving only warns, and test --bucket checks that bucket.
Actual operations validate read and write permissions. Failures show the cause and advice first; add --verbose for the original error.
`, `ストレージ接続
使い方: oss-transfer-cli storage <サブコマンド> [引数]

  list                            認証情報を伏せて接続一覧を表示
  add <接続名> --endpoint URL --access-key-env NAME --secret-key-env NAME
  update <接続名> [変更項目]       未指定項目は現在の値を保持
  remove <接続名> --yes            削除して実行ノードに同期
  buckets <接続名> [--bucket 名前] バケット一覧を表示して接続を確認
  test <接続名> [--bucket 名前]    接続を確認: バケットを一覧し、実際のアドレス指定で 1 つのバケットのオブジェクトを一覧
      --bucket を指定すると、移行で使う操作（一覧、HEAD、GET）を 1 つずつ確認し、必須の項目が失敗すれば終了コード 1
      --write                       書き込みも確認: 条件付き PUT、読み戻し、マルチパートアップロード。テストオブジェクトを書き込んで削除します。
                                    マルチパートアップロードの中止とテストオブジェクトの削除は書き込みに不要で、失敗しても注意を表示するだけです
      --prefix <プレフィックス>      書き込みの確認に使うプレフィックス。テストオブジェクトをこの下に書き込みます。末尾に「/」がなければ、
                                    --mapping add-prefix で転送先プレフィックスを付けるときと同じく補います。キーが特定のプレフィックスにしか
                                    書き込めない場合は、移行先のプレフィックス（例: backup/）を指定します。--write と一緒に指定してください

  --endpoint <http[s]://ホスト>    例: https://s3.example.com、http://10.0.0.5:9000
  --region <リージョン>            S3 署名リージョン
  --access-key-env <NAME>          または --access-key-file <ファイル>
  --secret-key-env <NAME>          または --secret-key-file <ファイル>
  --session-token-env <NAME>       または --session-token-file <ファイル>
  --clear-session-token           保存済みの一時認証トークンを削除
  --validate true|false           保存前に接続を確認。既定: true
  --v2-signer default|true|false   署名バージョン: default は V4、true は V2
  --path-style auto|true|false     アドレス指定。既定: auto

アドレス指定
  auto   エンドポイントにポートがある場合、またはホストが IP アドレス、localhost、
         ドットを含まない名前、.internal・.local・.lan で終わる名前の場合はパス形式、
         それ以外は仮想ホスト形式。セルフホストの S3（MinIO、SeaweedFS、Ceph）は
         通常自動でパス形式になり、AWS や JD Cloud などのクラウドのドメインは仮想ホスト形式のままです。
  true   常にパス形式（http://endpoint/bucket/key）
  false  常に仮想ホスト形式（http://bucket.endpoint/key）

  oss-transfer-cli storage add source --endpoint https://oss.example.com --access-key-env OSS_ACCESS_KEY --secret-key-env OSS_SECRET_KEY
  oss-transfer-cli storage add minio --endpoint http://10.0.0.5:9000 --access-key-env MINIO_ACCESS_KEY --secret-key-env MINIO_SECRET_KEY
  oss-transfer-cli storage update source --path-style true
  oss-transfer-cli storage test source
  oss-transfer-cli storage test scoped --bucket only-bucket
  oss-transfer-cli storage test target --bucket backup --write
  oss-transfer-cli storage test team --bucket shared --write --prefix team-a/
  oss-transfer-cli storage remove source --yes

認証情報は環境変数またはファイルから読み取ります。コマンドラインには直接指定しません。
接続を保存または削除した後、まだ同期していない実行ノードがあれば一覧に表示し、終了コード 3 で終了します。
これらのノードは、次にタスクまたはオブジェクト比較を実行する前に自動で同期します。
接続を削除すると、その接続を使うタスクは実行中か停止中かを問わず、同じ名前の接続を追加し直すまで続行できません。
接続確認ではバケットを一覧し（ListBuckets）、1 つのバケットのオブジェクトを最大 1 件一覧します（ListObjectsV2）。
1 つのバケットに限定したキーはバケットを一覧できません。保存時は警告のみで、test --bucket でそのバケットを確認できます。
読み取り・書き込み権限は実際の操作で検証します。失敗時は原因と対処を先に表示し、元のエラーは --verbose で確認できます。
`},
	cliLimitHelp: {`Node rate limits
Usage: oss-transfer-cli limit <subcommand> [arguments]

  list                            Target/running limits and automatic adjustment status
  set <list|put|head|bandwidth|local-ops|local-bandwidth> <value|unlimited> (--worker NODE|--all)
       [--unit bps|Kbps|Mbps|Gbps|MB/s|GB/s]
  history [--limit 50]             Recent changes across all nodes, newest first; --limit is 1–200 in total
  adjustment --worker NODE --event-id ID [--cursor CURSOR]

  oss-transfer-cli limit set bandwidth 200 --worker 10.0.0.2
  oss-transfer-cli limit set bandwidth 1 --unit Gbps --all
  oss-transfer-cli limit set put 500 --all
  oss-transfer-cli limit set bandwidth unlimited --worker 10.0.0.2
  oss-transfer-cli limit set local-bandwidth 200 --unit MB/s --all
  oss-transfer-cli limit set local-ops 500 --worker 10.0.0.2
  oss-transfer-cli limit list --watch 5
  oss-transfer-cli limit adjustment --worker 10.0.0.2 --event-id EVENT_ID

bandwidth defaults to Mbps; other limits use requests/second and reject --unit.
local-ops and local-bandwidth limit the node's access to local storage: local-ops counts files opened,
created or looked up plus directory reads, one per 1,024 names, per second; local-bandwidth is the data
read from and written to local files (Mbps by default, or MB/s). Both are unlimited by default.
Values must be greater than zero; use unlimited to remove a limit.
Select one node or --all. Use task bandwidth for an additional task limit.
Adjustment details retain nextCursor, done, historyComplete and process restart information.
`, `ノードの速度制限
使い方: oss-transfer-cli limit <サブコマンド> [引数]

  list                            目標上限、動作上限、自動調整の状態を表示
  set <list|put|head|bandwidth|local-ops|local-bandwidth> <値|unlimited> (--worker ノード|--all)
       [--unit bps|Kbps|Mbps|Gbps|MB/s|GB/s]
  history [--limit 50]             全ノードの最近の調整（新しい順）。--limit は合計 1～200 件
  adjustment --worker ノード --event-id ID [--cursor カーソル]

  oss-transfer-cli limit set bandwidth 200 --worker 10.0.0.2
  oss-transfer-cli limit set bandwidth 1 --unit Gbps --all
  oss-transfer-cli limit set put 500 --all
  oss-transfer-cli limit set bandwidth unlimited --worker 10.0.0.2
  oss-transfer-cli limit set local-bandwidth 200 --unit MB/s --all
  oss-transfer-cli limit set local-ops 500 --worker 10.0.0.2
  oss-transfer-cli limit list --watch 5
  oss-transfer-cli limit adjustment --worker 10.0.0.2 --event-id EVENT_ID

bandwidth の既定単位は Mbps、他の制限は回/秒で、--unit は使えません。
local-ops と local-bandwidth はノードのローカルストレージへのアクセスを制限します。local-ops は 1 秒あたりに
ファイルを開く・作成する・照会する回数とディレクトリを読み取る回数（名前 1,024 件ごとに 1 回）、local-bandwidth
はローカルファイルの読み書き量（既定 Mbps、MB/s も可）です。どちらも既定では無制限です。
値は 0 より大きくしてください。解除には unlimited を使用します。
対象ノードまたは --all を明示します。タスクの追加上限には task bandwidth を使用します。
詳細には nextCursor、done、historyComplete、プロセスの再起動情報が保持されます。
`},
	cliExceptionsHelp: {`Exception records
Usage: oss-transfer-cli exceptions list|export|clear <type> [options]

Types: failed (failed objects), fallback (fallback transfers of the legacy engine; the current version no longer creates them), local (local failures).
  list failed|fallback [--task-id ID] [--source-bucket BUCKET] [--dest-bucket BUCKET]
                       [--worker NODE] [--limit 1000]
  list local [--task-id ID] [--worker NODE] [--direction OSS_TO_LOCAL|LOCAL_TO_OSS]
             [--endpoint VALUE] [--storage-id ID] [--offset 0] [--limit 25]
  export failed|fallback --output file.csv [same filters as list]
  export local --output file.zip
  clear failed|local --task-id ID --yes
  clear failed|local --all --yes

CSV contains this query's records and completeness/truncation indicators; existing files are not overwritten.
Local ZIP exports all local task reports without filters; use task report for one task.
Only ended or stopped tasks can be exported. Clear removes recovered or skipped exception records;
unresolved failures and tasks remain. Use filters or --all, not both.
Filters: --task-id, --worker, --direction, --source-bucket, --dest-bucket, --endpoint.
partial (complete false) means an offline Agent has unfinished subtasks whose failures may not be
reported yet; truncated describes the size cap. Legacy caps may return truncatedWorkers;
use ZIP reports for more records. A downloaded report does not confirm transfer correctness.

  oss-transfer-cli exceptions export failed --task-id 224 --output task-224-failures.csv
  oss-transfer-cli exceptions list local --direction OSS_TO_LOCAL --offset 25 --limit 25
`, `例外記録
使い方: oss-transfer-cli exceptions list|export|clear <種別> [オプション]

種別: failed（失敗オブジェクト）、fallback（旧転送エンジンの代替転送の記録。現在のバージョンでは作成されません）、local（ローカル転送の失敗）。
  list failed|fallback [--task-id ID] [--source-bucket バケット] [--dest-bucket バケット]
                       [--worker ノード] [--limit 1000]
  list local [--task-id ID] [--worker ノード] [--direction OSS_TO_LOCAL|LOCAL_TO_OSS]
             [--endpoint 値] [--storage-id ID] [--offset 0] [--limit 25]
  export failed|fallback --output ファイル.csv [list と同じ絞り込み条件]
  export local --output ファイル.zip
  clear failed|local --task-id ID --yes
  clear failed|local --all --yes

CSV は今回の記録と完全性・件数省略の情報を出力します。既存ファイルは上書きしません。
ローカル ZIP は絞り込まず全ローカルタスクを出力します。単一タスクには task report を使用します。
出力できるのは終了・停止したタスクのみです。削除するのは回復済み・スキップ済みの例外記録です。
未解決の失敗とタスクは残ります。絞り込み条件と --all は併用できません。
絞り込み: --task-id、--worker、--direction、--source-bucket、--dest-bucket、--endpoint。
partial（complete が false）は、未完了のサブタスクを持つノードがオフラインで、失敗記録がまだ報告されていない可能性を示します。
truncated は件数上限による省略を示します。
truncatedWorkers が返された場合、詳細には ZIP レポートを使用してください。
ダウンロード成功は転送データの検証完了を示しません。

  oss-transfer-cli exceptions export failed --task-id 224 --output task-224-failures.csv
  oss-transfer-cli exceptions list local --direction OSS_TO_LOCAL --offset 25 --limit 25
`},
	cliObjectHelp: {`Compare objects
Usage: oss-transfer-cli object <subcommand> [arguments]

Subcommands
  compare --task-id TASK_ID [--mode metadata|size-only|content]
                                  Use the task's source, destination, key mapping and filters
  compare --source-bucket ALIAS/BUCKET --dest-bucket ALIAS/BUCKET [--scope prefix]
          [--source-prefix PREFIX] [--dest-prefix PREFIX] [--mode metadata|size-only|content]
                                  Compare two prefixes; without prefixes, whole buckets
  compare --source-bucket ALIAS/BUCKET --source-key KEY --dest-bucket ALIAS/BUCKET --dest-key KEY
          [--scope object] [--mode metadata|size-only|content]
                                  Compare one object
  compare --source-local DIR --dest-bucket ALIAS/BUCKET --node NODE [--size-only]
  compare --url-list FILE --dest-local DIR --node NODE [--download]
  --source-local and --dest-local use absolute paths on the same selected Agent.
  --url-list is source-only. Enter a public HTTP(S) URL and a key per line, separated by a tab.
  --size-only compares lengths and can miss content changes. --download streams both sides for SHA-256.
  --one-way ignores extra targets. --checkers 1-64 sets concurrent checks.
  --date-after and --date-before filter source modification times, including the start and excluding the end.
  Repeat --include, --exclude, --include-regex, --exclude-regex, --include-prefix or --exclude-prefix to filter keys.
  --task-id inherits filters. For a local or URL task, add --size-only or --download.

  list                            List comparisons on every node with their status
  status <ID> [--after NUMBER] [--limit 1–1000] [--status RESULT[,RESULT...]]
                                  Show counts and a page of differences; 50 per page by default
  export <ID> --output FILE [--format zip|jsonl] [--status RESULT[,RESULT...]]
                                  Export every stored difference; ZIP by default
  resume <ID>                     Continue an interrupted, failed or canceled comparison after its checkpoint
  cancel <ID>                     Cancel a running comparison
  delete <ID>                     Delete the results of a finished comparison

Results
  DIFFERENT, ETAG_MISMATCH (ETag differs), MISSING_TARGET (missing from target), EXTRA_TARGET (only on target),
  CHANGED_DURING_COMPARE, ERROR (read failed), BOTH_MISSING (missing on both sides).

Examples
  oss-transfer-cli object compare --source-bucket source/photos --dest-bucket target/archive --source-prefix '2026/' --dest-prefix 'backup/'
  oss-transfer-cli object compare --source-bucket source/photos --source-key '2026/a.jpg' --dest-bucket target/archive --dest-key 'backup/a.jpg' --mode content
  oss-transfer-cli object list
  oss-transfer-cli object status <comparison-id> --watch 5
  oss-transfer-cli object status <comparison-id> --status MISSING_TARGET,DIFFERENT --limit 200
  oss-transfer-cli object export <comparison-id> --output comparison.zip
  oss-transfer-cli object resume <comparison-id>

Notes
  --scope is optional: object when --source-key/--dest-key are given, otherwise prefix. Manual local and URL comparisons default to size-only, bucket pairs to metadata.
  compare starts the comparison in the background and prints its ID. For a single object it waits up to 15 seconds
  and, when the comparison has finished, prints the result as status does.
  Empty prefixes compare whole buckets. Keys are matched after removing each prefix.
  metadata checks size, Content-Type, Content-Encoding, Content-Disposition, Cache-Control and custom metadata without reading content.
  Matching metadata does not prove matching content: when both ETags are plain MD5 values and differ, the result is ETAG_MISMATCH. Use content to confirm content.
  content streams both objects into SHA-256 without writing local files. Read traffic is charged by your provider.
  Modification time and storage class do not determine equality. Objects changed during comparison are reported separately.
  A comparison runs concurrently in the background on one node, which keeps its differences for at most 30 days by default; list finds comparison IDs again.
  When the comparison results on a node exceed its storage budget (2 GiB by default) or number more than 500, the comparisons that ended earliest are deleted first.
  The ZIP holds differences.csv, retry-source-keys.incr and summary.json. When both prefixes are equal,
  import-inventory can use retry-source-keys.incr to transfer missing, different or ETag-mismatched objects again.
  After an Agent restart or update, a comparison continues automatically when storage connections did not change;
  otherwise resume continues after the checkpoint and keeps the counts.
  When differences exceed the node's storage budget or free disk space runs low, later differences are counted but not stored.
  Exit code 3: status shows truncated differences, export is incomplete, or list cannot reach a node.
  delete removes finished comparisons only. If an ID starts with -, put -- before it, as in object status -- -abc.
  Keys and prefixes are passed unchanged. Quote shell metacharacters and spaces.
`, `オブジェクトの比較
使い方: oss-transfer-cli object <サブコマンド> [引数]

サブコマンド
  compare --task-id 親タスクID [--mode metadata|size-only|content]
                                  タスクの転送元、転送先、キー変換とフィルターを使用
  compare --source-bucket 接続名/バケット --dest-bucket 接続名/バケット [--scope prefix]
          [--source-prefix プレフィックス] [--dest-prefix プレフィックス] [--mode metadata|size-only|content]
                                  2 つのプレフィックスを比較。プレフィックスがなければバケット全体
  compare --source-bucket 接続名/バケット --source-key Key --dest-bucket 接続名/バケット --dest-key Key
          [--scope object] [--mode metadata|size-only|content]
                                  1 つのオブジェクトを比較
  compare --source-local DIR --dest-bucket 接続名/バケット --node ノード [--size-only]
  compare --url-list FILE --dest-local DIR --node ノード [--download]
  --source-local、--dest-local には同じ実行ノード上の絶対パスを指定します。
  --url-list は転送元専用です。公開 HTTP(S) URL とキーをタブで区切り、1 行に 1 件ずつ記入します。
  --size-only は同じサイズの内容変更を検出できません。--download は両側を読み取り SHA-256 を計算します。
  --one-way は転送先にのみ存在するオブジェクトを無視します。--checkers 1-64 で並列数を指定します。
  --date-after と --date-before は転送元の更新日時を絞り込みます。開始日時を含み、終了日時は含みません。
  --include、--exclude、--include-regex、--exclude-regex、--include-prefix、--exclude-prefix は複数指定できます。
  --task-id はフィルターを継承します。ローカルまたは URL タスクには --size-only か --download を追加してください。

  list                            各ノードの比較と状態を一覧表示
  status <ID> [--after 番号] [--limit 1–1000] [--status 結果[,結果...]]
                                  集計と差分の 1 ページを表示。既定は 1 ページ 50 件
  export <ID> --output ファイル [--format zip|jsonl] [--status 結果[,結果...]]
                                  保存済みの差分をすべてエクスポート。既定は ZIP
  resume <ID>                     中断、失敗、キャンセルした比較をチェックポイントの後から再開
  cancel <ID>                     実行中の比較をキャンセル
  delete <ID>                     終了した比較の結果を削除

結果
  DIFFERENT 不一致、ETAG_MISMATCH ETag が異なる、MISSING_TARGET 転送先に存在しない、EXTRA_TARGET 転送先のみに存在、
  CHANGED_DURING_COMPARE 比較中に変更、ERROR 読み取り失敗、BOTH_MISSING 両側に存在しない。

例
  oss-transfer-cli object compare --source-bucket source/photos --dest-bucket target/archive --source-prefix '2026/' --dest-prefix 'backup/'
  oss-transfer-cli object compare --source-bucket source/photos --source-key '2026/a.jpg' --dest-bucket target/archive --dest-key 'backup/a.jpg' --mode content
  oss-transfer-cli object list
  oss-transfer-cli object status <比較 ID> --watch 5
  oss-transfer-cli object status <比較 ID> --status MISSING_TARGET,DIFFERENT --limit 200
  oss-transfer-cli object export <比較 ID> --output comparison.zip
  oss-transfer-cli object resume <比較 ID>

説明
  --scope は省略できます。--source-key/--dest-key を指定すると object、それ以外は prefix です。手動指定のローカルまたは URL では size-only、バケット間では metadata が既定です。
  compare は比較をバックグラウンドで開始し、比較 ID を表示します。単一オブジェクトの場合は最大 15 秒待ち、
  終了していれば status と同じ形式で結果を表示します。
  プレフィックスが空の場合はバケット全体を比較します。それぞれのプレフィックスを除いた Key で対応付けます。
  metadata はサイズ、Content-Type、Content-Encoding、Content-Disposition、Cache-Control、カスタムメタデータを確認し、内容を読み取りません。
  メタデータが一致しても内容の一致は保証されません。両側の ETag が通常の MD5 形式で異なる場合、結果は ETAG_MISMATCH です。内容を確認するには content を使用してください。
  content は両側の内容をストリームで読み、SHA-256 を計算します。ローカルファイルは作成しません。読み取り通信が発生します。
  更新日時とストレージクラスは一致判定に使用しません。比較中に変更されたオブジェクトは別途表示します。
  比較は 1 つの実行ノードのバックグラウンドで並列に実行され、差分はすべてそのノードに既定で最長 30 日間保存されます。list で比較 ID を再確認できます。
  ノード上の比較結果の合計が保存容量の上限（既定 2 GiB）を超えるか、比較が 500 件を超えると、終了が最も早い比較から先に削除されます。
  ZIP には differences.csv、retry-source-keys.incr、summary.json が含まれます。両側のプレフィックスが同じ場合、
  retry-source-keys.incr を import-inventory に使用し、転送先に存在しない、不一致、ETag が異なるオブジェクトを再転送できます。
  Agent の再起動や更新の後、ストレージ接続が変わっていなければ比較は自動的に再開します。
  それ以外の場合は resume でチェックポイントの後から再開でき、集計済みの結果は保持されます。
  差分がノードの保存容量の上限を超えるか、ディスクの空き容量が不足すると、以降の差分は件数のみ集計し保存しません。
  終了コード 3: status の差分の明細が切り詰められた、export が不完全、または list で接続できないノードがある。
  delete は終了した比較の結果のみ削除します。ID が - で始まる場合は、object status -- -abc のように ID の前に -- を付けてください。
  Key とプレフィックスは変更せず渡します。空白やシェル特殊文字を含む場合は引用符で囲んでください。
`},
	cliAuthHelp: {`Login and account
  oss-transfer-cli login
  oss-transfer-cli change-password
  oss-transfer-cli login --username admin --password-stdin
  oss-transfer-cli login --username admin --password-env PASSWORD_ENV
  oss-transfer-cli login --username admin --password-file /path/to/password
  oss-transfer-cli whoami
  oss-transfer-cli logout
  oss-transfer-cli change-password --old-password-env OLD --new-password-env NEW

The service owner or system administrator can use the installed cluster without login. Other users or clusters use account login.
logout ends only an account session, not local service access. Log in before changing an account password.
The username defaults to admin; use --username for another account. Terminal password input is hidden.
After the first login, run change-password. Scripts can select an environment variable, file, or stdin.
A new password needs at least 8 characters, must not be a common password, one repeated character or a run of consecutive digits or letters (such as 12345678 or abcdefgh), and must differ from the user name and the current password.
--password-stdin reads standard input; --password-file reads a file.
Changes also accept --old-password-file / --new-password-file.
Sessions are saved per --host. OSS_TRANSFER_AUTH_TOKEN supplies a user login token.
OSS_TRANSFER_INTERNAL_TOKEN is not accepted by the CLI.
`, `ログインとアカウント
  oss-transfer-cli login
  oss-transfer-cli change-password
  oss-transfer-cli login --username admin --password-stdin
  oss-transfer-cli login --username admin --password-env PASSWORD_ENV
  oss-transfer-cli login --username admin --password-file /path/to/password
  oss-transfer-cli whoami
  oss-transfer-cli logout
  oss-transfer-cli change-password --old-password-env OLD --new-password-env NEW

サービス実行ユーザーやシステム管理者は、本機のクラスタをログインなしで利用できます。他のユーザーやクラスタにはアカウントでログインします。
logout はアカウントのセッションのみを終了します。パスワード変更には login が必要です。
ユーザー名の既定値は admin です。他のアカウントは --username で指定します。入力したパスワードは表示されません。
初回ログイン後は change-password を実行してください。スクリプトでは環境変数、ファイル、標準入力を選択できます。
新しいパスワードは 8 文字以上で、よく使われるパスワード、同じ文字の繰り返し、連続した数字や英字（12345678、abcdefgh など）は使えません。ユーザー名や現在のパスワードとも異なる必要があります。
--password-stdin は標準入力、--password-file はファイルから読み取ります。
変更には --old-password-file / --new-password-file も使用できます。
セッションは --host ごとに保存します。OSS_TRANSFER_AUTH_TOKEN でログイントークンを指定できます。
CLI は OSS_TRANSFER_INTERNAL_TOKEN を受け付けません。
`},
	cliToolsHelp: {`Inventory tools
  oss-transfer-cli diff-objects <source-CSV-dir> <sorted-target-manifest> <output-dir>
      [--mode sort-merge|bloom] [--false-positive 0.01]
  oss-transfer-cli count-lines <directory>
  oss-transfer-cli import-inventory <source-alias/bucket> <target-alias/bucket> <local-manifest-dir>
      [--node NODE] [--overwrite] [--request-id ID]

diff-objects defaults to sort-merge. Bloom reduces memory use but can produce false positives.
Sort the target manifest by key. Use different input and output directories.
import-inventory reads local .incr files, one UTF-8 key per line, and creates one parent task per file.
Blank lines are ignored and duplicates removed; other keys are unchanged. Only the key list is submitted.
--node can be repeated; otherwise Master selects nodes. Requires Master 4.1 or later.
After interruption, retain original files and arguments and retry with the returned --request-id.
Already accepted tasks will not be created again.
`, `マニフェストツール
  oss-transfer-cli diff-objects <転送元 CSV ディレクトリ> <ソート済み転送先マニフェスト> <出力ディレクトリ>
      [--mode sort-merge|bloom] [--false-positive 0.01]
  oss-transfer-cli count-lines <ディレクトリ>
  oss-transfer-cli import-inventory <転送元接続名/バケット> <転送先接続名/バケット> <ローカルマニフェストディレクトリ>
      [--node ノード] [--overwrite] [--request-id ID]

diff-objects の既定はソートマージです。bloom はメモリー使用量を減らせますが偽陽性があります。
転送先マニフェストは Key 順にソートしてください。入力と出力は異なるディレクトリを使用します。
import-inventory は .incr ファイルの各行にある UTF-8 Key を読み取り、ファイルごとに親タスクを作成します。
空行は無視し重複を除去します。他の Key は変更せず、Key 一覧のみ送信します。
--node は複数回指定できます。省略時は Master が選択します。Master 4.1 以降が必要です。
中断後は元のファイルと引数を保持し、返された --request-id で再試行してください。
受理済みのタスクを重複して作成しません。
`},
}
