# 关键问题回归测试清单

[English](regression-checklist.md)

按本次改动选择相关组。每行的编号链接到仓库中的相关用例或验收脚本，环境列说明验证整行还需要什么条件。文件中的单个测试通过，只能证明它实际检查的部分。完整平台范围见[验收测试](../../.github/acceptance/README.zh-CN.md)。

## 从哪里开始

| 改动范围 | 测试组 | 优先复测 |
| --- | --- | --- |
| 调度、并发、限速 | [PAR](#par-多任务并行与公平调度) · [SCN](#scn-扫描分页与断点) · [IO](#io-文件发布分片与限速) | PAR-01、PAR-02、PAR-03、SCN-01、IO-02 |
| 节点离线、共享路径 | [OWN](#own-任务归属停机与恢复) · [SRC](#src-连接筛选与路径保护) | OWN-01、OWN-02、SRC-10、SRC-11 |
| 磁盘写满、补传、比对 | [REC](#rec-异常未传清单与换目标补传) · [CMP](#cmp-对象比对与结论可信度) | REC-02、REC-06、CMP-03、CMP-04 |
| 事件、消息丢失、容灾 | [EVT](#evt-持续同步与回调) · [MQ](#mq-队列持久性与消息确认) · [HA](#ha-跨机故障演练) | EVT-04、MQ-03、MQ-04、HA-01 |
| 安装、升级、数据安全 | [INS](#ins-安装升级与卸载) · [DB](#db-状态库访问控制与备份) | INS-03、INS-06、INS-08、INS-09、DB-01 |
| 进度、控制台、交付 | [OBS](#obs-进度告警与操作界面) · [PKG](#pkg-构建测试集群与发布核验) | OBS-01、OBS-03、OBS-05、PKG-01 |

## 验收口径

1. 记录提交、Master 和各 Agent 的实际版本、平台、拓扑、节点限额、数据集和故障位置。先复现原问题，再用相同输入验证修复。只在隔离环境复现旧版本问题。
2. 只使用获准的专用目录、空前缀、主题和消费组。写入前核对源与目标，无关数据设置只读对照。清理时逐项核对本轮创建清单。报告隐去凭据、邀请、回调密钥和客户信息。
3. 独立生成预期清单，包含源 Key、实际目标、映射后的路径、字节数和 SHA-256。另用独立客户端读取目标，对比缺项、多余项和内容。对跳过、删除、失败和待核对项分别列账。任务完成、数量相同或积压为零均不足以证明内容一致。
4. 组件用例使用可控时钟、通道或状态变化判定顺序。进程验收运行真实程序和隔离存储。跨机演练需要独立故障域。界面检查记录浏览器、语言和窗口宽度。发布核验仅限已授权的发布。耗时、吞吐和分位数供对比，避免用墙钟时间作通过条件。
5. 每项记录通过、失败、受阻、未执行或不适用，并附日志、差异清单、截图或原因。跳过不算通过。发现漏传、越界写入、旧节点继续写入、错误报成功或无法回滚时，停止受影响的验收，保留现场并逐项复测。

## 两个容易漏测的场景

### 四个目标依次加入

按 PAR-01 分别测试同时启动和延后加入。使用四个独立目标，各准备 1,024 个 32 KiB 文件。节点设 8 个子任务名额，每个子任务对象并发为 1，扫描并发为 2。首任务填满名额后再加入另外三个任务，保证首任务仍有多批待处理文件。记录其他目标首次写入时首任务的完成数，最后核对 4,096 份内容。若首任务过早结束，应延长其积压后重新测试。

按 PAR-02 和 PAR-03 再测名额不足和运行中降并发。首要判据是各任务都有推进机会，允许大文件和确认阶段先收尾。同盘四目录可以验证调度，四块物理盘的带宽需另测。升级验证须核对实际运行的 Agent。

### 持续同步故障窗口

对 HA 组逐项组合适用的接入方式与故障。每一组合单独记录，先隔离入口故障，再测共用故障域。具体保证与限制见[运维说明](../operations.zh-CN.md#持续同步)和[独立接收器](../../eventqueue/receiver/README.zh-CN.md)。

| 路径 | 故障时重点核对 |
| --- | --- |
| 内置队列，Master 直收 | 应答前是否持久化。Master 离线窗口逐个核对上游重试和扫描补漏。 |
| Master 接收回调后写外部队列 | 对比待发记录、队列回执和实际消费。Master 不可达时检查上游投递。 |
| 直接消费已有外部队列 | 从上游入队凭据、保留期、分区位置和消费组恢复记录追踪。 |
| 独立接收器写外部队列 | 检查入口切换、各副本授权和本地待发日志，再对照队列回执。 |

每次分别在故障前、中、后写入新 Key、同长异内容改写和大对象，记录源端写入、入口应答、队列确认、消费、目标可读和摘要匹配。先保存自动恢复结果，再执行手动补漏。分别标明事件到达、上游重试、自动补漏、人工补漏和仍缺失的对象。若无法区分，记录证据不足。手动补齐不能证明事件链路通过。Kafka 及其他队列按驱动分别记录，单机测试无法证明跨机容灾。

## 本地快速复测

在已安装 Go、Python、前端依赖和 Chrome 的源码目录执行以下抽测。设置环境变量 `OSS_TRANSFER_TEST_REDIS_SERVER` 指向本地 Redis 8.2 及以上版本的可执行文件，测试会启动隔离实例。未设置时对应测试会跳过。浏览器用例采用模拟接口。

```sh
go test -race -count=5 -cpu=1,2 \
  -run '^Test(LateTasks|OneSlotRotates|LateTaskAfter|ObjectPermits|YieldDrains|ScanTurns)' \
  ./internal/agentservice ./internal/execution ./internal/discovery
python3 .github/tests/test-installer-startup.py \
  SystemdCompatibilityTests AgentMaintenanceTests AgentSwitchTests
go test -race -count=1 -run '^Test(CallbackLiveAgent|ReceiverIngressCoalesces|QueueGapRepairAcross|RecoveryExportPreview|TaskComparisonSummaryRequires)' \
  ./internal/master ./internal/task
(cd eventqueue && go test -race -count=1 \
  -run '^Test(KafkaCommitsOnly|ManagedKafkaEOF|ReceiverJournalRetry|ReceiverRequiresPublish|RedisDeletedPending)' .)
(cd frontend && npm test -- tests/task-comparison-summary.spec.ts \
  tests/unfinished.spec.ts tests/transfer-history.spec.ts --workers=2)
```

## 生成验收记录

在仓库根目录运行以下命令，将制表符分隔的输出另存为本轮记录。每个用例的不同平台、接入路径和故障组合各占一行。保留原编号，修复新问题时追加复现条件、通过标准和相关测试，同步两种语言。

```sh
awk -F ' *\\| *' 'BEGIN {OFS="\t"; print "编号","环境","操作","通过条件","结果","证据"}
/^\| \[[A-Z]+-[0-9]+\]/ {
  id=$2; sub(/^\[/,"",id); sub(/\].*/,"",id)
  print id,$3,$4,$5,"未执行",""
}' docs/development/regression-checklist.zh-CN.md
```

## PAR 多任务并行与公平调度

| 编号 | 环境 | 操作 | 通过条件 |
| --- | --- | --- | --- |
| [PAR-01](../../internal/agentservice/parallel_tasks_test.go "TestLateTasksShareFullNodeAtObjectBoundaries") | 进程 | 先让一个任务占满 8 个子任务名额，再依次加入另外三个任务。 | 首任务仍有足够积压时，四个目标都开始写入，最终逐文件核对。 |
| [PAR-02](../../internal/agentservice/parallel_tasks_test.go "TestOneSlotRotatesBeforeBatchesEnd") | 组件 | 用 1、2、3 个名额分别承载 4 个长任务，另测 12 个任务。 | 等待者在前一批结束前取得轮次，已开始的文件不被抢断，无等待者时继续传输。 |
| [PAR-03](../../internal/agentservice/parallel_tasks_test.go "TestLateTaskAfterLiveLimitReduction") | 组件 | 满载时将上限从 8 降至 1，再加入任务并调高上限。 | 在途对象正常收尾，新开工数服从新上限，等待任务能推进，名额全部归还。 |
| [PAR-04](../../internal/execution/fairness_test.go "TestObjectPermitsAreSharedAcrossParents") | 组件 | 让一个父任务排入大量子任务，另一个只排入一个，限制对象并发。 | 两个父任务都得到对象名额，取消等待者不消耗名额。 |
| [PAR-05](../../internal/master/task_parallel_test.go "TestParallelNodesProgressWhileFirstNodeWaits") | 组件 | 让首台节点阻塞，再提交超过一轮调度容量的任务和超过 256 个子任务。 | 健康节点继续派发和回收，未上报的派发也计入容量。 |
| [PAR-06](../../internal/agentservice/schedule_backoff_test.go "TestATaskWhoseChildrenAllFailProbesOneChildAtATime") | 组件 | 让一个任务反复无进展失败，再恢复权限并手动重试。 | 失败任务退避并限制探测，健康任务不被拖住，重试解除等待。 |
| [PAR-07](../../internal/execution/fairness_test.go "TestYieldDrainsConfirmationsAndHonorsStop") | 组件 | 在让出名额时阻塞落盘确认，并分别触发停止、取消和写入失败。 | 确认先结算，停止优先，不重复记账，只写目标的修复能结束。 |
| [PAR-08](../../internal/execution/adaptive_test.go "TestAdaptiveHonorsDiskAndCeiling") | 进程 | 分别注入磁盘繁忙、确认积压、吞吐下降和指标缺失，再切换手动与自适应。 | 积压时限制并发，恢复时按需求逐步调整且不超过上限，保留原手动值及在途对象。 |

## SCN 扫描、分页与断点

| 编号 | 环境 | 操作 | 通过条件 |
| --- | --- | --- | --- |
| [SCN-01](../../internal/discovery/scan_turns_test.go "TestScanTurnsRotateAtRealLocalPageBoundaries") | 组件 | 将扫描并发设为 1 和 2，交错扫描多个分页目录。 | 以实际页边界轮换，调低上限、停止和租约失效后不再越权读取。 |
| [SCN-02](../../internal/discovery/scan_turns_test.go "TestScanTurnsBoundLiveCursors") | 进程 | 同时发起超过当前游标容量的扫描，其中一条故意变慢。 | 超额扫描可重试，已打开的游标有界，收尾后无泄漏。 |
| [SCN-03](../../internal/transferstore/local_scan_stream_test.go "TestLocalScanStreamingResumesExactlyOnce") | 进程 | 构造超过 4096 项的目录、空目录、多级目录和缓慢的文件属性查询，翻页后重启。 | 核对独立清单，目录标记、文件数、字节数均不重不漏。 |
| [SCN-04](../../internal/discovery/checkpoint_test.go "TestCheckpointSurvivesActualProcessKill") | 组件 | 在批次已提交、扫描游标尚未提交时终止进程，再重复应答。 | 断点不能越过已持久分派的范围，重放不增加总数或遗漏对象。 |
| [SCN-05](../../internal/discovery/recovery_checkpoint_test.go "TestTakeoverCheckpointS3ContinuesAfterEntireFilteredPage") | 组件 | 让一整页对象被筛掉，随后断开扫描节点并接管。 | 新节点从已确认页继续，舍弃私有超前游标，最后一页和空源都能结束。 |
| [SCN-06](../../internal/transferstore/local_scan_import_test.go "TestSharedScanCheckpointRejectsUnrelatedOrReplacedDirectories") | 组件 | 对共享源变更挂载路径，再换成内容不同的同名目录，加入旧协议节点。 | 只接受可验证的同一源及兼容断点，拒绝不兼容恢复。 |
| [SCN-07](../../internal/discovery/inventory_test.go "TestInventoryFinalCheckpointAcrossPageBoundaries") | 进程 | 分别导入空清单、恰好满页和多页清单，在末页前重启。 | 终态断点有效，重开数据库后清单和子任务一一对应。 |

## IO 文件发布、分片与限速

| 编号 | 环境 | 操作 | 通过条件 |
| --- | --- | --- | --- |
| [IO-01](../../.github/acceptance/host-s3.py) | 进程 | 让同一组空文件、小文件和跨分片阈值的大文件分别走上传、下载和桶间复制。 | 核对完整相对路径、长度、内容摘要和目录标记，目标没有额外数据。 |
| [IO-02](../../internal/execution/finalization_test.go "TestFinalizationHandsOffWithoutEarlySuccess") | 组件 | 分别阻塞写入、文件同步、改名、目录同步和远端完成请求，注入错误。 | 传输与确认可独立限流，确认完成前不得报成功，失败或不确定的结果可复核。 |
| [IO-03](../../internal/agentservice/local_temporary_test.go "TestLocalTempRecoveryAfterKillPreservesOtherAgentAndUserFiles") | 进程 | 在临时文件登记前、区间写入中和发布后终止 Agent，重启前替换同名文件。 | 仅回收能确认归属的残留，保护原目标、用户文件和其他节点文件。 |
| [IO-04](../../internal/execution/execution_test.go "TestShortAndOversizedSourceFailWithoutPublishing") | 组件 | 向区间下载和分片上传返回短读、超长、错误范围或中途变更的数据。 | 拒绝拼接混合版本，不发布残缺文件，退还请求与内存名额。 |
| [IO-05](../../internal/agentservice/s3_recovery_real_test.go "TestRealS3CrashRecovery") | 进程 | 分片上传启动后停止进程，使存储暂时不可达，再恢复并修改连接配置。 | 按原记录核对上传归属，重试清理遗留分片，不中止其他上传。 |
| [IO-06](../../internal/execution/source_outcome_test.go "TestSourceDeletedIsSkippedAndChangedSourceIsReadAgainOnRetry") | 组件 | 扫描后删除或改写源对象，再删除一个指定版本但保留同名 Key。 | 区分已删除、已改写、清单缺项和本地源丢失，重试按新版本重新核算字节。 |
| [IO-07](../../internal/transferstore/s3_outage_test.go "TestS3RetriesAreLoggedAndRateLimited") | 组件 | 模拟限流、服务端错误、连接中断、权限拒绝和停止。 | 暂时性故障按预算重试，停止能打断等待，永久失败保留来源和原因，已提交请求先核定结果。 |
| [IO-08](../../internal/transferstore/local_ranged_order_test.go "TestLocalRangedWriteStaysWithinTheMemoryBudget") | 进程 | 拖慢首段和写盘端，反复传大文件并降低内存与文件句柄预算。 | 区间乱序缓冲受限，取消后读者退出，内存、句柄和临时空间可回收。 |
| [IO-09](../../internal/ratelimit/limiter_test.go "TestParallelReadersShareParentAndNodeBandwidth") | 组件 | 让多个任务共用节点和父任务的带宽、请求及本地操作限额，含区间下载、重试和 URL 源。 | 按实际读写和请求计量，饱和任务不阻塞其他任务，热更新不重置全部额度。 |
| [IO-10](../../internal/nodecontrol/throttle_test.go "TestInterleavedThrottlingLowersItsOwnLimitOncePerWindowAndRecovers") | 组件 | 让单类存储请求持续被限流，再逐渐恢复。 | 只下调受影响操作的限额，根据实际速率逐步探测恢复，人工修改上限后不沿用陈旧额度。 |
| [IO-11](../../internal/master/task_ranged_capability_test.go "TestRangedDownloadChoiceAcrossAgentVersions") | 进程 | 分别关闭和启用区间下载，混入旧节点与重派任务，并导出导入任务。 | 只向支持的节点发送适用选项，关闭后保持关闭，按实际传输方式核验内容。 |
| [IO-12](../../internal/nodecontrol/open_files_test.go "TestASavedConcurrencyAboveTheLimitRunsWhatFits") | 组件 | 降低文件句柄上限后加载高并发旧配置，发起多个客户端的请求与取消。 | 实际并发受资源约束，共享请求预算按真实尝试消耗，取消不泄漏额度。 |

## OWN 任务归属、停机与恢复

| 编号 | 环境 | 操作 | 通过条件 |
| --- | --- | --- | --- |
| [OWN-01](../../internal/master/task_dispatch_test.go "TestDispatchPageReconcilesLostFinalAcknowledgement") | 组件 | 丢弃派发或交接的最后一次应答，重启 Agent 并重放指令。 | 分派记录先落盘，同一子任务至多有一个可写执行者，队列满时等待重投。 |
| [OWN-02](../../internal/master/task_failover_transfer_test.go "TestFailoverScannerAndInFlightTransferFinishWithIdenticalBytes") | 跨机 | 中断扫描者和传输者的连接，分别允许和禁止其他节点接管，再送达迟到的续租。 | 只有满足路径、权限与租约条件的节点接手，原节点不能凭过期租约继续写入。 |
| [OWN-03](../../internal/master/task_stop_admission_test.go "TestStopHTTPAcceptsWithoutWaitingAndSurvivesRestart") | 进程 | 扫描、传输、确认时分别连续停止两次，Master 在应答后重启，再继续。 | 停止意图持久，旧轮次退出后才恢复，已完成对象保留，在途对象允许重传。 |
| [OWN-04](../../internal/agentservice/lease_rejoin_test.go "TestRejoinFencesOldQueueAndScannerAcrossRestart") | 跨机 | 让节点离线、移除、换身份再加入，回放旧任务、旧清理请求及旧凭据。 | 旧授权不能操作新身份，健康节点继续工作，正常重连只接收有效分派。 |
| [OWN-05](../../internal/master/node_change_bandwidth_test.go "TestNodeChangeDryRunAndCommitAgreeOnBandwidthShares") | 跨机 | 给多机任务增减节点，加入慢节点和旧版节点，分别预演与执行。 | 在增加份额前先收回旧份额，预演与实际分配一致，能力不足时明确拒绝。 |
| [OWN-06](../../internal/agentservice/cleanup_test.go "TestPermanentDeleteCommandPurgesScanAndExecutionButNotTransferredFiles") | 进程 | 节点离线时删除、恢复、再彻底删除一个任务，期间重启 Master。 | 回收保留可恢复记录，彻底删除等待必要清理确认，已迁移文件和相邻任务不受影响。 |
| [OWN-07](../../internal/master/task_api_test.go "TestTaskHTTPRealAgentPrecheckCreationIdempotencyAndBandwidth") | 进程 | 运行时重复提交创建、重试和继续请求，加入应答丢失和离线节点。 | 重复请求不重复建任务或执行，已接受、待下发与最终完成可区分。 |
| [OWN-08](../../internal/master/task_membership_fix_test.go "TestLocalDrainCancelAcceptsExistingBinding") | 进程 | 在本地任务调整节点时撤销移出、丢失请求应答后重试，再与停止并发。 | 沿用原请求标识和版本，撤销不误删目录，过期计划不能继续派发。 |

## SRC 连接、筛选与路径保护

| 编号 | 环境 | 操作 | 通过条件 |
| --- | --- | --- | --- |
| [SRC-01](../../internal/master/storage_endpoint_test.go) | 界面 | 通过控制台和 CLI 保存裸域名、端口 80、显式 HTTP、HTTPS 及无效地址。 | 默认补 HTTPS，端口 80 补 HTTP，保留显式协议，对错误输入给出原因。 |
| [SRC-02](../../internal/master/storage_check_test.go "TestStorageCheckWarnsForBucketScopedKeys") | 进程 | 用只授权单桶、拒绝 ListBuckets 的凭据手填桶名，再测跨区域桶和不同寻址方式。 | 保留手填值，区分拒绝、空列表和区域错误，显示实际检查的节点及端点。 |
| [SRC-03](../../internal/master/storage_check_test.go "TestStoragePermissionCheckReportsEachOperation") | 进程 | 分别只授予列举、读取、写入和删除权限，在隔离前缀下探测空对象与目录。 | 逐项报告真实结果，写成功与清理失败分开，探测不得改动原文件。 |
| [SRC-04](../../internal/master/storage_sync_result_test.go) | 跨机 | 节点离线时修改、删除或连续更新连接，再模拟保存成功但应答丢失。 | 核实节点实际保存的版本，区分待同步和失败，重连只应用有效配置，删除影响明确。 |
| [SRC-05](../../internal/objectfilter/unicode_test.go "TestRegexUnicodeObjectPaths") | 组件 | 用中文、空格、加号、嵌套路径和正则特殊字符组合前缀、通配符及 RE2 规则。 | 包含取并集，排除优先，`*` 不跨目录，`**` 可跨目录，无效规则明确拒绝。 |
| [SRC-06](../../internal/master/creation_preflight_parity_test.go) | 进程 | 将同一范围用于预检、扫描、复制任务、增量事件和任务比对，加入边界 Key 和带时区的时间条件。 | 每个入口都按保存的范围取同一批源对象。 |
| [SRC-07](../../internal/master/download_mapping_test.go) | 进程 | 分别保留原名、添加前缀、替换前缀和指定单个目标名，覆盖本地和桶目标。 | 核对实际路径，拒绝越界、链接逃逸以及可能回读自身的重叠范围。 |
| [SRC-08](../../internal/transferstore/url_test.go "TestURLManifestBoundsAndPublicDestination") | 进程 | 使用受控公开 URL 清单，混入重复目标、禁止的地址、私网重定向、HEAD 后变更和断流。 | 拒绝非法清单，按源版本读取，单条失败可单独重试。 |
| [SRC-09](../../internal/execution/conflict_test.go) | 进程 | 对目标缺失、同名异长、同长异内容、分片 ETag 和较新源时间执行四种覆盖策略。 | 核对跳过、按大小、按变化与全部覆盖的区别，同长漏检风险必须可见。 |
| [SRC-10](../../internal/master/shared_preflight_test.go "TestSharedPreflightUsesRealCrossAgentReadWriteAndAlwaysCleansUp") | 跨机 | 两节点分别指向真正共享、仅路径同名、只读和空目录。 | 交叉读写并清理探针，只读抽样与未核验明确区分，跳过检查须确认并记录。 |
| [SRC-11](../../internal/agentservice/mounts_linux_test.go "TestMissingSharedMountBlocksPrepareProbeTransferAndComparison") | 跨机 | 在隔离机模拟 JPFS 未挂载、重启后挂载点只剩底层目录及接管到错误设备。 | 预检、读写和比对均拒绝受保护路径及其子目录，普通目录仍可用。 |
| [SRC-12](../../internal/agentservice/http_protocol_test.go "TestAgentJDOSSProtocolSelectionPreservesAdmissionAndSharedPools") | 进程 | 复用多个 S3 客户端，对照京东云、其他兼容端点和自定义客户端，模拟首桶检查失败。 | 区分地址与协议选择，连接池相互隔离，单桶报错不丢弃其余桶列表。 |

## REC 异常、未传清单与换目标补传

| 编号 | 环境 | 操作 | 通过条件 |
| --- | --- | --- | --- |
| [REC-01](../../internal/master/task_retry_failed_test.go "TestRunningTaskRetriesOnlyFailedObjectsInPlace") | 进程 | 在独立限额卷制造磁盘写满，在另一目录制造写入拒绝。 | 其余任务正常完成，失败按真实错误分类，恢复空间与权限后仅重试失败项。 |
| [REC-02](../../internal/master/failure_summary_sample_test.go "TestFailureSummaryNamesItsSample") | 进程 | 用两个已结束的任务构造已知未传集合，其中一个含 13,418 条失败记录。 | 对照独立清单核对导出总数、大小和每个 Key，摘要的 1,000 条样本不能截断导出。 |
| [REC-03](../../internal/master/recovery_test.go "TestRecoveryUnknownIsReviewOnly") | 跨机 | 在节点离线、结果缺失、未扫描完和原目标仅可写时导出。 | 已知失败与无法核实项分离，标明缺口，不把未知项自动分配给新目标。 |
| [REC-04](../../internal/master/recovery_test.go "TestRecoveryPartitionsLargeTaskAndSharedVolume") | 进程 | 按容量拆分到多个目录、共享卷和存储桶，加入重名、嵌套根和单文件超限。 | 分配互斥且覆盖可补传集合，冲突先报错，共享容量不重复计算。 |
| [REC-05](../../internal/master/recovery_test.go "TestRecoveryExportPreviewAuthAndStalePlan") | 进程 | 预览后更改原任务或目标并提交旧预览，再重复提交有效请求。 | 过期方案拒绝执行，有效批次只建一次，无半批残留。 |
| [REC-06](../../internal/task/recovery_summary_test.go "TestRecoverySummaryFromReceipts") | 进程 | 让补传分别成功、同名跳过、失败或缺少回执，再重启。 | 只有可确认的完整补传才显示已补传，跳过或未知需核对，保留原目标和失败记录。 |
| [REC-07](../../internal/master/exceptions_test.go "TestResolvedExceptionCleanupIsFilteredAndCountsBeyondPage") | 界面 | 跨页批量重试并清理已解决的异常，中途停止任务。 | 逐对象保留原错误和重试结果，说明剩余项与不可用节点，筛选范围外的记录不变。 |

## CMP 对象比对与结论可信度

| 编号 | 环境 | 操作 | 通过条件 |
| --- | --- | --- | --- |
| [CMP-01](../../internal/master/comparison_batch_test.go "TestComparisonBatchSharedSourceAndURL") | 进程 | 从任务详情启动比对，覆盖桶、本地、共享目录及源端 URL，沿用任务前缀、映射与筛选。 | 核对实际源集合与目标路径，拒绝不适用的端点和模式。 |
| [CMP-02](../../internal/comparison/engine_content_test.go "TestEngineContentReportsSizeAndHashReasons") | 进程 | 放入同长异内容、空文件、源缺失、目标缺失及目标多余项。 | 按大小只能证明长度一致，SHA-256 检出同长改写，单向模式只忽略目标多余项。 |
| [CMP-03](../../internal/master/task_comparison_summary_test.go "TestTaskComparisonSummaryRequiresAllDestinations") | 跨机 | 原任务部分补传到多个目标，同一共享目录由两节点执行。 | 按分配清单比对每个实际目标，共享对象只核对一次，缺任一必要分区或清单均不得判为一致。 |
| [CMP-04](../../internal/master/task_comparison_summary_test.go "TestTaskComparisonSummaryFollowsBatchAndInvalidates") | 组件 | 构造空比对、缩小范围、部分结果、矛盾计数、任务换代和旧结果。 | 只有覆盖当前全部对象与目标的有效结果可标记已比对，发现差异与一致分开。 |
| [CMP-05](../../internal/master/comparison_batch_test.go "TestComparisonBatchAtomicScopeQueueAndRestart") | 进程 | 批量发起多任务比对，一台节点断线，取消一项，排队时重启 Master。 | 健康任务独立推进，恢复后等有效心跳，不重复执行或丢失批次归属。 |
| [CMP-06](../../internal/comparison/results_resume_test.go "TestResumeAfterRestartMatchesAnUninterruptedRun") | 进程 | 中断内容读取后恢复，再修改连接版本或移除结果文件。 | 可续比对时结果与完整运行一致，配置变化或证据缺失时停止自动恢复并说明原因。 |
| [CMP-07](../../cli/comparison_commands_test.go "TestComparisonExportZIPReportsIncompleteExports") | 界面 | 让差异超过保存上限，筛选稀疏差异并导出 ZIP，再测零检查数。 | 结论依据总计数，页面和导出标明截断、范围和缺口，零检查不得宣称一致。 |

## EVT 持续同步与回调

| 编号 | 环境 | 操作 | 通过条件 |
| --- | --- | --- | --- |
| [EVT-01](../../internal/task/callback_rotate_test.go "TestCallbackRotationSurvivesRestartAndFiltersCarriedEvents") | 进程 | 创建页按需生成回调，提交前发事件，重置地址后再提交，另测移除和过期。 | 重置保留暂存事件且旧凭据失效，移除前说明清理范围，重复提交只认领一次。 |
| [EVT-02](../../internal/master/task_callback_draft_test.go "TestCallbackAllProviderEndpoints") | 组件 | 逐个使用已适配来源的通知样本，混入中文、字面加号、空格、编码斜杠、错误桶和错误签名。 | 按来源解码一次，拒绝越界和鉴权失败的消息。 |
| [EVT-03](../../internal/master/task_callback_test.go "TestCallbackWakeDuringStepIsNotLost") | 进程 | 全量扫描期间、完成边界及空闲时分别新增和改写对象，再删除源对象。 | 事件与扫描交接不丢键，按策略收敛到源端当前内容，源端删除不删除目标。 |
| [EVT-04](../../internal/master/task_callback_test.go "TestCallbackLiveAgentDifferentKeysOverlapSameKeyOrdered") | 进程 | 同一 Key 连续改写小对象和分片大对象，乱序、重复送达事件，并发发送其他 Key。 | 同一对象的写入有序，不同对象可并行，最终摘要与当前源一致。 |
| [EVT-05](../../internal/task/sync_copy_test.go "TestSyncCopyTagsSurviveRestartAndProtectExternalWrites") | 进程 | 目标写入后、记录回执前中断，再让外部写入者修改目标。 | 恢复时重新核对源和目标，过期回执不覆盖外部变化，不把不确定写入算成功。 |
| [EVT-06](../../internal/task/sync_missing_test.go "TestSyncMissingSourceRetriesAcrossRestart") | 组件 | 让通知先于源可读，模拟短暂缺失、长期缺失和持续写入失败，再重启。 | 有限重试后保留未解决的失败，新事件可继续处理，手动重试只处理未解决项。 |
| [EVT-07](../../internal/task/sync_reconcile_test.go "TestSyncManualReconcileKeepsScheduleAcrossRestart") | 进程 | 暂停再继续，叠加手动补漏、周期扫描、故障补漏和 Master 重启。 | 保留原周期和未处理工作，临近或重叠的补漏合并，新事件仍能得到处理。 |

## MQ 队列持久性与消息确认

| 编号 | 环境 | 操作 | 通过条件 |
| --- | --- | --- | --- |
| [MQ-01](../../internal/master/task_callback_batch_test.go "TestCallbackBatchWaitsForDurableDecision") | 组件 | 在内置队列提交前阻塞或回滚事务，提交期间另送一批，提交后重启。 | 只有持久决策成功后才应答，下一批不会被前一批的应答覆盖。 |
| [MQ-02](../../internal/eventoutbox/journal_test.go "TestJournalPumpRetriesWithoutOvertakingOrFalseReceipts") | 进程 | 分别中断 Master 和独立接收器向外部队列的写入，模拟磁盘不足和入队回执丢失。 | 已核验事件留在持久待发记录中，无法持久接收时不报成功，确认入队后才清理。 |
| [MQ-03](../../eventqueue/availability_test.go "TestManagedProducerRefusedWhileBrokerIsReachable") | 进程 | 让队列探测成功但拒绝实际写入，恢复后不再发送新对象。 | 不能靠探测清空故障状态，待发记录自行重试，收到真实回执后才确认恢复。 |
| [MQ-04](../../eventqueue/kafka_commit_test.go "TestKafkaCommitsOnlyConfirmedPrefixOnFailure") | 进程 | 在 Kafka 同一分区的中间记录拒绝持久接收，再执行再均衡、退出与重启。 | 仅提交连续确认位置，未确认记录可重投，关闭时等待消费组退出。 |
| [MQ-05](../../eventqueue/kafka_gap_integration_test.go "TestKafkaGapRetention") | 进程 | 缩短专用 Kafka 主题保留期，让 Redis Streams 裁剪未读或待确认消息。 | 识别受影响分区或订阅，持久登记补漏后才推进，后续消息不被卡住。 |
| [MQ-06](../../eventqueue/lease_test.go "TestReturnedRabbitPublicationIsNotConfirmed") | 组件 | 注入 RabbitMQ 退回、RocketMQ 部分拒绝及其他驱动的确认超时。 | 拒绝或缺失回执不得结算，续租失败终止本次处理，结算使用最新凭据。 |
| [MQ-07](../../eventqueue/events_test.go "TestPoisonMessageRequiresSeparateConfirmation") | 组件 | 在合法消息间放入损坏消息并让隔离队列不可用，再恢复隔离。 | 隔离未确认不消费原记录，恢复后不循环隔离，不丢后续有效消息。 |
| [MQ-08](../../internal/task/external_queue_recycle_test.go "TestQueueRecycleProtectsAcknowledgedCallbackThroughRestart") | 进程 | 把固定消费组的任务放入回收站，重启后尝试重复占用，再恢复或彻底删除。 | 订阅和草稿按任务隔离，保留可恢复的消费位置，清理不影响其他任务。 |
| [MQ-09](../../eventqueue/console_test.go "TestReceiverOfflineLeaseIntegrityAndRotation") | 跨机 | 暂停控制面、轮换凭据、撤销授权并模拟旧副本离线重启。 | 检查租约有效期、撤销落盘与恢复同步，过期或范围不符的请求不获确认，记录离线撤销窗口。 |
| [MQ-10](../../eventqueue/console_test.go "TestReceiverLagIsUnknownForPartialOrTruncatedInput") | 界面 | 只保留部分分区指标，断开一个副本，再切换可用副本。 | 详情分别反映副本状态、积压未知与真实零值，保留切换前的峰值，探活不写业务消息。 |

## HA 跨机故障演练

| 编号 | 环境 | 操作 | 通过条件 |
| --- | --- | --- | --- |
| [HA-01](../../internal/task/ingress_recovery_test.go "TestCallbackSessionDistinguishesCleanRestartAndLostIngress") | 跨机 | 在通知到达前后停止 Master，保持上游持续写入。 | 队列已接收的消息恢复后可消费，直连入口不可达期间逐项查明上游重试或补漏结果。 |
| [HA-02](../../internal/master/task_sync_disconnect_test.go "TestSyncBalancedHealthyPeerProgressDuringDisconnectedRenewal") | 跨机 | 在小文件写入与大对象确认时分别停止 Agent，检查接管和原机恢复。 | 无双写者，已收事件可继续执行，原机重连后结果不倒退。 |
| [HA-03](../../internal/master/receiver_api_test.go "TestReceiverRecoveryRequiresOneFreshReplicaWithThisGrant") | 跨机 | 在不同主机的接收器副本间切换，依次中断一个副本和全部副本。 | 入口切走故障副本，恢复后各自重放待发日志，核对全停窗口的通知缺口。 |
| [HA-04](../../internal/task/ingress_recovery_test.go "TestIngressRepairAfterBrokerCrashAndDuringScan") | 跨机 | 在专用队列上分别模拟单个 Broker 停机、可用副本不足及全部停机。 | 区分副本切换和服务不可用，恢复后检查待发、消费位置、隔离与缺口修复。 |
| [HA-05](../../internal/task/ingress_recovery_test.go "TestReceiverIngressCoalescesWithBrokerAndSurvivesRestart") | 跨机 | 分别隔离接收器到队列、Master 到队列、Master 到 Agent 的连接，再单独丢弃应答。 | 恢复顺序互换，重投安全，重复中断只合并相关任务的补漏。 |
| [HA-06](../../internal/mountguard/mounts_linux_test.go "TestLinuxMountGuardRejectsUnderlayAfterRestart") | 跨机 | 在专用演练机上中断整机，再恢复持久盘、挂载和服务，分别测试同机及跨机副本。 | 核对身份、授权、积压、补漏和最终文件，单进程重启不能代替此项。 |

## INS 安装、升级与卸载

| 编号 | 环境 | 操作 | 通过条件 |
| --- | --- | --- | --- |
| [INS-01](../../.github/tests/test-combined-installer.py) | 进程 | 使用统一脚本分别安装 Master、Agent 和同机双角色，覆盖交互、非交互、自定义目录和带空格路径。 | 核实角色、实际监听地址与端口、初始登录、节点就绪和 CLI 入口。 |
| [INS-02](../../.github/tests/test-source-selection.py) | 进程 | 让首选下载源不可达、镜像版本落后、包损坏或架构不符。 | 校验选定版本和平台的来源与摘要，避免混版或用无效包替换正常服务。 |
| [INS-03](../../.github/tests/test-combined-installer.py) | 进程 | 断网只带 `install.sh`，依次提供有效缓存、损坏缓存、无缓存和手动路径。 | 复用前重验且显示版本，无包时给出文件名、下载地址、放置位置和选包方式，离线模式不探网。 |
| [INS-04](../../.github/tests/test-installer-startup.py) | 进程 | 在没有 systemd 的 Linux 上以普通用户离线安装，移走安装包后启动、查询、停止、重启和升级。 | 进程身份正确，不误停复用 PID 的进程，保留数据，明确重启主机后的启动方法。 |
| [INS-05](../../.github/tests/test-queue-install.py) | 进程 | 在支持的平台安装 Master，再移除队列组件并离线补装，另测不支持的平台。 | 匹配程序版本和架构，实际启动驱动，内置队列继续可用，保留独立部署入口。 |
| [INS-06](../../.github/tests/test-installer-startup.py) | 进程 | 用缺少 `cli-local-auth.json` 的旧 Agent、断连节点和正常节点分别原地升级。 | 可选维护保护不可用时明确降级，必需备份失败则停止，原身份与任务保留。 |
| [INS-07](../../.github/tests/test-installer-startup.py) | 进程 | 用回环地址与网卡地址访问同一 Master，再测试被移除节点、超时及拒绝。 | 验证原注册后才改地址，移除后用新邀请重入，通信失败不能推断为新集群。 |
| [INS-08](../../internal/agentinstall/install_test.go "TestNewMasterIsolatedStateAndRollback") | 进程 | 让全新 Master 复用旧地址，使用大库分别取消、传入 `--yes` 和明确授权切换。 | 先核对身份，普通确认不授权切换，旧库与密钥原地保留，新身份沿用默认路径，同机 Master 不变。 |
| [INS-09](../../.github/tests/test-installer-startup.py) | 进程 | 在 systemd 上带可信 JPFS 挂载保护升级，再测试软链接、权限异常、额外指令及启动前被替换的配置。 | 保留有效保护，拒绝未经验证的覆盖，启动前复核实际生效值。 |
| [INS-10](../../.github/acceptance/install.py) | 进程 | 分别模拟备份空间不足、启动失败、就绪检查失败及切换失败。 | 失败不标记为成功，恢复匹配的程序、服务、CLI、数据库和密钥，保留可用备份，核实重试。 |
| [INS-11](../../.github/tests/test-installer-startup.py) | 进程 | 对健康同版本、损坏版本、保留数据的旧安装及较新预发布版本重复安装。 | 按平台检查跳过或修复，拒绝静默降级，不覆盖其他角色的 CLI。 |
| [INS-12](../../.github/tests/test-compose-join.py) | 进程 | 通过 Compose 和手动脚本入群、自定义监听、重建与升级，另测离线镜像。 | 核对版本固定、卷与身份保留、端口生效、镜像摘要和重复运行行为。 |
| [INS-13](../../.github/tests/test-uninstall.py) | 进程 | 分别预览卸载、保留数据重装和在隔离机完整卸载，覆盖双角色、Windows 和容器。 | 仅清理所选受管资源，其他角色、业务文件、桶和外部队列保持原状。 |
| [INS-14](../../internal/agent/readiness_test.go "TestReadinessRequiresSuccessfulAuthenticatedPoll") | 进程 | 在旧版 Bash 和 systemd、IPv6、反向代理、仅回环监听及端口占用环境下入群。 | 检查复制命令、访问地址与端口范围，就绪必须来自本次启动且已认证的节点。 |
| [INS-15](../../internal/master/software_update_test.go "TestSoftwareUpdateQueueSurvivesMasterRestartAndSerializesAgents") | 进程 | 在线逐台更新节点，模拟短暂断线、升级拒绝、Master 重启及后续手动升级。 | 持久保存队列，前一台确认新版本后才继续，已恢复节点不再显示过期失败。 |

## DB 状态库、访问控制与备份

| 编号 | 环境 | 操作 | 通过条件 |
| --- | --- | --- | --- |
| [DB-01](../../internal/state/credentials_test.go "TestEncryptedBackupRestoreAndCompactKeepMatchingKeys") | 进程 | 在包含运行历史、回收记录、凭据和队列配置的副本上成对备份数据库与密钥，在独立目录恢复，再换错密钥。 | 正确备份能读取并核对清单，错误组合在修改前拒绝。 |
| [DB-02](../../internal/state/compact_offline_test.go "TestCompactOfflineShrinksAndPreservesRecordsNestedBucketsAndSequences") | 进程 | 使用活动库、损坏库、空间不足和目标已存在的场景测试离线压缩与恢复。 | 失败保护原库，成功保留嵌套数据、序号、格式约束和加密凭据。 |
| [DB-03](../../internal/legacyimport/tasks_test.go "TestRealV4TaskSnapshotConversion") | 进程 | 转换旧版状态，在准备和发布阶段分别中断再恢复。 | 核对账号、连接、历史、异常、回收记录和扫描边界，未完成任务保持停止，旧数据可恢复。 |
| [DB-04](../../internal/state/freelist_test.go "TestDeferredFreelistAvoidsRepeatedIndexWrites") | 进程 | 使用相同数据量连续执行小文件传输、空闲轮询、异常清理及异常退出恢复。 | 分开记录目标写入、数据库写入、日志、临时文件和空间峰值，检查重复写放大及重开一致性。 |
| [DB-05](../../internal/master/initial_password_test.go "TestPasswordRecoveryPreservesDataAndRevokesSessions") | 进程 | 测试首次登录、弱密码拒绝、密码重置、过期邀请、旧会话和本地 CLI 身份切换。 | 验证旧授权失效、文件权限收紧、重置不改其他账号和任务。 |
| [DB-06](../../internal/master/queue_api_test.go "TestQueueConnectionsRequireAdminAndNeverReturnSecrets") | 进程 | 用不同权限账户请求备份、存储与队列管理接口，查看日志、报表和错误响应。 | 拒绝越权，输出不泄露密码、访问密钥、回调凭据、会话或节点令牌。 |

## OBS 进度、告警与操作界面

| 编号 | 环境 | 操作 | 通过条件 |
| --- | --- | --- | --- |
| [OBS-01](../../internal/transferstore/s3_body_meter_test.go "TestRequestMeterWithdrawsFailedAttempt") | 进程 | 分别阻塞读取、写入和确认，重试一次失败请求并同步轮询详情。 | 区分源端读取与发往目标的速度，撤回失败请求的在途进度，最终成功仅计一次。 |
| [OBS-02](../../internal/master/live_progress_test.go "TestSilentNodeLeavesOtherNodesProgressAndIsNamed") | 界面 | 让一台节点停止上报，另一台继续写入，再改变并发与限速。 | 保留健康节点进度，标明缺失节点，未知的速度和剩余时间不能显示为真实零值。 |
| [OBS-03](../../internal/master/completed_chart_test.go "TestCompletedChartsSurviveEvictionAndRestart") | 界面 | 查看运行与完成任务的 10 分钟和 24 小时曲线，切换均值，重启 Master 并开始新轮次。 | 保留已存历史和终值，区分缺测与零值，不混入其他轮次。 |
| [OBS-04](../../internal/master/task_limits_offline_test.go "TestTaskLimitsChangeWithAnOfflineNodeIsSavedAndReportedPerNode") | 界面 | 在离线、旧版和在线节点混合时更新带宽、请求、传输、扫描和确认并发。 | 逐节点区分生效、待同步与拒绝，重连后复核最终值，其他设置不被覆盖。 |
| [OBS-05](../../frontend/tests/task-comparison-summary.spec.ts) | 界面 | 从列表打开已完成任务，进入详情、复制、比对及补传，回退后刷新。 | 列表单行操作仅保留详情入口，复制先生成可编辑草稿，查看结果不会自动触发写入或比对。 |
| [OBS-06](../../frontend/tests/compact-layout.spec.ts) | 界面 | 用中文、英文和日文，在窄屏和宽屏、深浅主题、长桶名和长错误下展开清单及边栏。 | 检查遮挡、跳动、孤立计数、分页宽度、版本与构建时间分行和键盘焦点。 |
| [OBS-07](../../frontend/tests/units-compare.spec.ts) | 界面 | 在列表、详情与图表切换单位并刷新，翻页查看子任务时保持自动刷新。 | 核对十进制与二进制边界、速率单位、用户偏好、筛选和阅读位置。 |
| [OBS-08](../../frontend/tests/transfer-safety.spec.ts) | 界面 | 检查删除、清空、重置、跳过校验、同大小改写漏检和内容比对收费提示。 | 风险在确认前可见或可聚焦查看，技术细节可展开，无重复操作说明或空白控件。 |
| [OBS-09](../../cli/watch_reconnect_test.go "TestWatchKeepsPollingWhileTheMasterRestarts") | 进程 | 用 CLI 连续观察任务，期间重启 Master，并让一个结果节点离线。 | 恢复轮询，核对终端、JSON、报告和控制台口径，部分报告标明缺口且返回约定退出码。 |

## PKG 构建、测试集群与发布核验

| 编号 | 环境 | 操作 | 通过条件 |
| --- | --- | --- | --- |
| [PKG-01](../../.github/tests/test-packaging.py) | 组件 | 逐一校验平台包外部摘要、内部清单、版本、完整提交、架构和安装入口。 | 检查全部 11 个平台包以及其中 6 个支持平台的队列组件，拒绝混版或缺件。 |
| [PKG-02](../../.github/tests/test-platform-runner.py) | 进程 | 区分默认、完整和可选平台验收，覆盖 Windows 文件身份、ARM 字长、服务注册及真实传输。 | 交叉编译、进程启动和运行验收分别记录，未执行的平台单列。 |
| [PKG-03](../../internal/master/build_header_test.go) | 跨机 | 仅在授权测试集群原地升级，先验证各节点数据库、密钥、配置和旧程序的备份。 | 升级后核对进程提交、控制台资源、节点身份、任务与回收记录、连接、队列、限额及挂载保护。 |
| [PKG-04](../../.github/tests/test-oss-layout.py) | 发布 | 仅在已授权的发布中比对同一提交的 CI 产物、公开下载和多架构镜像。 | 核对 GitHub 的 17 项、OSS 版本目录额外的 `release.json` 和适用的稳定指针，预发布不改稳定指针。 |

后续部署与发布分别参照[安装说明](../install.zh-CN.md)和[发布流程](../../.github/RELEASING.zh-CN.md)。测试、打包、部署和公开发布分别记录。
