package main

import "strings"

const cliHelp = `OSS Transfer CLI
用法：oss-transfer-cli [全局选项] <命令> [参数]

任务
  task list                      查看主任务、状态与进度
  task show <ID>                 查看主任务及首批子任务
  task children <ID>             分页查看子任务，编号从 ID-1 开始
  task recover-child <ID-序号>   立即尝试恢复等待恢复的子任务
  task create <方向> ...         创建 OSS 间迁移、下载或上传任务
  task import <类型> <文件>      批量导入任务
  task stop|resume|start|retry <ID...>
  task delete <ID...>            将任务记录移入回收站
  task trash                     查看及筛选回收站任务
  task restore <ID...>           从回收站恢复指定任务
  task purge <ID...> --yes       永久删除回收站内指定记录
  task bandwidth <ID> [Mbps|unlimited]
  task limits <ID> [--list-qps 值 --head-qps 值 --put-qps 值]
  task nodes <ID> [--add 节点] [--remove 节点 [--now]] [--yes]  查看或调整执行节点
  task report <ID> [--output 文件.zip]

节点与存储
  node list|show|details|network|add|invite|update|remove
  agent invite|invite-status|list|show|details|update|remove
  storage list|add|update|remove  管理存储连接
  storage buckets|test <连接名>  列举 Bucket 并检查连接

限速与排障
  limit list|set|history|adjustment
  exceptions list|export|clear <failed|fallback|local>
  object compare ...             比对存储桶、前缀或单个对象
  object list|status|export|resume|cancel|delete  查看、导出或继续比对
  update status|check            查看集群版本或检查新版本
  update master|agent|agents ...  更新服务
  backup list|prune ...          查看或清理升级备份

账户
  login                          登录（默认 admin）
  logout                         注销当前服务的会话
  whoami                         查看当前登录状态
  change-password --old-password-env OLD --new-password-env NEW

本机设置
  config get master              查看当前 Master 地址和来源
  config set master URL|auto     保存其他 Master 或恢复自动识别
  config get language            查看语言设置
  config set language auto|zh|en|ja  保存语言，默认跟随系统
  queue export <新目录>          离线导出队列程序、接收器示例和校验清单

清单工具
  diff-objects <源清单目录> <有序目标清单> <输出目录>
  count-lines <目录>
  import-inventory <源连接/桶> <目标连接/桶> <本机清单目录> [--overwrite]

全局选项
  --host <URL>                   临时连接其他 Master，默认使用所在集群
  --lang auto|zh|en|ja            临时指定语言
  --json                         输出结构化 JSON；持续刷新时每次一行
  --verbose                      将请求路径及 HTTP 状态写入标准错误
  --watch <秒|5s>                每隔 1–3600 整数秒刷新，只支持只读查询
  --version                      查看构建版本
  --help                         查看帮助，也可使用 help <命令组>

常用示例
  oss-transfer-cli task list --compact --watch 5
  oss-transfer-cli task show 224 --child 224-1
  oss-transfer-cli task resume 224,225
  oss-transfer-cli task bandwidth 224 200
  oss-transfer-cli task report 224 --output task-224-report.zip
  oss-transfer-cli help task create

说明
  在本机 Master 或 Agent 上，服务运行用户或系统管理员无需登录。连接其他集群使用 login。
  批量操作须明确指定主任务 ID，可用 224,225 或 224-226；不会默认操作全部任务。
  新任务受理后自动执行；已受理、预检通过均不代表迁移完成。
  删除节点、存储连接、永久删除任务及清空异常需要 --yes。
  查询不完整会保留节点错误；退出码 0=成功，1=操作失败，2=命令错误，3=结果不完整，130=用户中断。
  OSS_TRANSFER_MASTER_SERVER 可设置默认服务地址；密钥和密码请用环境变量或文件。
  OSS_TRANSFER_CLI_CONFIG_DIR 可指定配置和会话目录，须为绝对路径。
  默认跟随系统语言；无法识别时使用英文。config set language zh 可保存为中文，auto 恢复跟随系统。
  --lang 和 OSS_TRANSFER_LANG 可临时覆盖已保存设置。
  JSON 字段名、枚举值和用户数据保持原样。
  帮助：help task、help task create、help task import、help node、help storage、
        help agent、help setup、help limit、help exceptions、help object、help update、help backup、help login、help config、help tools。
`

