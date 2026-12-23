import { groupedCardRadius, radii } from "../theme";
import { t as tr, useI18n, formatDate } from "../lib/i18n";
import { useNodeLabels, useWorkerStatus } from "../lib/workerStatus";
import {
  taskNodeLabelList,
  taskNodeLabels,
  type NodeLabels,
} from "../lib/nodeRegistry";
import BatchComparisonDialog from "../components/BatchComparisonDialog";
import TaskComparisonSummary, {
  validComparison,
  type ComparisonSummary,
} from "../components/TaskComparisonSummary";
import RecoveryOutcome from "../components/RecoveryOutcome";
import {
  parentTaskFilterStates,
  taskStatusGroup,
  displayStatus,
  outstandingFailures,
  type RecoverySummary,
} from "../lib/taskStatus";
import {
  isValidElement,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type UIEvent,
} from "react";
import { Link as RouterLink, useSearchParams } from "react-router-dom";
import {
  Alert,
  Avatar,
  Box,
  Button,
  ButtonBase,
  Checkbox,
  Chip,
  CircularProgress,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  Divider,
  Drawer,
  IconButton,
  InputAdornment,
  LinearProgress,
  MenuItem,
  Paper,
  Stack,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  ToggleButton,
  ToggleButtonGroup,
  TableRow,
  useMediaQuery,
  useTheme,
  TextField,
  Tooltip,
  Typography,
} from "@mui/material";
import {
  AddRounded,
  ArrowForwardRounded,
  CheckCircleOutlineRounded,
  CloseRounded,
  CloudSyncRounded,
  CompareArrowsRounded,
  ChecklistRounded,
  DeleteOutlineRounded,
  DownloadRounded,
  EastRounded,
  FolderOutlined,
  PauseRounded,
  PlayArrowRounded,
  ReplayRounded,
  SearchRounded,
  StorageRounded,
  WarningAmberRounded,
} from "@mui/icons-material";
import { api, ApiError, saveFile, useApi, useNotify } from "../lib/api";
import { runTaskBatches, type BatchProgress } from "../lib/taskBatches";
import { runningRetryAllowed, useTaskRecovery } from "../lib/taskRecovery";
import {
  compareActiveSubtasks,
  compareAllSubtasks,
  activeSubtaskPriority,
  allSubtaskPriority,
  numberSubtasks,
} from "../lib/subtasks";
import { useTaskChildren, type ChildView } from "../lib/useTaskChildren";
import { downloadTaskReport } from "../lib/taskReport";
import RecoveryDialog, {
  canRedirect,
  ExportUnfinished,
} from "../components/RecoveryDialog";
import {
  currentSpeedText,
  etaText,
  speedBasisNote,
  speedText,
  shownProgress,
  speedHint,
  unreportedNodeNames,
} from "../lib/taskProgress";
import {
  mappingLabel,
  mapDestinationKey,
  mappingExample,
  type OssKeyMappingMode,
} from "../lib/ossKeyMapping";
import {
  refreshDescription,
  useRefreshPreference,
} from "../lib/refreshPreference";
import RefreshControls from "../components/RefreshControls";
import ListPagination, {
  savedPageSize,
  rememberPageSize,
} from "../components/ListPagination";
import TaskBandwidth from "../components/TaskBandwidth";
import TaskNodesDialog, {
  TaskMembershipNodes,
} from "../components/TaskNodesDialog";
import SubtaskDetails from "../components/SubtaskDetails";
import RunningFailureRetry, {
  canRetryRunningFailures,
} from "../components/RunningFailureRetry";
import TransferStatistics from "../components/TransferStatistics";
import TransferHistory from "../components/TransferHistory";
import ScanProgress from "../components/ScanProgress";
import { scanListTips } from "../lib/scanActivity";
import {
  conflictPolicyLabel,
  taskComparisonLink,
  taskConflictPolicy,
} from "../lib/conflictPolicy";
import TaskRequestRates from "../components/TaskRequestRates";
import { runtimeMessageLines } from "../lib/runtimeMessages";
import { formatFilterTime } from "../lib/filterTime";
import RuntimeMessageLine from "../components/RuntimeMessageLine";
import { useStableMessages } from "../lib/stableMessages";
import ScrollJumpButtons from "../components/ScrollJumpButtons";
import GettingStarted from "../components/GettingStarted";
import {
  EmptyState,
  ErrorAlert,
  formatBytes,
  formatNumber,
  HelpDetails,
  LoadingState,
  PageHeader,
  StatusChip,
  statusLabels,
} from "../components/Common";
import SelectField from "../components/SelectField";

import { ContentCopyRounded } from "@mui/icons-material";
import { RuleSummary } from "../components/TransferCriteria";
import { SyncChip, SyncSummary } from "../components/SyncSummary";
import { isLocalDirection } from "../lib/transferDraft";

type Task = Record<string, any> & {
  taskIndex: number;
  status: string;
  recoverySummary?: RecoverySummary;
};
const isLocal = (task: Task) => isLocalDirection(task.direction);
const isExploring = (task: Task) =>
  task.ossTaskGroup === true &&
  ["QUEUED", "RUNNING"].includes(task.creationStatus);
const groupIncomplete = (task: Task) =>
  isExploring(task) || (task.ossTaskGroup === true && task.partial === true);
const reportAvailable = (task: Task) =>
  !groupIncomplete(task) &&
  ["STOPPED", "COMPLETED", "FAILED", "PARTIAL_FAILED"].includes(task.status);

function comparisonScope(task?: Task) {
  const sourceObjectKey = task?.objectKey || task?.sourceEndpoint?.objectKey;
  const sourcePrefix =
    task?.prefix ||
    (task?.sourceEndpoint?.prefixFilterEnabled === true
      ? task.sourceEndpoint.prefix
      : task?.keyMapping?.mode === "REPLACE_PREFIX"
        ? task.keyMapping.sourcePrefix
        : undefined);
  const comparisonLink =
    task && !groupIncomplete(task) ? taskComparisonLink(task) || "" : "";
  return { sourceObjectKey, sourcePrefix, comparisonLink };
}

// SKIP decides by name alone, so a finished task with skipped objects says
// so and links to the task’s comparison scope when available.
function SkippedNotCompared({ comparison }: { comparison: string }) {
  return (
    <Alert
      severity="info"
      sx={{ mb: 2 }}
      action={
        comparison ? (
          <Button
            component={RouterLink}
            to={comparison}
            color="inherit"
            size="small"
          >
            {tr("对象比对")}
          </Button>
        ) : undefined
      }
    >
      <Typography variant="body2">
        {tr("同名对象未比较大小或内容，目标端可能仍是旧版本。")}
      </Typography>
      <HelpDetails summary={tr("跳过规则")}>
        {tr(
          "如需更新，请用“覆盖有变化的对象”重新创建任务。扫描后在源端删除的对象也会跳过，报告中标记为 SOURCE_DELETED。",
        )}
      </HelpDetails>
    </Alert>
  );
}

function progressLabel(task: Record<string, any>) {
  const shown = shownProgress(task);
  const format = shown.byBytes ? formatBytes : formatNumber;
  const ratio = `${format(shown.processed)} / ${format(shown.total)}`;
  const breakdown =
    shown.skipped > 0
      ? tr("已迁移 {transferred} · 已跳过 {skipped}", {
          transferred: format(shown.transferred),
          skipped: format(shown.skipped),
        })
      : "";
  return { ...shown, ratio, breakdown };
}

function SubtaskProgress({ task }: { task: Record<string, any> }) {
  const shown = progressLabel(task);
  const transferred = formatNumber(task.putObjectCount);
  const failed = formatNumber(task.failedObjectCount);
  return (
    <>
      <Typography variant="caption" color="text.secondary">
        {task.skippedObjectCount > 0
          ? tr("已迁移 {transferred} · 已跳过 {skipped} · 失败 {failed}", {
              transferred,
              skipped: formatNumber(task.skippedObjectCount),
              failed,
            })
          : tr("已迁移 {transferred} · 失败 {failed}", { transferred, failed })}
      </Typography>
      {typeof task.progressPercent === "number" &&
        shown.count <= shown.found && (
          <Tooltip title={shown.byBytes ? shown.breakdown : ""}>
            <Typography
              variant="caption"
              color="text.secondary"
              display="block"
              data-testid={
                shown.byBytes ? "child-byte-progress" : "child-count-progress"
              }
            >
              {shown.ratio} · {Math.floor(shown.percent)}%
            </Typography>
          </Tooltip>
        )}
    </>
  );
}
function TaskStatus({ task }: { task: Task }) {
  if (task.syncState && task.status === "RUNNING")
    return <SyncChip state={task.syncState} />;
  return <StatusChip status={displayStatus(task)} />;
}
const directionLabel = (task: Task) =>
  task.direction === "URL_TO_OSS"
    ? "URL → OSS"
    : task.direction === "OSS_TO_LOCAL"
      ? tr("OSS → 本地")
      : task.direction === "LOCAL_TO_OSS"
        ? tr("本地 → OSS")
        : "OSS → OSS";
const taskWorkers = (task: Task): string[] =>
  (task.participatingWorkerNodes?.length
    ? task.participatingWorkerNodes
    : task.eligibleWorkerNodes?.length
      ? task.eligibleWorkerNodes
      : [task.executionNodeIp || task.workerNode]
  ).filter(Boolean);
const workers = (task: Task, resolve?: NodeLabels) =>
  taskNodeLabels(task, resolve);
// The task list shows at most this many nodes; the rest are counted.
const LISTED_NODES = 2;
/** One node per line, so labels never wrap mid-name or around commas. */
function TaskNodesCell({ task, resolve }: { task: Task; resolve: NodeLabels }) {
  const labels = taskNodeLabelList(task, resolve);
  if (!labels.length)
    return <Typography variant="caption">{tr("等待分配")}</Typography>;
  const rest = labels.length - LISTED_NODES;
  return (
    <Tooltip
      title={
        <Box component="ul" sx={{ m: 0, pl: 2 }}>
          {labels.map((label, index) => (
            <li key={index}>{label}</li>
          ))}
        </Box>
      }
    >
      <Box
        aria-label={labels.join(", ")}
        sx={{ minWidth: 0, fontFamily: "var(--font-mono)" }}
      >
        {labels.slice(0, LISTED_NODES).map((label, index) => (
          <Typography
            key={index}
            variant="caption"
            component="div"
            noWrap
            sx={{ fontFamily: "inherit" }}
          >
            {label}
          </Typography>
        ))}
        {rest > 0 && (
          <Typography variant="caption" component="div" color="text.secondary">
            {tr("另 {count} 个节点", { count: rest })}
          </Typography>
        )}
      </Box>
    </Tooltip>
  );
}
function endpoint(task: Task, source: boolean) {
  if (source && task.direction === "URL_TO_OSS")
    return task.sourceEndpoint?.urlCount
      ? tr("URL 清单（{n} 项）", { n: task.sourceEndpoint.urlCount })
      : tr("URL 清单");
  const value = source ? task.sourceEndpoint : task.destinationEndpoint;
  if (
    value?.type === "LOCAL" ||
    (isLocal(task) && source === (task.direction === "LOCAL_TO_OSS"))
  )
    return (
      value?.localPath ||
      value?.nodeBindings?.[0]?.localPath ||
      task.localPath ||
      tr("本地文件系统")
    );
  return (
    [
      source ? task.sourceS3Alias : task.destS3Alias,
      source ? task.sourceBucket : task.destBucket,
    ]
      .filter(Boolean)
      .join("/") ||
    [value?.s3Alias, value?.bucket].filter(Boolean).join("/") ||
    "—"
  );
}
const subtaskNode = (task: Task) =>
  task.executionNodeIp || task.workerNode || "";
const subtaskIdentity = (task: Task) =>
  JSON.stringify([task.taskIndex, task.shardId, subtaskNode(task)]);
function subtaskEndpoint(task: Task, source: boolean) {
  const value = source ? task.sourceEndpoint : task.destinationEndpoint;
  if (
    value?.type === "LOCAL" ||
    (isLocal(task) && source === (task.direction === "LOCAL_TO_OSS"))
  ) {
    const binding = (value?.nodeBindings || task.nodeBindings || []).find(
      (item: any) => item.executionNodeIp === subtaskNode(task),
    );
    return (
      task.localPath ||
      binding?.localPath ||
      value?.localPath ||
      tr("本地文件系统")
    );
  }
  return endpoint(task, source);
}
const scanFinished = (task: Task) =>
  !groupIncomplete(task) &&
  (typeof task.scanComplete === "boolean"
    ? task.scanComplete
    : ["LIST_DONE", "COMPLETED"].includes(task.status));
const canStartTask = (task: Task) =>
  !isLocal(task) &&
  task.autoStart !== true &&
  task.status === "PENDING" &&
  !isExploring(task);
const canStopTask = (task: Task) =>
  isExploring(task) ||
  [
    "RUNNING",
    "LIST_DONE",
    "PENDING",
    "WAITING",
    "RESUMING",
    "RECOVERABLE",
  ].includes(task.status);
const canResumeTask = (task: Task) =>
  !isExploring(task) &&
  ["FAILED", "PARTIAL_FAILED", "STOPPED"].includes(displayStatus(task));
const recoveryLabel = (tasks: Task[]) => {
  const stopped = tasks.some((task) => task.status === "STOPPED");
  const failed = tasks.some((task) =>
    ["FAILED", "PARTIAL_FAILED"].includes(task.status),
  );
  if (stopped && failed) return "恢复任务";
  if (stopped || !failed) return "继续传输";
  return tasks.length > 0 &&
    tasks.every((task) => task.status === "PARTIAL_FAILED")
    ? "重试失败项"
    : "重试任务";
};
const recoveryVerb = (tasks: Task[]) => {
  const label = recoveryLabel(tasks);
  return label === "恢复任务"
    ? "恢复"
    : label === "继续传输"
      ? "继续传输"
      : "重试";
};
// A stop keeps completed objects but discards the bytes of objects in
// transfer: when the task continues, those objects start over. Running rows
// with a live sample say how many objects that is and how much was sent.
const inFlightAtStop = (tasks: Task[]) => {
  let count = 0,
    bytes = 0;
  let targetOnly = true;
  for (const task of tasks) {
    if (!["RUNNING", "STOPPING"].includes(task.status)) continue;
    if (
      task.liveProgress !== "LIVE" ||
      typeof task.inFlightObjectCount !== "number" ||
      typeof task.inFlightObjectBytes !== "number"
    )
      return undefined;
    count += task.inFlightObjectCount;
    bytes += task.inFlightObjectBytes;
    // Older Agents may count source reads before any bytes are sent.
    if (task.inFlightObjectCount > 0 && task.transferBasis !== "TARGET")
      targetOnly = false;
  }
  if (!count) return undefined;
  const values = { count: formatNumber(count), bytes: formatBytes(bytes) };
  return targetOnly
    ? tr("正在传输 {count} 个对象，已发送 {bytes}。", values)
    : tr("正在传输 {count} 个对象，节点上报进度为 {bytes}。", values);
};
const recoveryDescription = (tasks: Task[]) => {
  const label = recoveryLabel(tasks);
  if (label === "继续传输")
    return tr(
      "继续扫描和传输未完成的对象。已完成的对象不会重复传输，停止时正在传输的对象从头传输。",
    );
  if (label === "恢复任务")
    return tr(
      "失败任务重试失败或未完成的对象；已停止任务继续扫描和传输。已完成的对象不重复传输。",
    );
  return tr("重试失败或未完成的对象，已完成的对象不重复传输。");
};
const canDeleteTask = (task: Task) =>
  ![
    "RUNNING",
    "LIST_DONE",
    "STOPPING",
    "RESUMING",
    "RECOVERABLE",
    "WAITING",
  ].includes(task.status);
