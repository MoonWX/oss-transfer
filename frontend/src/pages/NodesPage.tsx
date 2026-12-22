import { radii } from "../theme";
import { alpha } from "@mui/material/styles";
import { t, useI18n, formatDate } from "../lib/i18n";
import { useState } from "react";
import { Link as RouterLink, useSearchParams } from "react-router-dom";
import {
  Alert,
  AlertTitle,
  Box,
  Button,
  Chip,
  CircularProgress,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  Divider,
  LinearProgress,
  Tooltip,
  IconButton,
  MenuItem,
  Paper,
  Stack,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TableRow,
  TextField,
  ToggleButton,
  ToggleButtonGroup,
  Typography,
  useMediaQuery,
  useTheme,
} from "@mui/material";
import {
  HistoryRounded,
  SpeedRounded,
  SystemUpdateAltRounded,
  TuneRounded,
  AddRounded,
  EditOutlined,
  DeleteOutlineRounded,
  InfoOutlined,
} from "@mui/icons-material";
import { api, ApiError, useApi, useNotify } from "../lib/api";
import { useNodeLabels, useWorkerStatus } from "../lib/workerStatus";
import type { Worker } from "../lib/rateStatus";
import { isBandwidthRate } from "../lib/rateStatus";
import NodeRateLimits, {
  adjustmentDetailsPath,
  adjustmentPhase,
  adjustmentReason,
  localRateTypes,
  rateNames,
  rateText,
  rateTypes,
  rateTarget,
  type RateType,
  type Adjustment,
} from "../components/NodeRateLimits";
import { useRefreshPreference } from "../lib/refreshPreference";
import RefreshControls from "../components/RefreshControls";
import AgentInvitationDialog from "../components/AgentInvitationDialog";
import SoftwareUpdates from "../components/SoftwareUpdates";
import NodeDetailsDialog from "../components/NodeDetailsDialog";
import {
  EmptyState,
  HelpDetails,
  PageTabs,
  formatNumber,
} from "../components/Common";
import {
  removeNode,
  saveNode,
  type NodeDisplay,
  type RegisteredNode,
  nodeName,
} from "../lib/nodeRegistry";
import SelectField from "../components/SelectField";
import { knownRuntimeMessage } from "../lib/runtimeMessages";

function disconnected(node?: RegisteredNode, worker?: Worker) {
  return !!worker?.offline || (!!node?.agent && node.online !== true);
}

function TransferConcurrencyMode({
  adaptive,
  childrenLimit,
  objectsLimit,
  disabled,
  onChange,
}: {
  adaptive: boolean;
  childrenLimit: number;
  objectsLimit: number;
  disabled: boolean;
  onChange: (adaptive: boolean) => void;
}) {
  const valid =
    Number.isInteger(childrenLimit) &&
    childrenLimit >= 1 &&
    childrenLimit <= 256 &&
    Number.isInteger(objectsLimit) &&
    objectsLimit >= 1 &&
    objectsLimit <= 64;
  return (
    <Stack
      direction={{ xs: "column", sm: "row" }}
      alignItems={{ xs: "stretch", sm: "center" }}
      justifyContent="space-between"
      gap={1}
    >
      <Stack
        direction="row"
        alignItems="baseline"
        justifyContent={{ xs: "space-between", sm: "flex-start" }}
        useFlexGap
        flexWrap="wrap"
        columnGap={1.25}
      >
        <Typography variant="subtitle2">{t("传输并发")}</Typography>
        {valid && (
          <Typography
            variant="caption"
            color="text.secondary"
            sx={{ visibility: adaptive ? "visible" : "hidden" }}
          >
            {t("最多 {count} 个对象", {
              count: formatNumber(childrenLimit * objectsLimit),
            })}
          </Typography>
        )}
      </Stack>
      <ToggleButtonGroup
        aria-label={t("传输并发")}
        value={adaptive ? "adaptive" : "manual"}
        disabled={disabled}
        color="primary"
        exclusive
        size="small"
        onChange={(_, mode: string | null) => {
          if (mode !== null) onChange(mode === "adaptive");
        }}
        sx={{
          bgcolor: "action.hover",
          p: 0.375,
          flexShrink: 0,
          "& .MuiToggleButtonGroup-grouped": {
            border: 0,
            borderRadius: radii.pill,
            flex: { xs: 1, sm: "none" },
            m: 0,
            px: 2,
            py: 0.5,
            color: "text.secondary",
            textTransform: "none",
            "&.Mui-selected": {
              color: "primary.main",
              fontWeight: 600,
              bgcolor: (theme) => alpha(theme.palette.primary.main, 0.13),
            },
          },
        }}
      >
        <ToggleButton value="manual">{t("手动")}</ToggleButton>
        <ToggleButton value="adaptive">{t("自适应")}</ToggleButton>
      </ToggleButtonGroup>
    </Stack>
  );
}

/** One node's answer to a rate change, as the Master returns it. */
type RateResult = NodeDisplay & {
  workerIp: string;
  success?: boolean;
  message?: string;
  /** RATE_TYPE_UNSUPPORTED: the node's version does not have this limit. */
  code?: string;
};
const unsupportedRate = (result: RateResult) =>
  result.code === "RATE_TYPE_UNSUPPORTED";