const cliTaskHelp = `任务管理
用法：oss-transfer-cli task <子命令> [参数]

查询
  list [--status 状态] [--source 源Bucket] [--dest 目标Bucket]
       [--worker 节点] [--direction oss-to-oss|oss-to-local|local-to-oss]
       [--search 关键词] [--all] [--limit 100] [--before-id ID]
       [--compact]                查看进度、速度、预计剩余时间和失败数
  show <ID> [--offset 0] [--limit 25]
  show <ID> --child ID-序号 [--node 节点]
  children <ID> [--active] [--order priority|id] [--cursor 游标] [--limit 25]
  progress <ID> [--child ID-序号] [--generation N] 查看文件进度
  cleanup-status <ID...>          查看后台清理结果
  recover-child <ID-序号>         立即尝试恢复子任务，仍遵守节点并发上限
  trash [--task-id ID] [--worker 节点] [--direction 方向] [--search 关键词]

操作
  stop <ID...>                    停止扫描和传输；已完成的对象会保留，
                                  正在传输的对象在任务继续后从头传输
  resume <ID...>                  继续已停止或失败的任务
  retry <ID...>                   重试未完成对象，保留已完成进度
                                  运行中的任务只重试已结束子任务的失败对象，不中断传输
  retry --all --yes               重试所有失败或部分失败任务
  start <ID...>                   启动尚未自动执行的待执行任务
  delete <ID...>                  将任务记录移入回收站
  restore <ID...>                 从回收站恢复指定任务
  purge <ID...> --yes             永久删除回收站内指定任务记录
  limits <ID> [选项]              查看或调整请求 QPS 与带宽
      --list-qps 值 --head-qps 值 --put-qps 值 --bandwidth-mbps 值
      --list-qps 同时限制 LIST 列举与 GET 对象读取
      QPS 支持 0 或 unlimited 解除单项限制；未填写的字段保持不变
  bandwidth <ID>                 查看任务带宽上限
  bandwidth <ID> <Mbps|unlimited> 设置或移除任务额外带宽上限
  report <ID> [--output 文件.zip] 导出已结束或已停止任务的 ZIP 报告
  nodes <ID>                      查看执行节点、可加入的 Agent 及每个节点的份额
  nodes <ID> --add 节点 --remove 节点 [--now] [--yes]
      增减执行节点；使用 help task nodes 查看完整说明

创建与导入
  copy <ID> [--output task.json]   保存可重新导入的配置
  events <ID> [--provider 来源] [--file events.json]  提交事件，默认读取标准输入
  callback status <ID>              查看事件回调状态
  callback create <ID> [--provider 来源] [--rule-id 名称] [--master-url https://域名]
  callback rotate <ID> --yes [--rule-id 名称] [--master-url https://域名]
  callback disable <ID> --yes       停用回调，保留已接收的事件
      来源可选 jdcloud, aws, aliyun, volcengine, tencent, huawei, baidu, ksyun, qiniu, minio,
      ceph, seaweedfs, s3, gcs, azure, cloudflare, backblaze, oracle, webhook
      默认使用 jdcloud，只有京东云需要通知规则 ID。地址和密钥仅显示一次。
      重置后旧地址立即失效。停用后请移除源桶对应规则。
  create url-to-oss <清单文件> <目标连接/桶>   每行填写公开 URL 和 Key，以制表符分隔
  create oss-to-oss <源连接/桶> <目标连接/桶> [选项]
  create oss-to-local <源连接/桶> --binding 节点=/目标目录 [选项]
  create local-to-oss <目标连接/桶> --binding 节点=/源路径 [选项]
  import buckets|tasks|local <文件> [选项]
  使用 help task create 或 help task import 查看完整参数。

示例
  oss-transfer-cli task list --direction oss-to-local --status FAILED
  oss-transfer-cli task list --limit 100 --before-id 500
  oss-transfer-cli task show 224 --child 224-1 --node 10.0.0.2
  oss-transfer-cli task children 224 --offset 25 --limit 25
  oss-transfer-cli task stop 224,225
  oss-transfer-cli task resume 224-226
  oss-transfer-cli task bandwidth 224 200
  oss-transfer-cli task bandwidth 224 unlimited
  oss-transfer-cli task limits 224 --list-qps 100 --head-qps 500 --put-qps 200
  oss-transfer-cli task report 224 --output ./task-224.zip
  oss-transfer-cli task trash --direction oss-to-local --worker 10.0.0.2

状态：RUNNING、STOPPING、RESUMING、COMPLETED、PARTIAL_FAILED、FAILED、STOPPED。
操作按指定主任务逐项检查，批量请求分批提交；运行中的任务只重试已结束子任务的失败对象。
子任务默认按状态优先级读取 25 项；--active 只看进行中，--cursor 继续读取。
按编号查看可用 --order id 或 --offset；--limit 为 1–200，不改变子任务编号。
list/trash 的 --limit 为 1–10000；--before-id 读取更早任务，list --all 自动读取全部分页。
--child 按编号直接读取详情，不加载其他子任务；同编号在多个节点存在时须用 --node。
--watch 支持 list/show/children/progress/cleanup-status/trash 及不带新值的 bandwidth/limits。
report 保存 ZIP 后显示各结果的对象数；报告不完整时列出原因并以退出码 3 结束。
删除操作只处理迁移记录，源端和目标端的数据对象不受影响。
`

