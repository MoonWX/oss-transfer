# Regression checklist for critical issues

[简体中文](regression-checklist.zh-CN.md)

Select groups affected by the change. Each case ID links to a related test or acceptance script in the repository. The environment column describes what the complete scenario requires. A passing test establishes only the behavior it actually checks. See [acceptance tests](../../.github/acceptance/README.md) for the platform matrix.

## Where to start

| Change | Groups | Start with |
| --- | --- | --- |
| Scheduling, concurrency and limits | [PAR](#par-parallel-tasks-and-fair-scheduling) · [SCN](#scn-scanning-pagination-and-checkpoints) · [IO](#io-file-publication-multipart-transfers-and-limits) | PAR-01, PAR-02, PAR-03, SCN-01, IO-02 |
| Node outages and shared paths | [OWN](#own-task-ownership-shutdown-and-recovery) · [SRC](#src-connections-filters-and-path-safeguards) | OWN-01, OWN-02, SRC-10, SRC-11 |
| Full disks, recovery and comparison | [REC](#rec-exceptions-unfinished-items-and-recovery-destinations) · [CMP](#cmp-comparison-scope-and-trustworthy-conclusions) | REC-02, REC-06, CMP-03, CMP-04 |
| Events, message loss and failover | [EVT](#evt-continuous-synchronization-and-callbacks) · [MQ](#mq-queue-durability-and-acknowledgements) · [HA](#ha-cross-host-fault-drills) | EVT-04, MQ-03, MQ-04, HA-01 |
| Installation, upgrades and state | [INS](#ins-installation-upgrades-and-uninstall) · [DB](#db-state-access-control-and-backups) | INS-03, INS-06, INS-08, INS-09, DB-01 |
| Progress, console and distribution | [OBS](#obs-progress-diagnostics-and-operator-workflows) · [PKG](#pkg-builds-test-clusters-and-distribution-checks) | OBS-01, OBS-03, OBS-05, PKG-01 |

## Acceptance criteria

1. Record the commit, running Master and Agent versions, platform, topology, node limits, fixture and fault location. Reproduce the original failure in isolation, then use the same inputs to verify the fix.
2. Use only authorized disposable directories, empty prefixes, topics and consumer groups. Verify both endpoints first. Keep unrelated data as read-only controls. Restrict cleanup to the run inventory. Redact credentials, invitations, callback secrets and customer information.
3. Prepare an independent manifest of source keys, actual destinations, mapped paths, byte counts and SHA-256 digests. Read the destination with a separate client and check missing, unexpected and changed entries. Account separately for skips, deletions, failures and unresolved items. Completion, equal counts and zero lag alone cannot establish content equality.
4. Use controlled clocks, channels or observable state transitions in component tests. Process checks require real binaries and isolated storage. Cross-host drills require separate failure domains. Record browser, language and window size for UI checks. Restrict release checks to authorized releases. Record elapsed time, throughput and percentiles for comparison without wall-clock pass thresholds.
5. Mark each case passed, failed, blocked, not run or not applicable, with a log, diff, screenshot or reason. Skips do not count as passes. For missing data, out-of-scope writes, stale writers, false success or failed rollback, halt the affected check, preserve evidence and retest each finding.

## Two scenarios easy to miss

### Four destinations joining in sequence

Run PAR-01 with both simultaneous and staggered starts. Prepare four separate destinations with 1,024 files of 32 KiB each. Set eight subtask slots, one concurrent object per subtask and two concurrent scans. Wait for the first task to fill the slots before adding the other three. Keep several batches pending on the first task. Record its completion count at the first write to each other destination, then verify all 4,096 files. Repeat with more backlog if the first task finishes too soon.

Repeat under slot pressure and a live limit reduction per PAR-02 and PAR-03. Look for progress on every task, allowing large files and finalization to finish. Four directories on one device exercise scheduling. Measure four-disk throughput separately. Check the running Agent build after each upgrade.

### Fault windows in continuous synchronization

Exercise each applicable route against each HA fault. Record every combination separately, isolating ingress failures before testing shared failure domains. See [operations](../operations.md#continuous-sync) and [standalone receivers](../../eventqueue/receiver/README.md) for guarantees and limitations.

| Route | Evidence during the outage |
| --- | --- |
| Internal queue with callbacks to the Master | Check durable intake before acknowledgement. Account for upstream retries and scan repairs while the Master is offline. |
| Master callback to an external queue | Reconcile pending records, broker receipts and consumption. Check upstream delivery during Master downtime. |
| Direct consumption of an external queue | Trace upstream publication receipts, retention, partition positions and consumer group recovery. |
| Standalone receivers to an external queue | Check ingress failover, replica grants and local journals against broker receipts. |

Before, during and after each fault, create new keys, same-size changes and large objects. Record source write, ingress response, broker receipt, consumption, destination visibility and digest match. Capture automatic recovery before manual reconciliation. Attribute each object to normal delivery, upstream retry, automatic repair, manual repair or a remaining gap. Mark uncertain attribution explicitly. Manual repair cannot prove event delivery. Record Kafka and other drivers separately. A single host cannot establish cross-host resilience.

## Targeted local checks

Run from a source checkout with Go, Python, frontend dependencies and Chrome installed. Set `OSS_TRANSFER_TEST_REDIS_SERVER` to a local Redis 8.2 or later executable to launch an isolated instance. Without it, the Redis check skips. The browser tests use mocked APIs.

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

## Create a run sheet

From the repository root, save the tab-separated output below as the run record. Use separate rows for distinct platform, route and fault combinations. Keep existing IDs. For each new fix, append the reproducer, acceptance criteria and related test in both languages.

```sh
awk -F ' *\\| *' 'BEGIN {OFS="\t"; print "Case","Environment","Scenario","Expected","Result","Evidence"}
/^\| \[[A-Z]+-[0-9]+\]/ {
  id=$2; sub(/^\[/,"",id); sub(/\].*/,"",id)
  print id,$3,$4,$5,"Not run",""
}' docs/development/regression-checklist.md
```

## PAR Parallel tasks and fair scheduling

| Case | Environment | Scenario | Expected |
| --- | --- | --- | --- |
| [PAR-01](../../internal/agentservice/parallel_tasks_test.go "TestLateTasksShareFullNodeAtObjectBoundaries") | Process | Fill all eight subtask slots with one task, then add three tasks in sequence. | All four destinations start receiving files while the first task still has ample work. Verify every file at the end. |
| [PAR-02](../../internal/agentservice/parallel_tasks_test.go "TestOneSlotRotatesBeforeBatchesEnd") | Component | Run four long tasks with one, two and three slots, then repeat with twelve tasks. | Waiting tasks get a turn before the preceding batch ends. Started files finish and a lone task keeps its slot. |
| [PAR-03](../../internal/agentservice/parallel_tasks_test.go "TestLateTaskAfterLiveLimitReduction") | Component | Reduce the limit from eight to one under load, add a task and raise the limit. | In-flight work drains, new starts obey the limit, waiting tasks make progress and all permits return. |
| [PAR-04](../../internal/execution/fairness_test.go "TestObjectPermitsAreSharedAcrossParents") | Component | Give one parent many children and another only one, then constrain object concurrency. | Both parents get permits. Cancelling a waiter consumes none. |
| [PAR-05](../../internal/master/task_parallel_test.go "TestParallelNodesProgressWhileFirstNodeWaits") | Component | Block the first node and submit more tasks than fit in a scheduling round, with over 256 subtasks. | Healthy nodes still dispatch and collect results. Pending deliveries count against capacity. |
| [PAR-06](../../internal/agentservice/schedule_backoff_test.go "TestATaskWhoseChildrenAllFailProbesOneChildAtATime") | Component | Repeatedly fail one task without progress, restore access and retry manually. | Failures back off with limited probes, healthy work advances and a retry clears the hold. |
| [PAR-07](../../internal/execution/fairness_test.go "TestYieldDrainsConfirmationsAndHonorsStop") | Component | Block finalization during a yield, then separately stop, cancel or fail a write. | Settle outstanding confirmations, honor stop, count each result once and finish repairs on write-only targets. |
| [PAR-08](../../internal/execution/adaptive_test.go "TestAdaptiveHonorsDiskAndCeiling") | Process | Exercise disk pressure, a finalization backlog, falling throughput and missing samples. | Switch between manual and adaptive modes. Limit concurrency under pressure and recover with demand within the ceiling. Preserve manual settings and in-flight objects. |

## SCN Scanning, pagination and checkpoints

| Case | Environment | Scenario | Expected |
| --- | --- | --- | --- |
| [SCN-01](../../internal/discovery/scan_turns_test.go "TestScanTurnsRotateAtRealLocalPageBoundaries") | Component | Interleave multiple paged directories with scan limits of one and two. | Rotate at actual page boundaries. Respect a reduced limit, stop and lease loss. |
| [SCN-02](../../internal/discovery/scan_turns_test.go "TestScanTurnsBoundLiveCursors") | Process | Start more scans than the cursor pool can hold and slow one listing. | Excess scans can retry, open cursors stay bounded and all close on completion. |
| [SCN-03](../../internal/transferstore/local_scan_stream_test.go "TestLocalScanStreamingResumesExactlyOnce") | Process | Use a directory with over 4,096 entries, nested and empty directories and a slow metadata lookup. | Restart between pages. Compare directory marks, counts and bytes with an independent inventory for omissions or duplicates. |
| [SCN-04](../../internal/discovery/checkpoint_test.go "TestCheckpointSurvivesActualProcessKill") | Component | Kill the process after a batch commits and before its cursor commits, then repeat an acknowledgement. | The checkpoint stays within durable assignments. Replay neither inflates totals nor loses objects. |
| [SCN-05](../../internal/discovery/recovery_checkpoint_test.go "TestTakeoverCheckpointS3ContinuesAfterEntireFilteredPage") | Component | Filter out an entire page, disconnect the scanner and transfer ownership. | Continue from the acknowledged page, discard private read-ahead and finish both a final page and an empty source. |
| [SCN-06](../../internal/transferstore/local_scan_import_test.go "TestSharedScanCheckpointRejectsUnrelatedOrReplacedDirectories") | Component | Change a shared mount path, substitute a different directory with the same name and introduce an older node. | Resume only with a verified source and a compatible checkpoint protocol. |
| [SCN-07](../../internal/discovery/inventory_test.go "TestInventoryFinalCheckpointAcrossPageBoundaries") | Process | Import empty, exact-page and multipage inventories and restart before the last page. | The terminal checkpoint remains valid and the reopened database accounts for each entry once. |

## IO File publication, multipart transfers and limits

| Case | Environment | Scenario | Expected |
| --- | --- | --- | --- |
| [IO-01](../../.github/acceptance/host-s3.py) | Process | Upload, download and copy between buckets using empty, small and multipart-sized files. | Check every mapped path, length, digest and directory marker. No unexpected destination data appears. |
| [IO-02](../../internal/execution/finalization_test.go "TestFinalizationHandsOffWithoutEarlySuccess") | Component | Block or fail writes, file sync, rename, directory sync and remote completion separately. | Transfer and finalization limits operate independently. No success precedes confirmation and uncertain results remain reviewable. |
| [IO-03](../../internal/agentservice/local_temporary_test.go "TestLocalTempRecoveryAfterKillPreservesOtherAgentAndUserFiles") | Process | Kill the Agent before temporary file registration, during a ranged write and after publication. | Replace a same-name file before restart. Reclaim only proven remnants and protect the existing destination, user files and other nodes. |
| [IO-04](../../internal/execution/execution_test.go "TestShortAndOversizedSourceFailWithoutPublishing") | Component | Return short, oversized, misaligned or changed data during range downloads and multipart uploads. | Reject mixed versions, publish no partial files and return request and memory permits. |
| [IO-05](../../internal/agentservice/s3_recovery_real_test.go "TestRealS3CrashRecovery") | Process | Kill an uploader after multipart initiation, interrupt storage access, restore it and change connection settings. | Check the saved ownership record. Retry abandoned upload cleanup without aborting unrelated uploads. |
| [IO-06](../../internal/execution/source_outcome_test.go "TestSourceDeletedIsSkippedAndChangedSourceIsReadAgainOnRetry") | Component | Delete or replace a listed object, then remove a pinned version while keeping its key. | Distinguish deletion, modification, a missing inventory key and a missing local file. Recalculate bytes when retrying a newer version. |
| [IO-07](../../internal/transferstore/s3_outage_test.go "TestS3RetriesAreLoggedAndRateLimited") | Component | Inject throttling, server errors, disconnects, access denial and stop. | Retry transient failures within budget. Stop interrupts backoff, permanent failures identify the failing side and committed requests settle before exit. |
| [IO-08](../../internal/transferstore/local_ranged_order_test.go "TestLocalRangedWriteStaysWithinTheMemoryBudget") | Process | Stall the first range and the disk writer while lowering memory and open-file budgets on large transfers. | Bound out-of-order buffering, stop readers on cancellation and reclaim memory, handles and temporary space. |
| [IO-09](../../internal/ratelimit/limiter_test.go "TestParallelReadersShareParentAndNodeBandwidth") | Component | Share node and parent bandwidth, request and local operation limits across range downloads, retries and URL reads. | Account for actual work, keep unrelated tasks moving and avoid refreshing all credits on a live edit. |
| [IO-10](../../internal/nodecontrol/throttle_test.go "TestInterleavedThrottlingLowersItsOwnLimitOncePerWindowAndRecovers") | Component | Throttle a single storage operation and gradually restore it. | Reduce only the affected limit, probe recovery using measured rates and discard stale credits after manual edits. |
| [IO-11](../../internal/master/task_ranged_capability_test.go "TestRangedDownloadChoiceAcrossAgentVersions") | Process | Disable and enable ranged downloads with legacy nodes and redeliveries, then export and import the task. | Send supported options only to capable nodes. Preserve the explicit off setting and verify content for the actual transfer method. |
| [IO-12](../../internal/nodecontrol/open_files_test.go "TestASavedConcurrencyAboveTheLimitRunsWhatFits") | Component | Load a high saved limit under a low file descriptor budget and issue concurrent requests and cancellations across clients. | Respect available resources, charge actual attempts to the shared budget and avoid leaking credit on cancellation. |

## OWN Task ownership, shutdown and recovery

| Case | Environment | Scenario | Expected |
| --- | --- | --- | --- |
| [OWN-01](../../internal/master/task_dispatch_test.go "TestDispatchPageReconcilesLostFinalAcknowledgement") | Component | Drop the final dispatch or handoff response, restart the Agent and replay commands. | Persist assignments before delivery, allow at most one writer per subtask and defer redelivery while the queue is full. |
| [OWN-02](../../internal/master/task_failover_transfer_test.go "TestFailoverScannerAndInFlightTransferFinishWithIdenticalBytes") | Cross-host | Disconnect the scanner and writer, with and without an eligible replacement, then deliver a late renewal. | Only a node with matching paths, permissions and a valid lease takes over. A stale owner cannot resume writes. |
| [OWN-03](../../internal/master/task_stop_admission_test.go "TestStopHTTPAcceptsWithoutWaitingAndSurvivesRestart") | Process | Stop twice during scanning, transfer and finalization. | Restart the Master after acknowledgement and resume. Stop survives restart and the old attempt drains before resumption. Completed objects remain and unfinished objects may restart. |
| [OWN-04](../../internal/agentservice/lease_rejoin_test.go "TestRejoinFencesOldQueueAndScannerAcrossRestart") | Cross-host | Disconnect, remove and re-enroll a node. | Replay old assignments, cleanup requests and credentials. Old grants cannot affect a replacement. Healthy nodes progress and a valid return receives current assignments only. |
| [OWN-05](../../internal/master/node_change_bandwidth_test.go "TestNodeChangeDryRunAndCommitAgreeOnBandwidthShares") | Cross-host | Add and remove nodes under load, including a slow peer and a legacy peer. | Compare preview with execution. Reduce existing allocations before granting new ones, match the preview and reject unsupported capabilities explicitly. |
| [OWN-06](../../internal/agentservice/cleanup_test.go "TestPermanentDeleteCommandPurgesScanAndExecutionButNotTransferredFiles") | Process | Delete, restore and permanently delete a task with an offline node and a Master restart. | Keep recoverable records in the bin, require cleanup acknowledgements for purge and preserve transferred files and neighboring tasks. |
| [OWN-07](../../internal/master/task_api_test.go "TestTaskHTTPRealAgentPrecheckCreationIdempotencyAndBandwidth") | Process | Repeat create, retry and resume requests during a run, losing replies and disconnecting one node. | Avoid duplicate jobs and execution. Distinguish acceptance, pending delivery and final completion. |
| [OWN-08](../../internal/master/task_membership_fix_test.go "TestLocalDrainCancelAcceptsExistingBinding") | Process | Cancel a removal on a local task, retry after a lost reply and race the change with stop. | Reuse request identity and revision. Keep directories intact and fence stale plans from dispatch. |

## SRC Connections, filters and path safeguards

| Case | Environment | Scenario | Expected |
| --- | --- | --- | --- |
| [SRC-01](../../internal/master/storage_endpoint_test.go) | UI | Save a bare host, port 80, explicit HTTP, HTTPS and malformed addresses in the console and CLI. | Storage connections default to HTTPS, infer HTTP on port 80, respect explicit schemes and explain invalid input with a reason. |
| [SRC-02](../../internal/master/storage_check_test.go "TestStorageCheckWarnsForBucketScopedKeys") | Process | Enter a bucket manually with bucket-only credentials that deny ListBuckets. | Try another region and both addressing styles. Preserve the typed bucket, distinguish denial from an empty list and region errors, and identify the node and endpoint tested. |
| [SRC-03](../../internal/master/storage_check_test.go "TestStoragePermissionCheckReportsEachOperation") | Process | Grant list, read, write and delete independently. | Probe an empty object and a directory in an isolated prefix. Report each operation separately, distinguish write success from cleanup failure and leave prior files untouched. |
| [SRC-04](../../internal/master/storage_sync_result_test.go) | Cross-host | Edit, delete and rapidly update a connection with an offline node. | Drop a reply after a successful save. Inspect the stored revision on the node, distinguish pending from failed, converge on the current configuration and show deletion impact. |
| [SRC-05](../../internal/objectfilter/unicode_test.go "TestRegexUnicodeObjectPaths") | Component | Combine prefix, glob and RE2 rules on Chinese names, spaces, plus signs, nested paths and regex metacharacters. | Union includes, apply exclusions first, distinguish `*` from recursive `**` and reject invalid rules. |
| [SRC-06](../../internal/master/creation_preflight_parity_test.go) | Process | Use one scope across preflight, listing, task duplication, incremental events and comparison, including boundary keys and zoned time filters. | Each path selects the same source set under the saved rules. |
| [SRC-07](../../internal/master/download_mapping_test.go) | Process | Preserve names, add or replace prefixes and set an exact name on local and bucket destinations. | Verify mapped paths and reject traversal, symlink escapes and overlapping scopes that would feed output back into the source. |
| [SRC-08](../../internal/transferstore/url_test.go "TestURLManifestBoundsAndPublicDestination") | Process | Use a controlled public URL manifest with duplicate destinations, forbidden addresses, redirects to private hosts, changes after HEAD and broken streams. | Reject invalid input, pin the source version and retry isolated failures independently. |
| [SRC-09](../../internal/execution/conflict_test.go) | Process | Run all four conflict policies against absent, differently sized and same-size modified targets, multipart ETags and newer sources. | Verify skip, size, changed and overwrite decisions. Make the same-size risk visible. |
| [SRC-10](../../internal/master/shared_preflight_test.go "TestSharedPreflightUsesRealCrossAgentReadWriteAndAlwaysCleansUp") | Cross-host | Point two nodes at shared, unrelated same-name, read-only and empty directories. | Cross-check and remove probes. Distinguish read-only sampling from unchecked nodes and require a recorded acknowledgement for bypass. |
| [SRC-11](../../internal/agentservice/mounts_linux_test.go "TestMissingSharedMountBlocksPrepareProbeTransferAndComparison") | Cross-host | Simulate a missing JPFS mount, an exposed underlying directory after restart and takeover on the wrong device in isolation. | Block preflight, I/O and comparison on the guarded path and descendants. Ordinary paths still work. |
| [SRC-12](../../internal/agentservice/http_protocol_test.go "TestAgentJDOSSProtocolSelectionPreservesAdmissionAndSharedPools") | Process | Reuse S3 clients for JD Cloud, other compatible endpoints and custom clients. | Fail the first bucket check. Verify addressing and protocol selection, isolate pool settings and retain the remaining bucket list. |

## REC Exceptions, unfinished items and recovery destinations

| Case | Environment | Scenario | Expected |
| --- | --- | --- | --- |
| [REC-01](../../internal/master/task_retry_failed_test.go "TestRunningTaskRetriesOnlyFailedObjectsInPlace") | Process | Exhaust a disposable quota volume and deny writes to another directory. | Unaffected tasks finish. Classify actual errors and retry only failed items after restoring space and permissions. |
| [REC-02](../../internal/master/failure_summary_sample_test.go "TestFailureSummaryNamesItsSample") | Process | Build two ended tasks with known unfinished sets, one with 13,418 failures. | Match exported counts, bytes and every key to an independent manifest. The 1,000-row summary sample must not cap the export. |
| [REC-03](../../internal/master/recovery_test.go "TestRecoveryUnknownIsReviewOnly") | Cross-host | Export with an offline node, missing results, a partial scan and a write-only destination. | Separate confirmed failures from unknowns, state gaps and exclude unverified items from automatic recovery. |
| [REC-04](../../internal/master/recovery_test.go "TestRecoveryPartitionsLargeTaskAndSharedVolume") | Process | Allocate by capacity across directories, a shared volume and buckets. | Include collisions, nested roots and an oversized file. Cover eligible items exactly once, reject conflicts up front and count shared space once. |
| [REC-05](../../internal/master/recovery_test.go "TestRecoveryExportPreviewAuthAndStalePlan") | Process | Change source results or a destination after preview, submit the stale plan and repeat a valid request. | Reject the stale plan and create the valid batch once, with no partial batch left behind. |
| [REC-06](../../internal/task/recovery_summary_test.go "TestRecoverySummaryFromReceipts") | Process | Complete, skip by name, fail or lose receipts for recovery copies, then restart. | Only fully confirmed recovery earns a recovered status. Skips and unknowns require review. Preserve original destinations and failures. |
| [REC-07](../../internal/master/exceptions_test.go "TestResolvedExceptionCleanupIsFilteredAndCountsBeyondPage") | UI | Retry across pages and clear resolved exceptions while stopping the task. | Preserve original errors and retry outcomes per object, identify remaining items and unavailable nodes and leave out-of-scope rows intact. |

## CMP Comparison scope and trustworthy conclusions

| Case | Environment | Scenario | Expected |
| --- | --- | --- | --- |
| [CMP-01](../../internal/master/comparison_batch_test.go "TestComparisonBatchSharedSourceAndURL") | Process | Start comparisons from task details for buckets, local and shared paths and URL sources. | Carry over prefixes, mapping and filters. Verify the exact source set and destination names and reject unsupported endpoint and mode combinations. |
| [CMP-02](../../internal/comparison/engine_content_test.go "TestEngineContentReportsSizeAndHashReasons") | Process | Include same-size changes, empty files, missing sources, missing destinations and extra targets. | Size mode proves length only, SHA-256 catches same-size changes and one-way mode only ignores destination extras. |
| [CMP-03](../../internal/master/task_comparison_summary_test.go "TestTaskComparisonSummaryRequiresAllDestinations") | Cross-host | Recover subsets to multiple destinations and use two nodes on a shared directory. | Compare each allocation at its actual destination and check shared objects once. A missing required partition or manifest prevents a match. |
| [CMP-04](../../internal/master/task_comparison_summary_test.go "TestTaskComparisonSummaryFollowsBatchAndInvalidates") | Component | Supply empty, narrowed, partial, contradictory and obsolete results, then change the task generation. | Only valid evidence for every current object and destination qualifies as checked. Distinguish differences from a match. |
| [CMP-05](../../internal/master/comparison_batch_test.go "TestComparisonBatchAtomicScopeQueueAndRestart") | Process | Batch multiple comparisons, disconnect one node, cancel an item and restart the Master while queued. | Healthy tasks progress independently. Wait for a valid heartbeat on recovery, preserving batch identity without double execution. |
| [CMP-06](../../internal/comparison/results_resume_test.go "TestResumeAfterRestartMatchesAnUninterruptedRun") | Process | Interrupt a content read, resume, then change the connection revision or remove the result file. | A valid resume matches an uninterrupted run. Changed settings or missing evidence prevent automatic resume with a visible reason. |
| [CMP-07](../../cli/comparison_commands_test.go "TestComparisonExportZIPReportsIncompleteExports") | UI | Exceed the difference retention limit, filter sparse results, export ZIP and repeat with zero checks. | Base conclusions on totals, disclose truncation, scope and gaps in both outputs and never infer a match from zero checks. |

## EVT Continuous synchronization and callbacks

| Case | Environment | Scenario | Expected |
| --- | --- | --- | --- |
| [EVT-01](../../internal/task/callback_rotate_test.go "TestCallbackRotationSurvivesRestartAndFiltersCarriedEvents") | Process | Generate a callback on demand, send events before creation, rotate the address and submit. | Also remove or expire a draft. Rotation preserves staged events and invalidates old credentials. Show removal scope and claim once across repeated submissions. |
| [EVT-02](../../internal/master/task_callback_draft_test.go "TestCallbackAllProviderEndpoints") | Component | Replay fixtures for every supported provider with Chinese text, literal plus signs, spaces, encoded slashes, wrong buckets and invalid signatures. | Decode once according to the provider and reject unauthorized or out-of-scope messages. |
| [EVT-03](../../internal/master/task_callback_test.go "TestCallbackWakeDuringStepIsNotLost") | Process | Create and overwrite objects during the initial scan, at completion and while idle, then delete a source object. | Retain keys across the handoff, converge on current content under the selected policy and preserve destination data after source deletion. |
| [EVT-04](../../internal/master/task_callback_test.go "TestCallbackLiveAgentDifferentKeysOverlapSameKeyOrdered") | Process | Rewrite one key with small and multipart objects. | Deliver duplicated and reordered events alongside other keys. Serialize writes for one object, overlap unrelated keys and verify the latest source digest. |
| [EVT-05](../../internal/task/sync_copy_test.go "TestSyncCopyTagsSurviveRestartAndProtectExternalWrites") | Process | Interrupt after a write and before recording its receipt, then modify the destination independently. | Recheck both endpoints on recovery. Stale receipts cannot authorize overwriting external changes or imply success for an uncertain write. |
| [EVT-06](../../internal/task/sync_missing_test.go "TestSyncMissingSourceRetriesAcrossRestart") | Component | Deliver a notification before the source becomes readable. | Repeat with persistent absence and write failures across restart. Bound retries, preserve unresolved failures, process fresh events and limit manual retries to open failures. |
| [EVT-07](../../internal/task/sync_reconcile_test.go "TestSyncManualReconcileKeepsScheduleAcrossRestart") | Process | Pause and resume across manual, periodic and outage recovery scans and a Master restart. | Preserve the original schedule and pending work, coalesce overlapping or imminent scans and keep new events moving. |

## MQ Queue durability and acknowledgements

| Case | Environment | Scenario | Expected |
| --- | --- | --- | --- |
| [MQ-01](../../internal/master/task_callback_batch_test.go "TestCallbackBatchWaitsForDurableDecision") | Component | Block or roll back an internal queue transaction, send another batch during commit and restart after commit. | Wait for a durable decision before acknowledgement. The previous batch cannot acknowledge the next. |
| [MQ-02](../../internal/eventoutbox/journal_test.go "TestJournalPumpRetriesWithoutOvertakingOrFalseReceipts") | Process | Interrupt external callback publication at the Master and receiver, exhaust journal space and lose broker receipts. | Keep validated events in durable pending records, withhold success on failed persistence and remove records only after confirmed publication. |
| [MQ-03](../../eventqueue/availability_test.go "TestManagedProducerRefusedWhileBrokerIsReachable") | Process | Let the broker pass a probe but reject writes. | Restore it without sending more objects. A probe cannot clear the fault. Pending records retry without traffic and recovery requires a genuine receipt. |
| [MQ-04](../../eventqueue/kafka_commit_test.go "TestKafkaCommitsOnlyConfirmedPrefixOnFailure") | Process | Reject a middle Kafka record before durable receipt, rebalance, close and restart. | Commit only the contiguous confirmed prefix. Unconfirmed records remain available and shutdown drains the consumer group. |
| [MQ-05](../../eventqueue/kafka_gap_integration_test.go "TestKafkaGapRetention") | Process | Expire entries on a disposable Kafka topic and trim unread or pending Redis Streams entries. | Identify affected partitions or subscriptions. Persist recovery requests before advancing and keep subsequent messages moving. |
| [MQ-06](../../eventqueue/lease_test.go "TestReturnedRabbitPublicationIsNotConfirmed") | Component | Return a RabbitMQ publication, reject part of a RocketMQ batch and time out other acknowledgements. | Never settle a negative or missing receipt. Lease loss cancels delivery and settlement uses the latest receipt. |
| [MQ-07](../../eventqueue/events_test.go "TestPoisonMessageRequiresSeparateConfirmation") | Component | Insert malformed messages among valid ones and take quarantine offline, then restore it. | Do not settle the source before quarantine confirmation. Avoid quarantine loops and retain later valid messages. |
| [MQ-08](../../internal/task/external_queue_recycle_test.go "TestQueueRecycleProtectsAcknowledgedCallbackThroughRestart") | Process | Recycle a task with a fixed group, restart, attempt to reuse it, then restore or purge. | Isolate subscriptions and drafts, retain recoverable positions and avoid affecting other tasks during cleanup. |
| [MQ-09](../../eventqueue/console_test.go "TestReceiverOfflineLeaseIntegrityAndRotation") | Cross-host | Interrupt the control plane, rotate credentials, revoke a grant and restart a stale replica offline. | Check lease expiry, persisted revocation and reconciliation. Reject expired and out-of-scope requests and record the offline revocation window. |
| [MQ-10](../../eventqueue/console_test.go "TestReceiverLagIsUnknownForPartialOrTruncatedInput") | UI | Drop some partition metrics, disconnect one replica and fail over to another. | Show each replica, distinguish unknown lag from zero, preserve the previous peak and keep health checks free of application writes. |

## HA Cross-host fault drills

| Case | Environment | Scenario | Expected |
| --- | --- | --- | --- |
| [HA-01](../../internal/task/ingress_recovery_test.go "TestCallbackSessionDistinguishesCleanRestartAndLostIngress") | Cross-host | Stop the Master before and after delivery while the upstream keeps writing. | Consume accepted messages after recovery. Trace upstream retries or scan repairs for the direct callback outage. |
| [HA-02](../../internal/master/task_sync_disconnect_test.go "TestSyncBalancedHealthyPeerProgressDuringDisconnectedRenewal") | Cross-host | Stop the Agent during a small write and large-object confirmation, testing both takeover and recovery in place. | Maintain one writer, continue accepted work and prevent stale results after reconnection. |
| [HA-03](../../internal/master/receiver_api_test.go "TestReceiverRecoveryRequiresOneFreshReplicaWithThisGrant") | Cross-host | Fail one receiver and then all receivers on separate hosts. | Route around the failed replica, drain each local journal on return and audit the window with no ingress. |
| [HA-04](../../internal/task/ingress_recovery_test.go "TestIngressRepairAfterBrokerCrashAndDuringScan") | Cross-host | On a dedicated broker cluster, stop one broker, lose the required write quorum and then stop all brokers. | Distinguish failover from unavailability. Check pending writes, offsets, quarantine and gap repair on recovery. |
| [HA-05](../../internal/task/ingress_recovery_test.go "TestReceiverIngressCoalescesWithBrokerAndSurvivesRestart") | Cross-host | Partition receiver to broker, Master to broker and Master to Agent separately, then drop replies alone. | Reverse the recovery order. Replay safely and coalesce recovery only for affected tasks. |
| [HA-06](../../internal/mountguard/mounts_linux_test.go "TestLinuxMountGuardRejectsUnderlayAfterRestart") | Cross-host | Take a dedicated host offline and bring disks, mounts and services back. | Exercise co-located and cross-host replicas. Check identity, grants, backlog, repair and final files. A process restart alone cannot satisfy this check. |

## INS Installation, upgrades and uninstall

| Case | Environment | Scenario | Expected |
| --- | --- | --- | --- |
| [INS-01](../../.github/tests/test-combined-installer.py) | Process | Install the Master, Agent and both on one host with the unified installer. | Cover prompted and unattended installs, custom paths and spaces. Check roles, bound address and port, first login, node readiness and CLI path. |
| [INS-02](../../.github/tests/test-source-selection.py) | Process | Make the preferred mirror unavailable, stale, corrupted or wrong for the platform. | Check source and digest for the selected version and architecture. Avoid mixing scripts, manifests and binaries or replacing a working service with an invalid package. |
| [INS-03](../../.github/tests/test-combined-installer.py) | Process | Disconnect with only `install.sh`. | Try valid, corrupted and absent caches and a manual path. Revalidate before reuse, show the version and list missing files, URLs, placement and manual selection. Explicit offline mode makes no download probes. |
| [INS-04](../../.github/tests/test-installer-startup.py) | Process | Install offline as a regular user on Linux without systemd. | Remove the archive, then start, query, stop, restart and upgrade. Verify process identity, spare reused PIDs, preserve data and explain startup after reboot. |
| [INS-05](../../.github/tests/test-queue-install.py) | Process | Install the Master on a supported platform, remove and repair the queue component offline, then test an unsupported platform. | Verify version and architecture, start the driver, retain the internal queue and preserve standalone deployment. |
| [INS-06](../../.github/tests/test-installer-startup.py) | Process | Upgrade a legacy Agent missing `cli-local-auth.json`, a disconnected Agent and a healthy one in place. | Explain unavailable optional maintenance protection, stop on mandatory backup failure and preserve identity and tasks. |
| [INS-07](../../.github/tests/test-installer-startup.py) | Process | Reach the same Master over loopback and a network address. | Repeat after node removal, timeout and refusal. Verify registration before changing addresses, rejoin with a fresh invitation after removal and never infer a new cluster from a network error. |
| [INS-08](../../internal/agentinstall/install_test.go "TestNewMasterIsolatedStateAndRollback") | Process | Reuse the old address on a fresh Master with a large Agent database. | Cancel, pass `--yes`, then explicitly authorize switching. Check identity first. Generic consent cannot switch clusters. Retain old state and keys in place, use the default paths for the new identity and preserve the local Master. |
| [INS-09](../../.github/tests/test-installer-startup.py) | Process | Upgrade a systemd installation with a trusted JPFS guard. | Repeat with symlinks, unsafe permissions, extra directives and changes before startup. Preserve verified guards, reject untrusted overrides and recheck effective settings before start. |
| [INS-10](../../.github/acceptance/install.py) | Process | Simulate insufficient backup space, startup failure, readiness failure and a failed switch. | Never mark failure as success. Restore matching binaries, service, CLI, database and keys. Keep usable backups and verify a retry. |
| [INS-11](../../.github/tests/test-installer-startup.py) | Process | Reinstall a healthy same-version service, a damaged install, retained state and a newer prerelease. | Check platform-specific skip or repair behavior. Reject silent downgrade and protect the other role's CLI. |
| [INS-12](../../.github/tests/test-compose-join.py) | Process | Join, bind a custom listener, recreate and upgrade with Compose and the manual runner. | Test offline images too. Verify pinned versions, volumes, identity, effective ports, image digests and repeated execution. |
| [INS-13](../../.github/tests/test-uninstall.py) | Process | Preview removal, reinstall with retained state and perform a full uninstall on a disposable host. | Include dual roles, Windows and containers. Remove only selected managed resources and preserve other roles, business files, buckets and external queues. |
| [INS-14](../../internal/agent/readiness_test.go "TestReadinessRequiresSuccessfulAuthenticatedPoll") | Process | Enroll with older Bash and systemd, IPv6, a reverse proxy, a loopback-only listener and an occupied port. | Check generated commands, advertised addresses and exposure. Verify readiness for this invocation and an authenticated node. |
| [INS-15](../../internal/master/software_update_test.go "TestSoftwareUpdateQueueSurvivesMasterRestartAndSerializesAgents") | Process | Update nodes serially through disconnects, rejection, Master restart and subsequent manual upgrades. | Persist the queue, advance only after verifying the preceding node and clear superseded failures. |

## DB State, access control and backups

| Case | Environment | Scenario | Expected |
| --- | --- | --- | --- |
| [DB-01](../../internal/state/credentials_test.go "TestEncryptedBackupRestoreAndCompactKeepMatchingKeys") | Process | Back up a database and matching key with history, recycled tasks, credentials and queue settings. | Restore in a separate directory, then swap keys. Reconcile all records after a valid restore and reject mismatched keys before mutation. |
| [DB-02](../../internal/state/compact_offline_test.go "TestCompactOfflineShrinksAndPreservesRecordsNestedBucketsAndSequences") | Process | Test offline compaction and restore against a live writer, corruption, low space and an existing output. | Preserve the source on failure. Retain nested records, sequences, format protections and encrypted credentials on success. |
| [DB-03](../../internal/legacyimport/tasks_test.go "TestRealV4TaskSnapshotConversion") | Process | Convert legacy state and interrupt both preparation and publication. | Recheck accounts, connections, history, exceptions, recycle records and scan boundaries. Unfinished work stays stopped and original data remains recoverable. |
| [DB-04](../../internal/state/freelist_test.go "TestDeferredFreelistAvoidsRepeatedIndexWrites") | Process | Repeat small-file transfers, idle polling, exception cleanup and abrupt restart under identical loads. | Separate destination, database, log and temporary writes. Compare peak space and write amplification and verify state after reopening. |
| [DB-05](../../internal/master/initial_password_test.go "TestPasswordRecoveryPreservesDataAndRevokesSessions") | Process | Test first login, weak password rejection, password reset, expired invitations, old sessions and local CLI identity changes. | Check revocation, private file permissions and preservation of other accounts and tasks. |
| [DB-06](../../internal/master/queue_api_test.go "TestQueueConnectionsRequireAdminAndNeverReturnSecrets") | Process | Exercise backup, storage and queue administration with different roles. | Inspect logs, exports and errors. Reject unauthorized access and redact passwords, storage secrets, callback credentials, sessions and node tokens. |

## OBS Progress, diagnostics and operator workflows

| Case | Environment | Scenario | Expected |
| --- | --- | --- | --- |
| [OBS-01](../../internal/transferstore/s3_body_meter_test.go "TestRequestMeterWithdrawsFailedAttempt") | Process | Block reads, writes and confirmation independently. | Retry a failed request while polling details. Distinguish source reads from destination speed, retract failed in-flight progress and count completion once. |
| [OBS-02](../../internal/master/live_progress_test.go "TestSilentNodeLeavesOtherNodesProgressAndIsNamed") | UI | Stop reports from one node while another keeps writing, then edit concurrency and limits. | Retain healthy progress, identify missing nodes and never display an unknown rate or ETA as a measured zero. |
| [OBS-03](../../internal/master/completed_chart_test.go "TestCompletedChartsSurviveEvictionAndRestart") | UI | View 10-minute and 24-hour charts for running and completed tasks. | Switch averages, restart the Master and start a new run. Retain saved history and final totals, leave gaps distinct from zero and isolate generations. |
| [OBS-04](../../internal/master/task_limits_offline_test.go "TestTaskLimitsChangeWithAnOfflineNodeIsSavedAndReportedPerNode") | UI | Edit bandwidth, requests and transfer, scan and finalization concurrency across offline, legacy and online nodes. | Distinguish applied, pending and rejected values per node. Verify convergence on reconnect and preserve unrelated settings. |
| [OBS-05](../../frontend/tests/task-comparison-summary.spec.ts) | UI | Open a completed task from the list, inspect, duplicate, compare, recover and return. | Keep only the details action on each row. Duplication opens an editable draft and viewing results starts neither writes nor a comparison. |
| [OBS-06](../../frontend/tests/compact-layout.spec.ts) | UI | Use all three locales, narrow and wide screens, both themes, long bucket names and long errors. | Expand manifest help and the sidebar. Check clipping, layout shifts, stray counts, pagination width, separate version and build lines and keyboard focus. |
| [OBS-07](../../frontend/tests/units-compare.spec.ts) | UI | Change units in lists, details and charts, reload and keep auto-refresh active on a later subtask page. | Verify decimal and binary boundaries, rate units, preferences, filters and reading position. |
| [OBS-08](../../frontend/tests/transfer-safety.spec.ts) | UI | Review deletion, purge, rotation, bypass, size-only risk and content comparison charges. | Make risks accessible before consent, including by keyboard. Keep technical details expandable and remove redundant instructions and empty controls. |
| [OBS-09](../../cli/watch_reconnect_test.go "TestWatchKeepsPollingWhileTheMasterRestarts") | Process | Watch a task from the CLI across a Master restart with one result node offline. | Resume polling, compare terminal, JSON, report and console semantics and return the documented partial-report exit code with an explanation. |

## PKG Builds, test clusters and distribution checks

| Case | Environment | Scenario | Expected |
| --- | --- | --- | --- |
| [PKG-01](../../.github/tests/test-packaging.py) | Component | Validate outer digests, internal manifests, version, full commit, architecture and installer entry points. | Check all 11 archives and the queue component on the six supported platforms. Reject mixed or incomplete builds. |
| [PKG-02](../../.github/tests/test-platform-runner.py) | Process | Separate default, full and optional platform runs, including Windows file identity, ARM word size, service setup and real transfers. | Record cross-compilation, startup and runtime acceptance separately and list untested platforms. |
| [PKG-03](../../internal/master/build_header_test.go) | Cross-host | Upgrade an authorized test cluster in place after verifying backups of each database, key, configuration and old binary. | Check running commits, web assets, node identities, tasks, recycle entries, connections, queues, limits and mount guards. |
| [PKG-04](../../.github/tests/test-oss-layout.py) | Release | Only on an authorized release, compare CI artifacts, public downloads and multi-architecture images for one commit. | Check all 17 GitHub assets, the additional `release.json` in the OSS version directory and applicable stable pointers. Prereleases leave stable pointers unchanged. |

For subsequent work, see [installation](../install.md) and [release procedures](../../.github/RELEASING.md). Record testing, packaging, deployment and publication separately.
