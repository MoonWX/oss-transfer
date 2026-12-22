import { useEffect, useRef, useState } from "react";
import { useNavigate } from "react-router-dom";
import {
  Alert,
  Box,
  Button,
  Checkbox,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  Divider,
  FormControlLabel,
  LinearProgress,
  MenuItem,
  Stack,
  TextField,
  Typography,
} from "@mui/material";
import { api, getToken } from "../lib/api";
import { t, useI18n } from "../lib/i18n";
import { useNodeLabels } from "../lib/workerStatus";
import { formatNumber } from "./Common";
import SelectField from "./SelectField";
import {
  ComparisonMethod,
  modeWarning,
  type Target,
} from "./ComparisonTargets";

type Item = {
  taskId: number;
  sourceKind: "S3" | "LOCAL" | "URL";
  sourceBucket?: string;
  sourcePrefix?: string;
  destPrefix?: string;
  scope: "object" | "prefix";
  targets: Target[];
};
type Plan = {
  token: string;
  items: Item[];
  skipped?: { taskId: number; reason: string }[];
};
type Route = {
  target: Target;
  node: string;
  offline: boolean;
  unchecked: boolean;
  needsNode: boolean;
  selector: boolean;
};

function skippedReason(code: string) {
  switch (code) {
    case "ACTIVE":
      return t("正在比对");
    case "OFFLINE":
      return t("无在线执行节点");
    case "UNFINISHED":
      return t("任务未完成");
    case "STALE":
      return t("补传清单不完整或仍在变更");
    case "UNSUPPORTED":
      return t("暂不支持比对");
    default:
      return t("无法读取任务配置。");
  }
}

// Pin each directory to one mount. Distribute independent verified shared
// directories over the eligible Agents without ever selecting an unchecked mount.
function initialNodes(items: Item[]) {
  const choices: Record<number, string> = {};
  const load = new Map<string, number>();
  for (const item of items) {
    for (const target of item.targets) {
      if (
        (item.targets.length > 1 && !target.expected) ||
        target.sharedUnchecked ||
        target.nodes?.some((n) => n.unverified)
      )
        continue;
      const online = target.nodes?.filter((n) => n.available) ?? [];
      if (!online.length || (online.length > 1 && !target.sharedDirectory))
        continue;
      const best = online.reduce((a, b) =>
        (load.get(a.id) ?? 0) <= (load.get(b.id) ?? 0) ? a : b,
      );
      choices[target.taskId] = best.id;
      load.set(best.id, (load.get(best.id) ?? 0) + 1);
    }
  }
  return choices;
}
function path(root?: string, prefix?: string) {
  return root && prefix
    ? root.replace(/[\\\/]$/, "") + "/" + prefix
    : root || prefix || "";
}
function destination(route: Route, item: Item) {
  const root =
    route.target.bucket ??
    route.target.nodes?.find((n) => n.id === route.node)?.root;
  return root ? path(root, item.destPrefix) : "";
}

function RouteNode({
  route,
  disabled,
  onChange,
}: {
  route: Route;
  disabled: boolean;
  onChange: (node: string) => void;
}) {
  const label = useNodeLabels();
  const { target, node, offline, selector } = route;
  if (offline)
    return (
      <Typography color="warning.main" variant="body2">
        {t("节点离线")}
      </Typography>
    );
  if (!selector)
    return target.nodes?.length === 1 ? (
      <Typography
        variant="body2"
        color="text.secondary"
        sx={{ overflowWrap: "anywhere" }}
      >
        {label(target.nodes[0].address)}
      </Typography>
    ) : null;
  return (
    <SelectField
      size="small"
      label={t("执行节点")}
      disabled={disabled}
      sx={{ width: { xs: "100%", sm: 196 }, minWidth: 0 }}
      value={node}
      onChange={(e) => onChange(e.target.value)}
    >
      {target.nodes?.map((n) => (
        <MenuItem key={n.id} value={n.id} disabled={!n.available}>
          {label(n.address)}
          {!n.available ? " · " + t("离线") : ""}
        </MenuItem>
      ))}
    </SelectField>
  );
}