const cliTaskCreateHelp = `创建迁移任务
用法：
  oss-transfer-cli task create url-to-oss <清单文件> <目标连接/桶>   每行填写公开 URL 和 Key，以制表符分隔
  oss-transfer-cli task create oss-to-oss <源连接/桶> <目标连接/桶> [选项]
  oss-transfer-cli task create oss-to-local <源连接/桶> --binding 节点=/目标目录 [选项]
  oss-transfer-cli task create local-to-oss <目标连接/桶> --binding 节点=/源路径 [选项]

通用选项
  --sync [--reconcile-minutes 15..43200]
      持续同步仅支持对象存储源，默认用 changed，也可选 size。源端删除不影响目标。
      接入通知后按事件同步。未接入时只定期补漏，默认每 1440 分钟一次。
  --conflict skip|overwrite|changed|size  目标已存在时的处理方式，单次迁移默认 skip
      skip：跳过同名对象或文件，不比较内容
      overwrite：覆盖同名对象或文件
      size：仅大小不同时覆盖，同大小的内容变化会跳过
      changed：大小不同、MD5 ETag 不同或源端较新时覆盖。判断时不读取对象内容。
               持续同步还会参考分片对象的上次同步记录。缺少指纹时可能漏掉同大小改写。
  --overwrite                     等同 --conflict overwrite
  --distribution affinity|balanced  任务分发方式，默认 balanced
  --include / --exclude <通配符>  按相对路径筛选，* 不跨目录，** 跨目录
  --include-regex / --exclude-regex <RE2 正则表达式>
  --include-prefix / --exclude-prefix <相对路径前缀>
      可重复。命中任一包含规则即可，排除规则优先。
  --date-after YYYY-MM-DDTHH:mm:ss  对象更新时间起点
  --date-before YYYY-MM-DDTHH:mm:ss 对象更新时间终点，须晚于起点
      不带时区的时间按 Master 所在时区解释；也可用带时区的 RFC 3339，如 2026-11-01T00:00:00+08:00
  --bandwidth-mbps <值>            任务带宽上限，0.1–1000000 Mbps
  --list-qps/--head-qps/--put-qps <值>  所有执行节点合计的任务请求上限
      --list-qps 同时限制 LIST 列举与 GET 对象读取
  --request-id <标识>              复用同一次创建请求；省略时自动生成

OSS 间迁移
  --node <节点[,节点...]>              指定执行节点，可重复；省略时选全部可用节点
  --prefix <前缀>                  迁移指定前缀，和 --object-key 互斥
  --object-key <Key>               仅迁移一个对象
  --mapping preserve              保留原始 Key，默认值
  --mapping add-prefix --target-prefix <前缀>
  --mapping replace-prefix --prefix <源前缀> [--target-prefix <目标前缀>]
  --mapping exact-key --object-key <源Key> --target-key <目标Key>

本地迁移
  --binding <节点=绝对路径>         按节点绑定本地路径，可重复
  --validate-only                  只执行节点和路径预检，不创建任务
  --skip-shared-check --yes        跳过多节点共享目录校验（慎用），须同时添加 --yes 确认。
        若各节点挂载的不是同一份存储：上传可能漏传文件或从错误的副本读取；下载的文件会
        分散在各节点各自的目录中，没有一个目录完整；任务报告仍显示成功，自动接管也不做
        校验。之后用 task nodes 加入的节点仍会校验，除非届时再次确认跳过。只绑定一个
        节点时没有可校验的内容，此项会被忽略。
        所有节点都无法写入测试文件（无写入权限、只读或存储已满）的上传源通常无需此项：
        预检会改为抽样比对最多 16 个文件的大小及首尾各 64 KiB。这弱于测试文件校验，
        内容相同的不同副本也能通过。
  下载：--prefix <前缀> 或 --object-key <Key>
        --mapping 用法同上，目标为绑定目录内的相对路径
        --target-relative-path <相对路径> 仅用于单对象下载
        --ranged-download auto|off 默认 auto：单个 Agent 内 128 MiB 及以上的对象按字节范围
            并发读取并按顺序写入文件；off 为每个对象单流顺序下载，仅在目标存储或网络
            不适合并发分段读取（Agent 内存紧张、存储限制并发 GET）或技术支持要求时使用。
            创建后在续传、重试和调整节点时保持不变。
  上传：--target-prefix <目标前缀> 或 --target-key <目标Key>
        指定目标 Key 仅适用于单节点上的单文件。
  本地上传根据绑定节点数量选择分发方式；多个节点须绑定同一逻辑目录。

示例
  oss-transfer-cli task create oss-to-oss source/photos target/archive --node 10.0.0.2 --prefix 2026/
  oss-transfer-cli task create oss-to-oss source/photos target/archive --object-key a.jpg --mapping exact-key --target-key backup/a.jpg
  oss-transfer-cli task create oss-to-local source/photos --binding 10.0.0.2=/data/download --prefix 2026/ --validate-only
  oss-transfer-cli task create oss-to-local source/photos --binding 10.0.0.2=/data/download --prefix 2026/
  oss-transfer-cli task create local-to-oss target/archive --binding 10.0.0.2=/data/upload --target-prefix backup/

连接名须先通过 storage 添加；本地路径属于执行节点，支持 /data、C:\data 和 UNC 共享目录。
本地迁移提交前会自动预检；创建受理后自动执行，请继续查询任务状态。
响应丢失时，可用原参数加 --request-id <返回标识> 重试，不会重复创建；改参数或新建任务应使用新标识。
4.1 之前的服务不支持此去重，重试前须核对任务列表。CLI 不自动重试创建请求。
`

