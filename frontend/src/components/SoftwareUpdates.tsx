import { useCallback, useEffect, useRef, useState } from "react";
import {
  Alert,
  Box,
  Button,
  Chip,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  LinearProgress,
  Paper,
  Stack,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TableRow,
  TextField,
  Tooltip,
  Typography,
} from "@mui/material";
import {
  ContentCopyRounded,
  RefreshRounded,
  SystemUpdateAltRounded,
} from "@mui/icons-material";
import { useSearchParams } from "react-router-dom";
import { api, ApiError, useNotify } from "../lib/api";
import { copyText } from "../lib/clipboard";
import {
  containerAgentCommands,
  containerMasterCommands,
} from "../lib/containerAgent";
import { formatDate, t, useI18n } from "../lib/i18n";
import { displayNode, type NodeDisplay } from "../lib/nodeRegistry";
import {
  compareVersions,
  displayVersion,
  isPrerelease,
  newerVersion,
  validVersion,
} from "../lib/semver";
import BackupManagement from "./BackupManagement";

type SoftwareInfo = {
  role: string;
  version: string;
  commit?: string;
  platform?: string;
  supported: boolean;
  reason?: string;
  // The node's explanation, localized by the Master.
  detail?: string;
  prereleaseUpdates?: boolean;
};
type Update = {
  id?: string;
  version?: string;
  phase?: string;
  error?: string;
  updatedAt?: string;
};
type Software = { info: SoftwareInfo | null; update?: Update };
type AgentSoftware = Software &
  NodeDisplay & {
    address: string;
    unavailable?: boolean;
    upgradeReason?: string;
  };
type QueueItem = {
  address: string;
  phase: string;
  reason?: string;
  error?: string;
};
type UpdateQueue = {
  id?: string;
  version?: string;
  phase: string;
  items: QueueItem[];
};
type Snapshot = {
  queue?: UpdateQueue;
  master: Software;
  agents: AgentSoftware[];
  latest?: { version: string; url?: string };
  available: boolean;
  checkedAt?: string;
  checking?: boolean;
  checkError?: string;
  // The reason each release source gave for the failed check, and when it
  // failed (Master 4.1.47 and later).
  checkErrorDetail?: string;
  checkFailedAt?: string;
  // The image container Agents are recreated from (Master 4.1.42 and later).
  agentImage?: string;
};
type Target = {
  address?: string;
  allAgents?: boolean;
  name: string;
  version: string;
  // Chosen through the hidden specific-version entry; sends allowPrerelease.
  explicit?: boolean;
};

// The specific-version entry stays hidden unless the page is opened with
// /tools?tab=updates&channel=prerelease (see docs/operations.md).
const prereleaseChannelParam = "channel";
const prereleaseChannelValue = "prerelease";

const busyUpdate = (update?: Update) =>
  ["QUEUED", "DOWNLOADING", "APPLYING"].includes(update?.phase ?? "");
/** Whether a time from the Master lies within the last hour. */
const withinHour = (value?: string) =>
  !!value && Date.now() - Date.parse(value) <= 3600_000;
// A node has reached an update's target once it runs that version or a newer
// one, for example after an operator upgraded it with the installer. Unknown
// versions (an offline node) have not.
const reached = (version?: string | null, target?: string) =>
  (compareVersions(version ?? "", target ?? "") ?? -1) >= 0;
// A queue entry that stopped the queue, or was skipped because of that stop.
const heldBack = (item?: QueueItem) =>
  item?.phase === "FAILED" || item?.reason === "PREVIOUS_FAILED";
