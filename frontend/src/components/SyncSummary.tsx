import { useId, useRef, useState } from "react";
import { api, useNotify } from "../lib/api";
import { TaskCallback, useTaskCallback } from "./TaskCallback";
import {
  Alert,
  Box,
  Button,
  Chip,
  Dialog,
  DialogTitle,
  DialogActions,
  DialogContent,
  Paper,
  Stack,
  Typography,
} from "@mui/material";
import {
  SyncRounded,
  ExpandLessRounded,
  ExpandMoreRounded,
} from "@mui/icons-material";
import { formatDate, t as tr } from "../lib/i18n";
import { formatNumber, HelpDetails } from "./Common";

type SyncInfo = {
  phase: string;
  ready: boolean;
  rounds: number;
  reconciling?: boolean;
  pending: number;
  received: number;
  retrying?: number;
  unresolved?: number;
  lastReceived?: number;
  lastChecked?: number;
  nextReconcile?: number;
  lastReconcile?: number;
  retryEventsAt?: number;
  lastProblem?: string;
};

export function SyncChip({ state }: { state: SyncInfo }) {
  const title =
    state.phase === "TRANSFERRING"
      ? tr("同步中")
      : state.phase === "PENDING"
        ? tr("待同步")
        : state.phase === "RECONCILING"
          ? tr("补漏中")
          : state.phase === "INITIAL"
            ? tr("首次迁移")
            : tr("等待变更");
  return (
    <Chip
      variant="outlined"
      size="small"
      color={state.lastProblem ? "warning" : "primary"}
      label={title}
    />
  );
}

function syncTime(value?: number) {
  if (!value) return "—";
  const now = new Date();
  const stamp = new Date(value);
  if (stamp.toDateString() === now.toDateString())
    return formatDate(value, {
      hour: "2-digit",
      minute: "2-digit",
      second: "2-digit",
    });
  now.setDate(now.getDate() + 1);
  if (stamp.toDateString() === now.toDateString())
    return tr("明天 {time}", {
      time: formatDate(value, { hour: "2-digit", minute: "2-digit" }),
    });
  return formatDate(value, {
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    ...(stamp.getFullYear() !== new Date().getFullYear()
      ? { year: "numeric" }
      : {}),
  });
}

type SyncProps = {
  id: number;
  generation: number;
  state: SyncInfo;
  active: boolean;
  disabled: boolean;
  onRefresh: () => void;
};

function ReconcileAction({
  id,
  generation,
  state,
  disabled,
  onRefresh,
}: Omit<SyncProps, "active">) {
  const notify = useNotify();
  const [confirm, setConfirm] = useState(false);
  const [pending, setPending] = useState(false);
  const [submitted, setSubmitted] = useState(false);
  const writing = useRef(false);
  const scanning = state.reconciling || state.phase === "RECONCILING";
  const blocked = disabled || pending || submitted || scanning;
  async function start() {
    if (!confirm || blocked || writing.current) return;
    writing.current = true;
    setPending(true);
    try {
      const { success, data } = await api<{
        success: boolean;
        data: {
          taskId: number;
          generation: number;
          rounds: number;
          accepted: boolean;
        };
      }>("/api/master/tasks/" + id + "/reconcile", {
        method: "POST",
        body: { expectedGeneration: generation, expectedRounds: state.rounds },
      });
      if (
        !success ||
        !data ||
        data.taskId !== id ||
        data.generation !== generation ||
        data.rounds !== state.rounds ||
        typeof data.accepted !== "boolean"
      ) {
        throw new Error(
          tr("无法确认任务 #{id} 的当前状态，请刷新后重试。", { id }),
        );
      }
      setSubmitted(true);
      notify(
        data.accepted ? tr("已安排补漏。") : tr("补漏已在进行。"),
        "success",
      );
    } catch (e) {
      notify(
        e instanceof Error
          ? e.message
          : tr("无法确认任务 #{id} 的当前状态，请刷新后重试。", { id }),
        "error",
      );
    } finally {
      writing.current = false;
      setPending(false);
      setConfirm(false);
      onRefresh();
    }
  }
  if (scanning && state.phase === "RECONCILING") return null;
  return (
    <>
      <Button size="small" disabled={blocked} onClick={() => setConfirm(true)}>
        {scanning
          ? tr("补漏中")
          : submitted
            ? tr("已安排补漏")
            : tr("立即补漏")}
      </Button>
      <Dialog
        open={confirm && !scanning}
        onClose={() => !pending && setConfirm(false)}
        maxWidth="xs"
        fullWidth
      >
        <DialogTitle>{tr("立即补漏？")}</DialogTitle>
        <DialogContent>
          <Typography variant="body2" sx={{ mb: 1.5 }}>
            {tr("按任务的筛选和覆盖规则同步。事件仍会接收。")}
          </Typography>
          <Alert severity="warning">
            {tr("扫描源端和核对目标可能产生请求费用。")}
          </Alert>
        </DialogContent>
        <DialogActions>
          <Button disabled={pending} onClick={() => setConfirm(false)}>
            {tr("取消")}
          </Button>
          <Button
            disabled={!confirm || blocked}
            loading={pending}
            variant="contained"
            onClick={() => void start()}
          >
            {tr("开始补漏")}
          </Button>
        </DialogActions>
      </Dialog>
    </>
  );
}

