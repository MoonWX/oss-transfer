import { displayStatus, type RecoverySummary } from "../lib/taskStatus";
import { useRef, useState } from "react";
import {
  AddRounded,
  CloseRounded,
  DownloadRounded,
  RemoveCircleOutlineRounded,
} from "@mui/icons-material";
import {
  Alert,
  Box,
  Button,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  IconButton,
  MenuItem,
  Stack,
  TextField,
  Tooltip,
  Typography,
} from "@mui/material";
import { api, ApiError, download, useApi, useNotify } from "../lib/api";
import { t, useI18n } from "../lib/i18n";
import { getByteUnits } from "../lib/byteUnits";
import { useNodeLabels } from "../lib/workerStatus";
import type { NodeDisplay } from "../lib/nodeRegistry";
import { formatBytes, formatNumber } from "./Common";
import SelectField from "./SelectField";
import { OssFields, type Connection } from "./StorageFields";

export type RecoveryTask = {
  recoverySummary?: RecoverySummary;
  taskIndex: number;
  status: string;
  direction?: string;
  sourceS3Alias?: string;
  sourceBucket?: string;
  failedObjectCount?: number;
  executionNodeIp?: string;
  syncState?: unknown;
  sync?: unknown;
  legacyHistorical?: boolean;
  migrationRecoveryRequired?: boolean;
  prefix?: string;
  objectKey?: string;
  nodeBindings?: { executionNodeIp: string }[];
  legacy?: unknown;
};

export const canRedirect = (task: RecoveryTask) =>
  !["RECOVERING", "RECOVERED"].includes(displayStatus(task)) &&
  ["PARTIAL_FAILED", "FAILED", "STOPPED"].includes(task.status) &&
  (task.direction === "OSS_TO_LOCAL" || task.direction === "OSS_TO_OSS") &&
  !task.syncState &&
  !task.sync &&
  !task.legacyHistorical &&
  !task.migrationRecoveryRequired &&
  !task.legacy;

const base = "/api/master/task-recovery/";
const timeoutMs = 15 * 60 * 1000;
type Node = NodeDisplay & {
  executionNodeIp: string;
  reachable: boolean;
  localTransferSupported: boolean;
};
type Target = {
  key: number;
  type: "OSS" | "LOCAL";
  node: string;
  path: string;
  alias: string;
  bucket: string;
  limit: string;
};
type Allocation = { files: number; bytes: number; freeBytes?: number };
type Plan = {
  planId?: string;
  taskCount: number;
  groups: Array<{
    taskId: number;
    files: number;
    bytes: number;
    review: number;
    unassigned: number;
    unassignedBytes: number;
    targets: Allocation[];
  }>;
};

export function ExportUnfinished({
  tasks,
  disabled,
  compact,
}: {
  tasks: RecoveryTask[];
  disabled?: boolean;
  compact?: boolean;
}) {
  useI18n();
  const notify = useNotify();
  const [working, setWorking] = useState(false);
  async function save() {
    setWorking(true);
    try {
      const headers = await download(base + "export", "unfinished.zip", {
        method: "POST",
        body: { taskIds: tasks.map((r) => r.taskIndex) },
        timeoutMs,
        expectedType: "application/zip",
      });
      const count = formatNumber(headers.get("X-Recovery-Files"));
      const review = Number(headers.get("X-Recovery-Review"));
      if (headers.get("X-Recovery-Incomplete") === "true")
        notify(t("扫描或结果不完整，请核对清单中的 summary.json。"), "warning");
      else if (review)
        notify(
          t("已导出 {count} 个文件，另有 {review} 个需复核。", {
            count,
            review: formatNumber(review),
          }),
          "warning",
        );
      else notify(t("已导出 {count} 个未传文件。", { count }));
    } catch (err) {
      notify((err as Error).message, "error");
    } finally {
      setWorking(false);
    }
  }
  const title = t("导出未传清单");
  return (
    <Button
      sx={
        compact
          ? {
              minWidth: { xs: 40, sm: "auto" },
              "& .MuiButton-startIcon": { m: { xs: 0, sm: "0 8px 0 -2px" } },
            }
          : undefined
      }
      aria-label={title}
      title={title}
      disabled={disabled}
      loading={working}
      size="small"
      startIcon={<DownloadRounded />}
      onClick={() => void save()}
    >
      <Box
        component="span"
        sx={compact ? { display: { xs: "none", sm: "inline" } } : undefined}
      >
        {title}
      </Box>
    </Button>
  );
}