const cliTaskImportHelp = `批量导入
用法：oss-transfer-cli task import buckets|tasks|local <文件> [选项]

类型
  buckets   存储桶迁移请求；支持 JSON 数组或无表头 CSV
  tasks     OSS 子任务请求；使用 JSON 数组
  local     本地迁移请求；使用 JSON 数组，提交前自动执行节点预检

选项
  --file <文件>                   也可代替文件位置参数
  --format json|csv               默认按扩展名识别，.csv/.txt 为 CSV
  --balanced                     设置 distributionMode 为 balanced
  --validate-only                仅适用于 local，只预检不创建任务
  --request-id <标识>              复用整批导入的请求标识；省略时自动生成

buckets CSV 列顺序（后 3 列可省略，无表头）
  源连接/桶,目标连接/桶,dateAfter,overwrite,distributionMode
  source/photos,target/archive,2026-09-01T00:00:00,false,balanced

JSON 使用 WebUI 对应 API 的请求字段，例如 buckets：
  [{"sourceS3Alias":"source","sourceBucket":"photos","destS3Alias":"target","destBucket":"archive","eligibleWorkerNodes":["10.0.0.2"],"distributionMode":"balanced"}]
local 下载请求（OSS_TO_LOCAL）可设置 "rangedDownload":"auto" 或 "off"，省略即 auto；
含义同 task create --ranged-download，其他方向不接受 off。
local 请求可设置 "skipSharedCheck":true 跳过多节点共享目录校验，须同时设置
"skipSharedCheckAcknowledged":true，表示已确认所有执行节点挂载的是同一份存储。
后果同 task create --skip-shared-check；导入时会对每个跳过校验的行给出警告。
tasks 请求中的 marker 不会被使用：每个子任务从 startKey 之后完整扫描其范围，不会从断点继续，
目标端已存在的对象按冲突策略处理；导入时会对每个设置了 marker 的行给出警告。

示例
  oss-transfer-cli task import buckets ./buckets.csv
  oss-transfer-cli task import buckets ./requests.json
  oss-transfer-cli task import local ./local-requests.json --validate-only

导入文件必须为非空任务数组；节点、密钥、路径等校验仍由服务端执行。
部分受理或响应丢失时，可用原文件及参数加 --request-id <返回标识> 重试整批。
不要删行、改顺序或改参数后复用标识；新建另一批任务应使用新标识。预检不使用请求标识。
4.1 之前的服务不支持此去重，重试前须核对任务列表。CLI 不自动重试创建请求。
`

const cliNodeHelp = `执行节点
用法：oss-transfer-cli node <子命令> [参数]

  list                            查看节点配置及连接状态
  show <节点>                     查看节点运行状态
  details <节点>                  查看主机、网卡 IP 和挂载目录
  network [--public-url URL] [--agent-url URL]
  add <节点> [--label 名称] [--master-url URL]
  invite [--address 节点] [--label 名称] [--master-url URL]
  update <节点> [--address 新地址] [--label 名称]
  update <节点> --child-concurrency 32 --object-concurrency 4
  update <节点> --scan-concurrency 4
  update <节点> --concurrency-mode adaptive  自适应，manual 切换为手动
  update <节点> --finalize-concurrency 12   节点确认并发 1–128，auto 恢复自动分配
  remove <节点> --yes              移除指定节点注册

示例
  oss-transfer-cli node list --watch 5
  oss-transfer-cli node add 10.0.0.2 --label 数据节点
  oss-transfer-cli node update 10.0.0.2 --label 备用节点
  oss-transfer-cli node update 10.0.0.2 --scan-concurrency 4
  oss-transfer-cli node remove 10.0.0.2 --yes

命令中的节点使用 node list 的“节点标识”列。新增节点使用 agent invite，--address 支持名称、IPv4 和 IPv6；省略时自动生成。
Agent 地址注册后不能直接修改，替换节点需重新加入。
node network 保留旧版地址配置；新邀请默认使用 CLI 当前连接地址，可用 --master-url 指定 Agent 可访问的地址。
服务端会检查节点身份、运行任务及主节点限制；未响应节点会明确列出。
--child-concurrency（1–256，默认 32）和 --object-concurrency（每个子任务的对象并发，1–64，默认 4）立即生效。两者乘积超过 1024 时，版本较旧的 Agent 需先升级，节点的打开文件数上限也要足够。
--scan-concurrency 设置同时运行的扫描数（1–16，默认 2）；node list 的“扫描”列中，1/2 表示正在运行 1 个扫描、上限为 2。调低后，正在运行的扫描不会中断；运行中的扫描数少于新上限后，才会开始新的扫描。版本较旧的 Agent 扫描并发固定为 2，升级后才能修改。
移除节点后，保存在该节点上的任务报告（逐个对象的结果）和对象比对结果将无法再获取；需要保留时请先用 task report 和 object export 导出。
队列与速率原始状态可使用 --json 查看，节点限速请使用 limit list。
`

const cliAgentHelp = `Agent 管理
用法：oss-transfer-cli agent <子命令> [参数]

  invite [--label 名称] [--address 节点] [--master-url URL]
  invite-status <邀请ID>          查看节点是否已加入
  list                            查看全部 Agent
  show <节点>                     查看连接、队列、根目录和限速
  details <节点>                  查看主机、网卡 IP 和挂载目录
  update <节点> [--label 名称] [--local-root 目录 ...]
  update <节点> --clear-local-roots
  update <节点> --child-concurrency 32 --object-concurrency 4
  update <节点> --scan-concurrency 4
  update <节点> --concurrency-mode adaptive  自适应，manual 切换为手动
  update <节点> --finalize-concurrency 12   节点确认并发 1–128，auto 恢复自动分配
  remove <节点> --yes              撤销该 Agent 的注册

示例
  oss-transfer-cli agent invite --address storage-node --label 迁移节点
  oss-transfer-cli agent show storage-node
  oss-transfer-cli agent update storage-node --local-root /mnt/data --local-root /mnt/archive
  oss-transfer-cli agent update windows-node --local-root 'D:\data'
  oss-transfer-cli agent remove storage-node --yes

--master-url 指定 Agent 可访问的 Master 地址；省略时使用 CLI 当前连接地址。
邀请有效期为 30 分钟，仅可加入一次。在要加入的主机上运行其中一条命令：Linux / macOS / FreeBSD 原生安装命令、Windows PowerShell 命令，或 Docker 命令（也适用于 Docker Desktop）。
--local-root 使用 Agent 所在系统的绝对路径；配置会替换该节点已有的根目录列表。
--child-concurrency（1–256，默认 32）和 --object-concurrency（每个子任务的对象并发，1–64，默认 4）立即生效。两者乘积超过 1024 时，版本较旧的 Agent 需先升级，节点的打开文件数上限也要足够。
--scan-concurrency 设置同时运行的扫描数（1–16，默认 2）。调低后，正在运行的扫描不会中断；运行中的扫描数少于新上限后，才会开始新的扫描。版本较旧的 Agent 扫描并发固定为 2，升级后才能修改。
移除节点后，保存在该节点上的任务报告（逐个对象的结果）和对象比对结果将无法再获取；需要保留时请先用 task report 和 object export 导出。
`