export function SyncSummary({
  id,
  state,
  active,
  generation,
  disabled,
  onRefresh,
}: SyncProps) {
  const [showEvents, setShowEvents] = useState(false);
  const panelId = useId();
  const query = useTaskCallback(id, showEvents);
  const queue = query.data?.data?.queue;
  const replicas = queue?.receiver?.replicas;
  const stale = showEvents && queue?.mode === "receiver" && !!query.error;
  const offline = Array.isArray(replicas)
    ? replicas.filter((rep) => rep.state === "offline").length
    : 0;
  const health = stale
    ? tr("数据过期")
    : offline
      ? offline === replicas?.length
        ? tr("全部离线")
        : tr("部分离线")
      : "";
  const details = [
    [tr("待处理对象"), stale ? "—" : formatNumber(state.pending)],
    [tr("上次收到事件"), syncTime(state.lastReceived)],
    [tr("上次核对"), syncTime(state.lastChecked)],
    [tr("下次补漏"), syncTime(state.nextReconcile)],
  ];
  return (
    <Paper
      variant="outlined"
      sx={{
        p: { xs: 2, sm: 2.5 },
        pt: 1.5,
        mb: 2.5,
        borderRadius: "24px",
        minWidth: 0,
      }}
      data-testid="sync-summary"
    >
      <Stack
        direction="row"
        gap={1}
        alignItems="center"
        flexWrap="wrap"
        sx={{ mb: 1.25 }}
      >
        <SyncRounded fontSize="small" color="primary" />
        <Typography fontWeight={600}>{tr("持续同步")}</Typography>
        {active &&
          (health ? (
            <Chip
              variant="outlined"
              size="small"
              color="warning"
              label={health}
            />
          ) : (
            <SyncChip state={state} />
          ))}
        <Stack
          direction="row"
          flexWrap="wrap"
          alignItems="center"
          sx={{ ml: "auto" }}
          gap={0.5}
        >
          {active &&
            state.ready &&
            Number.isSafeInteger(generation) &&
            generation > 0 &&
            Number.isSafeInteger(state.rounds) &&
            state.rounds >= 0 && (
              <ReconcileAction
                key={generation + "-" + state.rounds}
                id={id}
                generation={generation}
                state={state}
                disabled={disabled || stale}
                onRefresh={onRefresh}
              />
            )}
          <Button
            size="small"
            aria-expanded={showEvents}
            aria-controls={showEvents ? panelId : undefined}
            endIcon={showEvents ? <ExpandLessRounded /> : <ExpandMoreRounded />}
            onClick={() => setShowEvents(!showEvents)}
          >
            {tr("事件接入")}
          </Button>
        </Stack>
      </Stack>
      <Box
        sx={{
          display: "grid",
          gridTemplateColumns: {
            xs: "repeat(2,minmax(0,1fr))",
            md: "minmax(0,1.05fr) minmax(0,.88fr) minmax(0,.92fr) minmax(0,1.3fr)",
          },
          pt: 1.5,
          gap: 1.5,
          borderTop: "1px solid",
          borderColor: "divider",
        }}
      >
        {details.map(([label, value]) => (
          <Box
            key={label}
            sx={{
              display: "flex",
              flexDirection: "column",
              justifyContent: "space-between",
            }}
          >
            <Typography variant="caption" color="text.secondary">
              {label}
            </Typography>
            <Typography
              variant="body2"
              sx={{
                mt: 0.5,
                overflowWrap: "anywhere",
                fontWeight: 550,
                fontVariantNumeric: "tabular-nums",
              }}
            >
              {value}
            </Typography>
          </Box>
        ))}
      </Box>
      {showEvents && (
        <Box id={panelId}>
          <TaskCallback key={id} id={id} query={query} />
        </Box>
      )}
      {active && !state.lastReceived && (
        <Alert severity="warning" sx={{ mt: 2, py: 0.25 }}>
          {tr("尚未收到事件。未接入时仅定期补漏。")}
        </Alert>
      )}
      {state.lastProblem && (
        <Alert severity="warning" sx={{ mt: 2, py: 0.25 }}>
          {state.retrying
            ? tr("{n} 个对象等待重试。", { n: state.retrying })
            : state.unresolved
              ? tr("{n} 个对象仍未同步。", {
                  n: formatNumber(state.unresolved),
                })
              : tr("变更核对失败，稍后重试。")}
          <HelpDetails summary={tr("错误详情")}>
            {state.lastProblem}
          </HelpDetails>
        </Alert>
      )}
    </Paper>
  );
}