function newTarget(key: number, type: Target["type"], node = ""): Target {
  return { key, type, node, path: "", alias: "", bucket: "", limit: "" };
}
function describe(n: number, size: number) {
  return t("{n} 个文件", { n: formatNumber(n) }) + " · " + formatBytes(size);
}

export default function RecoveryDialog({
  tasks,
  onClose,
  onCreated,
}: {
  tasks: RecoveryTask[];
  onClose: () => void;
  onCreated: () => void;
}) {
  useI18n();
  const notify = useNotify();
  const label = useNodeLabels();
  // Keep the input and its conversion together if another tab changes units
  // while an operator is editing or reviewing a recovery plan.
  const [limitUnits] = useState(getByteUnits);
  function parseLimit(text: string) {
    if (!text.trim()) return;
    const bytes = Math.floor(Number(text) * limitUnits.base ** 3);
    return Number.isSafeInteger(bytes) && bytes > 0 ? bytes : 0;
  }
  const next = useRef(0);
  const [groups, setGroups] = useState(() =>
    tasks.map((r) => [
      newTarget(
        ++next.current,
        r.direction === "OSS_TO_LOCAL" ? "LOCAL" : "OSS",
        r.executionNodeIp ??
          (r.nodeBindings?.length === 1
            ? r.nodeBindings[0].executionNodeIp
            : undefined),
      ),
    ]),
  );
  const [plan, setPlan] = useState<Plan>();
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const sending = useRef(false);
  const connections = useApi<{ configs: Connection[] }>(
    groups.some((g) => g.some((x) => x.type === "OSS"))
      ? "/api/master/s3-config"
      : null,
  );
  const configs = connections.data?.configs ?? [];
  const local = useApi<{ data: { nodes: Node[] } }>(
    groups.some((g) => g.some((x) => x.type === "LOCAL"))
      ? "/api/master/local-nodes"
      : null,
  );
  const nodes = (local.data?.data?.nodes ?? []).filter(
    (n) => n.localTransferSupported && n.reachable,
  );
  const nodeFor = (item: Target) =>
    nodes.find((n) => n.executionNodeIp === item.node) ??
    (!item.node && nodes.length === 1 ? nodes[0] : undefined);
  const update = (index: number, targets: Target[]) => {
    if (sending.current) return;
    setPlan(undefined);
    setError("");
    setGroups((list) => list.map((g, i) => (i === index ? targets : g)));
  };
  const pending = plan?.groups.reduce((n, g) => n + g.unassigned, 0) ?? 0;
  const review = plan?.groups.reduce((n, g) => n + g.review, 0) ?? 0;
  const count = groups.reduce((n, g) => n + g.length, 0);
  const invalid = groups.some((g) =>
    g.some(
      (x) =>
        parseLimit(x.limit) === 0 ||
        (x.type === "OSS"
          ? !x.bucket.trim() || !configs.some((c) => c.alias === x.alias)
          : !x.path.trim() || !nodeFor(x)),
    ),
  );
  const [request, setRequest] = useState<unknown>();
  const [uncertain, setUncertain] = useState(false);
  async function submit() {
    if (sending.current) return;
    sending.current = true;
    setBusy(true);
    setError("");
    try {
      if (!plan) {
        const prepared = tasks.map((r, i) => ({
          taskId: r.taskIndex,
          targets: groups[i].map((item) => ({
            type: item.type,
            limitBytes: parseLimit(item.limit),
            ...(item.type === "LOCAL"
              ? {
                  executionNodeIp: nodeFor(item)?.executionNodeIp,
                  localPath: item.path,
                }
              : { s3Alias: item.alias, bucket: item.bucket.trim() }),
          })),
        }));
        const { data } = await api<{ data: Plan }>(base + "preview", {
          method: "POST",
          body: { groups: prepared },
          timeoutMs,
        });
        if (
          data?.groups?.length !== tasks.length ||
          data.groups.some(
            (g, i) =>
              g.taskId !== tasks[i].taskIndex ||
              g.targets?.length !== groups[i].length,
          )
        )
          throw Error(t("无法确认分配结果，请重试。"));
        setRequest({ groups: prepared, planId: data.planId });
        setPlan(data);
      } else {
        if (!plan.planId || pending || plan.taskCount < 1) return;
        const result = await api<{ taskIds: number[] }>(base + "create", {
          method: "POST",
          body: request,
          timeoutMs,
        });
        if (
          result.taskIds?.length !== plan.taskCount ||
          !result.taskIds.every((x) => Number.isSafeInteger(x) && x > 0)
        )
          throw Error(t("无法确认分配结果，请重试。"));
        notify(
          t("已创建补传任务 {ids}", {
            ids: result.taskIds.map((id) => "#" + id).join(", "),
          }),
        );
        onCreated();
        onClose();
      }
    } catch (err) {
      const unknown =
        !!plan &&
        (!(err instanceof ApiError) || err.status < 400 || err.status >= 500);
      setUncertain(unknown);
      setError(
        unknown
          ? t("提交结果待确认。按原分配重试，不会重复创建。")
          : (err as Error).message,
      );
      if (plan && !unknown) setPlan(undefined);
    } finally {
      sending.current = false;
      setBusy(false);
    }
  }
  return (
    <Dialog
      open
      fullWidth
      maxWidth="md"
      aria-labelledby="recovery-title"
      onClose={() => {
        if (!busy) onClose();
      }}
      sx={{
        "& .MuiDialog-paper": {
          m: { xs: 1.5, sm: 3 },
          width: { xs: "calc(100% - 24px)", sm: "calc(100% - 48px)" },
        },
      }}
    >
      <DialogTitle
        component="div"
        sx={{
          display: "flex",
          alignItems: "center",
          gap: { xs: 0.25, sm: 1 },
          px: { xs: 2, sm: 3 },
        }}
      >
        <Typography component="h2" id="recovery-title" variant="inherit">
          {t("换目标补传")}
        </Typography>
        {tasks.length > 1 && (
          <Typography
            component="span"
            variant="body2"
            color="text.secondary"
            sx={{ display: { xs: "none", sm: "inline" } }}
          >
            {t("已选 {count} 项", { count: formatNumber(tasks.length) })}
          </Typography>
        )}
        <Box sx={{ ml: "auto" }}>
          <ExportUnfinished compact tasks={tasks} disabled={busy} />
        </Box>
        <IconButton aria-label={t("关闭")} disabled={busy} onClick={onClose}>
          <CloseRounded />
        </IconButton>
      </DialogTitle>
      <DialogContent
        key={plan ? "preview" : "edit"}
        sx={{ px: { xs: 2, sm: 3 }, pb: 1 }}
      >
        <Stack spacing={1.5} sx={{ pt: 0.5 }}>
          {groups.map((group, i) => {
            const task = tasks[i],
              summary = plan?.groups[i];
            const source = [
              task.sourceS3Alias,
              task.sourceBucket,
              task.objectKey || task.prefix,
            ]
              .filter(Boolean)
              .join("/");
            return (
              <Stack
                key={task.taskIndex}
                component="section"
                aria-label={t("任务 #{id}", { id: task.taskIndex })}
                spacing={1.75}
                sx={{
                  border: 1,
                  borderColor: "divider",
                  borderRadius: "18px",
                  p: { xs: 1.5, sm: 2 },
                  minWidth: 0,
                }}
              >
                <Stack
                  direction="row"
                  gap={1}
                  flexWrap="wrap"
                  alignItems="center"
                >
                  <Typography variant="subtitle2" fontWeight={600}>
                    {t("任务 #{id}", { id: task.taskIndex })}
                  </Typography>
                  <Typography
                    variant="body2"
                    color="text.secondary"
                    sx={{
                      overflowWrap: "anywhere",
                      order: { xs: 1, sm: 0 },
                      flexBasis: { xs: "100%", sm: "auto" },
                      flexGrow: 1,
                      flexShrink: 1,
                      minWidth: 0,
                    }}
                  >
                    {[
                      source,
                      summary
                        ? group.length > 1
                          ? describe(summary.files, summary.bytes)
                          : ""
                        : task.failedObjectCount
                          ? t("{n} 个对象失败", {
                              n: formatNumber(task.failedObjectCount),
                            })
                          : "",
                    ]
                      .filter(Boolean)
                      .join(" · ")}
                  </Typography>
                  {!plan && (
                    <Button
                      sx={{ ml: "auto" }}
                      size="small"
                      disabled={busy || count >= 128}
                      startIcon={<AddRounded />}
                      onClick={() =>
                        update(i, [
                          ...group,
                          newTarget(
                            ++next.current,
                            group.at(-1)!.type,
                            group.at(-1)!.node,
                          ),
                        ])
                      }
                    >
                      {t("添加目标")}
                    </Button>
                  )}
                </Stack>
                {group.map((item, j) => {
                  const slot = summary?.targets[j];
                  const node = nodeFor(item);
                  const change = (patch: Partial<Target>) =>
                    update(
                      i,
                      group.map((x) =>
                        x.key === item.key ? { ...item, ...patch } : x,
                      ),
                    );
                  if (slot)
                    return (
                      <Stack
                        key={item.key}
                        direction={{ xs: "column", sm: "row" }}
                        justifyContent="space-between"
                        gap={0.75}
                        alignItems={{ sm: "center" }}
                        sx={{ minWidth: 0, overflowWrap: "anywhere" }}
                      >
                        <Typography variant="body2">
                          {item.type === "LOCAL"
                            ? label(node?.executionNodeIp ?? item.node, node) +
                              " · " +
                              item.path
                            : item.alias + "/" + item.bucket}
                        </Typography>
                        <Stack
                          alignItems={{ sm: "end" }}
                          sx={{ flexShrink: 0 }}
                        >
                          <Typography
                            variant="body2"
                            fontWeight={550}
                            color={
                              slot.files ? "text.primary" : "text.secondary"
                            }
                          >
                            {slot.files
                              ? describe(slot.files, slot.bytes)
                              : t("未分配文件")}
                          </Typography>
                          {item.type === "LOCAL" && (
                            <Typography
                              variant="caption"
                              color="text.secondary"
                            >
                              {slot.freeBytes == null
                                ? t("无法获取可用空间")
                                : t("可用 {size}", {
                                    size: formatBytes(slot.freeBytes),
                                  })}
                            </Typography>
                          )}
                        </Stack>
                      </Stack>
                    );
                  return (
                    <Box
                      key={item.key}
                      component="fieldset"
                      aria-label={t("目标") + " " + (j + 1)}
                      disabled={busy}
                      sx={{
                        display: "grid",
                        border: 0,
                        p: 0,
                        m: 0,
                        minWidth: 0,
                        gridTemplateColumns: {
                          xs: "minmax(0,1fr) minmax(0,1fr) auto",
                          md: "minmax(138px,.9fr) minmax(0,3fr) minmax(132px,.75fr) 38px",
                        },
                        columnGap: 1.25,
                        rowGap: 2,
                        alignItems: "start",
                        "& > *": { minWidth: 0 },
                      }}
                    >
                      <SelectField
                        label={t("目标")}
                        value={item.type}
                        onChange={(e) =>
                          change(
                            newTarget(
                              item.key,
                              e.target.value as Target["type"],
                            ),
                          )
                        }
                      >
                        <MenuItem value="LOCAL">{t("本地目录")}</MenuItem>
                        <MenuItem value="OSS">{t("存储桶")}</MenuItem>
                      </SelectField>
                      <Box
                        sx={{
                          gridColumn: { xs: "1/-1", md: "2" },
                          gridRow: { xs: 2, md: 1 },
                        }}
                      >
                        {item.type === "LOCAL" ? (
                          <Box
                            sx={{
                              display: "grid",
                              gridTemplateColumns: {
                                xs: "minmax(0,1fr)",
                                sm: "minmax(0,2fr) minmax(0,3fr)",
                              },
                              gap: { xs: 2, sm: 1.25 },
                            }}
                          >
                            <SelectField
                              required
                              label={t("执行节点")}
                              value={node?.executionNodeIp ?? ""}
                              onChange={(e) => change({ node: e.target.value })}
                              helperText={
                                !local.loading && !nodes.length
                                  ? t("没有可用的执行节点")
                                  : undefined
                              }
                            >
                              {nodes.map((n) => (
                                <MenuItem
                                  key={n.executionNodeIp}
                                  value={n.executionNodeIp}
                                >
                                  {label(n.executionNodeIp, n)}
                                </MenuItem>
                              ))}
                            </SelectField>
                            <TextField
                              required
                              label={t("目标目录")}
                              value={item.path}
                              onChange={(e) => change({ path: e.target.value })}
                            />
                          </Box>
                        ) : (
                          <OssFields
                            side="目标"
                            configs={configs}
                            connection={configs.find(
                              (c) => c.alias === item.alias,
                            )}
                            bucket={item.bucket}
                            onAlias={(alias) => change({ alias, bucket: "" })}
                            onBucket={(bucket) => change({ bucket })}
                          />
                        )}
                      </Box>
                      <TextField
                        label={t("上限 {unit}", { unit: limitUnits.labels[3] })}
                        placeholder={t("不限")}
                        value={item.limit}
                        error={parseLimit(item.limit) === 0}
                        slotProps={{ htmlInput: { inputMode: "decimal" } }}
                        onChange={(e) => change({ limit: e.target.value })}
                      />
                      {group.length > 1 && (
                        <Tooltip title={t("移除目标")}>
                          <IconButton
                            aria-label={t("移除目标")}
                            onClick={() =>
                              update(
                                i,
                                group.filter((x) => x.key !== item.key),
                              )
                            }
                          >
                            <RemoveCircleOutlineRounded />
                          </IconButton>
                        </Tooltip>
                      )}
                    </Box>
                  );
                })}
                {!!summary?.unassigned && (
                  <Alert severity="error">
                    {t("还有 {value} 未分配。请增加目标或调整上限。", {
                      value: describe(
                        summary.unassigned,
                        summary.unassignedBytes,
                      ),
                    })}
                  </Alert>
                )}
              </Stack>
            );
          })}
          {!plan && count > tasks.length && (
            <Typography variant="caption" color="text.secondary">
              {t("大文件优先，按目标顺序分配。上限留空时使用可用空间。")}
            </Typography>
          )}

          {plan && !pending && plan.taskCount === 0 && (
            <Alert severity="info">{t("没有可自动补传的文件。")}</Alert>
          )}
        </Stack>
      </DialogContent>
      <Box
        sx={{
          px: { xs: 2, sm: 3 },
          pt: 0.5,
          maxHeight: "30vh",
          overflowY: "auto",
          flexShrink: 0,
        }}
      >
        {(error || local.error || connections.error) && (
          <Alert severity="error" sx={{ overflowWrap: "anywhere", mb: 1 }}>
            {error || local.error || connections.error}
          </Alert>
        )}
        <Alert severity="warning">
          {t("按源端当前版本补传，跳过目标已有文件。保留原目标记录。")}
          {tasks.some((task) => task.recoverySummary) && (
            <Box>{t("按原目标的未传清单重新分配，可能重复补传。")}</Box>
          )}
          {!!review && (
            <Box>
              {t(
                "另有 {n} 个文件需复核，已排除。请查看清单中的 review.jsonl。",
                { n: formatNumber(review) },
              )}
            </Box>
          )}
        </Alert>
      </Box>
      <DialogActions
        sx={{ px: { xs: 2, sm: 3 }, py: 2, flexWrap: "wrap", rowGap: 1 }}
      >
        <Button
          disabled={busy}
          onClick={() => {
            if (!plan || uncertain) onClose();
            else {
              setPlan(undefined);
              setError("");
            }
          }}
        >
          {plan && !uncertain ? t("调整目标") : t("取消")}
        </Button>
        <Button
          variant="contained"
          loading={busy}
          disabled={
            plan ? !plan.planId || !!pending || !plan.taskCount : invalid
          }
          onClick={() => void submit()}
        >
          {!plan
            ? t("预览分配")
            : uncertain
              ? t("确认提交结果")
              : !plan.planId
                ? t("创建补传任务")
                : t("创建 {n} 个任务", { n: plan.taskCount })}
        </Button>
      </DialogActions>
    </Dialog>
  );
}