function Metrics({ data }: { data: any }) {
  useI18n();
  const failures = (data?.tasks ?? []).reduce(
    (total: { objects: number; tasks: number }, row: Task) => {
      if (row.recoverySummary) {
        total.objects -=
          Number(row.failedObjectCount || 0) - outstandingFailures(row);
        if (
          displayStatus(row) === "RECOVERED" &&
          ["FAILED", "PARTIAL_FAILED"].includes(row.status)
        )
          total.tasks--;
      }
      return total;
    },
    {
      objects: Number(data?.totalFailedObjectCount || 0),
      tasks: (data?.failedTasks || 0) + (data?.partialFailedTasks || 0),
    },
  );
  const cards = [
    {
      label: tr("迁移任务"),
      value: formatNumber(data?.totalTasks),
      icon: <CloudSyncRounded />,
      color: "primary.main",
    },
    {
      label: tr("执行中任务"),
      value: formatNumber(
        (data?.runningTasks || 0) + (data?.listDoneTasks || 0),
      ),
      icon: <PlayArrowRounded />,
      color: "info.main",
    },
    {
      label: tr("已迁移数据"),
      // Includes fresh in-flight bytes; older Masters send the durable total only.
      value: formatBytes(
        data?.totalTransferredBytes ?? data?.totalPutObjectSize,
      ),
      detail: tr("{value1} 个对象已传输", {
        value1: formatNumber(data?.totalPutObjectCount),
      }),
      icon: <CheckCircleOutlineRounded />,
      color: "success.main",
    },
    {
      label: tr("失败对象"),
      value: formatNumber(Math.max(0, failures.objects)),
      detail: tr("{value1} 个失败或部分失败任务", {
        value1: formatNumber(Math.max(0, failures.tasks)),
      }),
      icon: <WarningAmberRounded />,
      color: "warning.main",
    },
  ];
  return (
    <Box
      sx={{
        display: "grid",
        gridTemplateColumns: {
          xs: "repeat(2, minmax(0, 1fr))",
          lg: "repeat(4, minmax(0, 1fr))",
        },
        gap: { xs: 1.5, md: 2 },
        mb: 3,
      }}
    >
      {cards.map((card) => (
        <Paper
          variant="outlined"
          key={card.label}
          sx={{ p: { xs: 2, md: 2.5 }, borderRadius: radii.surface }}
        >
          <Stack
            direction="row"
            alignItems="center"
            justifyContent="space-between"
          >
            <Typography color="text.secondary" variant="body2">
              {card.label}
            </Typography>
            <Box
              sx={{
                color: card.color,
                display: "flex",
                "& svg": { fontSize: 21 },
              }}
            >
              {card.icon}
            </Box>
          </Stack>
          <Typography
            sx={{
              fontSize: { xs: 26, md: 32 },
              fontWeight: 500,
              letterSpacing: "-.8px",
              my: 1.5,
            }}
          >
            {data ? card.value : "—"}
          </Typography>
          {card.detail && (
            <Typography variant="caption" color="text.secondary">
              {data ? card.detail : tr("等待服务响应")}
            </Typography>
          )}
        </Paper>
      ))}
    </Box>
  );
}
function TaskPace({ task }: { task: Task }) {
  const speed = task.currentSpeedBytesPerSecond;
  if (
    task.status !== "RUNNING" ||
    !Number.isFinite(speed) ||
    speed < 0 ||
    task.liveProgress === "PARTIAL" ||
    (task.syncState?.ready &&
      !task.syncState.pending &&
      !task.inFlightObjectCount &&
      !speed)
  )
    return null;
  const eta = etaText(task);
  return (
    <Tooltip title={speedBasisNote(task) ?? speedHint(task) ?? ""}>
      <Typography
        data-testid="task-pace"
        component="div"
        variant="caption"
        color="text.secondary"
        sx={{ mt: 0.625, fontVariantNumeric: "tabular-nums", lineHeight: 1.45 }}
      >
        <Box component="span" sx={{ whiteSpace: "nowrap" }}>
          {speedText(speed, formatBytes)}
        </Box>
        {eta && (
          <Box component="span" sx={{ whiteSpace: "nowrap" }}>
            {" "}
            · {tr("剩余约 {duration}", { duration: eta })}
          </Box>
        )}
      </Typography>
    </Tooltip>
  );
}