function phaseText(update?: Update) {
  switch (update?.phase) {
    case "QUEUED":
      return t("更新已排队");
    case "DOWNLOADING":
      return t("正在下载更新");
    case "APPLYING":
      return t("正在安装更新");
    case "COMPLETED":
      return t("更新完成");
    case "FAILED":
      return t("更新失败");
    default:
      return "";
  }
}
function reason(info?: SoftwareInfo | null) {
  if (!info || info.reason === "OFFLINE")
    return t("节点离线，重新连接后可更新。");
  if (info.reason === "LEGACY")
    return t("此版本需先用安装脚本升级一次，之后可在这里更新。");
  if (info.reason === "CONTAINER" || info.reason === "container")
    return t("Docker 部署请更新镜像后重新创建容器。");
  // The Master localizes the node's own explanation (for example that the
  // service must run as root); fall back to a generic sentence.
  if (!info.supported)
    return info.detail || t("此安装方式暂不支持在线升级，请使用安装脚本升级。");
  return "";
}

const isContainer = (info?: SoftwareInfo | null) =>
  info?.reason === "CONTAINER" || info?.reason === "container";

function CommandBlock({ label, value }: { label: string; value: string }) {
  const notify = useNotify();
  return (
    <Box>
      <Stack
        direction="row"
        alignItems="center"
        justifyContent="space-between"
        gap={1}
      >
        <Typography variant="subtitle2">{label}</Typography>
        <Button
          size="small"
          startIcon={<ContentCopyRounded />}
          aria-label={t("复制{label}", { label })}
          onClick={() =>
            copyText(value).then(
              () => notify(t("已复制")),
              (e) =>
                notify(e instanceof Error ? e.message : String(e), "error"),
            )
          }
        >
          {t("复制")}
        </Button>
      </Stack>
      <Box
        component="pre"
        sx={{
          m: 0,
          mt: 0.5,
          p: 1.5,
          borderRadius: 1,
          bgcolor: "action.hover",
          fontFamily: "var(--font-mono)",
          fontSize: 12.5,
          whiteSpace: "pre-wrap",
          overflowWrap: "anywhere",
        }}
      >
        {value}
      </Box>
    </Box>
  );
}