const queues = [
  { key: "list", label: "对象扫描" },
  { key: "put", label: "对象传输" },
  { key: "progress", label: "进度上报" },
  { key: "failedKey", label: "失败记录" },
  { key: "fallback", label: "降级记录" },
];
export default function NodesPage() {
  const { locale } = useI18n();
  const compact = useMediaQuery(useTheme().breakpoints.down("sm"));
  const { refreshMs } = useRefreshPreference();
  const workers = useWorkerStatus();
  const nodeLabel = useNodeLabels();
  const registry = workers.registry;
  const history = useApi<{
    adjustments: Adjustment[];
    partial?: boolean;
    complete?: boolean;
    failedWorkers?: string[];
    errors?: Record<string, string>;
  }>("/api/master/rate-limit/history?limit=50", refreshMs);
  const notify = useNotify();
  const [tab, setTab] = useState(0);
  const [edit, setEdit] = useState<{
    worker: string;
    type: RateType;
    value: string;
  } | null>(null);
  const [saving, setSaving] = useState(false);
  const [saveError, setSaveError] = useState<{
    message: string;
    /** Nodes that did not confirm the change, as the Master reports them. */
    unconfirmed?: RateResult[];
    /** The limit that was set, which nodes too old for it are named with. */
    type?: RateType;
  } | null>(null);
  const [nodeEdit, setNodeEdit] = useState<{
    original: string | null;
    address: string;
    label: string;
    master: boolean;
    agent: boolean;
    children: string;
    objects: string;
    initialChildren?: number;
    initialObjects?: number;
    concurrencyEditable: boolean;
    adaptive: boolean;
    initialAdaptive?: boolean;
    scans: string;
    initialScans?: number;
    /** The node's Agent accepts a scan concurrency. */
    scansEditable: boolean;
    finalizations: string;
    invalidFinalizations?: boolean;
    initialFinalizations?: number;
    effectiveFinalizations?: number;
    finalizationsEditable: boolean;
    online: boolean;
    /** The node's current settings were read. */
    statusRead: boolean;
  } | null>(null);
  const [nodeDelete, setNodeDelete] = useState<RegisteredNode | null>(null);
  const [nodeSaving, setNodeSaving] = useState(false);
  const [nodeError, setNodeError] = useState<string | null>(null);
  // The first-run checklist links here with ?add=1 to open the add dialog.
  const [params, setParams] = useSearchParams();
  // It is read on every render, not only on mount: the link also opens the
  // dialog when the page is already showing (the help dialog has it too).
  const [inviteOpen, setInviteOpen] = useState(false);
  const addRequested = params.get("add") === "1";
  const [detailNode, setDetailNode] = useState<RegisteredNode | null>(null);
  const registeredByAddress = new Map(
    registry.data?.data?.nodes?.map((node) => [node.address, node]),
  );
  const knownWorkers = workers.data
    ? [
        ...new Set([
          ...Object.keys(workers.data.workers ?? {}),
          ...registeredByAddress.keys(),
        ]),
      ]
    : [];
  const entries: [string, Worker][] = knownWorkers.map((ip) => [
    ip,
    workers.data?.workers?.[ip] ?? {
      success: false,
      message: t("节点未返回状态，请检查节点服务和网络。"),
    },
  ]);
  const reachable = entries.filter(
    ([address, worker]) =>
      worker.success && !disconnected(registeredByAddress.get(address), worker),
  ).length;
  const refresh = () =>
    Promise.all([workers.refresh(), history.refresh(), registry.refresh()]);
  // Agents before local storage limits report no row for them. An offline
  // node reports nothing, so whether it has them is unknown.
  const lacksLocalLimits = (ip: string) => {
    const rateLimit = workers.data?.workers?.[ip]?.rateLimit;
    return !!rateLimit && localRateTypes.every((type) => !rateLimit[type]);
  };
  // The nodes a local storage limit being edited cannot take effect on.
  const withoutLocalLimits =
    edit && localRateTypes.includes(edit.type)
      ? (edit.worker
          ? [edit.worker]
          : Object.keys(workers.data?.workers ?? {})
        ).filter(lacksLocalLimits)
      : [];
  const openNodeEditor = (node?: RegisteredNode) => {
    setNodeError(null);
    const worker = workers.data?.workers?.[node?.address ?? ""];
    const execution = worker?.executionStatus;
    const concurrencyEditable =
      !!worker?.success &&
      !disconnected(node, worker) &&
      typeof execution?.objectsPerChild === "number";
    setNodeEdit({
      original: node?.address ?? null,
      address: node?.address ?? "",
      label: node?.label ?? "",
      master: !!node?.master,
      agent: !!node?.agent,
      children: String(execution?.maxConcurrentChildren ?? ""),
      objects: String(execution?.objectsPerChild ?? ""),
      initialChildren: execution?.maxConcurrentChildren,
      initialObjects: execution?.objectsPerChild,
      concurrencyEditable,
      adaptive: execution?.adaptiveConcurrency === true,
      initialAdaptive:
        concurrencyEditable &&
        (execution?.adaptiveConcurrencyProtocol ?? 0) >= 1
          ? execution?.adaptiveConcurrency
          : undefined,
      scans: String(execution?.maxConcurrentScans ?? ""),
      initialScans: execution?.maxConcurrentScans,
      scansEditable:
        concurrencyEditable &&
        (execution?.scanConcurrencyProtocol ?? 0) >= 1 &&
        typeof execution?.maxConcurrentScans === "number",
      finalizations: String(execution?.finalizationConcurrency || ""),
      initialFinalizations: execution?.finalizationConcurrency,
      effectiveFinalizations: execution?.maxConcurrentFinalizations,
      finalizationsEditable:
        concurrencyEditable &&
        (execution?.finalizationConcurrencyProtocol ?? 0) >= 1 &&
        typeof execution?.finalizationConcurrency === "number" &&
        typeof execution?.maxConcurrentFinalizations === "number",
      // An Agent's connection comes from the registry: a connected Agent can
      // still fail to answer one status read.
      online: node?.agent ? !disconnected(node, worker) : !!worker?.success,
      statusRead: !!worker?.success,
    });
  };
  const lostConnection =
    nodeEdit?.agent &&
    nodeEdit.concurrencyEditable &&
    disconnected(
      registeredByAddress.get(nodeEdit.address),
      workers.data?.workers?.[nodeEdit.address],
    );
  async function saveNodeEdit() {
    if (!nodeEdit || lostConnection) return;
    if (!nodeEdit.address.trim()) {
      setNodeError(t("请输入节点标识。"));
      return;
    }
    const children = Number(nodeEdit.children);
    const objects = Number(nodeEdit.objects);
    if (
      nodeEdit.concurrencyEditable &&
      (!Number.isInteger(children) ||
        children < 1 ||
        children > 256 ||
        !Number.isInteger(objects) ||
        objects < 1 ||
        objects > 64)
    ) {
      setNodeError(t("子任务并发为 1–256，对象并发为 1–64。"));
      return;
    }
    // Checked on its own, apart from the subtask settings.
    const scans = Number(nodeEdit.scans);
    if (
      nodeEdit.scansEditable &&
      (!Number.isInteger(scans) || scans < 1 || scans > 16)
    ) {
      setNodeError(t("扫描并发必须是 1–16 的整数。"));
      return;
    }
    const finalizations = Number(nodeEdit.finalizations);
    if (
      nodeEdit.finalizationsEditable &&
      (nodeEdit.invalidFinalizations ||
        (nodeEdit.finalizations !== "" &&
          (!Number.isInteger(finalizations) ||
            finalizations < 1 ||
            finalizations > 128)))
    ) {
      setNodeError(t("确认并发须为 1–128 的整数，留空自动分配。"));
      return;
    }
    setNodeSaving(true);
    setNodeError(null);
    try {
      await saveNode(nodeEdit.original, {
        address: nodeEdit.address.trim(),
        label: nodeEdit.label.trim(),
        ...(nodeEdit.concurrencyEditable &&
        (children !== nodeEdit.initialChildren ||
          objects !== nodeEdit.initialObjects)
          ? { maxConcurrentChildren: children, objectsPerChild: objects }
          : {}),
        // Sent only when changed, and only to Agents that accept it.
        ...(typeof nodeEdit.initialAdaptive === "boolean" &&
        nodeEdit.adaptive !== nodeEdit.initialAdaptive
          ? { adaptiveConcurrency: nodeEdit.adaptive }
          : {}),
        ...(nodeEdit.scansEditable && scans !== nodeEdit.initialScans
          ? { maxConcurrentScans: scans }
          : {}),
        ...(nodeEdit.finalizationsEditable &&
        finalizations !== nodeEdit.initialFinalizations
          ? { maxConcurrentFinalizations: finalizations }
          : {}),
      });
      notify(
        nodeEdit.original ? t("节点设置已保存。") : t("节点已添加。"),
        "success",
      );
      setNodeEdit(null);
      await refresh();
    } catch (error) {
      setNodeError(error instanceof Error ? error.message : String(error));
    } finally {
      setNodeSaving(false);
    }
  }
  async function deleteSelectedNode() {
    if (!nodeDelete) return;
    setNodeSaving(true);
    setNodeError(null);
    try {
      await removeNode(nodeDelete.address);
      notify(t("节点已移除。"), "success");
      setNodeDelete(null);
      await refresh();
    } catch (error) {
      setNodeError(error instanceof Error ? error.message : String(error));
    } finally {
      setNodeSaving(false);
    }
  }
  const targetForEditor = (worker: string, type: RateType) => {
    const target = rateTarget(
      workers.data?.workers?.[worker]?.rateLimit?.[type],
      type,
    );
    return target === undefined
      ? ""
      : String(Math.max(0, target) / (isBandwidthRate(type) ? 1000000 : 1));
  };
  const openEditor = (worker = "", type: RateType = "put", value?: number) => {
    setSaveError(null);
    setEdit({
      worker,
      type,
      value:
        value === undefined
          ? ""
          : String(
              value > 0 ? (isBandwidthRate(type) ? value / 1000000 : value) : 0,
            ),
    });
  };
  async function saveRate() {
    const qps = edit
      ? Number(edit.value) * (isBandwidthRate(edit.type) ? 1000000 : 1)
      : NaN;
    if (!edit || edit.value.trim() === "" || !Number.isFinite(qps) || qps < 0) {
      setSaveError({ message: t("请输入大于或等于 0 的数值。") });
      return;
    }
    setSaving(true);
    setSaveError(null);
    try {
      await api(
        `/api/master/rate-limit/${edit.type}${edit.worker ? `/${encodeURIComponent(edit.worker)}` : ""}`,
        { method: "POST", body: { qps } },
      );
      notify(t("限速设置已提交，正在刷新节点状态。"), "success");
      setEdit(null);
      await refresh();
    } catch (error) {
      const response = error instanceof ApiError ? error.response : undefined;
      if (response?.code === "RATE_UPDATE_UNCONFIRMED") {
        // The Master keeps an English message for API and CLI clients; its
        // stable code selects the text in the console language.
        const unconfirmed = (
          Array.isArray(response.results) ? response.results : []
        ).filter((result: RateResult) => result.success !== true);
        // A node too old for the limit rejected it; retrying cannot help
        // until it is upgraded, so it is not counted as unconfirmed.
        const tooOld = unconfirmed.filter(unsupportedRate).length;
        const pending = (response.failedCount ?? unconfirmed.length) - tooOld;
        setSaveError({
          message: [
            pending > 0 &&
              t("{count} 个执行节点未确认限速设置，请核对节点状态后重试。", {
                count: formatNumber(pending),
              }),
            tooOld > 0 &&
              t("{count} 个执行节点的版本不支持“{type}”限速，请先升级。", {
                count: formatNumber(tooOld),
                type: rateNames[edit.type],
              }),
          ]
            .filter(Boolean)
            .join("\n"),
          unconfirmed,
          type: edit.type,
        });
      } else
        setSaveError({
          message: error instanceof Error ? error.message : String(error),
        });
      await workers.refresh();
    } finally {
      setSaving(false);
    }
  }
  return (
    <Stack spacing={3}>
      <Box
        sx={{
          display: "grid",
          gridTemplateColumns: {
            xs: "minmax(0,1fr) auto",
            md: "minmax(0,1fr) auto auto",
          },
          alignItems: "center",
          columnGap: 1.5,
          rowGap: 2,
        }}
      >
        <Typography
          variant="h4"
          component="h1"
          sx={{
            fontSize: { xs: 23, sm: 28, md: 32 },
            overflowWrap: "anywhere",
          }}
        >
          {t("执行节点")}
        </Typography>
        <RefreshControls
          onRefresh={refresh}
          loading={workers.loading || registry.loading || history.loading}
        />
        <Box
          sx={{
            gridColumn: { xs: "1/-1", md: "auto" },
            display: "grid",
            gap: 1,
            gridTemplateColumns: "repeat(2,minmax(0,1fr))",
            "& .MuiButton-root": { px: { xs: 1, sm: 2 } },
          }}
        >
          <Button
            variant="outlined"
            startIcon={<AddRounded />}
            onClick={() => setInviteOpen(true)}
          >
            {t("添加节点")}
          </Button>
          <Button
            variant="contained"
            startIcon={<TuneRounded />}
            onClick={() => openEditor()}
            disabled={!entries.length}
          >
            {t("调整限速")}
          </Button>
        </Box>
      </Box>
      {workers.error && <Alert severity="error">{workers.error}</Alert>}
      {registry.error && (
        <Alert severity="error">
          {t("节点配置读取失败：{error}", { error: registry.error || "" })}
        </Alert>
      )}
      <Stack
        direction="row"
        gap={1.5}
        alignItems="center"
        justifyContent="space-between"
      >
        <Typography variant="body2" color="text.secondary">
          {workers.data
            ? compact && locale === "en-US"
              ? t("{count}/{total} 个节点可达", {
                  count: reachable,
                  total: entries.length,
                })
              : t("{value1} / {value2} 个节点正常响应", {
                  value1: reachable,
                  value2: entries.length,
                })
            : t("正在读取节点状态")}
        </Typography>
        {workers.data &&
          (entries.length === 0 || reachable !== entries.length) && (
            <Chip
              size="small"
              sx={{
                flexShrink: { xs: 0, sm: 1 },
                maxWidth: { xs: "60%", sm: "55%" },
                height: "auto",
                "& .MuiChip-label": { whiteSpace: "normal", py: 0.25 },
              }}
              label={
                entries.length
                  ? compact && locale === "ja-JP"
                    ? t("部分节点未响应")
                    : t("部分节点不可达")
                  : t("尚未配置节点")
              }
              color="warning"
              variant="outlined"
            />
          )}
      </Stack>
      <PageTabs
        value={tab}
        onChange={setTab}
        label={t("节点视图")}
        tabs={[
          { label: t("实时状态"), icon: <SpeedRounded fontSize="small" /> },
          {
            label: t("限速历史"),
            shortLabel: locale !== "zh-CN" ? t("限速记录") : undefined,
            icon: <HistoryRounded fontSize="small" />,
          },
          {
            label: t("版本更新"),
            shortLabel: locale !== "zh-CN" ? t("软件更新") : undefined,
            icon: <SystemUpdateAltRounded fontSize="small" />,
          },
        ]}
      />
      {tab === 2 && <SoftwareUpdates agentsOnly />}
      {workers.loading && !workers.data && <LinearProgress />}
      {tab === 0 && (
        <>
          {workers.data && entries.length === 0 && (
            <EmptyState
              title={t("暂无执行节点")}
              description={t("添加 Agent 后可查看节点状态。")}
            />
          )}
          <Box
            sx={{
              display: "grid",
              gridTemplateColumns: {
                xs: "minmax(0, 1fr)",
                lg: "repeat(2, minmax(0, 1fr))",
              },
              gap: 3,
              alignItems: "start",
            }}
          >
            {entries.map(([ip, worker]) => {
              const registered = registeredByAddress.get(ip);
              const offline = disconnected(registered, worker);
              const execution = worker.executionStatus;
              const activity = execution
                ? [
                    {
                      key: "scans",
                      label: t("扫描并发"),
                      size: execution.activeScans,
                      capacity: execution.maxConcurrentScans,
                    },
                    {
                      key: "children",
                      label: t("子任务并发"),
                      size: execution.activeChildren,
                      capacity: execution.maxConcurrentChildren,
                    },
                    ...(execution.adaptiveConcurrency &&
                    (execution.adaptiveConcurrencyProtocol ?? 0) >= 1
                      ? [
                          {
                            key: "adaptive",
                            label: t("传输并发 · 自适应"),
                            size: execution.activeTransfers,
                            capacity: execution.transferLimit,
                          },
                        ]
                      : []),
                    {
                      key: "unfinished",
                      label: t("未完成子任务"),
                      size: execution.unfinishedChildren,
                      capacity: execution.maxUnfinishedChildren,
                    },
                  ]
                : queues.map((queue) => ({
                    ...queue,
                    label: t(queue.label),
                    size: worker.queueStatus?.[`${queue.key}QueueSize`],
                    capacity: worker.queueStatus?.[`${queue.key}QueueCapacity`],
                  }));
              const visibleActivity = activity.filter(
                (
                  item,
                ): item is typeof item & {
                  size: number;
                  capacity: number;
                } =>
                  typeof item.size === "number" &&
                  Number.isFinite(item.size) &&
                  item.size >= 0 &&
                  typeof item.capacity === "number" &&
                  Number.isFinite(item.capacity) &&
                  item.capacity > 0,
              );
              return (
                <Paper
                  key={ip}
                  component="section"
                  aria-label={t("执行节点 {value1}", {
                    value1: nodeLabel(ip, registered ?? worker),
                  })}
                  variant="outlined"
                  sx={{ overflow: "hidden" }}
                >
                  <Stack
                    direction="row"
                    spacing={2}
                    justifyContent="space-between"
                    alignItems="center"
                    sx={{ p: 2.5 }}
                  >
                    <Box>
                      <Typography
                        variant="h6"
                        sx={{ overflowWrap: "anywhere" }}
                      >
                        {nodeLabel(ip, registered ?? worker)}
                      </Typography>
                      <Typography variant="body2" color="text.secondary">
                        {registered?.master
                          ? registered.agent
                            ? t("主节点 · 执行节点")
                            : t("主节点")
                          : t("执行节点")}
                      </Typography>
                      {registered?.agent &&
                        !registered.online &&
                        registered.lastSeen && (
                          <Typography variant="caption" color="text.secondary">
                            {t("最后连接：{time}", {
                              time: formatDate(registered.lastSeen),
                            })}
                          </Typography>
                        )}
                    </Box>
                    <Stack direction="row" spacing={1} alignItems="center">
                      {registered?.master && !registered.agent && (
                        <Tooltip title={t("编辑节点")}>
                          <IconButton
                            size="small"
                            aria-label={t("编辑节点")}
                            onClick={() => openNodeEditor(registered)}
                          >
                            <EditOutlined fontSize="small" />
                          </IconButton>
                        </Tooltip>
                      )}
                      {registered?.agent && (
                        <Chip size="small" variant="outlined" label="Agent" />
                      )}
                      <Chip
                        size="small"
                        variant="outlined"
                        color={
                          (registered?.agent ? !offline : worker.success)
                            ? "success"
                            : "error"
                        }
                        label={
                          registered?.agent
                            ? offline
                              ? t("离线")
                              : t("在线")
                            : worker.success
                              ? t("在线")
                              : t("无法连接")
                        }
                      />
                    </Stack>
                  </Stack>
                  {registered && (!registered.master || registered.agent) && (
                    <Stack
                      direction="row"
                      spacing={1}
                      flexWrap="wrap"
                      useFlexGap
                      sx={{
                        px: 2.5,
                        pb: 2,
                        "@media(max-width:600px)": {
                          display: "grid",
                          gridAutoFlow: "column",
                          gridAutoColumns: "minmax(0,1fr)",
                          gap: 0.5,
                          "& .MuiButton-root": {
                            px: 0.25,
                            lineHeight: 1.4,
                            textWrap: "balance",
                          },
                          "& .MuiButton-startIcon": { display: "none" },
                        },
                      }}
                    >
                      {registered.agent && (
                        <Button
                          size="small"
                          startIcon={<InfoOutlined />}
                          onClick={() => setDetailNode(registered)}
                        >
                          {t("节点详情")}
                        </Button>
                      )}
                      <Button
                        size="small"
                        startIcon={<EditOutlined />}
                        onClick={() => openNodeEditor(registered)}
                      >
                        {t("编辑节点")}
                      </Button>
                      {!registered.master && (
                        <Button
                          size="small"
                          color="error"
                          startIcon={<DeleteOutlineRounded />}
                          onClick={() => {
                            setNodeError(null);
                            setNodeDelete(registered);
                          }}
                        >
                          {t("移除节点")}
                        </Button>
                      )}
                    </Stack>
                  )}
                  {!worker.success || offline ? (
                    offline ? (
                      // The Master does not ask an Agent that is not connected.
                      <Alert severity="info" sx={{ mx: 2.5, mb: 2.5 }}>
                        {t("节点离线，重新连接后显示运行状态。")}
                      </Alert>
                    ) : (
                      <Alert severity="error" sx={{ mx: 2.5, mb: 2.5 }}>
                        <AlertTitle>{t("未能读取节点状态")}</AlertTitle>
                        <Box component="span">
                          {(worker.message &&
                            knownRuntimeMessage(worker.message)) ||
                            worker.message ||
                            t("节点未返回有效状态，请检查节点服务和网络。")}
                        </Box>
                      </Alert>
                    )
                  ) : (
                    <>
                      <Divider />
                      <Box sx={{ p: 2.5 }}>
                        <NodeRateLimits
                          ip={ip}
                          rateLimit={worker.rateLimit}
                          refreshMs={refreshMs}
                          stale={workers.stale}
                          onEdit={openEditor}
                        />
                      </Box>
                      {visibleActivity.length > 0 && (
                        <>
                          <Divider />
                          <Box sx={{ p: 2.5 }}>
                            <Typography variant="subtitle2" sx={{ mb: 2 }}>
                              {execution ? t("执行负载") : t("队列占用")}
                            </Typography>
                            <Stack spacing={1.75}>
                              {visibleActivity.map((queue) => {
                                const { size, capacity } = queue;
                                const percentage = Math.min(
                                  100,
                                  (size / capacity) * 100,
                                );
                                return (
                                  <Box key={queue.key}>
                                    <Stack
                                      direction="row"
                                      justifyContent="space-between"
                                      sx={{ mb: 0.75 }}
                                    >
                                      <Typography
                                        variant="body2"
                                        color="text.secondary"
                                      >
                                        {queue.label}
                                      </Typography>
                                      <Typography variant="caption">
                                        {formatNumber(size)} /{" "}
                                        {formatNumber(capacity)}
                                      </Typography>
                                    </Stack>
                                    <LinearProgress
                                      variant="determinate"
                                      value={percentage}
                                      color={
                                        queue.key !== "adaptive" &&
                                        percentage > 85
                                          ? "warning"
                                          : "primary"
                                      }
                                      sx={{
                                        height: 5,
                                        borderRadius: radii.pill,
                                      }}
                                      aria-label={
                                        execution
                                          ? queue.label
                                          : t("{value1}队列占用", {
                                              value1: queue.label,
                                            })
                                      }
                                    />
                                    {/* In-flight work drains naturally after a reduction. */}
                                    {queue.key === "scans" &&
                                      size > capacity && (
                                        <Typography
                                          variant="caption"
                                          color="text.secondary"
                                          sx={{ display: "block", mt: 0.75 }}
                                        >
                                          {t(
                                            "扫描数已超过新上限，降至上限以下后再启动新扫描。",
                                          )}
                                        </Typography>
                                      )}
                                  </Box>
                                );
                              })}
                            </Stack>
                          </Box>
                        </>
                      )}
                    </>
                  )}
                </Paper>
              );
            })}
          </Box>
        </>
      )}
      {tab === 1 && (
        <Stack spacing={2}>
          {history.error && <Alert severity="error">{history.error}</Alert>}
          {(history.data?.partial || history.data?.complete === false) && (
            <Alert severity="warning">
              {history.data.failedWorkers?.length
                ? t("限速历史不完整。未获取到节点 {nodes} 的记录。", {
                    nodes: history.data.failedWorkers
                      .map((ip) => nodeLabel(ip))
                      .join(", "),
                  })
                : t("限速历史不完整。部分节点未返回记录。")}
            </Alert>
          )}
          <Typography variant="body2" color="text.secondary">
            {t("所有节点最近 50 条记录。自动调速不改变已保存的目标值。")}
          </Typography>
          {history.loading && !history.data && <LinearProgress />}
          {history.data?.adjustments?.length ? (
            <TableContainer component={Paper} variant="outlined">
              <Table size="small">
                <TableHead>
                  <TableRow>
                    <TableCell>{t("时间")}</TableCell>
                    <TableCell>{t("节点")}</TableCell>
                    <TableCell>{t("类型")}</TableCell>
                    <TableCell>{t("运行上限变化")}</TableCell>
                    <TableCell>{t("阶段")}</TableCell>
                    <TableCell>{t("依据")}</TableCell>
                    <TableCell>{t("详情")}</TableCell>
                  </TableRow>
                </TableHead>
                <TableBody>
                  {[...history.data.adjustments]
                    .sort((a, b) => (b.timestamp ?? 0) - (a.timestamp ?? 0))
                    .map((item, index) => (
                      <TableRow
                        key={`${item.workerIp}-${item.timestamp}-${index}`}
                      >
                        <TableCell sx={{ whiteSpace: "nowrap" }}>
                          {item.timestamp != null
                            ? formatDate(item.timestamp)
                            : item.timestampFormatted || "—"}
                        </TableCell>
                        <TableCell sx={{ fontFamily: "var(--font-mono)" }}>
                          {nodeLabel(item.workerIp, item)}
                        </TableCell>
                        <TableCell>
                          {rateNames[item.type] || item.type}
                        </TableCell>
                        <TableCell sx={{ whiteSpace: "nowrap" }}>
                          {rateText(
                            item.previousValue,
                            isBandwidthRate(item.type),
                          )}{" "}
                          → {rateText(item.value, isBandwidthRate(item.type))}
                        </TableCell>
                        <TableCell>
                          <Chip
                            size="small"
                            label={adjustmentPhase(item)}
                            color={
                              item.reasonCode === "OSS_503"
                                ? "warning"
                                : item.reasonCode === "RECOVERED"
                                  ? "success"
                                  : "default"
                            }
                            variant="outlined"
                          />
                        </TableCell>
                        <TableCell sx={{ minWidth: 240 }}>
                          {adjustmentReason(item)}
                          {item.manualTarget != null && (
                            <Typography
                              variant="caption"
                              display="block"
                              color="text.secondary"
                            >
                              {t("当时目标：{limit}", {
                                limit: rateText(
                                  item.manualTarget,
                                  isBandwidthRate(item.type),
                                ),
                              })}
                            </Typography>
                          )}
                        </TableCell>
                        <TableCell sx={{ whiteSpace: "nowrap" }}>
                          {item.id &&
                          item.workerIp &&
                          item.detailsAvailable !== false ? (
                            <Button
                              component={RouterLink}
                              to={adjustmentDetailsPath(item.workerIp, item.id)}
                              size="small"
                            >
                              {t("查看详情")}
                            </Button>
                          ) : (
                            <Typography
                              variant="caption"
                              color="text.secondary"
                            >
                              {t("未记录详情")}
                            </Typography>
                          )}
                        </TableCell>
                      </TableRow>
                    ))}
                </TableBody>
              </Table>
            </TableContainer>
          ) : (
            !history.loading &&
            !history.error && (
              <EmptyState
                title={
                  history.data?.partial || history.data?.complete === false
                    ? t("已响应节点暂无调整记录")
                    : t("暂无调整记录")
                }
                description={
                  history.data?.partial || history.data?.complete === false
                    ? t("其余节点的历史尚未获取，无法确认是否发生调节。")
                    : undefined
                }
              />
            )
          )}
        </Stack>
      )}
      {(inviteOpen || addRequested) && (
        <AgentInvitationDialog
          open
          onClose={() => {
            setInviteOpen(false);
            if (params.has("add"))
              setParams(
                (previous) => {
                  const next = new URLSearchParams(previous);
                  next.delete("add");
                  return next;
                },
                { replace: true },
              );
          }}
          onJoined={() => void refresh()}
        />
      )}
      {detailNode && (
        <NodeDetailsDialog
          node={detailNode}
          onClose={() => setDetailNode(null)}
        />
      )}
      <Dialog
        open={nodeEdit !== null}
        onClose={() => !nodeSaving && setNodeEdit(null)}
        fullWidth
        maxWidth="sm"
      >
        <DialogTitle>
          {nodeEdit?.original ? t("编辑节点") : t("添加节点")}
        </DialogTitle>
        <DialogContent>
          <Stack spacing={2.5} sx={{ pt: 1 }}>
            {nodeError && <Alert severity="error">{nodeError}</Alert>}
            {!nodeEdit?.agent && (
              <TextField
                label={nodeEdit?.agent ? t("节点标识") : t("节点地址")}
                required
                fullWidth
                value={nodeEdit?.address ?? ""}
                disabled={nodeSaving || !!nodeEdit?.master || !!nodeEdit?.agent}
                onChange={(event) =>
                  setNodeEdit(
                    (value) =>
                      value && { ...value, address: event.target.value },
                  )
                }
                helperText={
                  nodeEdit?.agent
                    ? undefined
                    : t("服务端口：{value1}", {
                        value1: registry.data?.data?.port ?? t("使用集群配置"),
                      })
                }
              />
            )}
            <TextField
              label={t("节点名称")}
              fullWidth
              value={nodeEdit?.label ?? ""}
              disabled={nodeSaving}
              slotProps={{ htmlInput: { maxLength: 80 } }}
              onChange={(event) =>
                setNodeEdit(
                  (value) => value && { ...value, label: event.target.value },
                )
              }
            />
            {nodeEdit?.agent &&
              (nodeEdit.concurrencyEditable && !lostConnection ? (
                <Stack spacing={1.5}>
                  {typeof nodeEdit.initialAdaptive === "boolean" && (
                    <TransferConcurrencyMode
                      adaptive={nodeEdit.adaptive}
                      childrenLimit={Number(nodeEdit.children)}
                      objectsLimit={Number(nodeEdit.objects)}
                      disabled={nodeSaving}
                      onChange={(adaptive) =>
                        setNodeEdit((v) => v && { ...v, adaptive })
                      }
                    />
                  )}
                  <Stack direction={{ xs: "column", sm: "row" }} spacing={2}>
                    <TextField
                      label={t("子任务并发")}
                      type="number"
                      fullWidth
                      value={nodeEdit.children}
                      disabled={nodeSaving}
                      slotProps={{ htmlInput: { min: 1, max: 256, step: 1 } }}
                      onChange={(event) =>
                        setNodeEdit(
                          (value) =>
                            value && { ...value, children: event.target.value },
                        )
                      }
                    />
                    <TextField
                      label={t("每个子任务的对象并发")}
                      type="number"
                      fullWidth
                      value={nodeEdit.objects}
                      disabled={nodeSaving}
                      slotProps={{ htmlInput: { min: 1, max: 64, step: 1 } }}
                      onChange={(event) =>
                        setNodeEdit(
                          (value) =>
                            value && { ...value, objects: event.target.value },
                        )
                      }
                    />
                  </Stack>
                  <Stack direction={{ xs: "column", sm: "row" }} spacing={2}>
                    <TextField
                      label={t("扫描并发")}
                      type="number"
                      fullWidth
                      value={nodeEdit.scans}
                      disabled={nodeSaving}
                      slotProps={{
                        htmlInput: {
                          min: 1,
                          max: 16,
                          step: 1,
                          readOnly: !nodeEdit.scansEditable,
                        },
                      }}
                      onChange={(event) =>
                        setNodeEdit(
                          (value) =>
                            value && { ...value, scans: event.target.value },
                        )
                      }
                    />
                    {nodeEdit.finalizationsEditable && (
                      <TextField
                        label={t("节点确认并发")}
                        type="number"
                        fullWidth
                        value={nodeEdit.finalizations}
                        placeholder={
                          nodeEdit.initialFinalizations === 0 &&
                          nodeEdit.effectiveFinalizations !== undefined &&
                          Number(nodeEdit.children) ===
                            nodeEdit.initialChildren &&
                          Number(nodeEdit.objects) === nodeEdit.initialObjects
                            ? t("自动（{count}）", {
                                count: nodeEdit.effectiveFinalizations,
                              })
                            : t("自动")
                        }
                        disabled={nodeSaving}
                        slotProps={{
                          inputLabel: { shrink: true },
                          htmlInput: { min: 1, max: 128, step: 1 },
                        }}
                        onChange={({ target }) => {
                          // An unfinished number can also have an empty value.
                          const finalizations = target.value;
                          const invalidFinalizations = target.validity.badInput;
                          setNodeEdit(
                            (value) =>
                              value && {
                                ...value,
                                finalizations,
                                invalidFinalizations,
                              },
                          );
                        }}
                      />
                    )}
                  </Stack>
                  {nodeEdit.finalizationsEditable && (
                    <Typography
                      variant="body2"
                      color="text.secondary"
                      sx={{ textWrap: "balance" }}
                    >
                      {t("确认名额已满时，新传输会等待。留空自动分配。")}
                    </Typography>
                  )}
                  {nodeEdit.scansEditable ? (
                    <>
                      <Box>
                        <Typography variant="body2" color="text.secondary">
                          {t(
                            "扫描并发 1–16，默认 2。使用 NFS 时，调高并发可能拖慢传输。",
                          )}
                        </Typography>
                        <HelpDetails summary={t("扫描资源占用")}>
                          {t(
                            "每次扫描最多并发 1 个对象存储 LIST 请求、16 个清单 HEAD 请求或 32 次本地查询。各扫描共用节点的 LIST 和 HEAD 上限。",
                          )}
                        </HelpDetails>
                      </Box>
                      {nodeEdit.initialScans !== undefined &&
                        nodeEdit.scans.trim() !== "" &&
                        Number(nodeEdit.scans) < nodeEdit.initialScans && (
                          <Typography variant="body2" color="text.secondary">
                            {t(
                              "正在运行的扫描会继续，低于新上限后才启动新扫描。",
                            )}
                          </Typography>
                        )}
                    </>
                  ) : (
                    <Typography variant="body2" color="text.secondary">
                      {t("当前 Agent 的扫描并发固定为 2，升级后可修改。")}
                    </Typography>
                  )}
                  <Typography variant="body2" color="text.secondary">
                    {t("保存后生效，调低并发不会中断传输。")}
                  </Typography>
                </Stack>
              ) : (
                <Typography variant="body2" color="text.secondary">
                  {!nodeEdit.online || lostConnection
                    ? t("节点离线时无法调整并发。")
                    : nodeEdit.statusRead
                      ? t("升级节点后可调整并发。")
                      : t("未能读取节点当前的并发设置，请刷新后再调整。")}
                </Typography>
              ))}
          </Stack>
        </DialogContent>
        <DialogActions>
          <Button disabled={nodeSaving} onClick={() => setNodeEdit(null)}>
            {t("取消")}
          </Button>
          <Button
            variant="contained"
            disabled={nodeSaving || lostConnection}
            onClick={() => void saveNodeEdit()}
          >
            {nodeSaving ? t("正在保存…") : t("保存节点")}
          </Button>
        </DialogActions>
      </Dialog>
      <Dialog
        open={nodeDelete !== null}
        onClose={() => !nodeSaving && setNodeDelete(null)}
        fullWidth
        maxWidth="sm"
      >
        <DialogTitle>
          {t("移除节点 {node}", {
            node: nodeDelete ? nodeName(nodeDelete) : "",
          })}
        </DialogTitle>
        <DialogContent>
          <Stack spacing={2}>
            {nodeError && <Alert severity="error">{nodeError}</Alert>}
            <Typography>
              {t(
                "移除后，节点无法再连接集群。容器内的 Agent 保持空闲，其他 Agent 退出且不再重启。节点上的文件、对象和数据库不会被删除。",
              )}
            </Typography>
            <Alert severity="warning">
              {t(
                "请先导出任务报告和比对结果。移除后无法读取此节点的结果，任务报告会不完整，比对记录会消失。",
              )}
            </Alert>
            <Alert severity="info">
              {t("若仍有任务使用此节点，请先停止任务或将节点移出任务。")}
            </Alert>
          </Stack>
        </DialogContent>
        <DialogActions>
          <Button disabled={nodeSaving} onClick={() => setNodeDelete(null)}>
            {t("取消")}
          </Button>
          <Button
            color="error"
            variant="contained"
            disabled={nodeSaving}
            onClick={() => void deleteSelectedNode()}
          >
            {nodeSaving ? t("正在检查…") : t("确认移除")}
          </Button>
        </DialogActions>
      </Dialog>
      <Dialog
        open={edit !== null}
        onClose={() => !saving && setEdit(null)}
        fullWidth
        maxWidth="sm"
      >
        <DialogTitle>{t("调整传输限速")}</DialogTitle>
        <DialogContent>
          <Stack spacing={2.5} sx={{ pt: 1 }}>
            {saveError && (
              <Alert severity="error">
                {/* One line per outcome: unconfirmed, and too old for the limit. */}
                <Box component="span" sx={{ whiteSpace: "pre-line" }}>
                  {saveError.message}
                </Box>
                {!!saveError.unconfirmed?.length && (
                  <Stack spacing={0.5} sx={{ mt: 0.75 }}>
                    {saveError.unconfirmed.map((result) => (
                      <Typography
                        key={result.workerIp}
                        variant="body2"
                        sx={{ overflowWrap: "anywhere" }}
                      >
                        {nodeLabel(result.workerIp, result)}：
                        {/* Known timeouts and cancellations are translated;
                            other Agent reasons are shown as reported. */}
                        {unsupportedRate(result) && saveError.type
                          ? t("此节点版本不支持“{type}”限速，请先升级。", {
                              type: rateNames[saveError.type],
                            })
                          : (result.message &&
                              knownRuntimeMessage(result.message)) ||
                            result.message ||
                            t("状态待确认")}
                      </Typography>
                    ))}
                  </Stack>
                )}
              </Alert>
            )}
            <SelectField
              fullWidth
              label={t("应用范围")}
              slotProps={{
                select: { displayEmpty: true },
                inputLabel: { shrink: true },
              }}
              value={edit?.worker ?? ""}
              onChange={(event) =>
                setEdit(
                  (value) =>
                    value && {
                      ...value,
                      worker: event.target.value,
                      value: targetForEditor(event.target.value, value.type),
                    },
                )
              }
            >
              <MenuItem value="">{t("全部执行节点")}</MenuItem>
              {entries.map(([ip]) => (
                <MenuItem key={ip} value={ip}>
                  {nodeLabel(ip)}
                </MenuItem>
              ))}
            </SelectField>
            <SelectField
              fullWidth
              label={t("限制类型")}
              value={edit?.type ?? "put"}
              onChange={(event) =>
                setEdit(
                  (value) =>
                    value && {
                      ...value,
                      type: event.target.value as RateType,
                      value: targetForEditor(
                        value.worker,
                        event.target.value as RateType,
                      ),
                    },
                )
              }
            >
              {rateTypes.map((type) => (
                <MenuItem
                  key={type}
                  value={type}
                  // A node too old for local storage limits is not offered them.
                  disabled={
                    localRateTypes.includes(type) &&
                    !!edit?.worker &&
                    lacksLocalLimits(edit.worker)
                  }
                >
                  {rateNames[type]}
                </MenuItem>
              ))}
            </SelectField>
            <TextField
              autoFocus
              required
              fullWidth
              label={
                isBandwidthRate(edit?.type ?? "")
                  ? t("带宽上限（Mbps）")
                  : edit?.type === "localOps"
                    ? t("文件操作上限（次/秒）")
                    : t("请求上限（次/秒）")
              }
              type="number"
              value={edit?.value ?? ""}
              onChange={(event) =>
                setEdit(
                  (value) => value && { ...value, value: event.target.value },
                )
              }
              slotProps={{ htmlInput: { min: 0, step: "any" } }}
              helperText={
                <>
                  {t("0 表示不限速。保存后立即生效，重启后保留。")}{" "}
                  {edit?.type === "localOps"
                    ? t(
                        "打开、创建或查询文件各计 1 次。读取目录每 1,024 个名称计 1 次，含挂载的 NAS。",
                      )
                    : edit?.type === "localBandwidth"
                      ? t("本地文件和挂载的 NAS 共用读写带宽上限。")
                      : t("自动降速不会改写目标值。")}
                </>
              }
            />
            {!edit?.worker && (
              <Alert severity="info">{t("每个节点分别应用此上限。")}</Alert>
            )}
            {edit && withoutLocalLimits.length > 0 && (
              <Alert severity="warning">
                {edit.worker
                  ? t("此节点版本不支持“{type}”限速，请先升级。", {
                      type: rateNames[edit.type],
                    })
                  : t(
                      "{count} 个执行节点的版本不支持“{type}”限速，不会应用此设置。",
                      {
                        count: formatNumber(withoutLocalLimits.length),
                        type: rateNames[edit.type],
                      },
                    )}
              </Alert>
            )}
          </Stack>
        </DialogContent>
        <DialogActions>
          <Button disabled={saving} onClick={() => setEdit(null)}>
            {t("取消")}
          </Button>
          <Button
            variant="contained"
            disabled={
              saving || (!!edit?.worker && withoutLocalLimits.length > 0)
            }
            onClick={() => void saveRate()}
            startIcon={
              saving ? (
                <CircularProgress size={16} color="inherit" />
              ) : undefined
            }
          >
            {t("应用设置")}
          </Button>
        </DialogActions>
      </Dialog>
    </Stack>
  );
}