function BatchItem({
  item,
  routes,
  disabled,
  choose,
}: {
  item: Item;
  routes: Route[];
  disabled: boolean;
  choose: (id: number, node: string) => void;
}) {
  const multi = item.targets.length > 1;
  const first = routes[0];
  const source =
    item.sourceKind === "URL"
      ? t("URL 清单")
      : path(
          item.sourceBucket ??
            first.target.nodes?.find((n) => n.id === first.node)?.root,
          item.sourcePrefix,
        );
  const node = (r: Route) => (
    <RouteNode
      route={r}
      disabled={disabled}
      onChange={(n) => choose(r.target.taskId, n)}
    />
  );
  const warning = (r: Route) =>
    r.unchecked &&
    !r.offline && (
      <Typography variant="body2" color="warning.main">
        {t("未验证共享目录。请手动选择节点，结果仅代表该节点可见的文件。")}
      </Typography>
    );
  const line = {
    display: "grid",
    alignItems: "center",
    gap: 1.5,
    gridTemplateColumns: {
      xs: "minmax(0,1fr)",
      sm: "minmax(0,1fr) fit-content(40%)",
    },
    minWidth: 0,
  };
  return (
    <Box
      py={1.5}
      role="group"
      aria-label={t("任务 #{id}", { id: item.taskId })}
      sx={{ overflowWrap: "anywhere" }}
    >
      <Box sx={line}>
        <Stack direction="row" gap={2} minWidth={0} alignItems="center">
          <Typography variant="body2" fontWeight={600} minWidth={44}>
            #{item.taskId}
          </Typography>
          <Box minWidth={0}>
            <Typography variant="body2" sx={{ whiteSpace: "pre-wrap" }}>
              {source || t("本地目录")}
            </Typography>
            {!multi && (
              <Typography
                variant="body2"
                color="text.secondary"
                sx={{ whiteSpace: "pre-wrap" }}
              >
                {destination(first, item)}
              </Typography>
            )}
          </Box>
        </Stack>
        {!multi && node(first)}
      </Box>
      {multi ? (
        <Box
          component="details"
          open={
            routes.some((r) => r.unchecked || r.offline || r.selector) ||
            undefined
          }
          sx={{ mt: 0.5, ml: { sm: "60px" } }}
        >
          <Typography
            component="summary"
            color="primary"
            variant="body2"
            sx={{ cursor: "pointer" }}
          >
            {routes.length > 4
              ? t("{n} 个目标", { n: formatNumber(routes.length) })
              : routes
                  .map(({ target }) =>
                    target.taskId === item.taskId
                      ? t("原目标")
                      : t("补传 #{id}", { id: target.taskId }),
                  )
                  .join(" · ")}
          </Typography>
          {routes.map((r) => (
            <Box key={r.target.taskId} mt={1.25}>
              <Box sx={line}>
                <Box>
                  <Typography variant="caption" color="text.secondary">
                    {r.target.taskId === item.taskId
                      ? t("原目标")
                      : t("补传 #{id}", { id: r.target.taskId })}
                  </Typography>
                  <Typography variant="body2" sx={{ whiteSpace: "pre-wrap" }}>
                    {destination(r, item)}
                  </Typography>
                </Box>
                {node(r)}
              </Box>
              {warning(r)}
            </Box>
          ))}
        </Box>
      ) : (
        warning(first)
      )}
    </Box>
  );
}