export default function SoftwareUpdates({
  agentsOnly = false,
}: {
  agentsOnly?: boolean;
}) {
  useI18n();
  const [snapshot, setSnapshot] = useState<Snapshot>();
  const [error, setError] = useState("");
  // A check that failed on this page; one that failed earlier comes with the
  // snapshot.
  const [checkError, setCheckError] = useState<{
    message: string;
    detail?: string;
  }>();
  const [checking, setChecking] = useState(false);
  const [target, setTarget] = useState<Target>();
  const [starting, setStarting] = useState(false);
  const [startError, setStartError] = useState("");
  const [params] = useSearchParams();
  const prereleaseChannel =
    !agentsOnly &&
    params.get(prereleaseChannelParam) === prereleaseChannelValue;
  const [requestedVersion, setRequestedVersion] = useState("");
  const [containerNode, setContainerNode] = useState<AgentSoftware>();
  const inFlight = useRef(false);
  const mounted = useRef(true);
  const firstCheck = useRef(false);
  const generation = useRef(0);
  const refresh = useCallback(async (signal?: AbortSignal) => {
    if (inFlight.current) return;
    inFlight.current = true;
    const startedAt = generation.current;
    try {
      const result = await api<{ data: Snapshot }>(
        "/api/master/software-updates",
        { signal },
      );
      if (
        mounted.current &&
        !signal?.aborted &&
        startedAt === generation.current
      ) {
        setSnapshot(result.data);
        setError("");
      }
    } catch (e) {
      if (
        mounted.current &&
        !signal?.aborted &&
        startedAt === generation.current
      )
        setError(e instanceof Error ? e.message : String(e));
    } finally {
      inFlight.current = false;
    }
  }, []);
  const check = useCallback(async () => {
    setChecking(true);
    setCheckError(undefined);
    try {
      await api("/api/master/software-updates/check", {
        method: "POST",
        body: {},
      });
      await refresh();
    } catch (e) {
      if (mounted.current)
        setCheckError({
          message: e instanceof Error ? e.message : String(e),
          detail:
            e instanceof ApiError && typeof e.response?.detail === "string"
              ? e.response.detail
              : undefined,
        });
    } finally {
      if (mounted.current) setChecking(false);
    }
  }, [refresh]);
  useEffect(() => {
    mounted.current = true;
    const controller = new AbortController();
    void refresh(controller.signal);
    const timer = window.setInterval(() => {
      if (!document.hidden) void refresh(controller.signal);
    }, 3000);
    return () => {
      mounted.current = false;
      controller.abort();
      window.clearInterval(timer);
    };
  }, [refresh]);
  useEffect(() => {
    if (agentsOnly || !snapshot || firstCheck.current) return;
    firstCheck.current = true;
    // A check that failed within the hour is shown with its reason instead:
    // without access to the release sources every check fails the same way.
    if (
      !withinHour(snapshot.checkedAt) &&
      !withinHour(snapshot.checkFailedAt) &&
      !snapshot.checking &&
      !busyUpdate(snapshot.master.update)
    )
      void check();
  }, [snapshot, check, agentsOnly]);
  async function start() {
    if (!target || starting) return;
    setStarting(true);
    setStartError("");
    try {
      const agentUpdate = target.allAgents || !!target.address;
      const result = await api<{ data: Update | UpdateQueue }>(
        target.allAgents
          ? "/api/master/software-updates/agents"
          : target.address
            ? `/api/master/software-updates/agents/${encodeURIComponent(target.address)}`
            : "/api/master/software-updates/master",
        {
          method: "POST",
          body: target.explicit
            ? { version: target.version, allowPrerelease: true }
            : { version: target.version },
        },
      );
      generation.current++;
      setSnapshot(
        (current) =>
          current && {
            ...current,
            ...(agentUpdate
              ? { queue: result.data as UpdateQueue }
              : {
                  master: { ...current.master, update: result.data as Update },
                }),
          },
      );
      setTarget(undefined);
      void refresh();
    } catch (e) {
      setStartError(e instanceof Error ? e.message : String(e));
    } finally {
      setStarting(false);
    }
  }
  const master = snapshot?.master;
  const masterBusy = busyUpdate(master?.update);
  const version = master?.info?.version ?? "";
  const queue = snapshot?.queue;
  const queueBusy = queue?.phase === "RUNNING";
  const eligible = (node: AgentSoftware) =>
    !!node.info?.supported &&
    !node.unavailable &&
    newerVersion(version, node.info?.version ?? "") &&
    // Agents follow a prerelease Master only if they accept the explicit flag.
    (!isPrerelease(version) || !!node.info?.prereleaseUpdates) &&
    !busyUpdate(node.update);
  const requested = requestedVersion.trim().replace(/^v/, "");
  // The hidden entry installs prereleases only; stable releases use the
  // normal checked-update flow.
  const requestedValid =
    validVersion(requested) &&
    isPrerelease(requested) &&
    newerVersion(requested, version);
  const eligibleCount = snapshot?.agents.filter(eligible).length ?? 0;
  // The queue is kept until the next node update, so its failure, and the
  // nodes it held back, apply only while the node still runs an older
  // version. A node upgraded since (with the installer, say) is up to date.
  const queuedItem = (node: AgentSoftware) => {
    const item = queue?.items.find((entry) => entry.address === node.address);
    return heldBack(item) && reached(node.info?.version, queue?.version)
      ? undefined
      : item;
  };
  // A node no longer registered cannot lag behind.
  const queueStopped =
    queue?.phase === "FAILED" &&
    queue.items.some((item) => {
      if (!heldBack(item)) return false;
      const node = snapshot?.agents.find(
        (entry) => entry.address === item.address,
      );
      return !!node && !reached(node.info?.version, queue.version);
    });
  const nodeStatus = (node: AgentSoftware) => {
    const item = queuedItem(node);
    if (item?.phase === "UPDATING")
      return node.unavailable
        ? t("正在更新，等待节点重新连接…")
        : phaseText(node.update) || t("正在安装更新");
    if (item?.phase === "QUEUED") return t("更新已排队");
    if (item?.phase === "FAILED") return item.error || t("更新失败");
    if (item?.reason === "PREVIOUS_FAILED")
      return t("前一节点更新失败，尚未更新");
    if (node.unavailable) return t("节点离线，重新连接后可更新。");
    if (node.upgradeReason === "LEGACY")
      return t("此版本需先用安装脚本升级一次，之后可在这里更新。");
    if (!node.info?.supported) return reason(node.info);
    if (node.update?.phase === "FAILED")
      return node.update.error || t("更新失败");
    return node.info.version === version
      ? t("版本一致")
      : phaseText(node.update) || t("版本不一致");
  };
  // Why a node's update button is disabled; empty when it can be updated.
  const blockedReason = (node: AgentSoftware) => {
    if (error) return t("无法读取版本信息，请刷新后重试。");
    if (masterBusy) return t("Master 正在更新，完成后可更新执行节点。");
    if (queueBusy || busyUpdate(node.update))
      return t("已有更新正在进行，请稍候。");
    if (node.unavailable) return t("节点离线，重新连接后可更新。");
    if (isContainer(node.info))
      return newerVersion(version, node.info?.version ?? "")
        ? t(
            "Docker 部署的节点不能在线更新，请在其主机上用新镜像重新创建容器（见“更新命令”）。",
          )
        : t("已与 Master 版本一致，无需更新。");
    if (node.upgradeReason === "LEGACY")
      return t("此版本需先用安装脚本升级一次，之后可在这里更新。");
    if (!node.info?.supported) return reason(node.info);
    if (!newerVersion(version, node.info.version ?? ""))
      return t("已与 Master 版本一致，无需更新。");
    if (isPrerelease(version) && !node.info.prereleaseUpdates)
      return t("此节点不支持在线安装预发布版本，请使用安装脚本升级。");
    return "";
  };
  // At the Master's version the commands recreate the container unchanged.
  const containerRecreate =
    !!containerNode &&
    !newerVersion(version, containerNode.info?.version ?? "");
  const containerCommands =
    containerNode && snapshot?.agentImage
      ? containerAgentCommands(snapshot.agentImage, containerNode.hostname)
      : undefined;
  return (
    <Stack gap={3}>
      {!agentsOnly && (
        <Stack
          direction="row"
          alignItems="center"
          justifyContent="space-between"
          gap={{ xs: 1, sm: 2 }}
        >
          <Typography variant="h6">{t("版本更新")}</Typography>
          <Button
            sx={{ flexShrink: 0 }}
            startIcon={<RefreshRounded />}
            disabled={
              checking || !!snapshot?.checking || masterBusy || queueBusy
            }
            onClick={() => void check()}
          >
            {checking || snapshot?.checking ? t("正在检测") : t("检测新版本")}
          </Button>
        </Stack>
      )}
      {!snapshot && !error && <LinearProgress aria-label={t("读取版本信息")} />}
      {error && (
        <Alert severity={masterBusy ? "info" : "warning"}>
          {masterBusy ? t("正在重新连接主节点…") : error}
        </Alert>
      )}
      {!agentsOnly && (checkError || snapshot?.checkError) && (
        <Alert severity="error">
          {checkError?.message || snapshot?.checkError}
          {(checkError ? checkError.detail : snapshot?.checkErrorDetail) && (
            <Box
              component="pre"
              data-testid="version-check-detail"
              sx={{ m: 0, mt: 1, whiteSpace: "pre-wrap", fontSize: 13 }}
            >
              {checkError ? checkError.detail : snapshot?.checkErrorDetail}
            </Box>
          )}
          {!checkError && snapshot?.checkFailedAt && (
            <Typography variant="body2" sx={{ mt: 1 }}>
              {t("检测时间：{time}", {
                time: formatDate(snapshot.checkFailedAt),
              })}
            </Typography>
          )}
        </Alert>
      )}
      {!agentsOnly && master && (
        <Paper variant="outlined" sx={{ p: 3 }}>
          <Stack
            direction={{ xs: "column", sm: "row" }}
            gap={2}
            justifyContent="space-between"
            alignItems={{ sm: "center" }}
          >
            <Box>
              <Typography variant="subtitle1">Master</Typography>
              <Typography variant="h5">
                {displayVersion(version) || t("版本未知")}
              </Typography>
              <Typography color="text.secondary" variant="body2">
                {master.info?.platform}
              </Typography>
            </Box>
            {snapshot?.available && snapshot.latest ? (
              <Stack gap={1} alignItems={{ sm: "flex-end" }}>
                <Typography>
                  {t("新版本 {version}", {
                    version: displayVersion(snapshot.latest.version),
                  })}
                </Typography>
                <Button
                  variant="contained"
                  startIcon={<SystemUpdateAltRounded />}
                  disabled={
                    !master.info?.supported ||
                    masterBusy ||
                    queueBusy ||
                    !!error
                  }
                  onClick={() => {
                    setStartError("");
                    setTarget({
                      name: "Master",
                      version: snapshot.latest!.version,
                    });
                  }}
                >
                  {t("更新 Master")}
                </Button>
              </Stack>
            ) : (
              snapshot?.latest && (
                <Chip
                  variant="outlined"
                  label={t("已是最新版本")}
                  color="success"
                />
              )
            )}
          </Stack>
          {reason(master.info) && (
            <Typography sx={{ mt: 2 }} color="text.secondary" variant="body2">
              {reason(master.info)}
            </Typography>
          )}
          {isContainer(master.info) && (
            <Stack gap={1.5} sx={{ mt: 2 }}>
              <Typography variant="body2" color="text.secondary">
                {t(
                  "镜像标签固定为某个版本时（安装脚本生成的 compose 文件即是如此），仅拉取镜像不会更新。请先把 image 改为新版本的标签，再拉取镜像并重新创建容器。",
                )}
              </Typography>
              <CommandBlock
                label={t("用安装脚本以 Docker Compose 部署的 Master")}
                value={containerMasterCommands()}
              />
              <Typography variant="body2" color="text.secondary">
                {t(
                  "安装时指定了其他目录时，请替换 compose 文件路径。用仓库中的 docker-compose.yml 部署时，请在其所在目录运行 docker compose pull master 和 docker compose up -d master；如果 .env 固定了版本，请先修改其中的 OSS_TRANSFER_IMAGE。",
                )}
              </Typography>
            </Stack>
          )}
          {phaseText(master.update) && (
            <Stack gap={1} sx={{ mt: 2 }}>
              <Typography>{phaseText(master.update)}</Typography>
              {masterBusy && <LinearProgress />}
              {master.update?.error && (
                <Alert severity="error">{master.update.error}</Alert>
              )}
            </Stack>
          )}
          {prereleaseChannel && (
            <Box
              component="section"
              aria-label={t("指定版本")}
              sx={{ mt: 3, pt: 2, borderTop: 1, borderColor: "divider" }}
            >
              <Typography variant="subtitle1">{t("指定版本")}</Typography>
              <Typography variant="body2" color="text.secondary" sx={{ mb: 2 }}>
                {t("用于测试预发布（beta/rc）版本。正常更新只提供稳定版。")}
              </Typography>
              <Stack
                direction={{ xs: "column", sm: "row" }}
                gap={2}
                alignItems={{ sm: "flex-start" }}
              >
                <TextField
                  size="small"
                  label={t("版本号")}
                  placeholder="4.1.29-beta.1"
                  value={requestedVersion}
                  onChange={(event) => setRequestedVersion(event.target.value)}
                  error={!!requested && !requestedValid}
                  helperText={
                    requested && !requestedValid
                      ? t("请输入比当前更新的预发布版本号，如 4.1.29-beta.1")
                      : " "
                  }
                  inputProps={{ maxLength: 65, spellCheck: false }}
                />
                <Button
                  variant="outlined"
                  disabled={
                    !requestedValid ||
                    !master.info?.supported ||
                    masterBusy ||
                    queueBusy ||
                    !!error
                  }
                  onClick={() => {
                    setStartError("");
                    setTarget({
                      name: "Master",
                      version: requested,
                      explicit: true,
                    });
                  }}
                >
                  {t("安装指定版本")}
                </Button>
              </Stack>
            </Box>
          )}
        </Paper>
      )}
      {!!snapshot?.agents.length && (
        <Box>
          <Stack
            direction={{ xs: "column", sm: "row" }}
            justifyContent="space-between"
            gap={2}
            sx={{ mb: 2 }}
          >
            <Box>
              <Typography variant="h6">{t("执行节点更新")}</Typography>
              <Typography variant="body2" color="text.secondary">
                {t("更新至 Master {version}，逐台重启并恢复任务。", {
                  version: displayVersion(version),
                })}
              </Typography>
            </Box>
            <Button
              variant="contained"
              startIcon={<SystemUpdateAltRounded />}
              disabled={!eligibleCount || queueBusy || masterBusy || !!error}
              onClick={() => {
                setStartError("");
                setTarget({ allAgents: true, name: t("待升级节点"), version });
              }}
            >
              {t("更新全部节点")}
            </Button>
          </Stack>
          {queueBusy && (
            <Alert severity="info" sx={{ mb: 2 }}>
              {t("节点正在逐台更新，关闭页面不影响进度。")}
            </Alert>
          )}
          {queueStopped && (
            <Alert severity="error" sx={{ mb: 2 }}>
              {t("节点更新已停止，请处理失败原因后重试。")}
            </Alert>
          )}
          <TableContainer component={Paper} variant="outlined">
            <Table aria-label={t("节点版本")}>
              <TableHead>
                <TableRow>
                  <TableCell>{t("执行节点")}</TableCell>
                  <TableCell>{t("当前版本")}</TableCell>
                  <TableCell>{t("状态")}</TableCell>
                  <TableCell />
                </TableRow>
              </TableHead>
              <TableBody>
                {snapshot.agents.map((node) => (
                  <TableRow key={node.address}>
                    <TableCell>{displayNode(node.address, node)}</TableCell>
                    <TableCell>
                      {displayVersion(node.info?.version) || t("版本未知")}
                    </TableCell>
                    <TableCell>
                      <Stack gap={1}>
                        <Typography
                          variant="body2"
                          color={
                            queuedItem(node)?.phase === "FAILED" ||
                            node.update?.phase === "FAILED"
                              ? "error"
                              : "text.secondary"
                          }
                        >
                          {nodeStatus(node)}
                        </Typography>
                        {(queuedItem(node)?.phase === "UPDATING" ||
                          busyUpdate(node.update)) && <LinearProgress />}
                      </Stack>
                    </TableCell>
                    <TableCell align="right">
                      <Stack
                        direction="row"
                        justifyContent="flex-end"
                        alignItems="center"
                        gap={0.5}
                      >
                        {/* Also offered at the same version: recreating the
                            container is how a directory mount is added. */}
                        {isContainer(node.info) &&
                          !node.unavailable &&
                          !!snapshot.agentImage && (
                            <Button
                              size="small"
                              onClick={() => setContainerNode(node)}
                            >
                              {newerVersion(version, node.info?.version ?? "")
                                ? t("更新命令")
                                : t("重建命令")}
                            </Button>
                          )}
                        <Tooltip title={blockedReason(node)}>
                          {/* A disabled button gets no pointer events. */}
                          <span>
                            <Button
                              disabled={!!blockedReason(node)}
                              onClick={() => {
                                setStartError("");
                                setTarget({
                                  address: node.address,
                                  name: displayNode(node.address, node),
                                  version,
                                });
                              }}
                            >
                              {t("更新")}
                            </Button>
                          </span>
                        </Tooltip>
                      </Stack>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </TableContainer>
        </Box>
      )}
      {snapshot && !snapshot.agents.length && agentsOnly && (
        <Typography color="text.secondary">{t("暂无执行节点")}</Typography>
      )}
      {snapshot && (
        <BackupManagement
          agentsOnly={agentsOnly}
          updateBusy={masterBusy || queueBusy}
        />
      )}
      <Dialog
        open={!!target}
        onClose={() => !starting && setTarget(undefined)}
        fullWidth
        maxWidth="xs"
      >
        <DialogTitle>
          {target?.explicit
            ? t("安装实验版本 {version}？", {
                version: displayVersion(target.version),
              })
            : t("更新 {name}", { name: target?.name ?? "" })}
        </DialogTitle>
        <DialogContent>
          {target?.explicit && (
            <Alert severity="warning" sx={{ mb: 2 }}>
              {t(
                "这是实验性的预发布版本，不会出现在正常更新中，可能包含未完成的功能或问题。请仅在测试环境或明确需要时安装；之后可在新的稳定版发布时正常更新。",
              )}
            </Alert>
          )}
          <Typography>
            {t(
              "将安装 {version}，服务会重启。安装器会备份当前版本，启动失败时回退。",
              { version: displayVersion(target?.version) },
            )}
          </Typography>
          {(target?.address || target?.allAgents) && (
            <Typography sx={{ mt: 1 }} color="text.secondary">
              {t("正在执行的子任务会中断，节点重新连接后自动恢复。")}
            </Typography>
          )}
          {target?.explicit && (
            <Typography sx={{ mt: 1 }} color="text.secondary">
              {t("执行节点可在之后跟随 Master 更新到此版本。")}
            </Typography>
          )}
          {target?.allAgents && (
            <Typography sx={{ mt: 1 }} color="text.secondary">
              {t(
                "共 {count} 个可升级节点。前一台恢复后再更新下一台，失败时停止。",
                { count: eligibleCount },
              )}
            </Typography>
          )}
          {startError && (
            <Alert severity="error" sx={{ mt: 2 }}>
              {startError}
            </Alert>
          )}
        </DialogContent>
        <DialogActions>
          <Button disabled={starting} onClick={() => setTarget(undefined)}>
            {t("取消")}
          </Button>
          <Button
            variant="contained"
            disabled={starting}
            onClick={() => void start()}
          >
            {starting
              ? t("正在提交")
              : target?.explicit
                ? t("确认安装实验版本")
                : t("确认更新")}
          </Button>
        </DialogActions>
      </Dialog>
      <Dialog
        open={!!containerNode}
        onClose={() => setContainerNode(undefined)}
        fullWidth
        maxWidth="md"
      >
        <DialogTitle>
          {t(
            containerRecreate
              ? "重建 Docker 执行节点 {name}"
              : "更新 Docker 执行节点 {name}",
            {
              name: containerNode
                ? displayNode(containerNode.address, containerNode)
                : "",
            },
          )}
        </DialogTitle>
        <DialogContent>
          {containerCommands && (
            <Stack gap={2.5}>
              {containerRecreate && (
                <Alert severity="info">
                  {t(
                    "该节点已与 Master 版本一致，无需更新。需要修改容器参数（例如添加本地目录挂载）时，可以用下面的命令重新创建容器，并在 docker run 中加入新的参数。",
                  )}
                </Alert>
              )}
              <Typography>
                {t(
                  "在该节点所在的主机上运行下面的命令，用镜像 {image} 重新创建容器。节点身份和配置保存在数据卷中，会保留；正在执行的子任务会中断，节点重新连接后自动恢复。",
                  { image: snapshot?.agentImage ?? "" },
                )}
              </Typography>
              <CommandBlock
                label={t("用 docker run 加入的节点")}
                value={containerCommands.run}
              />
              <Typography variant="body2" color="text.secondary">
                {t(
                  "创建容器时如果加了其他参数（如本地目录挂载），请在 docker run 中一并保留。",
                )}
              </Typography>
              <CommandBlock
                label={t("用安装脚本以 Docker Compose 部署的节点")}
                value={containerCommands.compose}
              />
              <Typography variant="body2" color="text.secondary">
                {t(
                  "先把 compose 文件中的 image 改为 {image}，再运行上面的命令。安装时指定了其他目录时，请替换 compose 文件路径。",
                  { image: snapshot?.agentImage ?? "" },
                )}
              </Typography>
            </Stack>
          )}
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setContainerNode(undefined)}>
            {t("关闭")}
          </Button>
        </DialogActions>
      </Dialog>
    </Stack>
  );
}