const cliSetupHelp = `首次登录
  oss-transfer-cli login
  oss-transfer-cli change-password

使用安装完成时显示的 admin 初始密码登录，然后修改密码。
setup status 仅保留用于旧脚本查询，不再需要初始化步骤。
`

const cliStorageHelp = `存储连接
用法：oss-transfer-cli storage <子命令> [参数]

  list                            列出连接，密钥始终脱敏
  add <连接名> --endpoint URL --access-key-env NAME --secret-key-env NAME
  update <连接名> [要修改的字段]   未指定字段沿用现有配置
  remove <连接名> --yes            删除连接并同步到执行节点
  buckets <连接名> [--bucket 名称] 列出 Bucket 并检查连接
  test <连接名> [--bucket 名称]    检查连接：列举 Bucket，再用实际寻址方式列举一个 Bucket 中的对象
      指定 --bucket 时逐项检查迁移用到的操作（列举、HEAD、GET），任一必需项未通过则退出码为 1
      --write                       同时检查写入：条件 PUT、读回、分片上传，会写入并删除一个测试对象；
                                    中止分片上传和删除测试对象不是写入所必需的，未通过时只给出提示
      --prefix <前缀>                写入检查使用的前缀，测试对象写在此前缀下；末尾没有“/”时自动补上，
                                    与 --mapping add-prefix 添加目标前缀相同；密钥只能写入某个前缀时，
                                    填写迁移的目标前缀，例如 backup/；需与 --write 一起使用

添加/更新选项
  --endpoint <http[s]://地址>      例如 https://s3.example.com 或 http://10.0.0.5:9000
  --region <区域>                 S3 签名区域
  --access-key-env <环境变量名>    或 --access-key-file <文件>
  --secret-key-env <环境变量名>    或 --secret-key-file <文件>
  --session-token-env <环境变量名> 或 --session-token-file <文件>
  --clear-session-token           移除已保存的临时凭据令牌
  --validate true|false           保存时是否检查连接，默认 true
  --v2-signer default|true|false   签名版本：default 为 V4，true 为 V2
  --path-style auto|true|false     寻址方式，默认 auto

寻址方式
  auto   Endpoint 带端口、主机是 IP 地址、localhost、不含点的主机名，或以
         .internal、.local、.lan 结尾时使用 Path-style，其他使用 Virtual-hosted。
         自建 S3（MinIO、SeaweedFS、Ceph）通常自动为 Path-style；
         AWS、京东云等云厂商的域名保持 Virtual-hosted。
  true   始终使用 Path-style（http://endpoint/bucket/key）
  false  始终使用 Virtual-hosted（http://bucket.endpoint/key）

示例
  oss-transfer-cli storage add source --endpoint https://oss.example.com --access-key-env OSS_ACCESS_KEY --secret-key-env OSS_SECRET_KEY
  oss-transfer-cli storage add minio --endpoint http://10.0.0.5:9000 --access-key-env MINIO_ACCESS_KEY --secret-key-env MINIO_SECRET_KEY
  oss-transfer-cli storage update source --path-style true
  oss-transfer-cli storage test source
  oss-transfer-cli storage test scoped --bucket only-bucket
  oss-transfer-cli storage test target --bucket backup --write
  oss-transfer-cli storage test team --bucket shared --write --prefix team-a/
  oss-transfer-cli storage remove source --yes

密钥仅从环境变量或文件读取，避免出现在命令历史中。
保存或删除连接后，如有执行节点尚未同步，结果会列出这些节点，并以退出码 3 结束；
这些节点会在下次执行任务或对象比对前自动同步。
删除连接后，所有使用此连接的任务（包括执行中和已停止的任务）都将无法继续执行，直到重新添加同名连接。
连接检查先列举 Bucket（ListBuckets），再对一个 Bucket 列举最多 1 个对象（ListObjectsV2）。
只授权到单个 Bucket 的密钥无法列举 Bucket：保存时只给出警告，可用 test --bucket 检查该 Bucket。
读取和写入权限由迁移时的实际操作验证。失败时先显示原因和建议，加 --verbose 查看原始错误。
`