function TaskDetail({
  task,
  detail,
  comparison,
  comparisonPending,
  taskId,
  loading,
  busy,
  stopSubmitting,
  onAction,
  onRefresh,
  operationError,
  childId: requestedChildId,
  childNode: requestedChildNode,
  onSelectChild,
  loadError,
  loadPartial,
  onClose,
}: {
  task: Task | undefined;
  detail: Task | undefined;
  comparison?: ComparisonSummary;
  comparisonPending: boolean;
  taskId: number | undefined;
  loading: boolean;
  busy: boolean;
  stopSubmitting: boolean;
  onAction: (task: Task, operation: string) => void;
  onRefresh: () => void;
  operationError: string;
  childId?: string;
  childNode?: string;
  onSelectChild: (id?: string, node?: string) => void;
  loadError?: string | null;
  loadPartial: boolean;
  onClose: () => void;
}) {
  const { locale } = useI18n();
  const compact = useMediaQuery(useTheme().breakpoints.down("sm"));
  const nodeLabel = useNodeLabels();
  const notify = useNotify();
  const [exporting, setExporting] = useState(false);
  const [nodesOpen, setNodesOpen] = useState<number>();
  const recovery = useTaskRecovery();
  const recoveryState =
    taskId === undefined ? undefined : recovery.states[taskId];
  const local = task && isLocal(task);
  const { refreshMs } = useRefreshPreference();
  const childNumber = Number(requestedChildId?.split("-")[1]);
  const [visibility, setVisibility] = useState({
    parentId: taskId,
    visible: false,
  });
  const pageVisible = visibility.parentId === taskId && visibility.visible;
  const childrenRegion = useRef<HTMLDivElement>(null);
  const regionObserver = useRef<IntersectionObserver | undefined>(undefined);
  const attachChildrenRegion = useCallback(
    (region: HTMLDivElement | null) => {
      childrenRegion.current = region;
      regionObserver.current?.disconnect();
      setVisibility({ parentId: taskId, visible: false });
      if (region) {
        regionObserver.current = new IntersectionObserver(([entry]) =>
          setVisibility({ parentId: taskId, visible: entry.isIntersecting }),
        );
        regionObserver.current.observe(region);
      }
    },
    [taskId],
  );
  const [childrenFilter, setChildrenFilter] = useState<{
    parentId?: number;
    view: ChildView;
  }>({ parentId: taskId, view: "all" });
  const childView =
    childrenFilter.parentId === taskId ? childrenFilter.view : "all";
  const paperRef = useRef<HTMLDivElement>(null);
  const activeAnchor = useRef<{
    taskId?: number;
    scrollTop: number;
    rows: { id?: string; node?: string; priority?: string; top: number }[];
  } | null>(null);
  const beforeChildrenChange = useCallback(() => {
    const paper = paperRef.current;
    if (requestedChildId || !paper || activeAnchor.current) return;
    const bounds = paper.getBoundingClientRect();
    // At the list head, let new high-priority work appear without following
    // the old first row down into history.
    const atHead =
      !childrenRegion.current ||
      childrenRegion.current.getBoundingClientRect().top >= bounds.top - 1;
    const rows = Array.from(
      paper.querySelectorAll<HTMLElement>("[data-child-id]"),
    )
      .filter((row) => {
        const rect = row.getBoundingClientRect();
        // A clipped edge of the preceding card is not the row being read.
        // Anchor a readable row so tight card spacing does not cause jumps.
        const visibleHeight =
          Math.min(rect.bottom, bounds.bottom) - Math.max(rect.top, bounds.top);
        return !atHead && visibleHeight >= Math.min(rect.height, 24);
      })
      .map((row) => ({
        id: row.dataset.childId,
        node: row.dataset.childNode,
        priority: row.dataset.childPriority,
        top: row.getBoundingClientRect().top - bounds.top,
      }));
    activeAnchor.current = { taskId, scrollTop: paper.scrollTop, rows };
  }, [childView, requestedChildId, taskId]);
  const visibleChildOffsets = useRef(new Set<number>());
  const visibleChildElements = useRef(new Set<Element>());
  const visibleChildNumbers = useCallback(() => {
    const numbers = new Set<number>();
    for (const element of visibleChildElements.current) {
      if (!element.isConnected) continue;
      const row = element.querySelector<HTMLElement>("[data-child-id]");
      const id = row?.dataset.childId || "";
      const [parent, child] = id.split("-");
      const number = Number(child);
      if (
        parent === String(taskId) &&
        Number.isSafeInteger(number) &&
        number > 0
      )
        numbers.add(number);
      if (numbers.size >= 200) break;
    }
    return [...numbers];
  }, [taskId]);
  const childRowsObserver = useRef<IntersectionObserver | undefined>(undefined);
  const observeChildRow = useCallback((element: HTMLDivElement | null) => {
    if (!element) return;
    childRowsObserver.current ??= new IntersectionObserver((entries) => {
      for (const entry of entries) {
        if (entry.isIntersecting)
          visibleChildElements.current.add(entry.target);
        else visibleChildElements.current.delete(entry.target);
      }
      visibleChildOffsets.current = new Set(
        [...visibleChildElements.current].map((row) =>
          Number(row.getAttribute("data-child-offset")),
        ),
      );
    });
    const observer = childRowsObserver.current;
    observer.observe(element);
    return () => {
      observer.unobserve(element);
      visibleChildElements.current.delete(element);
      visibleChildOffsets.current = new Set(
        [...visibleChildElements.current].map((row) =>
          Number(row.getAttribute("data-child-offset")),
        ),
      );
    };
  }, []);
  const children = useTaskChildren({
    parentId: taskId,
    view: childView,
    initialOffset: 0,
    enabled: !!taskId && !requestedChildId && pageVisible,
    refreshMs,
    visibleOffsets: visibleChildOffsets,
    beforeRowsChange: beforeChildrenChange,
    visibleChildNumbers,
  });
  const [moreVisible, setMoreVisible] = useState(false);
  const moreObserver = useRef<IntersectionObserver | undefined>(undefined);
  const attachMore = useCallback(
    (element: HTMLDivElement | null) => {
      moreObserver.current?.disconnect();
      setMoreVisible(false);
      if (element) {
        moreObserver.current = new IntersectionObserver(
          ([entry]) => setMoreVisible(entry.isIntersecting),
          { rootMargin: "0px 0px 160px 0px" },
        );
        moreObserver.current.observe(element);
      }
    },
    [taskId, childView],
  );
  useEffect(() => {
    if (moreVisible && !children.loading && !children.error) {
      setMoreVisible(false);
      children.loadMore();
    }
  }, [moreVisible, children.loading, children.error, children.loadMore]);
  useEffect(
    () => () => {
      regionObserver.current?.disconnect();
      childRowsObserver.current?.disconnect();
      moreObserver.current?.disconnect();
    },
    [],
  );
  const validChild =
    !!taskId &&
    requestedChildId === `${taskId}-${childNumber}` &&
    Number.isInteger(childNumber) &&
    childNumber > 0;
  const child = useApi(
    validChild
      ? `/api/master/tasks/${taskId}/children/${childNumber}${requestedChildNode ? `?executionNodeIp=${encodeURIComponent(requestedChildNode)}` : ""}`
      : null,
    refreshMs,
  );
  // Never show samples or errors from a previous run of this task.
  const attentionTask =
    detail &&
    detail.taskIndex === taskId &&
    (detail.generation == null ||
      task?.generation == null ||
      detail.generation === task.generation)
      ? detail
      : undefined;
  const attention = attentionTask?.attention as
    { code: string; severity?: string; message?: string } | undefined;
  const offlineNodes =
    (attentionTask?.offlineNodes as
      | {
          displayLabel?: string;
          lastSeen?: number;
          /** No connection recorded since the Master started at this time. */
          notConnectedSince?: number;
        }[]
      | undefined) || [];
  const failureSummary = attentionTask?.failureSummary as
    | {
        failed?: number;
        sampled?: number;
        causes?: { code: string; count: number; message: string }[];
        // The causes were counted in the first records only (a sample).
        truncated?: boolean;
      }
    | undefined;
  const attentionCauses = failureSummary?.causes || [];
  const sample =
    attention?.code === "OBJECTS_FAILED" &&
    failureSummary?.truncated &&
    failureSummary.sampled &&
    failureSummary.failed &&
    attentionCauses[0]
      ? failureSummary
      : undefined;
  const [redirect, setRedirect] = useState<Task>();

  const pageData = children.data;
  const childData =
    taskId != null &&
    child.data?.data?.parentTaskId === taskId &&
    child.data.data.offset === childNumber - 1
      ? child.data.data
      : undefined;
  const lastView = useRef<
    | {
        taskId: number;
        childId?: string;
        childNode?: string;
        current: Task | undefined;
        shards: any[];
        shardsLoading: boolean;
        shardsComplete: boolean;
        childrenTotal: number;
        childShards: any[];
        childLoading: boolean;
        childPartial: boolean;
        childError?: string | null;
        loading: boolean;
        operationError: string;
        error: string | null;
        partial: boolean;
      }
    | undefined
  >(undefined);
  if (taskId) {
    lastView.current = {
      taskId,
      childId: requestedChildId,
      childNode: requestedChildNode,
      current: task,
      shards: pageData?.items || [],
      shardsLoading: !pageData && !children.error,
      shardsComplete: !!pageData && !children.error && !pageData.partial,
      childrenTotal: pageData?.totalCount || 0,
      childShards: childData?.items || [],
      childLoading: validChild && !childData && !child.error,
      childPartial: !!childData?.partial,
      childError: child.error,
      loading,
      operationError,
      error: loadError || null,
      partial: loadPartial || !!task?.partial || !!pageData?.partial,
    };
  }
  // Polling follows the live task above; only presentation survives the exit.
  const view = lastView.current;
  const current = view?.current;
  // A running task's runtime problems can be raised and cleared by a single
  // reconciliation step (for example while nodes join or leave). Show only
  // problems that persist; an ended task's error is final and shows at once.
  const liveTask =
    !!current &&
    ["RUNNING", "LIST_DONE", "RESUMING", "STOPPING", "PENDING"].includes(
      current.status,
    );
  const stability = { enabled: liveTask, refreshMs, scope: current?.taskIndex };
  const errorLines = useStableMessages(
    runtimeMessageLines(current?.errorMessage),
    current,
    stability,
  );
  // Incomplete data can come from the task or from its separately loaded
  // child page. A new task snapshot, or a change in the child page's answer,
  // is a new observation; a re-render is not (the child data object is
  // rebuilt on every render).
  const pagePartial = !!pageData?.partial;
  const partialSnapshot = useMemo(
    () => ({ current, pagePartial }),
    [current, pagePartial],
  );
  const partialShown =
    useStableMessages(
      view?.partial ? ["partial"] : [],
      partialSnapshot,
      stability,
    ).length > 0;
  const childId = view?.childId;
  const childNode = view?.childNode;
  const download = current?.direction === "OSS_TO_LOCAL";
  const showMapping = !local || download;
  const {
    sourceObjectKey,
    sourcePrefix,
    comparisonLink: originalLink,
  } = comparisonScope(current);
  const comparisonLink = comparisonPending
    ? ""
    : comparison && originalLink
      ? "/tools?comparisonTask=" + comparison.rootTaskId
      : originalLink;
  const outcome = current?.recoverySummary;
  const compareAtTop =
    !!comparisonLink &&
    (current?.status === "COMPLETED" || !!outcome || !!comparison);
  const compareLabel = comparison
    ? tr("重新比对")
    : outcome || current?.recoveryOf
      ? tr("比对全部目标")
      : tr("比对源和目标");
  const redirectable =
    !!current && canRedirect(current) && reportAvailable(current);
  const redirectDisabled = busy || !!recoveryState || partialShown;
  const reportHint =
    !current || reportAvailable(current)
      ? ""
      : current.ossTaskGroup && current.partial
        ? tr("节点状态恢复后可导出报告。")
        : tr("停止或结束后可导出报告。");
  const showSkipNote =
    current &&
    reportAvailable(current) &&
    taskConflictPolicy(current) === "SKIP" &&
    Number(current.skippedObjectCount) > 0;
  const shards = numberSubtasks(
    (view?.shards || []).filter(
      (shard) =>
        shard.taskIndex !== current?.taskIndex || shard.shardId !== "discovery",
    ),
    current?.childTaskIds,
  );
  shards.sort(
    childView === "active" ? compareActiveSubtasks : compareAllSubtasks,
  );
  const parentScroll = useRef(0);
  const previousScreen = useRef({ taskId, childId, childNode });
  const parentFocus = useRef<{ id: string; node?: string } | undefined>(
    undefined,
  );
  const selectedIdentity = useRef<{ key: string; identity?: string }>({
    key: "",
  });
  const selectionKey = JSON.stringify([view?.taskId, childId, childNode]);
  if (selectedIdentity.current.key !== selectionKey)
    selectedIdentity.current = { key: selectionKey };
  const matches = numberSubtasks(view?.childShards || []).filter(
    (shard: Task) =>
      childId === `${view?.taskId}-${shard.subtaskNumber}` &&
      (!childNode || subtaskNode(shard) === childNode),
  );
  const selectedChild = selectedIdentity.current.identity
    ? matches.find(
        (shard: Task) =>
          subtaskIdentity(shard) === selectedIdentity.current.identity,
      )
    : matches.length === 1
      ? matches[0]
      : undefined;
  if (selectedChild)
    selectedIdentity.current.identity = subtaskIdentity(selectedChild);
  useLayoutEffect(() => {
    const anchor = activeAnchor.current;
    activeAnchor.current = null;
    const paper = paperRef.current;
    if (!anchor || !paper || childId || anchor.taskId !== taskId) return;
    // Do not undo a user's scroll between the response and the DOM update.
    if (Math.abs(paper.scrollTop - anchor.scrollTop) > 2) return;
    const rows = Array.from(
      paper.querySelectorAll<HTMLElement>("[data-child-id]"),
    );
    for (const previous of anchor.rows) {
      const row = rows.find(
        (item) =>
          item.dataset.childId === previous.id &&
          item.dataset.childNode === previous.node &&
          item.dataset.childPriority === previous.priority,
      );
      if (!row) continue;
      paper.scrollTop +=
        row.getBoundingClientRect().top -
        paper.getBoundingClientRect().top -
        previous.top;
      parentScroll.current = paper.scrollTop;
      break;
    }
  });
  useLayoutEffect(() => {
    if (!taskId) {
      parentFocus.current = undefined;
      return;
    }
    const paper = paperRef.current;
    const previous = previousScreen.current;
    if (paper) {
      if (previous.taskId !== taskId) parentScroll.current = 0;
      if (childId) {
        paper.scrollTop = 0;
        paper
          .querySelector<HTMLElement>("[data-subtask-heading]")
          ?.focus({ preventScroll: true });
      } else if (previous.childId) {
        parentFocus.current = {
          id: previous.childId,
          node: previous.childNode,
        };
        paper.scrollTop = parentScroll.current;
        if (!pageData)
          childrenRegion.current?.scrollIntoView({ block: "start" });
      }
      if (!childId && parentFocus.current) {
        const target = parentFocus.current;
        const button = Array.from(
          paper.querySelectorAll<HTMLButtonElement>("[data-child-id]"),
        ).find(
          (button) =>
            button.dataset.childId === target.id &&
            (!target.node || button.dataset.childNode === target.node),
        );
        if (button) {
          button.scrollIntoView({ block: "nearest" });
          button.focus({ preventScroll: true });
          parentFocus.current = undefined;
        }
      }
    }
    previousScreen.current = { taskId, childId, childNode };
  }, [taskId, childId, childNode, pageData?.items.length]);
  const exportReport = async () => {
    if (!current || !reportAvailable(current)) return;
    const taskId = current.taskIndex;
    setExporting(true);
    try {
      await downloadTaskReport(taskId, (message) =>
        notify(
          tr("任务 #{value1}：{value2}", { value1: taskId, value2: message }),
          "error",
        ),
      );
      notify(tr("报告下载已请求，请查看浏览器下载列表。"), "info");
    } catch (error) {
      notify(
        error instanceof Error ? error.message : tr("报告下载失败，请重试。"),
        "error",
      );
    } finally {
      setExporting(false);
    }
  };
  return (
    <Drawer
      anchor="right"
      open={!!taskId}
      onClose={onClose}
      slotProps={{
        paper: {
          ref: paperRef,
          onScroll: (event: UIEvent<HTMLDivElement>) => {
            if (!childId) parentScroll.current = event.currentTarget.scrollTop;
          },
        },
        transition: {
          onExited: () => {
            lastView.current = undefined;
          },
        },
      }}
      sx={{
        "& .MuiDrawer-paper": {
          width: { xs: "100%", sm: 560 },
          p: { xs: 2.5, sm: 3.5 },
          // The reading anchor above handles live insertions. Native scroll
          // anchoring would also follow rows that move to a different status.
          overflowAnchor: "none",
        },
      }}
    >
      {childId && (
        <SubtaskDetails
          childId={childId}
          task={selectedChild}
          refreshMs={refreshMs}
          liveProgressEnabled={!!taskId}
          direction={selectedChild ? directionLabel(selectedChild as Task) : ""}
          source={
            selectedChild ? subtaskEndpoint(selectedChild as Task, true) : ""
          }
          destination={
            selectedChild ? subtaskEndpoint(selectedChild as Task, false) : ""
          }
          loading={!!view?.childLoading}
          partial={!!view?.childPartial}
          error={view?.childError}
          canRecover={
            current?.status === "RUNNING" &&
            !current.legacyHistorical &&
            !current.migrationRecoveryRequired &&
            !view?.partial &&
            !view?.error &&
            !view?.childPartial &&
            !view?.childError
          }
          onBack={() => onSelectChild()}
          onClose={onClose}
          onRefresh={() => {
            onRefresh();
            void child.refresh();
          }}
        />
      )}
      {!current && !childId && (
        <>
          <Stack
            direction="row"
            justifyContent="space-between"
            alignItems="center"
            sx={{ mb: 3 }}
          >
            <Typography variant="h5">
              {tr("迁移任务 #")}
              {view?.taskId}
            </Typography>
            <IconButton onClick={onClose} aria-label={tr("关闭详情")}>
              <CloseRounded />
            </IconButton>
          </Stack>
          {view?.loading ? (
            <LoadingState />
          ) : (
            <Alert
              severity="info"
              action={
                <Button onClick={onRefresh} size="small" color="inherit">
                  {tr("刷新")}
                </Button>
              }
            >
              {tr("当前列表中未找到此任务，请刷新任务状态。")}
            </Alert>
          )}
        </>
      )}
      {current && (
        <Box sx={{ display: childId ? "none" : "block" }}>
          <Stack direction="row" alignItems="flex-start" gap={1} sx={{ mb: 2 }}>
            <Stack
              direction="row"
              gap={1}
              alignItems="center"
              flexWrap="wrap"
              sx={{ minHeight: 40, minWidth: 0 }}
            >
              <Typography
                variant="h5"
                sx={{
                  mr: 0.5,
                  overflowWrap: "anywhere",
                  flexBasis: { xs: "100%", sm: "auto" },
                }}
              >
                {tr("迁移任务 #")}
                {current.taskIndex}
              </Typography>

              <Stack
                direction="row"
                alignItems="center"
                gap={1}
                flexWrap="wrap"
              >
                {(!current.syncState || current.status !== "RUNNING") && (
                  <TaskStatus task={current} />
                )}
                <Chip
                  variant="outlined"
                  size="small"
                  label={directionLabel(current)}
                />
              </Stack>
            </Stack>
            <IconButton
              onClick={onClose}
              aria-label={tr("关闭详情")}
              sx={{ ml: "auto" }}
            >
              <CloseRounded />
            </IconButton>
          </Stack>
          <TaskBandwidth
            completed={current.status === "COMPLETED" || !!outcome}
            hideUnavailable={redirectable || !!outcome}
            live={liveTask}
            key={current.taskIndex}
            taskId={current.taskIndex}
            active={!!taskId}
            refreshMs={refreshMs}
          >
            {(limitControl) => (
              <Stack
                direction="row"
                alignItems="center"
                flexWrap="wrap"
                gap={0.5}
                data-testid="task-detail-actions"
                sx={{
                  "& > .MuiButton-root": {
                    px: compact && comparison && locale === "en-US" ? 1 : 1.75,
                  },
                  "& > span > .MuiButton-root": { px: 0.75, minHeight: 38 },
                }}
              >
                {compareAtTop && (
                  <Button
                    variant={comparison ? "outlined" : "contained"}
                    component={RouterLink}
                    to={comparisonLink}
                    onClick={onClose}
                    startIcon={<CompareArrowsRounded />}
                    aria-label={compareLabel}
                  >
                    {!comparison && (compact || locale !== "zh-CN")
                      ? tr("比对")
                      : compareLabel}
                  </Button>
                )}
                {canStartTask(current) && (
                  <Button
                    variant="contained"
                    startIcon={<PlayArrowRounded />}
                    disabled={busy || !!recoveryState}
                    onClick={() => onAction(current, "启动")}
                    loading={
                      !!recoveryState && recoveryState.phase !== "completed"
                    }
                  >
                    {tr("启动任务")}
                  </Button>
                )}
                {canStopTask(current) && (
                  <Button
                    variant="outlined"
                    color="warning"
                    startIcon={<PauseRounded />}
                    disabled={busy}
                    loading={stopSubmitting}
                    onClick={() => onAction(current, "停止")}
                  >
                    {tr("停止任务")}
                  </Button>
                )}
                {canRetryRunningFailures(current) &&
                  runningRetryAllowed(recoveryState, current) && (
                    <RunningFailureRetry
                      task={current}
                      disabled={busy}
                      onSubmitted={onRefresh}
                    />
                  )}
                {canResumeTask(current) && (
                  <Button
                    variant="contained"
                    startIcon={
                      current.status === "STOPPED" ? (
                        <PlayArrowRounded />
                      ) : (
                        <ReplayRounded />
                      )
                    }
                    disabled={busy || !!recoveryState}
                    onClick={() => onAction(current, "继续传输")}
                  >
                    {recoveryState?.phase === "completed"
                      ? tr("已完成")
                      : recoveryState
                        ? tr("处理中…")
                        : tr(recoveryLabel([current]))}
                  </Button>
                )}

                {redirectable && (
                  <Button
                    disabled={redirectDisabled}
                    startIcon={<CompareArrowsRounded />}
                    onClick={() => setRedirect(current)}
                  >
                    {tr("换目标补传")}
                  </Button>
                )}
                {redirectable &&
                  (outcome || attention?.code !== "OBJECTS_FAILED") && (
                    <ExportUnfinished
                      tasks={[current]}
                      disabled={redirectDisabled}
                    />
                  )}
                {!outcome && limitControl}
                <Stack
                  direction="row"
                  alignItems="center"
                  gap={0.25}
                  sx={{
                    ml: "auto",
                    "& .action-caption": {
                      display: { xs: "none", sm: "inline" },
                    },
                    "& .MuiButton-root": {
                      minWidth: 38,
                      minHeight: 38,
                      px: 0.75,
                    },
                    "& .MuiButton-startIcon": {
                      mx: { xs: 0, sm: undefined },
                      mr: { sm: 0.5 },
                    },
                  }}
                >
                  {!current.legacyHistorical &&
                    !current.inventoryManifestId &&
                    !groupIncomplete(current) && (
                      <Tooltip title={tr("复制任务")} describeChild>
                        <Button
                          size="small"
                          startIcon={<ContentCopyRounded />}
                          component={RouterLink}
                          to="/create"
                          state={{ copyTaskId: current.taskIndex }}
                          aria-label={tr("复制任务")}
                        >
                          <span className="action-caption">
                            {tr("复制任务")}
                          </span>
                        </Button>
                      </Tooltip>
                    )}
                  <Tooltip
                    describeChild
                    enterTouchDelay={0}
                    title={reportHint || tr("导出任务报告")}
                  >
                    <span
                      tabIndex={reportHint ? 0 : undefined}
                      style={{ display: "inline-flex" }}
                    >
                      <Button
                        size="small"
                        aria-label={
                          exporting ? tr("正在准备下载") : tr("导出任务报告")
                        }
                        startIcon={
                          exporting ? (
                            <CircularProgress size={16} color="inherit" />
                          ) : (
                            <DownloadRounded />
                          )
                        }
                        disabled={exporting || !reportAvailable(current)}
                        onClick={() => void exportReport()}
                      >
                        <span className="action-caption">
                          {exporting ? tr("正在准备下载") : tr("导出报告")}
                        </span>
                      </Button>
                    </span>
                  </Tooltip>
                  {canDeleteTask(current) && (
                    <>
                      <Divider
                        orientation="vertical"
                        sx={{ height: 18, mx: 0.5 }}
                      />
                      <Tooltip title={tr("删除任务")} describeChild>
                        <span>
                          <IconButton
                            color="error"
                            aria-label={tr("删除任务")}
                            disabled={
                              busy ||
                              (!!recoveryState &&
                                recoveryState.phase !== "completed")
                            }
                            onClick={() => onAction(current, "删除")}
                          >
                            <DeleteOutlineRounded fontSize="small" />
                          </IconButton>
                        </span>
                      </Tooltip>
                    </>
                  )}
                </Stack>
              </Stack>
            )}
          </TaskBandwidth>
          {view?.operationError && (
            <Alert severity="warning" sx={{ mb: 2 }}>
              {view.operationError}
            </Alert>
          )}
          {current.sharedCheckSkipped && (
            // Shown for the task's whole life: its success is no evidence
            // that every node read the same storage.
            <Alert
              severity="warning"
              sx={{ mb: 2 }}
              data-testid="task-shared-check-skipped"
            >
              <Typography variant="body2" fontWeight={600}>
                {tr("此任务跳过了共享目录校验")}
              </Typography>
              {current.direction === "OSS_TO_LOCAL"
                ? tr(
                    "若挂载不同，下载的文件可能分散到多个目录。即使任务成功，单个目录也可能缺少文件。",
                  )
                : tr(
                    "若挂载不同，即使任务成功，也可能漏传文件或上传错误的副本。",
                  )}
              <HelpDetails summary={tr("校验范围")}>
                {current.direction === "OSS_TO_LOCAL" && (
                  <div>{tr("每个节点只在自己的目录检查同名文件。")}</div>
                )}
                {tr(
                  "新增节点默认会预检。创建时跳过校验，所有节点在运行和接管时都不再校验。仅在添加节点时跳过，则只影响本次新增节点。",
                )}
              </HelpDetails>
            </Alert>
          )}
          {redirect && redirect.taskIndex === current.taskIndex && (
            <RecoveryDialog
              tasks={[redirect]}
              onClose={() => setRedirect(undefined)}
              onCreated={onRefresh}
            />
          )}
          {nodesOpen === current.taskIndex && (
            <TaskNodesDialog
              taskId={current.taskIndex}
              open={!!taskId}
              refreshMs={refreshMs}
              onClose={() => setNodesOpen(undefined)}
              onChanged={onRefresh}
            />
          )}
          <ErrorAlert error={view?.error || null} onRetry={onRefresh} />
          {partialShown && (
            <Alert severity="warning" sx={{ mb: 2 }}>
              {tr("任务信息不完整，请刷新或检查执行节点。")}
            </Alert>
          )}
          {comparison && (
            <TaskComparisonSummary summary={comparison} onClose={onClose} />
          )}
          {outcome && (
            <RecoveryOutcome
              summary={outcome}
              originalStatus={current.status}
              originalMessage={[attention?.message, ...errorLines]
                .filter(Boolean)
                .join(" ")}
              exceptionLink={
                current.failedObjectCount > 0
                  ? "/exceptions?taskId=" +
                    current.taskIndex +
                    "&type=" +
                    (local ? "local" : "oss")
                  : undefined
              }
            />
          )}
          {!outcome && errorLines.length > 0 && (
            <Alert
              severity="error"
              sx={{ mb: 2, overflowWrap: "anywhere" }}
              data-testid="task-runtime-alert"
            >
              {errorLines.map((line) => (
                <RuntimeMessageLine key={line} line={line} />
              ))}
            </Alert>
          )}
          {!outcome && attention?.message && (
            <Alert
              severity={attention.severity === "warning" ? "warning" : "error"}
              sx={{
                mb: 2,
                overflowWrap: "anywhere",
                alignItems: "flex-start",
                "& .MuiAlert-message": { flex: 1, minWidth: 0 },
              }}
              data-testid="task-attention"
            >
              <Stack
                direction={{ xs: "column", sm: "row" }}
                gap={0.75}
                alignItems={{ xs: "flex-start", sm: "center" }}
                justifyContent="space-between"
              >
                {sample ? (
                  <Tooltip describeChild title={attention.message}>
                    <Box tabIndex={0}>
                      <Typography variant="body2" fontWeight={600}>
                        {tr("{n} 个对象失败", {
                          n: formatNumber(sample.failed),
                        })}
                      </Typography>
                      <Typography variant="caption">
                        {sample.sampled === attentionCauses[0].count
                          ? tr("抽样的 {n} 条均为{reason}。", {
                              n: formatNumber(sample.sampled),
                              reason: attentionCauses[0].message,
                            })
                          : tr("抽样 {n} 条，{count} 条为{reason}。", {
                              n: formatNumber(sample.sampled),
                              count: formatNumber(attentionCauses[0].count),
                              reason: attentionCauses[0].message,
                            })}
                      </Typography>
                    </Box>
                  </Tooltip>
                ) : (
                  <Typography variant="body2" fontWeight={600}>
                    {attention.message}
                  </Typography>
                )}
                {redirectable && attention.code === "OBJECTS_FAILED" && (
                  <Box sx={{ flexShrink: 0 }}>
                    <ExportUnfinished
                      tasks={[current]}
                      disabled={redirectDisabled}
                    />
                  </Box>
                )}
              </Stack>
              {attention.code === "NODES_OFFLINE" &&
                offlineNodes.map((node) => (
                  <Typography
                    key={node.displayLabel}
                    variant="caption"
                    display="block"
                  >
                    {node.lastSeen
                      ? tr("{node} 最后连接于 {time}", {
                          node: node.displayLabel || "",
                          time: formatDate(node.lastSeen),
                        })
                      : node.notConnectedSince
                        ? tr("{node} 自 Master 启动（{time}）以来未连接", {
                            node: node.displayLabel || "",
                            time: formatDate(node.notConnectedSince),
                          })
                        : tr("{node} 的最后连接时间未知", {
                            node: node.displayLabel || "",
                          })}
                  </Typography>
                ))}
              {attention.code === "OBJECTS_FAILED" && (
                <>
                  {attentionCauses.slice(1).map((cause) => (
                    <Typography
                      key={cause.code}
                      variant="caption"
                      display="block"
                    >
                      {failureSummary?.truncated
                        ? // Counts of the sampled records, not of all objects.
                          tr("{count} 条：{message}", {
                            count: formatNumber(cause.count),
                            message: cause.message,
                          })
                        : tr("另有 {count} 个：{message}", {
                            count: formatNumber(cause.count),
                            message: cause.message,
                          })}
                    </Typography>
                  ))}
                  {!redirectable && (
                    <Typography variant="caption" display="block">
                      {tr("可在“异常记录”中查看失败对象并重试。")}
                    </Typography>
                  )}
                </>
              )}
            </Alert>
          )}
          <Paper
            variant="outlined"
            sx={{ p: { xs: 2, sm: 2.5 }, mb: 2, borderRadius: radii.inset }}
          >
            <Box
              component="dl"
              sx={{
                display: "grid",
                gridTemplateColumns: "minmax(52px,max-content) minmax(0,1fr)",
                m: 0,
                gap: 1.5,
                "& dt": {
                  color: "text.secondary",
                  typography: "caption",
                  alignSelf: "baseline",
                },
                "& dd": {
                  m: 0,
                  minWidth: 0,
                  overflowWrap: "anywhere",
                  alignSelf: "baseline",
                },
              }}
            >
              <dt>{tr("来源")}</dt>
              <dd>
                {endpoint(current, true)}
                {current.direction === "URL_TO_OSS" &&
                  attentionTask?.sourceEndpoint?.urls?.length > 0 && (
                    <HelpDetails summary={tr("清单详情")}>
                      <Box
                        component="pre"
                        sx={{
                          whiteSpace: "pre-wrap",
                          overflowWrap: "anywhere",
                          maxHeight: 240,
                          overflowY: "auto",
                        }}
                      >
                        {attentionTask?.sourceEndpoint.urls
                          .map(
                            (item: { url: string; key: string }) =>
                              item.url + "\t" + item.key,
                          )
                          .join("\n")}
                      </Box>
                    </HelpDetails>
                  )}
              </dd>
              <dt>{tr("目标")}</dt>
              <dd>{endpoint(current, false)}</dd>
            </Box>
            {current.filters?.length > 0 && (
              <Box
                sx={{
                  mt: 1.5,
                  pt: 1.25,
                  borderTop: "1px solid",
                  borderColor: "divider",
                }}
              >
                <HelpDetails summary={tr("对象筛选")}>
                  <RuleSummary rules={current.filters} />
                </HelpDetails>
              </Box>
            )}
          </Paper>
          {current.syncState && (
            <SyncSummary
              key={`sync-${current.taskIndex}`}
              id={current.taskIndex}
              state={current.syncState}
              active={current.status === "RUNNING"}
              generation={current.generation}
              disabled={busy || stopSubmitting || loadPartial || !!loadError}
              onRefresh={onRefresh}
            />
          )}
          {taskConflictPolicy(current) === "OVERWRITE_SIZE" && (
            <Alert severity="warning" sx={{ mb: 2 }}>
              {tr("大小相同就跳过，内容改动可能漏传。")}
            </Alert>
          )}
          <Stack
            direction="row"
            flexWrap="wrap"
            gap={1}
            alignItems="center"
            sx={{ mb: 2 }}
          >
            <Typography variant="h6">
              {outcome ? tr("原目标传输统计") : tr("传输统计")}
            </Typography>
            {comparisonLink && !compareAtTop && !showSkipNote && (
              <Button
                size="small"
                startIcon={<CompareArrowsRounded />}
                component={RouterLink}
                to={comparisonLink}
                onClick={onClose}
                aria-label={tr("比对源和目标")}
                sx={{ ml: "auto" }}
              >
                {compact && locale !== "zh-CN"
                  ? tr("比对")
                  : tr("比对源和目标")}
              </Button>
            )}
          </Stack>
          <TransferStatistics task={current} />
          <TransferHistory
            key={`${current.taskIndex}:${current.generation}`}
            points={attentionTask?.transferHistory}
            initialMinutes={attentionTask?.transferHistoryMinutes}
            result={
              current.status === "COMPLETED"
                ? {
                    written: Number(current.putObjectCount || 0),
                    skipped: Number(current.skippedObjectCount || 0),
                  }
                : undefined
            }
            taskId={current.taskIndex}
            generation={current.generation}
            active={
              current.status === "RUNNING" || current.status === "STOPPING"
            }
            refreshMs={refreshMs}
          />
          <ScanProgress activity={current.scanActivity} />
          {showSkipNote && (
            <SkippedNotCompared
              comparison={compareAtTop ? "" : comparisonLink}
            />
          )}
          {!outcome &&
            (current.failedObjectCount > 0 ||
              ["FAILED", "PARTIAL_FAILED"].includes(current.status)) &&
            (current.legacyHistorical ? (
              // A task converted from v4.0.x: its failed objects are only in
              // its task report, so the exception records would be empty.
              <Alert
                severity="info"
                data-testid="legacy-failures-note"
                sx={{ mb: 3 }}
              >
                {tr(
                  "该任务从 v4.0.x 转换而来，其失败对象不在异常记录中列出。请导出该任务的任务报告，在 file-results.csv 和 exception-details.csv 中查看。",
                )}
              </Alert>
            ) : (
              <Button
                component={RouterLink}
                to={`/exceptions?taskId=${current.taskIndex}&type=${local ? "local" : current.direction === "URL_TO_OSS" ? "url" : "oss"}`}
                onClick={onClose}
                color="warning"
                variant="outlined"
                endIcon={<ArrowForwardRounded />}
                sx={{ mb: 3 }}
              >
                {current.failedObjectCount > 0
                  ? tr("查看失败对象")
                  : tr("查看异常记录")}
              </Button>
            ))}
          <Divider sx={{ mb: 3 }} />
          <Typography variant="h6" sx={{ mb: 2 }}>
            {tr("执行信息")}
          </Typography>
          <Stack gap={2}>
            {[
              [
                tr("执行节点"),
                current.executionMembership ? (
                  <Stack
                    direction="row"
                    gap={1}
                    alignItems="flex-start"
                    justifyContent="space-between"
                  >
                    {Array.isArray(current.executionMembership.nodes) &&
                    current.executionMembership.nodes.length ? (
                      <TaskMembershipNodes
                        nodes={current.executionMembership.nodes}
                        nodeLabel={nodeLabel}
                      />
                    ) : (
                      <Typography
                        variant="body2"
                        sx={{ overflowWrap: "anywhere" }}
                      >
                        {workers(current, nodeLabel)}
                      </Typography>
                    )}
                    {current.status !== "COMPLETED" && (
                      <Button
                        size="small"
                        // Text aligns with the first node name.
                        sx={{ flexShrink: 0, mt: "-5px", mr: -1.5 }}
                        onClick={() => setNodesOpen(current.taskIndex)}
                      >
                        {tr("编辑节点")}
                      </Button>
                    )}
                  </Stack>
                ) : (
                  workers(current, nodeLabel)
                ),
              ],
              [
                tr("节点分发方式"),
                current.distributionMode === "balanced"
                  ? tr("均衡分发")
                  : tr("亲和分发"),
              ],
              [
                tr("分段下载"),
                // Only local destinations have the option; old tasks are auto.
                current.direction === "OSS_TO_LOCAL"
                  ? current.rangedDownload === "off"
                    ? tr("停用")
                    : tr("自动")
                  : null,
              ],
              [
                tr("共享目录校验"),
                current.sharedCheckSkipped ? tr("已跳过") : null,
              ],
              [tr("共享存储 ID"), current.storageId],
              [
                tr("当前速度"),
                currentSpeedText(current, formatBytes),
                speedHint(current),
              ],
              [tr("预计剩余"), etaText(current)],
              [
                tr("平均速度"),
                current.averageSpeedBytesPerSecond == null
                  ? "—"
                  : `${formatBytes(current.averageSpeedBytesPerSecond)}/s`,
              ],
              [
                tr("请求速率"),
                current.requestRates ? (
                  <TaskRequestRates rates={current.requestRates} />
                ) : null,
              ],
              [
                tr("创建时间"),
                current.createTime == null || current.createTime === ""
                  ? null
                  : formatDate(current.createTime),
              ],
              [
                tr("开始时间"),
                current.startTime == null || current.startTime === ""
                  ? null
                  : formatDate(current.startTime),
              ],
              [
                tr("结束时间"),
                current.endTime == null || current.endTime === ""
                  ? null
                  : formatDate(current.endTime),
              ],
              [tr("耗时"), current.duration],
              [tr("起始 Key"), current.startKey],
              [tr("结束 Key"), current.endKey],
              [tr("源对象 Key"), showMapping ? sourceObjectKey : null],
              [tr("源前缀"), showMapping ? sourcePrefix : null],
              [
                tr("目标命名"),
                showMapping
                  ? mappingLabel(
                      (current.keyMapping?.mode ||
                        "PRESERVE") as OssKeyMappingMode,
                      download,
                    ) || current.keyMapping?.mode
                  : null,
              ],
              [
                tr("目标前缀"),
                showMapping && current.keyMapping?.targetPrefix != null
                  ? JSON.stringify(current.keyMapping.targetPrefix)
                  : null,
              ],
              [
                download ? tr("目标相对路径") : tr("目标对象 Key"),
                showMapping
                  ? current.keyMapping?.targetKey || current.targetRelativePath
                  : null,
              ],
              [
                sourceObjectKey ? tr("Key 映射") : tr("Key 示例"),
                // Keeping every key needs no example.
                showMapping &&
                current.keyMapping &&
                (sourceObjectKey || current.keyMapping.mode !== "PRESERVE")
                  ? mappingExample(
                      sourceObjectKey
                        ? "object"
                        : sourcePrefix
                          ? "prefix"
                          : "all",
                      sourceObjectKey || sourcePrefix || "",
                      current.keyMapping,
                    )
                  : null,
              ],
              [
                tr("修改时间晚于"),
                current.dateAfter == null || current.dateAfter === ""
                  ? null
                  : (formatFilterTime(current.dateAfter) ??
                    formatDate(current.dateAfter)),
              ],
              [
                tr("修改时间早于"),
                current.dateBefore == null || current.dateBefore === ""
                  ? null
                  : (formatFilterTime(current.dateBefore) ??
                    formatDate(current.dateBefore)),
              ],
              [
                tr("冲突策略"),
                conflictPolicyLabel(taskConflictPolicy(current) || "SKIP"),
              ],
            ]
              .filter(([, value]) => value != null && value !== "")
              .map(([label, value, hint]) => (
                <Box
                  key={label}
                  sx={{
                    display: "grid",
                    // A table value needs the full width on a phone, so its
                    // label moves above it.
                    gridTemplateColumns: isValidElement(value)
                      ? { xs: "minmax(0, 1fr)", sm: "105px minmax(0, 1fr)" }
                      : "105px minmax(0, 1fr)",
                    gap: isValidElement(value) ? { xs: 0.75, sm: 2 } : 2,
                  }}
                >
                  <Typography
                    variant="body2"
                    color="text.secondary"
                    title={typeof hint === "string" ? hint : undefined}
                  >
                    {label}
                  </Typography>
                  {isValidElement(value) ? (
                    value
                  ) : (
                    <Typography
                      variant="body2"
                      sx={{ overflowWrap: "anywhere", whiteSpace: "pre-wrap" }}
                    >
                      {String(value)}
                    </Typography>
                  )}
                </Box>
              ))}
          </Stack>
          {(local || current.ossTaskGroup) && (
            <>
              <Divider sx={{ my: 3 }} />
              <Box
                ref={attachChildrenRegion}
                data-testid="task-children-region"
              >
                <Stack
                  direction="row"
                  justifyContent="space-between"
                  alignItems="center"
                  spacing={1}
                  sx={{ mb: 2 }}
                >
                  <Typography variant="h6">{tr("子任务")}</Typography>
                  <ToggleButtonGroup
                    value={childView}
                    exclusive
                    size="small"
                    aria-label={tr("子任务筛选")}
                    onChange={(_, value: ChildView | null) => {
                      if (value)
                        setChildrenFilter({ parentId: taskId, view: value });
                    }}
                  >
                    <ToggleButton value="all">{tr("全部")}</ToggleButton>
                    <ToggleButton value="active">{tr("进行中")}</ToggleButton>
                  </ToggleButtonGroup>
                </Stack>
                {view?.shardsLoading ? (
                  <Stack
                    direction="row"
                    alignItems="center"
                    gap={1}
                    role="status"
                  >
                    <CircularProgress size={16} />
                    <Typography variant="body2" color="text.secondary">
                      {tr("正在加载子任务…")}
                    </Typography>
                  </Stack>
                ) : shards.length === 0 ? (
                  view?.shardsComplete ? (
                    <Typography variant="body2" color="text.secondary">
                      {childView === "active"
                        ? tr("暂无进行中的子任务")
                        : view?.childrenTotal
                          ? tr("此范围暂无子任务")
                          : tr("尚未生成子任务")}
                    </Typography>
                  ) : null
                ) : (
                  <Stack gap={0.5}>
                    {shards.map((shard: any, index: number) => (
                      <Paper
                        variant="outlined"
                        key={subtaskIdentity(shard)}
                        ref={observeChildRow}
                        data-child-offset={children.pageOffset(shard)}
                        sx={{
                          overflow: "hidden",
                          borderRadius: groupedCardRadius(index, shards.length),
                        }}
                      >
                        <ButtonBase
                          aria-label={tr("查看子任务 {value1}-{value2}", {
                            value1: current.taskIndex,
                            value2: shard.subtaskNumber,
                          })}
                          data-child-id={`${current.taskIndex}-${shard.subtaskNumber}`}
                          data-child-node={subtaskNode(shard)}
                          data-child-priority={
                            childView === "active"
                              ? activeSubtaskPriority(shard)
                              : allSubtaskPriority(shard)
                          }
                          onClick={() =>
                            onSelectChild(
                              `${current.taskIndex}-${shard.subtaskNumber}`,
                              subtaskNode(shard),
                            )
                          }
                          sx={{
                            p: 2,
                            width: "100%",
                            textAlign: "left",
                            display: "flex",
                            gap: 1.5,
                            justifyContent: "space-between",
                            "&:hover": { bgcolor: "action.hover" },
                            "&.Mui-focusVisible": {
                              bgcolor: "action.focus",
                              outline: "2px solid",
                              outlineColor: "primary.main",
                              outlineOffset: -2,
                            },
                          }}
                        >
                          <Box sx={{ minWidth: 0, flex: 1 }}>
                            <Stack
                              direction="row"
                              justifyContent="space-between"
                              gap={1}
                            >
                              <Typography
                                variant="body2"
                                sx={{ overflowWrap: "anywhere" }}
                              >
                                {tr("子任务 #")}
                                {current.taskIndex}-{shard.subtaskNumber} ·{" "}
                                {taskNodeLabels(shard, nodeLabel)}
                              </Typography>
                              <StatusChip status={shard.status} />
                            </Stack>
                            <SubtaskProgress task={shard} />
                          </Box>
                          <ArrowForwardRounded
                            sx={{ fontSize: 18, color: "text.secondary" }}
                          />
                        </ButtonBase>
                      </Paper>
                    ))}
                  </Stack>
                )}
                {(pageData || children.error) && (
                  <Box
                    ref={attachMore}
                    data-testid="task-children-more"
                    sx={{ pt: 2, minHeight: 32, textAlign: "center" }}
                  >
                    {children.error ? (
                      <ErrorAlert
                        error={children.error}
                        onRetry={children.retry}
                      />
                    ) : children.loadingMore ? (
                      <CircularProgress size={18} />
                    ) : pageData?.hasMore ? (
                      <Typography variant="caption" color="text.secondary">
                        {tr("向下滚动加载更多")}
                      </Typography>
                    ) : shards.length > 0 ? (
                      <Typography variant="caption" color="text.secondary">
                        {tr("已加载全部 {count} 个子任务", {
                          count: shards.length,
                        })}
                      </Typography>
                    ) : null}
                  </Box>
                )}
              </Box>
            </>
          )}
        </Box>
      )}
      <ScrollJumpButtons
        containerRef={paperRef}
        regionRef={childrenRegion}
        enabled={!!taskId && !childId && pageVisible && shards.length > 0}
        regionKey={`${taskId}:${childView}`}
      />
    </Drawer>
  );
}
export default function TasksPage({
  overview = false,
}: {
  overview?: boolean;
}) {
  const { locale } = useI18n();
  const notify = useNotify();
  const recovery = useTaskRecovery();
  const { refreshMs, refreshSeconds } = useRefreshPreference();
  const { data, loading, error, refresh } = useApi(
    "/api/master/status",
    refreshMs,
    true,
  );
  const [historyTasks, setHistoryTasks] = useState<Task[] | null>(null);
  const [historyCursor, setHistoryCursor] = useState<number | null>();
  const [historyLoading, setHistoryLoading] = useState(false);
  const [historyError, setHistoryError] = useState<string | null>(null);
  const historyRequest = useRef<AbortController | null>(null);
  useEffect(() => () => historyRequest.current?.abort(), []);
  const mergeTasks = (older: Task[], newer: Task[]) => [
    ...new Map(
      [...older, ...newer].map((task) => [task.taskIndex, task]),
    ).values(),
  ];
  useEffect(() => {
    if (data?.tasks)
      setHistoryTasks((previous) =>
        previous === null ? null : mergeTasks(previous, data.tasks),
      );
  }, [data]);
  const nextHistoryCursor =
    historyCursor === undefined ? data?.nextBeforeId : historyCursor;
  async function loadEarlierTasks() {
    if (!nextHistoryCursor || historyRequest.current) return;
    const controller = new AbortController();
    historyRequest.current = controller;
    setHistoryLoading(true);
    setHistoryError(null);
    try {
      const next = await api<{ tasks: Task[]; nextBeforeId?: number }>(
        `/api/master/status?beforeId=${nextHistoryCursor}&limit=1000`,
        { signal: controller.signal },
      );
      setHistoryTasks((previous) =>
        mergeTasks(mergeTasks(previous ?? [], data?.tasks ?? []), next.tasks),
      );
      setHistoryCursor(next.nextBeforeId ?? null);
    } catch (cause) {
      if (!controller.signal.aborted)
        setHistoryError(
          cause instanceof Error ? cause.message : tr("加载失败"),
        );
    } finally {
      historyRequest.current = null;
      if (!controller.signal.aborted) setHistoryLoading(false);
    }
  }
  const health = useWorkerStatus();
  const nodeLabel = useNodeLabels();
  const nodeHealth = useApi("/api/master/local-nodes", refreshMs);
  const registry = health.registry;
  const [query, setQuery] = useState("");
  const [status, setStatus] = useState("");
  const [direction, setDirection] = useState("");
  const [worker, setWorker] = useState("");
  const [selected, setSelected] = useState<number[]>([]);
  const selectedSet = useMemo(() => new Set(selected), [selected]);
  const [page, setPage] = useState(0);
  const [pageSize, setPageSize] = useState(() =>
    savedPageSize("oss-transfer-task-page-size"),
  );
  const [searchParams, setSearchParams] = useSearchParams();
  const childId = searchParams.get("childTaskId") || undefined;
  const childNode = searchParams.get("childNode") || undefined;
  const setChildId = (id?: string, node?: string) => {
    setSearchParams((current) => {
      const next = new URLSearchParams(current);
      if (id) next.set("childTaskId", id);
      else next.delete("childTaskId");
      if (id && node) next.set("childNode", node);
      else next.delete("childNode");
      return next;
    });
  };
  const requestedId = Number(searchParams.get("taskId"));
  const linkedTask =
    data?.tasks?.find((task: Task) => task.taskIndex === requestedId) ||
    data?.tasks?.find(
      (task: Task) =>
        task.ossTaskGroup && task.childTaskIds?.includes(requestedId),
    );
  const detailId =
    Number.isSafeInteger(requestedId) && requestedId > 0
      ? (linkedTask?.taskIndex ?? requestedId)
      : undefined;
  // A finished transfer can still have a comparison in progress. Reuse
  // the existing detail request, leaving idle completed tasks unpolled.
  const [watchComparison, setWatchComparison] = useState<number>();
  const detailFinished =
    linkedTask &&
    ["COMPLETED", "FAILED", "STOPPED", "PARTIAL_FAILED"].includes(
      linkedTask.status,
    );
  const detailSnapshot = useApi<{ data: Task }>(
    detailId !== undefined ? `/api/master/tasks/${detailId}` : null,
    detailFinished &&
      watchComparison !== detailId &&
      !linkedTask.failedObjectCount &&
      !linkedTask.recoverySummary
      ? 0
      : refreshMs,
  );
  // The last detail request may have started just before the status poll
  // observed completion. Fetch the durable end point once before going idle.
  const finishedRun = detailFinished
    ? `${detailId}:${linkedTask.generation}:${linkedTask.status}`
    : undefined;
  const reconciledRun = useRef<string | undefined>(undefined);
  const snapshot = detailSnapshot.data?.data;
  const runningComparison =
    snapshot?.taskIndex === detailId &&
    snapshot?.comparisonSummary?.state === "RUNNING";
  useEffect(() => {
    setWatchComparison(runningComparison ? detailId : undefined);
  }, [detailId, runningComparison]);
  const refreshDetail = detailSnapshot.refresh;
  useEffect(() => {
    if (!finishedRun) {
      reconciledRun.current = undefined;
      return;
    }
    if (!snapshot || reconciledRun.current === finishedRun) return;
    reconciledRun.current = finishedRun;
    if (
      snapshot.status !== linkedTask?.status ||
      (snapshot.generation != null &&
        linkedTask?.generation != null &&
        snapshot.generation !== linkedTask.generation)
    )
      void refreshDetail();
  }, [
    finishedRun,
    snapshot,
    linkedTask?.status,
    linkedTask?.generation,
    refreshDetail,
  ]);
  useEffect(() => {
    const task = detailSnapshot.data?.data;
    if (task && !linkedTask)
      setHistoryTasks((previous) =>
        previous === null ? null : mergeTasks(previous, [task]),
      );
  }, [detailSnapshot.data, linkedTask]);
  useEffect(() => {
    if (detailId === undefined || detailId === requestedId) return;
    setSearchParams(
      (current) => {
        const next = new URLSearchParams(current);
        next.set("taskId", String(detailId));
        return next;
      },
      { replace: true },
    );
  }, [detailId, requestedId, setSearchParams]);
  const setDetailId = (id: number | undefined) => {
    setSearchParams((current) => {
      const next = new URLSearchParams(current);
      next.delete("childTaskId");
      next.delete("childNode");
      if (id === undefined) {
        next.delete("taskId");
        next.delete("creationId");
      } else next.set("taskId", String(id));
      return next;
    });
  };
  const [operation, setOperation] = useState("");
  const [operationOpen, setOperationOpen] = useState(false);
  const [confirmationTasks, setConfirmationTasks] = useState<Task[]>([]);
  const [busy, setBusy] = useState(false);
  const [stopSubmittingIds, setStopSubmittingIds] = useState<number[]>([]);
  const [actionResult, setActionResult] = useState("");
  const [actionFailed, setActionFailed] = useState(false);
  const [actionIssues, setActionIssues] = useState<
    { taskIds: number[]; message: string }[]
  >([]);
  const [batchProgress, setBatchProgress] = useState<BatchProgress | null>(
    null,
  );
  const actionInFlight = useRef(false);
  const tasks: Task[] = useMemo(
    () => mergeTasks(historyTasks ?? [], data?.tasks ?? []),
    [historyTasks, data],
  );
  const stateOptions = parentTaskFilterStates(tasks, status);
  const workerOptions = useMemo(() => {
    const nodes = new Map<string, string>();
    const registered = registry.data?.data?.nodes ?? [];
    for (const node of registered) {
      nodes.set(node.address, nodeLabel(node.address, node));
    }
    for (const task of tasks) {
      for (const address of taskWorkers(task)) {
        if (!nodes.has(address))
          nodes.set(
            address,
            nodeLabel(
              address,
              task.executionNodes?.find(
                (node: any) => node.address === address,
              ),
            ),
          );
      }
    }
    if (worker && !nodes.has(worker)) nodes.set(worker, nodeLabel(worker));
    return [...nodes.entries()].sort((a, b) =>
      a[1].localeCompare(b[1], locale),
    );
  }, [registry.data, tasks, worker, locale, nodeLabel]);
  // A newly accepted plan may appear in the detail response before the
  // next list refresh. Never carry it over to a different run.
  const detailTask =
    linkedTask &&
    !linkedTask.recoverySummary &&
    snapshot?.recoverySummary &&
    linkedTask.taskIndex === snapshot.taskIndex &&
    linkedTask.generation === snapshot.generation &&
    linkedTask.status === snapshot.status
      ? { ...linkedTask, recoverySummary: snapshot.recoverySummary }
      : linkedTask || snapshot;
  // useApi retains the previous response on refresh failure. Never attribute
  // a result to a new generation, or use a cached list/history row as proof.
  const comparisonPending =
    !!detailSnapshot.error ||
    !!error ||
    (!snapshot && detailSnapshot.loading) ||
    !!(
      snapshot &&
      (snapshot.taskIndex !== detailId ||
        snapshot.status !== detailTask?.status ||
        (detailTask?.generation != null &&
          snapshot.generation !== detailTask.generation))
    );
  const comparison =
    !comparisonPending &&
    snapshot &&
    detailTask &&
    !snapshot.partial &&
    !snapshot.syncState &&
    snapshot.scanComplete !== false &&
    reportAvailable(detailTask) &&
    taskComparisonLink(detailTask) &&
    validComparison(snapshot.comparisonSummary, detailTask)
      ? snapshot.comparisonSummary
      : undefined;
  const actionCandidates = detailTask ? mergeTasks(tasks, [detailTask]) : tasks;
  const filtered = useMemo(
    () =>
      tasks
        .filter(
          (t) =>
            (!status || taskStatusGroup(displayStatus(t)) === status) &&
            (!direction || (t.direction || "OSS_TO_OSS") === direction) &&
            (!worker || taskWorkers(t).includes(worker)) &&
            (!query ||
              `${t.taskIndex} ${endpoint(t, true)} ${endpoint(t, false)} ${workers(t, nodeLabel)} ${t.storageId || ""}`
                .toLowerCase()
                .includes(query.toLowerCase())),
        )
        .sort((a, b) => b.taskIndex - a.taskIndex),
    [tasks, query, status, direction, worker, locale, nodeLabel],
  );
  useEffect(() => {
    setPage(0);
    setSelected([]);
  }, [query, status, direction, worker]);
  useEffect(() => {
    if (data) {
      const available = new Set(tasks.map((task) => task.taskIndex));
      setSelected((s) => s.filter((id) => available.has(id)));
      setPage((p) =>
        Math.min(p, Math.max(0, Math.ceil(filtered.length / pageSize) - 1)),
      );
    }
  }, [data, tasks, filtered.length, pageSize]);
  const shown = overview
    ? filtered.slice(0, 5)
    : filtered.slice(page * pageSize, (page + 1) * pageSize);
  const chosen = tasks.filter((t) => selectedSet.has(t.taskIndex));
  const [redirectBatch, setRedirectBatch] = useState<Task[]>();
  const [compareBatch, setCompareBatch] = useState<number[]>();
  const batchRedirect =
    chosen.length > 0 &&
    chosen.length <= 128 &&
    chosen.length === selected.length &&
    chosen.every((row) => canRedirect(row) && reportAvailable(row));
  const redirectBusy =
    busy || chosen.some((t) => !!recovery.states[t.taskIndex]);
  const openOperation = (next: string, ids: number[] | null) => {
    if (actionInFlight.current) return;
    if (
      (next === "启动" || next === "继续传输") &&
      (ids ?? chosen.map((task) => task.taskIndex)).some(
        (id) => recovery.states[id],
      )
    )
      return;
    const idSet = ids ? new Set(ids) : null;
    setBatchProgress(null);
    setConfirmationTasks(
      ids === null
        ? chosen
        : actionCandidates.filter((task) => idSet?.has(task.taskIndex)),
    );
    setOperation(next);
    setOperationOpen(true);
  };
  const canStart =
    chosen.length > 0 &&
    chosen.every(
      (task) => canStartTask(task) && !recovery.states[task.taskIndex],
    );
  const canStop = chosen.length > 0 && chosen.every(canStopTask);
  const canResume =
    chosen.length > 0 &&
    chosen.every(
      (task) => canResumeTask(task) && !recovery.states[task.taskIndex],
    );
  const canDelete = chosen.length > 0 && chosen.every(canDeleteTask);
  const offline = Object.values(health.data?.workers || {}).filter(
    (w: any) => w.success === false || w.error || w.reachable === false,
  );
  const missingNodes = (nodeHealth.data?.data?.nodes || []).some(
    (n: any) =>
      !n.reachable ||
      (health.data && !health.data.workers?.[n.executionNodeIp]),
  );
  const toggle = (id: number) =>
    setSelected((s) =>
      s.includes(id) ? s.filter((i) => i !== id) : [...s, id],
    );
  // The dialog stays open while rows refresh: count from their latest sample.
  const stopInFlight =
    operation === "停止"
      ? inFlightAtStop(
          confirmationTasks.map(
            (task) =>
              actionCandidates.find(
                (latest) => latest.taskIndex === task.taskIndex,
              ) ?? task,
          ),
        )
      : undefined;
  async function execute() {
    if (!confirmationTasks.length || actionInFlight.current) return;
    const recovering = operation === "启动" || operation === "继续传输";
    const stopping = operation === "停止";
    const submittedTasks = confirmationTasks;
    const snapshots = new Map(
      submittedTasks.map((task) => [task.taskIndex, task]),
    );
    if (recovering && !recovery.begin([...snapshots.keys()])) return;
    actionInFlight.current = true;
    setBusy(true);
    setActionResult(stopping ? tr("正在提交停止请求…") : "");
    setActionFailed(false);
    setActionIssues([]);
    if (stopping) {
      setStopSubmittingIds([...snapshots.keys()]);
      setOperationOpen(false);
    }
    const issues: { taskIds: number[]; message: string }[] = [];
    const sent = new Set<number>();
    try {
      const ids = (local: boolean) =>
        submittedTasks
          .filter((task) => isLocal(task) === local)
          .map((task) => task.taskIndex);
      const requests =
        operation === "启动"
          ? [{ path: "/api/master/start", taskIds: ids(false) }]
          : operation === "停止"
            ? [
                { path: "/api/master/stop", taskIds: ids(false) },
                {
                  path: "/api/master/local-transfers/stop",
                  taskIds: ids(true),
                },
              ]
            : operation === "继续传输"
              ? [
                  { path: "/api/master/resume", taskIds: ids(false) },
                  {
                    path: "/api/master/local-transfers/resume",
                    taskIds: ids(true),
                  },
                ]
              : [{ path: "/api/master/clear", taskIds: [...snapshots.keys()] }];
      const result = await runTaskBatches(requests, {
        isCurrent: recovery.isCurrent,
        onProgress: (progress) => {
          if (recovery.isCurrent()) setBatchProgress(progress);
        },
        prepare: async (taskIds) => {
          if (!recovering) return {};
          const expectedGenerations: Record<number, number> = {};
          for (const id of taskIds) {
            const generation =
              snapshots.get(id)?.generation ??
              (await api<{ data: Task }>(`/api/master/tasks/${id}`)).data
                .generation;
            if (!recovery.isCurrent()) return {};
            if (!Number.isSafeInteger(generation) || generation <= 0)
              throw new Error(
                tr("无法确认任务 #{id} 的当前状态，请刷新后重试。", { id }),
              );
            expectedGenerations[id] = generation;
          }
          return { expectedGenerations };
        },
        onResult: (detail, taskIds, body) => {
          taskIds.forEach((id) => sent.add(id));
          const entries = Array.isArray(detail.details) ? detail.details : [];
          const byId = new Map<number, any>(
            entries.map((item: any) => [item.taskId, item]),
          );
          if (recovering)
            recovery.settle(
              taskIds.map((id) => {
                const item = byId.get(id);
                const expected = (
                  body.expectedGenerations as Record<number, number> | undefined
                )?.[id];
                if (item?.success === false || item?.error)
                  return { id, phase: "release" as const };
                if (
                  item?.success === true ||
                  (!entries.length &&
                    !detail.partial &&
                    !Number(detail.failed) &&
                    Number(detail.accepted ?? 0) +
                      Number(detail.ignored ?? 0) ===
                      taskIds.length)
                )
                  return {
                    id,
                    phase: "accepted" as const,
                    generation:
                      item?.generation ??
                      (expected
                        ? expected + (Number(detail.ignored) > 0 ? 0 : 1)
                        : undefined),
                  };
                return { id, phase: "checking" as const, generation: expected };
              }),
            );
          for (const item of entries) {
            if (item?.success === false || item?.error)
              issues.push({
                taskIds: Number.isSafeInteger(item.taskId)
                  ? [item.taskId]
                  : taskIds,
                message: item.message || item.error || tr("请求失败"),
              });
          }
          const unavailable = [
            ...new Set<string>([
              ...(detail.unreachableWorkers || []),
              ...(detail.failedWorkers || []),
            ]),
          ];
          if (unavailable.length)
            issues.push({
              taskIds,
              message: tr("未响应节点：{value1}", {
                value1: unavailable
                  .map((id) => nodeLabel(id, detail.nodeDisplays?.[id]))
                  .join("、"),
              }),
            });
          if (
            (detail.partial || Number(detail.failed) > 0) &&
            !entries.some((item: any) => item?.success === false || item?.error)
          )
            issues.push({
              taskIds,
              message:
                detail.message || tr("部分操作未完成，详见列表上方的结果。"),
            });
        },
        onError: (error, taskIds, submitted) => {
          if (submitted) taskIds.forEach((id) => sent.add(id));
          if (recovering)
            recovery.settle(
              taskIds.map((id) => ({
                id,
                phase:
                  !submitted ||
                  (error instanceof ApiError &&
                    error.status >= 400 &&
                    error.status < 500 &&
                    error.status !== 408)
                    ? "release"
                    : "checking",
                generation: snapshots.get(id)?.generation,
              })),
            );
        },
      });
      if (recovering)
        recovery.settle(
          result.unsubmittedIds.map((id) => ({ id, phase: "release" })),
        );
      if (!recovery.isCurrent()) return;
      issues.push(...result.issues);
      setOperationOpen(false);
      const successful = new Set(result.successfulIds);
      setSelected((previous) => previous.filter((id) => !successful.has(id)));
      if (operation === "删除") {
        if (detailId !== undefined && successful.has(detailId))
          setDetailId(undefined);
        setHistoryTasks(
          (previous) =>
            previous?.filter((task) => !successful.has(task.taskIndex)) ?? null,
        );
      }
      const refreshed = Promise.allSettled([
        refresh(),
        detailSnapshot.refresh(),
      ]);
      setActionIssues(issues);
      const pending = result.progress.uncertain + result.progress.unsubmitted;
      const summary = tr(
        "已受理 {accepted}，忽略 {ignored}，失败 {failed}",
        result.progress,
      );
      if (issues.length || pending) {
        setActionFailed(true);
        setActionResult(
          issues.length
            ? tr("部分请求未完成：{value1}", { value1: issues[0].message })
            : tr("部分结果待确认，请刷新任务状态。"),
        );
        notify(tr("部分操作未完成，详见列表上方的结果。"), "warning");
      } else {
        setActionResult("");
        notify(
          tr("{value1}请求已提交{value2}。请以刷新后的任务状态为准。", {
            value1: tr(
              operation === "继续传输"
                ? recoveryLabel(submittedTasks)
                : operation,
            ),
            value2: `，${summary}`,
          }),
          "info",
        );
      }
      // Keep duplicate controls locked until the accepted STOPPING state has
      // been read, while leaving the page and detail drawer usable throughout.
      if (stopping) await refreshed;
    } catch (cause) {
      if (recovering)
        recovery.settle(
          submittedTasks.map((task) => ({
            id: task.taskIndex,
            phase: sent.has(task.taskIndex) ? "checking" : "release",
          })),
        );
      if (!recovery.isCurrent()) return;
      const message = cause instanceof Error ? cause.message : String(cause);
      setOperationOpen(false);
      setActionResult(message);
      setActionFailed(true);
      notify(message, "error");
    } finally {
      actionInFlight.current = false;
      setBusy(false);
      setStopSubmittingIds([]);
    }
  }
  const renderBatchProgress = () =>
    batchProgress && (
      <Stack spacing={1} sx={{ mt: 2 }} aria-label={tr("批量操作进度")}>
        <Typography variant="body2">
          {tr("已处理 {done} / {total}", {
            done: batchProgress.processed,
            total: batchProgress.total,
          })}
        </Typography>
        {busy && batchProgress.total > 1 && (
          <LinearProgress
            variant="determinate"
            value={(batchProgress.processed / batchProgress.total) * 100}
          />
        )}
        <Typography variant="caption">
          {tr(
            "已受理 {accepted}，忽略 {ignored}，失败 {failed}",
            batchProgress,
          )}
        </Typography>
        {(batchProgress.uncertain > 0 ||
          (!busy && batchProgress.unsubmitted > 0)) && (
          <Typography variant="caption">
            {tr("待确认 {uncertain}，未提交 {unsubmitted}", batchProgress)}
          </Typography>
        )}
      </Stack>
    );
  const rowRoute = (task: Task) => (
    <Stack spacing={0.5} sx={{ minWidth: 0 }}>
      <Typography
        variant="body2"
        sx={{ fontWeight: 500, overflowWrap: "anywhere" }}
      >
        {endpoint(task, true)}
      </Typography>
      <Stack direction="row" gap={0.7} alignItems="center">
        <EastRounded sx={{ fontSize: 14, color: "text.secondary" }} />
        <Typography
          variant="caption"
          color="text.secondary"
          sx={{ overflowWrap: "anywhere" }}
        >
          {endpoint(task, false)}
        </Typography>
      </Stack>
    </Stack>
  );
  const rowProgress = (task: Task) => {
    const summary = task.recoverySummary;
    if (summary) {
      const total = Number(task.listObjectCount);
      const processed = Math.min(
        total,
        Number(task.putObjectCount || 0) +
          Number(task.skippedObjectCount || 0) +
          summary.written,
      );
      const done = summary.status === "RECOVERED";
      const percent =
        total > 0 ? Math.min(done ? 100 : 99.9, (processed * 100) / total) : 0;
      return (
        <Box data-testid="recovery-progress" sx={{ minWidth: 120 }}>
          <Stack direction="row" justifyContent="space-between" gap={1}>
            <Typography variant="caption" color="text.secondary">
              {formatNumber(processed)} / {formatNumber(total)}
            </Typography>
            <Typography variant="caption">{Math.floor(percent)}%</Typography>
          </Stack>
          <LinearProgress
            variant="determinate"
            color={
              done
                ? "success"
                : summary.status === "RECOVERING"
                  ? "primary"
                  : "warning"
            }
            value={percent}
            sx={{
              height: 4,
              borderRadius: radii.pill,
              mt: 0.7,
              bgcolor: "action.hover",
            }}
          />
        </Box>
      );
    }
    if (task.syncState?.ready && task.status === "RUNNING") {
      return (
        <Box data-testid="sync-volume">
          <Typography variant="body2">
            {formatBytes(task.putObjectSize)}
          </Typography>
          <Typography variant="caption" color="text.secondary">
            {tr("待处理 {n}", { n: formatNumber(task.syncState.pending) })}
          </Typography>
          <TaskPace task={task} />
        </Box>
      );
    }
    const shown = progressLabel(task);
    const countsCurrent = shown.count <= shown.found;
    const complete = scanFinished(task) && countsCurrent;
    const scanning = ["RUNNING", "LIST_DONE"].includes(task.status);
    const percent = complete ? shown.percent : 0;
    const unreported = unreportedNodeNames(task);
    // What a running scan reports, behind its "扫描中" label.
    const scanTips =
      !complete && countsCurrent && scanning && task.status !== "PENDING"
        ? scanListTips(task.scanActivity)
        : [];
    // A PARTIAL sample is a lower bound: say which nodes it leaves out.
    const tips = [
      countsCurrent ? shown.breakdown : "",
      shown.byBytes && countsCurrent
        ? task.skippedObjectCount > 0
          ? tr("已迁移 {transferred} 个对象 · 已跳过 {skipped} 个对象", {
              transferred: formatNumber(task.putObjectCount),
              skipped: formatNumber(task.skippedObjectCount),
            })
          : tr("{value1} 个对象", {
              value1: `${formatNumber(shown.count)} / ${formatNumber(shown.found)}`,
            })
        : "",
      unreported
        ? tr(
            "执行节点 {nodes} 暂未上报实时进度：已迁移数据不含其正在传输的部分，速度暂时未知。",
            { nodes: unreported },
          )
        : "",
    ].filter(Boolean);
    return (
      <Box sx={{ minWidth: 120 }}>
        <Stack direction="row" justifyContent="space-between" gap={1}>
          <Tooltip
            title={
              tips.length ? tips.map((tip) => <Box key={tip}>{tip}</Box>) : ""
            }
          >
            <Typography variant="caption" color="text.secondary">
              {!countsCurrent
                ? tr("{value1} 已迁移", {
                    value1: formatNumber(task.putObjectCount),
                  })
                : shown.ratio}
            </Typography>
          </Tooltip>
          <Tooltip
            title={
              scanTips.length
                ? scanTips.map((tip) => <Box key={tip}>{tip}</Box>)
                : ""
            }
          >
            <Typography
              variant="caption"
              data-testid="task-scan-label"
              sx={{ whiteSpace: "nowrap" }}
            >
              {complete
                ? `${Math.floor(percent)}%`
                : !countsCurrent
                  ? tr("统计更新中")
                  : task.status === "PENDING"
                    ? tr("待扫描")
                    : scanning
                      ? tr("扫描中")
                      : tr("扫描未完成")}
            </Typography>
          </Tooltip>
        </Stack>
        <LinearProgress
          variant={!complete && scanning ? "indeterminate" : "determinate"}
          value={percent}
          color={
            task.failedObjectCount > 0
              ? "warning"
              : task.status === "COMPLETED"
                ? "success"
                : "primary"
          }
          sx={{
            height: 4,
            borderRadius: radii.pill,
            mt: 0.7,
            bgcolor: "action.hover",
          }}
        />
        <TaskPace task={task} />
      </Box>
    );
  };
  return (
    <>
      <PageHeader
        title={overview ? tr("迁移概览") : tr("迁移任务")}
        action={
          <Stack
            direction="row"
            gap={1}
            alignItems="center"
            justifyContent="space-between"
            sx={{ minWidth: 0 }}
          >
            <RefreshControls
              refreshLabel={tr("刷新任务")}
              onRefresh={() =>
                Promise.all([
                  refresh(),
                  health.refresh(),
                  registry.refresh(),
                  nodeHealth.refresh(),
                ])
              }
              loading={
                loading ||
                health.loading ||
                registry.loading ||
                nodeHealth.loading
              }
            />
            <Button
              component={RouterLink}
              to="/create"
              variant="contained"
              sx={{
                px: { xs: 1.5, sm: 2.5 },
                lineHeight: 1.35,
                minHeight: 42,
                "@media(max-width:400px)": {
                  "& .MuiButton-startIcon": { display: "none" },
                },
              }}
              startIcon={<AddRounded />}
            >
              {tr("创建迁移")}
            </Button>
          </Stack>
        }
      />
      <ErrorAlert error={error} onRetry={refresh} />
      {!overview && (data?.truncated || nextHistoryCursor) && (
        <Alert
          severity="info"
          action={
            nextHistoryCursor ? (
              <Button
                disabled={historyLoading}
                onClick={() => void loadEarlierTasks()}
              >
                {historyLoading ? tr("加载中") : tr("加载更早任务")}
              </Button>
            ) : undefined
          }
        >
          {tr("已加载 {count} 个任务。统计仅包含最近一页。", {
            count: formatNumber(tasks.length),
          })}
        </Alert>
      )}
      {overview && data?.truncated && (
        // The Master totals one page of the most recent tasks; older tasks
        // are not counted in the cards below.
        <Alert
          severity="info"
          data-testid="overview-truncated"
          sx={{ mb: 2 }}
          action={
            <Button component={RouterLink} to="/tasks" size="small">
              {tr("查看全部")}
            </Button>
          }
        >
          {tr("以下统计仅包含最近 {count} 个任务，更早的任务未计入。", {
            count: formatNumber(data.tasks?.length ?? 0),
          })}
        </Alert>
      )}
      <ErrorAlert
        error={historyError}
        onRetry={() => void loadEarlierTasks()}
      />
      {(health.error ||
        nodeHealth.error ||
        offline.length > 0 ||
        missingNodes) && (
        <Alert severity="warning" sx={{ mb: 2 }}>
          {tr("部分节点状态不可用，任务统计可能不完整。")}
          <Button component={RouterLink} to="/nodes" size="small">
            {tr("查看节点")}
          </Button>
        </Alert>
      )}
      <Metrics data={data} />
      {overview && (
        <Paper
          variant="outlined"
          sx={{
            p: { xs: 2, md: 2.5 },
            mb: 3,
            display: "flex",
            alignItems: "center",
            justifyContent: "space-between",
            gap: 1,
          }}
        >
          <Stack direction="row" alignItems="center" gap={2}>
            <Avatar
              sx={{
                width: 48,
                height: 48,
                bgcolor: "action.selected",
                color: "primary.main",
                borderRadius: radii.control,
              }}
            >
              <StorageRounded />
            </Avatar>
            <Typography variant="h6" sx={{ overflowWrap: "anywhere" }}>
              {tr("存储连接")}
            </Typography>
          </Stack>
          <Button
            component={RouterLink}
            to="/storage"
            aria-label={tr("管理存储连接")}
            sx={{ flexShrink: 0, px: 1 }}
            endIcon={<ArrowForwardRounded />}
          >
            {tr("管理")}
          </Button>
        </Paper>
      )}
      {actionResult && (
        <Alert
          variant="outlined"
          severity={actionFailed ? "warning" : "info"}
          icon={
            stopSubmittingIds.length > 0 ? (
              <CircularProgress size={20} color="inherit" />
            ) : undefined
          }
          onClose={busy ? undefined : () => setActionResult("")}
          sx={{
            mb: 2,
            bgcolor: "background.paper",
            "& .MuiAlert-message": { flex: 1 },
          }}
        >
          {actionResult}
          {(actionFailed || (busy && (batchProgress?.total ?? 0) > 1)) &&
            renderBatchProgress()}
          {actionIssues.length > 0 && (
            <Box component="details" sx={{ mt: 1 }}>
              <Box component="summary" sx={{ cursor: "pointer" }}>
                {tr("查看失败详情")}
              </Box>
              <Typography
                component="pre"
                variant="body2"
                sx={{
                  whiteSpace: "pre-wrap",
                  overflowWrap: "anywhere",
                  maxHeight: 240,
                  overflow: "auto",
                }}
              >
                {actionIssues
                  .map(
                    (issue) =>
                      `${issue.taskIds.map((id) => `#${id}`).join(", ")}: ${issue.message}`,
                  )
                  .join("\n")}
              </Typography>
            </Box>
          )}
        </Alert>
      )}
      <Paper
        variant="outlined"
        sx={{
          overflow: "hidden",
          borderRadius: radii.surface,
          containerType: "inline-size",
        }}
      >
        <Stack
          direction="row"
          alignItems="center"
          justifyContent="space-between"
          sx={{ px: { xs: 2, md: 3 }, py: 2.5 }}
        >
          <Stack direction="row" alignItems="center" gap={1.5}>
            <Typography variant="h6">
              {overview ? tr("最近任务") : tr("全部任务")}
            </Typography>
            <Chip
              size="small"
              label={formatNumber(filtered.length)}
              sx={{ height: 22, fontSize: 12 }}
            />
          </Stack>
          {overview && (
            <Button
              component={RouterLink}
              to="/tasks"
              size="small"
              endIcon={<ArrowForwardRounded />}
            >
              {tr("查看全部")}
            </Button>
          )}
        </Stack>
        {!overview && (
          <>
            <Box
              sx={{
                display: "grid",
                gridTemplateColumns: {
                  xs:
                    locale === "en-US"
                      ? "minmax(0,1fr)"
                      : "repeat(2, minmax(0,1fr))",
                  sm: "repeat(2, minmax(0, 1fr))",
                  lg: "minmax(200px, 1.6fr) 1fr 1fr 1fr",
                },
                gap: 1.5,
                px: { xs: 2, md: 3 },
                pb: 2.5,
              }}
            >
              <TextField
                placeholder={tr("搜索任务、存储桶或路径")}
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                sx={{ gridColumn: { xs: "1 / -1", sm: "auto" } }}
                slotProps={{
                  htmlInput: { "aria-label": tr("搜索任务") },
                  input: {
                    startAdornment: (
                      <InputAdornment position="start">
                        <SearchRounded fontSize="small" />
                      </InputAdornment>
                    ),
                  },
                }}
              />
              <SelectField
                label={tr("任务状态")}
                value={status}
                onChange={(e) => setStatus(e.target.value)}
              >
                <MenuItem value="">{tr("全部状态")}</MenuItem>
                {stateOptions.map((key) => (
                  <MenuItem key={key} value={key}>
                    {statusLabels[key]}
                  </MenuItem>
                ))}
              </SelectField>
              <SelectField
                label={tr("传输方向")}
                value={direction}
                onChange={(e) => setDirection(e.target.value)}
              >
                <MenuItem value="">{tr("全部方向")}</MenuItem>
                <MenuItem value="OSS_TO_OSS">OSS → OSS</MenuItem>
                <MenuItem value="URL_TO_OSS">URL → OSS</MenuItem>
                <MenuItem value="OSS_TO_LOCAL">{tr("OSS → 本地")}</MenuItem>
                <MenuItem value="LOCAL_TO_OSS">{tr("本地 → OSS")}</MenuItem>
              </SelectField>
              <SelectField
                label={tr("执行节点")}
                value={worker}
                onChange={(e) => setWorker(e.target.value)}
                sx={{ gridColumn: { xs: "1 / -1", sm: "auto" } }}
              >
                <MenuItem value="">{tr("全部节点")}</MenuItem>
                {workerOptions.map(([address, label]) => (
                  <MenuItem key={address} value={address}>
                    {label}
                  </MenuItem>
                ))}
              </SelectField>
            </Box>
            {selected.length > 0 && (
              <Stack
                direction="row"
                gap={1}
                flexWrap="wrap"
                alignItems="center"
                sx={{ p: 2, bgcolor: "action.selected" }}
              >
                <Typography variant="body2" sx={{ mr: 1 }}>
                  {tr("已选 {count} 项", {
                    count: formatNumber(selected.length),
                  })}
                </Typography>
                {filtered.some((task) => !selectedSet.has(task.taskIndex)) && (
                  <Button
                    size="small"
                    onClick={() =>
                      setSelected(filtered.map((task) => task.taskIndex))
                    }
                  >
                    {tr("选择全部 {value1} 个结果", {
                      value1: filtered.length,
                    })}
                  </Button>
                )}
                {[
                  ["启动", canStart, <PlayArrowRounded />],
                  ["停止", canStop, <PauseRounded />],
                  [
                    "继续传输",
                    canResume,
                    chosen.every((task) => task.status === "STOPPED") ? (
                      <PlayArrowRounded />
                    ) : (
                      <ReplayRounded />
                    ),
                  ],
                  ["删除", canDelete, <DeleteOutlineRounded />],
                ].map(([label, enabled, icon]) => (
                  <Tooltip
                    key={String(label)}
                    title={
                      enabled
                        ? label === "继续传输"
                          ? recoveryDescription(chosen)
                          : tr("{value1}选中任务", {
                              value1: tr(String(label)),
                            })
                        : label === "启动"
                          ? tr("请选择待启动的 OSS→OSS 任务")
                          : label === "停止"
                            ? tr("请选择待启动或运行中的任务")
                            : label === "继续传输"
                              ? tr("请选择已停止或失败的任务")
                              : tr("请选择未在运行的任务")
                    }
                  >
                    <span>
                      <Button
                        size="small"
                        startIcon={icon as any}
                        disabled={!enabled || busy}
                        onClick={() => openOperation(String(label), null)}
                      >
                        {tr(
                          label === "继续传输"
                            ? recoveryLabel(chosen)
                            : String(label),
                        )}
                      </Button>
                    </span>
                  </Tooltip>
                ))}
                <Button
                  size="small"
                  startIcon={<ChecklistRounded />}
                  disabled={busy || selected.length !== chosen.length}
                  onClick={() => setCompareBatch([...selected])}
                >
                  {tr("批量比对")}
                </Button>
                {batchRedirect && (
                  <>
                    <Button
                      size="small"
                      disabled={redirectBusy}
                      startIcon={<CompareArrowsRounded />}
                      onClick={() => setRedirectBatch(chosen)}
                    >
                      {tr("换目标补传")}
                    </Button>
                    <ExportUnfinished tasks={chosen} disabled={redirectBusy} />
                  </>
                )}
                <Button
                  size="small"
                  startIcon={<DownloadRounded />}
                  onClick={() =>
                    saveFile(
                      // A running scan's activity and what the speed counts
                      // are live state, not part of the task; Masters before
                      // them reject the fields on import.
                      JSON.stringify(
                        chosen.map((task) => ({
                          ...task,
                          scanActivity: undefined,
                          transferBasis: undefined,
                        })),
                        null,
                        2,
                      ),
                      "transfer-tasks.json",
                    )
                  }
                >
                  {tr("导出 JSON")}
                </Button>
                <Button size="small" onClick={() => setSelected([])}>
                  {tr("取消选择")}
                </Button>
              </Stack>
            )}
          </>
        )}
        {loading && !data ? (
          <LoadingState />
        ) : !shown.length ? (
          <>
            <EmptyState
              title={
                query || status || direction || worker
                  ? tr("没有匹配的任务")
                  : error
                    ? tr("任务加载失败")
                    : tr("暂无迁移任务")
              }
              description={
                query || status || direction || worker
                  ? tr("请调整筛选条件或搜索关键词。")
                  : error
                    ? tr("请检查连接后重试。")
                    : tr("先添加执行节点和存储连接，再创建迁移任务。")
              }
              action={
                !query && !status && !direction && !worker && !error ? (
                  <Button
                    component={RouterLink}
                    to="/create"
                    variant="contained"
                    startIcon={<AddRounded />}
                  >
                    {tr("创建迁移任务")}
                  </Button>
                ) : undefined
              }
            />
            {overview && !error && !data?.totalTasks && (
              <Box
                role="region"
                aria-label={tr("开始使用")}
                sx={{ maxWidth: 560, mx: "auto", px: 3, pb: 5 }}
              >
                <GettingStarted />
              </Box>
            )}
          </>
        ) : (
          <>
            <TableContainer
              sx={{
                display: "none",
                "@container (min-width: 900px)": { display: "block" },
              }}
            >
              <Table
                size="small"
                sx={{
                  tableLayout: "fixed",
                  "& .MuiTableCell-paddingCheckbox": {
                    width: 48,
                    px: 0,
                    textAlign: "center",
                  },
                  "@container (max-width: 1079px)": {
                    "& .MuiTableCell-root:not(.MuiTableCell-paddingCheckbox)": {
                      px: 1,
                    },
                  },
                }}
                aria-label={tr("迁移任务列表")}
              >
                <TableHead>
                  <TableRow>
                    {!overview && (
                      <TableCell padding="checkbox" sx={{ width: 48 }}>
                        <Checkbox
                          size="small"
                          disabled={busy}
                          checked={
                            shown.length > 0 &&
                            shown.every((t) => selectedSet.has(t.taskIndex))
                          }
                          indeterminate={
                            shown.some((t) => selectedSet.has(t.taskIndex)) &&
                            !shown.every((t) => selectedSet.has(t.taskIndex))
                          }
                          slotProps={{
                            input: { "aria-label": tr("选择当前页任务") },
                          }}
                          onChange={(_, checked) =>
                            setSelected((s) =>
                              checked
                                ? [
                                    ...new Set([
                                      ...s,
                                      ...shown.map((t) => t.taskIndex),
                                    ]),
                                  ]
                                : s.filter(
                                    (id) =>
                                      !shown.some((t) => t.taskIndex === id),
                                  ),
                            )
                          }
                        />
                      </TableCell>
                    )}
                    <TableCell sx={{ width: 92 }}>{tr("任务")}</TableCell>
                    <TableCell>{tr("来源 / 目标")}</TableCell>
                    <TableCell sx={{ width: "21%" }}>
                      {tr("已处理 / 已发现")}
                    </TableCell>
                    <TableCell sx={{ width: 112 }}>{tr("状态")}</TableCell>
                    <TableCell sx={{ width: "13%" }}>
                      {tr("执行节点")}
                    </TableCell>
                    <TableCell align="right" sx={{ width: 62 }}>
                      {tr("失败")}
                    </TableCell>
                    <TableCell sx={{ width: 56 }} />
                  </TableRow>
                </TableHead>
                <TableBody>
                  {shown.map((task) => (
                    <TableRow
                      key={task.taskIndex}
                      hover
                      selected={selectedSet.has(task.taskIndex)}
                      // The whole row opens the details; its own controls
                      // (selection, links and buttons) keep their action.
                      onClick={(event) => {
                        if (
                          (event.target as HTMLElement).closest(
                            "button, a, input, label",
                          ) ||
                          // Selecting text to copy does not open the details.
                          !!window.getSelection()?.toString()
                        )
                          return;
                        setDetailId(task.taskIndex);
                      }}
                      sx={{ cursor: "pointer" }}
                    >
                      {!overview && (
                        <TableCell padding="checkbox">
                          <Checkbox
                            size="small"
                            checked={selectedSet.has(task.taskIndex)}
                            disabled={busy}
                            onChange={() => toggle(task.taskIndex)}
                            slotProps={{
                              input: {
                                "aria-label": tr("选择任务 {value1}", {
                                  value1: task.taskIndex,
                                }),
                              },
                            }}
                          />
                        </TableCell>
                      )}
                      <TableCell>
                        <Button
                          size="small"
                          onClick={() => setDetailId(task.taskIndex)}
                          sx={{ minWidth: 0, px: 0 }}
                        >
                          #{task.taskIndex}
                        </Button>
                        <Typography
                          variant="caption"
                          display="block"
                          color="text.secondary"
                          sx={{ fontSize: 10, whiteSpace: "nowrap" }}
                        >
                          {directionLabel(task)}
                        </Typography>
                      </TableCell>
                      <TableCell>{rowRoute(task)}</TableCell>
                      <TableCell>{rowProgress(task)}</TableCell>
                      <TableCell>
                        <TaskStatus task={task} />
                      </TableCell>
                      <TableCell>
                        <TaskNodesCell task={task} resolve={nodeLabel} />
                        <Typography
                          variant="caption"
                          display="block"
                          color="text.secondary"
                        >
                          {task.duration || "—"}
                        </Typography>
                      </TableCell>
                      <TableCell align="right">
                        {task.failedObjectCount > 0 && task.legacyHistorical ? (
                          <Tooltip
                            title={tr(
                              "该任务从 v4.0.x 转换而来，其失败对象不在异常记录中列出。请导出该任务的任务报告，在 file-results.csv 和 exception-details.csv 中查看。",
                            )}
                          >
                            <Typography
                              variant="body2"
                              color="warning.main"
                              tabIndex={0}
                              data-testid="legacy-failed-count"
                            >
                              {formatNumber(task.failedObjectCount)}
                            </Typography>
                          </Tooltip>
                        ) : outstandingFailures(task) > 0 ? (
                          <Button
                            size="small"
                            color="warning"
                            component={RouterLink}
                            to={`/exceptions?taskId=${task.taskIndex}&type=${isLocal(task) ? "local" : "oss"}`}
                            sx={{ px: 0, minWidth: 0 }}
                          >
                            {formatNumber(outstandingFailures(task))}
                          </Button>
                        ) : (
                          <Typography variant="body2" color="text.secondary">
                            0
                          </Typography>
                        )}
                      </TableCell>
                      <TableCell align="right" sx={{ pl: 0, pr: 1.5 }}>
                        <Tooltip title={tr("查看详情")}>
                          <IconButton
                            size="small"
                            aria-label={tr("查看任务 {value1}", {
                              value1: task.taskIndex,
                            })}
                            onClick={() => setDetailId(task.taskIndex)}
                          >
                            <ArrowForwardRounded sx={{ fontSize: 18 }} />
                          </IconButton>
                        </Tooltip>
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </TableContainer>
            <Stack
              sx={{
                display: "flex",
                "@container (min-width: 900px)": { display: "none" },
              }}
              divider={<Divider />}
            >
              {shown.map((task) => (
                <Box key={task.taskIndex} sx={{ p: 2 }}>
                  <Stack
                    direction="row"
                    justifyContent="space-between"
                    alignItems="center"
                    sx={{ mb: 1.5 }}
                  >
                    <Stack direction="row" alignItems="center">
                      {!overview && (
                        <Checkbox
                          checked={selectedSet.has(task.taskIndex)}
                          disabled={busy}
                          onChange={() => toggle(task.taskIndex)}
                          slotProps={{
                            input: {
                              "aria-label": tr("选择任务 {value1}", {
                                value1: task.taskIndex,
                              }),
                            },
                          }}
                          size="small"
                          sx={{ ml: -1 }}
                        />
                      )}
                      <Button
                        size="small"
                        onClick={() => setDetailId(task.taskIndex)}
                      >
                        #{task.taskIndex}
                      </Button>
                      <Typography variant="caption" color="text.secondary">
                        {directionLabel(task)}
                      </Typography>
                    </Stack>
                    <TaskStatus task={task} />
                  </Stack>
                  {rowRoute(task)}
                  <Box sx={{ my: 2 }}>{rowProgress(task)}</Box>
                  <Stack
                    direction="row"
                    justifyContent="space-between"
                    alignItems="center"
                  >
                    <Typography
                      variant="caption"
                      color="text.secondary"
                      sx={{ overflowWrap: "anywhere" }}
                    >
                      {workers(task, nodeLabel)} · {task.duration || "—"}
                    </Typography>
                    <Button
                      size="small"
                      sx={{ flexShrink: 0 }}
                      onClick={() => setDetailId(task.taskIndex)}
                    >
                      {tr("查看详情")}
                    </Button>
                  </Stack>
                </Box>
              ))}
            </Stack>
          </>
        )}
        {!overview && filtered.length > 0 && (
          <ListPagination
            ariaLabel={tr("任务分页")}
            count={filtered.length}
            page={page}
            onPageChange={setPage}
            pageSize={pageSize}
            onPageSizeChange={(size) => {
              setPage(Math.floor((page * pageSize) / size));
              setPageSize(size);
              rememberPageSize("oss-transfer-task-page-size", size);
            }}
          />
        )}
      </Paper>
      <Stack
        direction="row"
        justifyContent="space-between"
        sx={{ mt: 2, px: 0.5 }}
      >
        <Typography variant="caption" color="text.secondary">
          {overview
            ? tr("最近创建的 5 个任务")
            : tr("共 {value1} 个任务", {
                value1: formatNumber(filtered.length),
              })}{" "}
          · {refreshDescription(refreshSeconds)}
        </Typography>
      </Stack>
      {compareBatch && (
        <BatchComparisonDialog
          ids={compareBatch}
          onClose={() => setCompareBatch(undefined)}
        />
      )}
      {redirectBatch && (
        <RecoveryDialog
          tasks={redirectBatch}
          onClose={() => setRedirectBatch(undefined)}
          onCreated={() => {
            setSelected([]);
            void refresh();
          }}
        />
      )}
      <TaskDetail
        task={detailTask}
        detail={detailSnapshot.data?.data}
        comparison={comparison}
        comparisonPending={comparisonPending || runningComparison}
        taskId={detailId}
        childId={childId}
        childNode={childNode}
        onSelectChild={setChildId}
        loadError={error || detailSnapshot.error}
        loadPartial={
          !!data?.partial && !data?.truncated && !detailSnapshot.data
        }
        loading={linkedTask ? loading : detailSnapshot.loading}
        busy={busy}
        stopSubmitting={
          detailId !== undefined && stopSubmittingIds.includes(detailId)
        }
        onRefresh={() =>
          void Promise.all([refresh(), detailSnapshot.refresh()])
        }
        operationError={actionFailed ? actionResult : ""}
        onAction={(task, next) => openOperation(next, [task.taskIndex])}
        onClose={() => setDetailId(undefined)}
      />
      <Dialog
        open={operationOpen}
        onClose={() => !busy && setOperationOpen(false)}
        slotProps={{
          transition: {
            onExited: () => {
              setOperation("");
              setConfirmationTasks([]);
            },
          },
        }}
        fullWidth
        maxWidth="xs"
      >
        <DialogTitle>
          {operation === "继续传输" &&
          recoveryLabel(confirmationTasks) === "重试失败项"
            ? tr("重试 {count} 个任务的失败项？", {
                count: formatNumber(confirmationTasks.length),
              })
            : tr("{operation} {count} 个任务？", {
                operation: tr(
                  operation === "继续传输"
                    ? recoveryVerb(confirmationTasks)
                    : operation,
                ),
                count: formatNumber(confirmationTasks.length),
              })}
        </DialogTitle>
        <DialogContent>
          <Typography variant="body2" color="text.secondary">
            {operation === "删除"
              ? tr("任务记录将移至回收站，不会删除源或目标存储中的对象。")
              : operation === "停止"
                ? tr("已完成的对象会保留。继续任务时，未传完的对象将从头传输。")
                : operation === "继续传输"
                  ? recoveryDescription(confirmationTasks)
                  : tr("任务将开始传输，请确认来源和目标配置。")}
          </Typography>
          {operation === "停止" && stopInFlight && (
            <Alert
              severity="warning"
              icon={false}
              sx={{ mt: 2 }}
              data-testid="stop-in-flight"
            >
              {stopInFlight}
            </Alert>
          )}
          <Typography variant="body2" sx={{ mt: 2 }}>
            {tr("任务：")}
            {confirmationTasks
              .slice(0, 10)
              .map((task) => `#${task.taskIndex}`)
              .join("、")}
            {confirmationTasks.length > 10 &&
              tr("等 {count} 个任务", {
                count: formatNumber(confirmationTasks.length),
              })}
          </Typography>
          {busy && renderBatchProgress()}
        </DialogContent>
        <DialogActions sx={{ p: 3 }}>
          <Button onClick={() => setOperationOpen(false)} disabled={busy}>
            {tr("取消")}
          </Button>
          <Button
            variant="contained"
            color={operation === "删除" ? "error" : "primary"}
            onClick={execute}
            disabled={busy}
          >
            {busy
              ? tr("提交中…")
              : tr("确认{value1}", {
                  value1: tr(
                    operation === "继续传输"
                      ? recoveryVerb(confirmationTasks)
                      : operation,
                  ),
                })}
          </Button>
        </DialogActions>
      </Dialog>
    </>
  );
}