export default function BatchComparisonDialog({
  ids,
  onClose,
}: {
  ids: number[];
  onClose: () => void;
}) {
  useI18n();
  const navigate = useNavigate();
  const [plan, setPlan] = useState<Plan>();
  const [revision, setRevision] = useState(0);
  const [nodes, setNodes] = useState<Record<number, string>>({});
  const [mode, setMode] = useState("size-only");
  const [checkers, setCheckers] = useState("");
  const [oneWay, setOneWay] = useState(true);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const submitting = useRef(false);
  const live = useRef(false);
  useEffect(() => {
    const controller = new AbortController();
    live.current = true;
    setPlan(undefined);
    setError("");
    api<{ data: Plan }>("/api/master/comparison-batches/preview", {
      method: "POST",
      body: { taskIds: ids },
      signal: controller.signal,
    })
      .then(({ data }) => {
        if (controller.signal.aborted) return;
        if (
          !data?.token ||
          !Array.isArray(data.items) ||
          data.items.some(
            (item) =>
              !item.targets?.length ||
              (item.targets.length > 1 &&
                !item.targets.some((target) => target.expected > 0)),
          )
        )
          throw new Error(t("无法读取任务配置。"));
        setNodes(initialNodes(data.items));
        setPlan(data);
      })
      .catch((e) => {
        if (!controller.signal.aborted) setError(e.message || t("请求失败"));
      });
    return () => {
      live.current = false;
      controller.abort();
    };
  }, [ids, revision]);

  const skipped = new Map<string, string[]>();
  for (const row of plan?.skipped ?? []) {
    const ids = skipped.get(row.reason) ?? [];
    ids.push("#" + row.taskId);
    skipped.set(row.reason, ids);
  }
  const items = plan?.items ?? [];
  const groups = items.map((item) => {
    const routes = item.targets
      .filter((target) => item.targets.length === 1 || target.expected > 0)
      .map((target): Route => {
        const local = item.sourceKind === "LOCAL" || !target.bucket;
        const choices = target.nodes ?? [];
        const node = nodes[target.taskId] || "";
        const unchecked =
          !!target.sharedUnchecked || choices.some((n) => n.unverified);
        const offline = local && !choices.some((n) => n.available);
        return {
          target,
          node,
          unchecked,
          offline,
          selector: local && (unchecked || choices.length > 1),
          needsNode:
            local &&
            !offline &&
            !choices.some((n) => n.available && n.id === node),
        };
      });
    return { item, routes };
  });
  const routes = groups.flatMap((row) => row.routes);
  const metadata = groups.every(
    ({ item, routes }) =>
      item.sourceKind === "S3" && routes.every((r) => r.target.bucket),
  );
  const method = mode === "metadata" && !metadata ? "size-only" : mode;
  const canChooseExtras = items.some(
    (i) => i.scope === "prefix" && i.targets.length === 1,
  );
  const validCount =
    !checkers ||
    (/^[0-9]+$/.test(checkers) &&
      Number(checkers) > 0 &&
      Number(checkers) <= 64);
  const ready =
    !!plan &&
    routes.length > 0 &&
    validCount &&
    !pending &&
    !error &&
    !routes.some((r) => r.needsNode);
  async function start() {
    if (!plan || !ready || submitting.current) return;
    submitting.current = true;
    setPending(true);
    const session = getToken();
    try {
      const result = await api<{ data: { id: string } }>(
        "/api/master/comparison-batches",
        {
          method: "POST",
          body: {
            taskIds: ids,
            token: plan.token,
            mode: method,
            nodes,
            ...(canChooseExtras && oneWay ? { oneWay: true } : {}),
            ...(checkers ? { checkers: Number(checkers) } : {}),
          },
        },
      );
      if (!result.data?.id) throw new Error(t("请在比对历史中核对提交结果。"));
      if (!live.current || session !== getToken()) return;
      onClose();
      void navigate(
        "/tools?comparisonBatch=" + encodeURIComponent(result.data.id),
      );
    } catch (e) {
      if (live.current && session === getToken())
        setError(e instanceof Error ? e.message : String(e));
    } finally {
      submitting.current = false;
      if (live.current) setPending(false);
    }
  }
  return (
    <Dialog
      open
      fullWidth
      maxWidth="md"
      slotProps={{
        paper: {
          sx: {
            maxWidth: 784,
            m: { xs: 1.5, sm: 4 },
            width: { xs: "calc(100% - 24px)", sm: "calc(100% - 64px)" },
            maxHeight: { xs: "calc(100% - 24px)", sm: "calc(100% - 64px)" },
          },
        },
      }}
      onClose={() => {
        if (!pending) onClose();
      }}
      aria-labelledby="batch-comparison-title"
    >
      <DialogTitle
        component="div"
        sx={{
          display: "flex",
          alignItems: "center",
          justifyContent: "space-between",
          px: { xs: 2, sm: 3 },
          gap: 2,
          flexWrap: "wrap",
        }}
      >
        <Box>
          <Typography variant="h6" component="h2" id="batch-comparison-title">
            {t("批量比对")}
          </Typography>
          {plan && items.length > 0 && (
            <Typography variant="body2" color="text.secondary">
              {t("{tasks} 个任务 · {targets} 个目标", {
                tasks: formatNumber(items.length),
                targets: formatNumber(routes.length),
              })}
            </Typography>
          )}
        </Box>
        {items.length > 0 && (
          <ComparisonMethod
            mode={method}
            metadata={metadata}
            onChange={setMode}
            disabled={pending}
          />
        )}
      </DialogTitle>
      <DialogContent dividers sx={{ py: 0, px: { xs: 2, sm: 3 } }}>
        {!plan && !error && <LinearProgress />}
        {error && (
          <Alert
            severity="error"
            sx={{ my: 1.5 }}
            action={
              <Button onClick={() => setRevision((x) => x + 1)}>
                {t("刷新")}
              </Button>
            }
          >
            {error}
          </Alert>
        )}
        {!!plan?.skipped?.length && (
          <Box
            sx={{
              py: 1.5,
              color: "warning.main",
              overflowWrap: "anywhere",
              borderBottom: items.length ? 1 : 0,
              borderColor: "divider",
            }}
          >
            {Array.from(skipped).map(([reason, skip]) => (
              <Typography variant="body2" key={reason}>
                {t("跳过 {ids} · {reason}", {
                  ids: skip.join(", "),
                  reason: skippedReason(reason),
                })}
              </Typography>
            ))}
            {plan.skipped.some(
              (s) => s.reason === "OFFLINE" || s.reason === "ACTIVE",
            ) && (
              <Button
                size="small"
                disabled={pending}
                onClick={() => setRevision((x) => x + 1)}
              >
                {t("刷新")}
              </Button>
            )}
          </Box>
        )}
        {items.length > 0 && (
          <Box
            component="details"
            sx={{
              py: 1.5,
              borderBottom: 1,
              borderColor: "divider",
              "&[open] summary span": { display: "none" },
            }}
          >
            <Typography
              variant="body2"
              color="primary"
              component="summary"
              sx={{ cursor: "pointer" }}
            >
              {t("更多设置")}
              {canChooseExtras && oneWay && (
                <Typography
                  component="span"
                  variant="body2"
                  color="text.secondary"
                  sx={{ ml: 1.5 }}
                >
                  {t("忽略目标端多出的对象")}
                </Typography>
              )}
            </Typography>
            <Stack
              direction={{ xs: "column", sm: "row" }}
              mt={2}
              alignItems={{ sm: "center" }}
              gap={1.5}
            >
              <TextField
                size="small"
                type="number"
                disabled={pending}
                sx={{ maxWidth: 190 }}
                label={t("比对并发数")}
                placeholder={t("默认")}
                value={checkers}
                onChange={(e) => setCheckers(e.target.value)}
                slotProps={{
                  inputLabel: { shrink: true },
                  htmlInput: { min: 1, max: 64, step: 1 },
                }}
                error={!validCount}
                helperText={
                  !validCount ? t("并发数须为 1 至 64 的整数。") : undefined
                }
              />
              {canChooseExtras && (
                <FormControlLabel
                  disabled={pending}
                  control={
                    <Checkbox
                      checked={oneWay}
                      onChange={(e) => setOneWay(e.target.checked)}
                    />
                  }
                  label={
                    <Typography variant="body2">
                      {t("忽略目标端多出的对象")}
                    </Typography>
                  }
                />
              )}
            </Stack>
          </Box>
        )}
        <Stack divider={<Divider />}>
          {groups.map(({ item, routes }) => (
            <BatchItem
              key={item.taskId}
              item={item}
              routes={routes}
              choose={(id, node) =>
                setNodes((prev) => ({ ...prev, [id]: node }))
              }
              disabled={pending}
            />
          ))}
        </Stack>
      </DialogContent>
      <DialogActions
        sx={{ px: { xs: 2, sm: 3 }, py: 2, flexWrap: "wrap", gap: 1 }}
      >
        {items.length > 0 && (
          <Typography
            color="warning.main"
            variant="body2"
            sx={{ flex: "1 1 220px" }}
          >
            {modeWarning(method)}
          </Typography>
        )}
        <Stack direction="row" gap={1} sx={{ ml: "auto!important" }}>
          <Button disabled={pending} onClick={onClose}>
            {t("取消")}
          </Button>
          <Button disabled={!ready} variant="contained" onClick={start}>
            {t("开始比对")}
          </Button>
        </Stack>
      </DialogActions>
    </Dialog>
  );
}