const cliLimitHelp = `节点限速
用法：oss-transfer-cli limit <子命令> [参数]

  list                            查看目标上限、运行上限和自动调节状态
  set <list|put|head|bandwidth|local-ops|local-bandwidth> <数值|unlimited> (--worker 节点|--all)
       [--unit bps|Kbps|Mbps|Gbps|MB/s|GB/s]
  history [--limit 50]             查看所有节点最近的调节记录，按时间倒序；--limit 为合计 1–200 条
  adjustment --worker 节点 --event-id ID [--cursor 游标]

示例
  oss-transfer-cli limit set bandwidth 200 --worker 10.0.0.2
  oss-transfer-cli limit set bandwidth 1 --unit Gbps --all
  oss-transfer-cli limit set put 500 --all
  oss-transfer-cli limit set bandwidth unlimited --worker 10.0.0.2
  oss-transfer-cli limit set local-bandwidth 200 --unit MB/s --all
  oss-transfer-cli limit set local-ops 500 --worker 10.0.0.2
  oss-transfer-cli limit list --watch 5
  oss-transfer-cli limit history --limit 50
  oss-transfer-cli limit adjustment --worker 10.0.0.2 --event-id EVENT_ID

bandwidth 默认单位 Mbps；其他类型单位为次/秒，不接受 --unit。
local-ops 和 local-bandwidth 限制节点对本地存储的访问：local-ops 为每秒打开、创建、查询文件和读取目录的次数
（每读取 1,024 个名称计一次），local-bandwidth 为读写本地文件的数据量（默认 Mbps，也可用 MB/s）。两者默认不限速。
数值须大于 0；移除上限须明确使用 unlimited，不将无效数值转成不限速。
必须明确选择一个节点或 --all；任务额外带宽请使用 task bandwidth。
调节详情保留 nextCursor、done、historyComplete 及进程重启信息。
`

const cliExceptionsHelp = `异常记录
用法：oss-transfer-cli exceptions list|export|clear <类型> [选项]

类型
  failed     迁移失败对象
  fallback   旧版传输引擎的降级迁移记录；当前版本不再产生
  local      本地迁移失败

查询
  list failed|fallback [--task-id ID] [--source-bucket 桶] [--dest-bucket 桶]
                       [--worker 节点] [--limit 1000]
  list local [--task-id ID] [--worker 节点] [--direction OSS_TO_LOCAL|LOCAL_TO_OSS]
             [--endpoint 值] [--storage-id ID] [--offset 0] [--limit 25]

导出
  export failed|fallback --output 文件.csv [与查询相同的筛选选项]
  export local --output 文件.zip
  CSV 导出本次查询返回的记录，保留截断和节点完整性提示；不会覆盖已有文件。
  local ZIP 包含全量本地任务报告，不接受查询筛选；单任务请使用 task report。

清理已处理记录
  clear failed|local --task-id ID --yes
  clear failed|local --all --yes
  仅清理已恢复或已跳过的异常记录，保留未解决的失败，不删除任务。
  支持 --worker、--direction、--source-bucket、--dest-bucket、--endpoint 筛选；
  --all 与筛选条件不能同时使用。

示例
  oss-transfer-cli exceptions list failed --task-id 224 --limit 1000
  oss-transfer-cli exceptions export failed --task-id 224 --output task-224-failures.csv
  oss-transfer-cli exceptions list local --direction OSS_TO_LOCAL --offset 25 --limit 25
  oss-transfer-cli exceptions export local --output local-report.zip
  oss-transfer-cli exceptions clear failed --all --yes

partial（complete 为 false）表示有执行节点离线，其未完成子任务的失败记录可能尚未上报；
truncated 表示记录被数量上限截断。
旧版服务可能限制每节点记录数，超过时显示 truncatedWorkers；更多记录用 ZIP 报告。
报告仅可导出已结束或已停止任务，不能将下载成功视为迁移验收通过。
`

const cliObjectHelp = `对象比对
用法：oss-transfer-cli object <子命令> [参数]

子命令
  compare --task-id 主任务ID [--mode metadata|size-only|content]
                                  沿用任务的源、目标、命名规则和筛选条件
  compare --source-bucket 连接/桶 --dest-bucket 连接/桶 [--scope prefix]
          [--source-prefix 前缀] [--dest-prefix 前缀] [--mode metadata|size-only|content]
                                  比对两个前缀；不填前缀时比对整个桶
  compare --source-bucket 连接/桶 --source-key Key --dest-bucket 连接/桶 --dest-key Key
          [--scope object] [--mode metadata|size-only|content]
                                  比对单个对象
  compare --source-local 目录 --dest-bucket 连接/桶 --node 节点 [--size-only]
  compare --url-list 清单 --dest-local 目录 --node 节点 [--download]
  --source-local、--dest-local 使用所选节点上的绝对目录。两端可选同一节点的不同目录。
  --url-list 仅用于源端。每行填写公开 HTTP(S) URL 和 Key，用制表符分隔。
  --size-only 仅比较大小，内容变化可能漏检。--download 流式读取并计算 SHA-256。
  --one-way 忽略目标端多出的对象。--checkers 1-64 设置并发数。
  --date-after 和 --date-before 按源端修改时间筛选，包含起点，不含终点。
  --include、--exclude、--include-regex、--exclude-regex、--include-prefix 和 --exclude-prefix 可重复使用。
  --task-id 沿用任务的筛选条件。本地或 URL 任务请加 --size-only 或 --download。

  list                            列出各节点上的比对及其状态
  status <ID> [--after 编号] [--limit 1–1000] [--status 结果[,结果...]]
                                  查看统计和一页差异，默认每页 50 条
  export <ID> --output 文件 [--format zip|jsonl] [--status 结果[,结果...]]
                                  导出全部已保存的差异，默认 ZIP
  resume <ID>                     从检查点之后继续已中断、失败或已取消的比对
  cancel <ID>                     取消正在执行的比对
  delete <ID>                     删除已结束比对的结果

结果
  DIFFERENT 不一致、ETAG_MISMATCH ETag 不同、MISSING_TARGET 目标缺失、EXTRA_TARGET 目标多余、
  CHANGED_DURING_COMPARE 比对期间已变化、ERROR 读取失败、BOTH_MISSING 两端均不存在。

示例
  oss-transfer-cli object compare --source-bucket source/photos --dest-bucket target/archive --source-prefix '2026/' --dest-prefix 'backup/'
  oss-transfer-cli object compare --source-bucket source/photos --source-key '2026/a.jpg' --dest-bucket target/archive --dest-key 'backup/a.jpg' --mode content
  oss-transfer-cli object list
  oss-transfer-cli object status <比对ID> --watch 5
  oss-transfer-cli object status <比对ID> --status MISSING_TARGET,DIFFERENT --limit 200
  oss-transfer-cli object export <比对ID> --output comparison.zip
  oss-transfer-cli object resume <比对ID>

说明
  --scope 可省略：指定 --source-key/--dest-key 时为 object，否则为 prefix。手动选择本地或 URL 端时默认仅比较大小，桶间默认 metadata。
  compare 在后台启动比对并显示比对 ID。单对象比对最多等待 15 秒，结束时直接按 status 的格式显示结果。
  prefix 范围不填前缀时比对整个桶；两端按去掉前缀后的 Key 对应。
  metadata 检查大小、Content-Type、Content-Encoding、Content-Disposition、Cache-Control 和自定义元数据，不读取内容。
  元数据一致不代表内容一致：两端 ETag 都是普通 MD5 形式且不同时，结果为 ETAG_MISMATCH。需要确认内容时使用 content。
  content 流式读取两端对象并计算 SHA-256，不写入本地文件，会产生读取流量。
  修改时间和存储类型不作为一致依据。比对期间变化的对象单独列出。
  比对在一个执行节点后台并发运行，所有差异保存在该节点上，默认最多保留 30 天；list 可找回比对 ID。
  节点上的比对结果合计超过存储预算（默认 2 GiB）或超过 500 个时，从最早结束的比对开始提前删除。
  ZIP 包含 differences.csv、retry-source-keys.incr 和 summary.json。两端前缀相同时，
  retry-source-keys.incr 可用于 import-inventory，重新迁移目标缺失、不一致或 ETag 不同的对象。
  Agent 重启或升级后，若存储连接未变会自动继续；否则用 resume 从检查点之后继续，已统计的结果保留。
  差异超过节点的存储预算或磁盘剩余空间不足时，之后的差异只计数不保存。
  退出码 3：status 的差异明细被截断，export 的结果不完整，或 list 有节点无法连接。
  delete 只删除已结束的比对结果。比对 ID 以 - 开头时，在 ID 前加 --，如 object status -- -abc。
  Key 和前缀按原值传递，含空格或 shell 特殊字符时请加引号。
`

const cliAuthHelp = `登录与账户
  oss-transfer-cli login
  oss-transfer-cli change-password
  oss-transfer-cli login --username admin --password-stdin
  oss-transfer-cli login --username admin --password-env PASSWORD_ENV
  oss-transfer-cli login --username admin --password-file /path/to/password
  oss-transfer-cli whoami
  oss-transfer-cli logout
  oss-transfer-cli change-password --old-password-env OLD --new-password-env NEW

本机服务运行用户或系统管理员可直接管理所属集群，无需 login。其他用户或集群使用账号登录。
logout 仅注销账号会话，不移除本机服务访问权限；修改账号密码需先 login。
默认用户名为 admin；其他账号使用 --username。终端中会隐藏密码输入，首次登录后需修改初始密码。
新密码至少 8 个字符，不能是常见密码、同一字符重复或连续的数字或字母（如 12345678、abcdefgh），也不能与用户名或当前密码相同。
脚本可选择环境变量、文件或 stdin 输入密码。
--password-stdin 从标准输入读取；文件读取使用 --password-file。
修改密码的来源也可使用 --old-password-file / --new-password-file。
登录会话按 --host 对应服务保存；切换服务时须使用对应会话。
OSS_TRANSFER_AUTH_TOKEN 可提供用户登录令牌；CLI 不接受 OSS_TRANSFER_INTERNAL_TOKEN。
`

const cliToolsHelp = `对象清单工具
  oss-transfer-cli diff-objects <源CSV目录> <有序目标清单> <输出目录>
      [--mode sort-merge|bloom] [--false-positive 0.01]
  oss-transfer-cli count-lines <目录>
  oss-transfer-cli import-inventory <源连接/桶> <目标连接/桶> <本机清单目录>
      [--node 节点] [--overwrite] [--request-id 标识]

diff-objects 默认排序归并；bloom 可节省内存，但存在误判率。
目标清单必须按 Key 排序；输入与输出目录请使用不同路径。
import-inventory 读取本机目录中的 .incr 文件，每行一个 UTF-8 Key，每个文件创建一个主任务。
空行忽略，重复 Key 去重，其余 Key 保持原样；文件内容不会上传，仅提交 Key 清单。
--node 可重复填写；未指定时由 Master 选择执行节点。此命令需要 4.1 及以上版本的 Master。
连接中断后，保留原文件和参数，用输出的 --request-id 重试，不会重复创建已受理的任务。
`

const cliQueueHelp = `oss-transfer-cli queue export <新目录>
从 Linux、macOS、Windows 的 amd64 或 arm64 平台包导出队列组件。
目录必须不存在。导出不会启动服务或修改 Master 配置。
`

func helpFor(args []string) string {
	if len(args) > 0 && args[0] == "help" {
		args = args[1:]
	}
	if len(args) == 0 {
		return cliHelp
	}
	switch strings.ToLower(args[0]) {
	case "queue":
		return cliQueueHelp
	case "config":
		return cliConfigHelp
	case "task":
		if len(args) > 1 {
			switch args[1] {
			case "create":
				return cliTaskCreateHelp
			case "import":
				return cliTaskImportHelp
			case "nodes":
				return cliTaskNodesHelp
			}
		}
		return cliTaskHelp
	case "node", "list-worker", "worker-status":
		return cliNodeHelp
	case "agent":
		return cliAgentHelp
	case "setup":
		return cliSetupHelp
	case "storage", "list-s3-config", "remove-s3-config", "set-s3-config":
		return cliStorageHelp
	case "limit", "set-rate-limit", "list-rate-limit", "list-rate-limit-history", "rate-limit", "rate-limit-history":
		return cliLimitHelp
	case "exceptions", "list-failed-objs", "list-fallback-objs", "failed", "fallback", "delete-failed-objs", "delete-fallback-objs", "clear-failed", "clear-fallback":
		return cliExceptionsHelp
	case "object":
		return cliObjectHelp
	case "update":
		return cliUpdateHelp
	case "backup":
		return cliBackupHelp
	case "login", "logout", "whoami", "change-password", "auth":
		return cliAuthHelp
	case "tools", "diff-objects", "count-lines", "import-inventory":
		return cliToolsHelp
	case "add-task":
		return cliTaskCreateHelp
	case "import-tasks":
		return cliTaskImportHelp
	case "list-task", "status", "show-task", "stop", "resume", "start", "retry", "delete-task", "clear", "list-deleted", "permanent-delete", "export-report":
		return cliTaskHelp
	default:
		return cliHelp
	}
}

const cliConfigHelp = `本机设置
用法：
  oss-transfer-cli config get master
  oss-transfer-cli config set master https://transfer.example.com
  oss-transfer-cli config set master auto
  oss-transfer-cli config get language
  oss-transfer-cli config set language auto|zh|en|ja

Master 默认从所在安装识别。保存其他 Master 后持续使用，auto 恢复自动识别。
语言默认跟随系统；保存一次后生效，auto 恢复跟随系统。
--lang 和 OSS_TRANSFER_LANG 只覆盖当前运行；auto 可临时使用系统语言。
`

const cliTaskNodesHelp = `调整任务执行节点
用法：
  oss-transfer-cli task nodes <ID>
  oss-transfer-cli task nodes <ID> [--add 节点 ...] [--remove 节点 ...] [--binding 节点=/绝对路径 ...] [--now] [--skip-shared-check] [--yes]

不带 --add 或 --remove 时，只显示当前执行节点、状态、扫描节点、待完成子任务、
每个节点的带宽和 QPS 份额、已移出的节点以及可加入的 Agent。

选项
  --add 节点          加入执行节点，可重复填写或用逗号分隔
  --remove 节点       移出执行节点，可重复填写或用逗号分隔
  --binding 节点=路径  本地迁移任务必须为每个加入的节点指定一个共享目录
  --now               立即移出：撤回运行中的工作，由其余节点继续；默认等待当前工作完成后移出
  --skip-shared-check 跳过新加入节点的共享目录校验（慎用），须同时添加 --yes 确认；后果与
                      task create --skip-shared-check 相同，会输出到标准错误，任务随后
                      记录为已跳过校验
  --yes               确认提交；未指定时只显示变更内容和预检结果，不提交
  --request-id ID     结果未确认时，用输出的请求标识安全重试
  --expected-revision N  重试时沿用输出的成员版本

说明
  默认的移出方式不再分配新工作，排队的工作交给其他节点，运行中的工作完成后离开。
  本地迁移会先预检新节点的路径和共享目录；预检未通过时不会提交。即使任务此前跳过了
  共享目录校验，新加入的节点仍会校验，除非本次添加 --skip-shared-check 和 --yes。
  “节点调整预检未通过”表示 Master 拒绝了本次调整，例如节点离线、版本过旧、正在更新
  或成员已被他人调整；“共享目录预检未通过”表示新节点的路径、下载目录写入检查或
  共享目录校验未通过，逐节点结果会说明原因。
  节点长时间处于加入中时，会显示尚未加入的原因；可用 --remove 该节点取消加入。
  有节点正在加入或移出时，只能取消加入、立即移出正在移出的节点，或重新加入以撤回移出。
  若其他人已先调整成员，Master 会拒绝本次变更，请重新查看后再提交。
  已停止或失败的任务也可调整，恢复后生效；已完成任务和单对象/单文件任务不能调整。

示例
  oss-transfer-cli task nodes 224
  oss-transfer-cli task nodes 224 --add 10.0.0.3 --yes
  oss-transfer-cli task nodes 224 --remove 10.0.0.2 --now --yes
  oss-transfer-cli task nodes 225 --add 10.0.0.3 --binding 10.0.0.3=/mnt/share --yes
`
