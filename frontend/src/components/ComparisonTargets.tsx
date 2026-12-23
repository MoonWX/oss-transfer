import { useEffect, useRef, useState, type ReactNode } from "react";
import { useLocation } from "react-router-dom";
import {
  Alert,
  Box,
  Button,
  Chip,
  Divider,
  LinearProgress,
  MenuItem,
  Paper,
  Stack,
  Typography,
} from "@mui/material";
import { api, useApi } from "../lib/api";
import { t, useI18n } from "../lib/i18n";
import { nodeName, type RegisteredNode } from "../lib/nodeRegistry";
import { formatNumber } from "./Common";
import SelectField from "./SelectField";

// Task links point at the saved run, never at the submit button. A selected
// individual result has its own focus target. Don't move focus on each poll.
export function useComparisonAnchor(ready: boolean) {
  const { hash, search, key } = useLocation();
  const params = new URLSearchParams(search);
  const linked = hash === "#result" && !params.get("comparison");
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!linked || !ready || !ref.current) return;
    ref.current.focus({ preventScroll: true });
    ref.current.scrollIntoView({ block: "start" });
  }, [linked, ready, key]);
  return {
    task: Number(params.get("comparisonTask")),
    anchor: linked ? { ref, tabIndex: -1 } : undefined,
  };
}

export type BoundNode = {
  id: string;
  address: string;
  root: string;
  unverified?: boolean;
  available?: boolean;
};
export function boundOptions(
  nodes: BoundNode[] | undefined,
  members: RegisteredNode[],
) {
  return (nodes ?? []).map((n) => {
    const member = members.find(
      (v) => v.id === n.id || (!v.id && v.address === n.address),
    );
    return {
      value: n.id,
      label: member ? nodeName(member) : n.address,
      offline: !member?.online || n.available === false,
    };
  });
}
export function preferredNode(
  options: { value: string; offline: boolean }[],
  shared?: boolean,
  unchecked?: boolean,
) {
  if (unchecked) return "";
  if (options.length === 1) return options[0].value;
  return shared ? (options.find((o) => !o.offline)?.value ?? "") : "";
}

export type Target = {
  taskId: number;
  bucket?: string;
  expected: number;
  nodes?: BoundNode[];
  sharedDirectory?: boolean;
  sharedUnchecked?: boolean;
};
export type ComparisonGroupPlan = { token: string; targets: Target[] };
export type Part = {
  destination?: string;
  taskId: number;
  node?: string;
  id?: string;
  status: string;
  reason?: string;
  compared: number;
  matched: number;
  probe?: boolean;
  unverified?: boolean;
};
type Run = {
  id: string;
  taskId: number;
  token: string;
  mode: string;
  active: boolean;
  parts: Part[];
};

export function modeWarning(mode: string) {
  switch (mode) {
    case "size-only":
      return t("大小相同的文件，内容也可能不同。");
    case "content":
      return t("SHA-256 会读取两端内容，可能产生流量费用。");
    default:
      return t("元数据一致不代表内容一致。");
  }
}

export function comparisonReason(code?: string) {
  switch (code) {
    case "CANCELED":
      return t("已取消");
    case "NO_MATCH":
      return t("没有符合任务筛选条件的对象。");
    case "OFFLINE":
      return t("节点离线，无法确认比对结果。");
    case "UPGRADE":
      return t("请升级执行节点后重试。");
    case "BUSY":
      return t("节点正在执行其他比对。");
    case "STALE":
      return t("补传分配已变化，请刷新。");
    case "STORAGE":
      return t("请检查存储连接。");
    case "INCOMPLETE":
      return t("未核对全部分配对象，请查看结果。");
    case "STOPPED":
      return t("比对已中止。");
    case "UNKNOWN":
      return t("节点未返回结果，请核对状态。");
    default:
      return t("无法读取比对结果。");
  }
}

export function checkedPart(part: Part, expected?: number) {
  return (
    part.status === "COMPLETED" &&
    !part.reason &&
    !part.probe &&
    !part.unverified &&
    Number.isSafeInteger(part.compared) &&
    part.compared > 0 &&
    Number.isSafeInteger(part.matched) &&
    part.matched >= 0 &&
    part.matched <= part.compared &&
    (expected === undefined || part.compared === expected)
  );
}

export function comparisonStatus(part: Part, mode: string, expected?: number) {
  if (part.status === "PENDING")
    return (
      <Typography variant="body2" color="text.secondary">
        {t("等待比对")}
      </Typography>
    );
  if (part.status === "RUNNING")
    return (
      <Typography variant="body2" color="primary">
        {t("比对中")}
      </Typography>
    );
  if (part.status === "EMPTY") return null;
  if (!checkedPart(part, expected))
    return (
      <Chip
        size="small"
        color="warning"
        variant="outlined"
        label={
          part.unverified && part.status === "COMPLETED"
            ? t("仅当前节点")
            : t("未核对")
        }
      />
    );
  const differences = part.compared - part.matched;
  return (
    <Chip
      size="small"
      color={differences ? "warning" : "success"}
      variant="outlined"
      label={
        differences
          ? t("{n} 个差异", { n: formatNumber(differences) })
          : mode === "size-only"
            ? t("大小一致")
            : mode === "metadata"
              ? t("元数据一致")
              : t("内容一致")
      }
    />
  );
}

export function ComparisonMethod({
  mode,
  onChange,
  disabled,
  metadata,
}: {
  mode: string;
  onChange: (value: string) => void;
  disabled: boolean;
  metadata: boolean;
}) {
  return (
    <SelectField
      size="small"
      label={t("比对方式")}
      sx={{ width: { xs: "100%", sm: 220 }, flexShrink: 0 }}
      value={mode}
      disabled={disabled}
      onChange={(e) => onChange(e.target.value)}
    >
      <MenuItem value="size-only">{t("仅比较大小")}</MenuItem>
      {metadata && (
        <MenuItem value="metadata">{t("元数据（不读取内容）")}</MenuItem>
      )}
      <MenuItem value="content">{t("内容 SHA-256（流式）")}</MenuItem>
    </SelectField>
  );
}

type Props = {
  plan: ComparisonGroupPlan;
  reloadToken: number;
  taskId: number;
  focused?: number;
  source: string;
  prefix: string;
  destinationPrefix: string;
  members: RegisteredNode[];
  onSelect: (id: string) => void;
  onChanged: () => void;
  refreshScope: () => void;
  risk: (mode: string) => string;
  children: ReactNode;
};

export function ComparisonTargets({
  plan,
  reloadToken,
  taskId,
  focused,
  source,
  prefix,
  destinationPrefix,
  members,
  onSelect,
  onChanged,
  refreshScope,
  risk,
  children,
}: Props) {
  useI18n();
  const path = "/api/master/tasks/" + taskId + "/comparison-group";
  const [poll, setPoll] = useState(false);
  const query = useApi<{ data: Run | null }>(path, poll ? 2000 : 0);
  const lastReload = useRef(reloadToken);
  useEffect(() => {
    if (reloadToken !== lastReload.current) {
      lastReload.current = reloadToken;
      void query.refresh();
    }
  }, [reloadToken, query.refresh]);
  const saved = query.data?.data;
  const { anchor } = useComparisonAnchor(!!query.data);
  const run =
    saved?.token === plan.token && saved.taskId === taskId ? saved : null;
  const [choice, setChoice] = useState("");
  const [nodes, setNodes] = useState<Record<number, string>>({});
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const previous = useRef("");
  const busy = pending || !!saved?.active;
  const mode = run?.active ? run.mode : choice || run?.mode || "size-only";
  const shown = !query.error && run?.mode === mode ? run : null;
  useEffect(() => {
    if (!saved) return;
    setPoll(saved.active);
    const key = saved.id + "-" + saved.active;
    if (previous.current && previous.current !== key) onChanged();
    previous.current = key;
  }, [saved, onChanged]);

  const rows = plan.targets.map((target) => {
    const options = boundOptions(target.nodes, members);
    const part = shown?.parts.find((p) => p.taskId === target.taskId);
    const unchecked =
      target.sharedUnchecked || target.nodes?.some((n) => n.unverified);
    const pinned = part?.node;
    const selected =
      nodes[target.taskId] ??
      pinned ??
      preferredNode(options, target.sharedDirectory, unchecked);
    const active = options.some((o) => o.value === selected && !o.offline);
    const offline = !target.bucket && !options.some((o) => !o.offline);
    const needsNode =
      target.expected > 0 && !target.bucket && !active && !offline;
    const changed = !!part?.node && part.node !== selected;
    const unavailable = offline || needsNode;
    const current = changed
      ? undefined
      : unavailable && part?.status === "COMPLETED"
        ? { ...part, status: "UNVERIFIED", reason: "OFFLINE" }
        : unchecked && part
          ? { ...part, unverified: true }
          : part;
    return {
      target,
      options,
      selected,
      part,
      needsNode,
      offline,
      unchecked,
      current,
      changed,
      unavailable,
    };
  });
  const blocked = busy || !!query.error || !query.data;
  const hasResults =
    !!shown || rows.some((r) => r.offline && r.target.expected > 0);
  const complete =
    !blocked &&
    rows.some((r) => r.target.expected > 0) &&
    rows.every(
      ({ target, current }) =>
        target.expected === 0 ||
        (current?.id && checkedPart(current, target.expected)),
    );
  async function submit(retry?: number) {
    if (blocked) return;
    setPending(true);
    setError("");
    try {
      const selected = Object.fromEntries(
        rows
          .filter((r) => r.selected && (!retry || retry === r.target.taskId))
          .map((r) => [r.target.taskId, r.selected]),
      );
      await api(path, {
        method: "POST",
        body: {
          token: plan.token,
          mode,
          nodes: selected,
          previous: saved?.id,
          retryTaskId: retry,
        },
      });
      setPoll(true);
      await query.refresh();
      onChanged();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      await query.refresh();
    } finally {
      setPending(false);
    }
  }

  return (
    <Paper
      {...anchor}
      role={anchor && "region"}
      aria-label={anchor && t("比对结果")}
      variant="outlined"
      sx={{
        p: { xs: 2, md: 3 },
        minWidth: 0,
        containerType: "inline-size",
        scrollMarginTop: { xs: 76, md: 16 },
      }}
    >
      <Stack spacing={2}>
        <Stack
          direction={{ xs: "column", sm: "row" }}
          gap={1.5}
          alignItems={{ sm: "center" }}
          justifyContent="space-between"
        >
          <Stack spacing={0.5} minWidth={0}>
            <Typography variant="h6">
              {t("任务 #{id} · {n} 个目标", {
                id: taskId,
                n: plan.targets.length,
              })}
            </Typography>
            <Stack
              direction="row"
              gap={1}
              alignItems="baseline"
              flexWrap="wrap"
            >
              <Typography
                variant="body2"
                color="text.secondary"
                sx={{ overflowWrap: "anywhere" }}
              >
                {source}
                {prefix && "/" + prefix}
              </Typography>
              {children}
            </Stack>
          </Stack>
          <ComparisonMethod
            mode={mode}
            onChange={setChoice}
            disabled={busy}
            metadata={plan.targets.every((row) => row.bucket || !row.expected)}
          />
        </Stack>
        {busy && <LinearProgress />}
        <Stack
          divider={<Divider />}
          sx={{ borderBlock: "1px solid", borderColor: "divider" }}
        >
          {rows.map(
            ({
              target: r,
              options,
              part,
              selected,
              offline,
              needsNode,
              unchecked,
              current,
              changed,
              unavailable,
            }) => {
              const original = r.taskId === taskId;
              const title = original
                ? t("原目标")
                : t("补传 #{id}", { id: r.taskId });
              const node = r.nodes?.find((n) => n.id === selected);
              const root = r.bucket || node?.root;
              const pathLabel = root
                ? destinationPrefix
                  ? root.replace(/\/$/, "") + "/" + destinationPrefix
                  : root
                : "";
              const retry =
                part &&
                r.expected > 0 &&
                (changed ||
                  part.status === "UNVERIFIED" ||
                  (current?.status === "COMPLETED" &&
                    (!checkedPart(current, r.expected) ||
                      current.compared !== current.matched)));
              const reasonText = current?.reason
                ? comparisonReason(current.reason)
                : offline && !current && r.expected > 0
                  ? comparisonReason("OFFLINE")
                  : "";
              return (
                <Box
                  key={r.taskId}
                  role="group"
                  aria-label={title}
                  aria-current={focused === r.taskId || undefined}
                  sx={{
                    display: "grid",
                    gridTemplateColumns: {
                      xs: "minmax(0,1fr) auto",
                      sm: "minmax(100px,auto) minmax(0,1fr) auto",
                    },
                    ...(hasResults && {
                      "@container (min-width: 760px)": {
                        gridTemplateColumns: "108px minmax(0,1fr) auto 244px",
                      },
                    }),
                    columnGap: 2,
                    rowGap: 0.75,
                    py: 1.5,
                    alignItems: "center",
                  }}
                >
                  <Typography
                    variant="body2"
                    fontWeight={600}
                    color={focused === r.taskId ? "primary.main" : undefined}
                  >
                    {title}
                  </Typography>
                  <Stack
                    sx={{
                      gridRow: { xs: 2, sm: 1 },
                      gridColumn: { xs: "1 / -1", sm: 2 },
                      minWidth: 0,
                    }}
                    gap={0.75}
                  >
                    {pathLabel && (
                      <Typography
                        variant="body2"
                        sx={{
                          overflowWrap: "anywhere",
                          whiteSpace: "pre-wrap",
                        }}
                      >
                        {pathLabel}
                      </Typography>
                    )}
                    {!r.bucket &&
                      r.expected > 0 &&
                      (options.length > 1 || unchecked) && (
                        <SelectField
                          label={t("执行节点")}
                          size="small"
                          sx={{ mt: 0.5, maxWidth: 340 }}
                          disabled={busy || !!part?.probe}
                          value={selected}
                          onChange={(e) =>
                            setNodes({ ...nodes, [r.taskId]: e.target.value })
                          }
                        >
                          {options.map((o) => (
                            <MenuItem
                              key={o.value}
                              value={o.value}
                              disabled={o.offline}
                            >
                              {o.label}
                              {o.offline ? " · " + t("离线") : ""}
                            </MenuItem>
                          ))}
                        </SelectField>
                      )}
                    {!r.bucket && options.length === 1 && !unchecked && (
                      <Typography variant="caption" color="text.secondary">
                        {options[0].label}
                      </Typography>
                    )}
                  </Stack>
                  <Typography
                    variant="body2"
                    color="text.secondary"
                    sx={{ textAlign: "right" }}
                  >
                    {t("{n} 个文件", { n: formatNumber(r.expected) })}
                  </Typography>
                  {(reasonText || (part && part.status !== "EMPTY")) && (
                    <Stack
                      direction="row"
                      alignItems="center"
                      flexWrap="wrap"
                      gap={1}
                      sx={{
                        gridColumn: "1 / -1",
                        "@container (min-width: 760px)": {
                          gridColumn: 4,
                        },
                      }}
                    >
                      {current && comparisonStatus(current, mode, r.expected)}
                      {(offline || (needsNode && part?.probe)) && (
                        <Button size="small" onClick={refreshScope}>
                          {t("刷新节点")}
                        </Button>
                      )}
                      {current?.id && current.status !== "PENDING" && (
                        <Button
                          size="small"
                          onClick={() => onSelect(current.id!)}
                        >
                          {current.status === "RUNNING"
                            ? t("查看进度")
                            : t("查看结果")}
                        </Button>
                      )}
                      {retry && !unavailable && (
                        <Button
                          size="small"
                          disabled={blocked}
                          onClick={() => submit(r.taskId)}
                        >
                          {part.probe ? t("核对状态") : t("重试")}
                        </Button>
                      )}
                    </Stack>
                  )}
                  {reasonText && (
                    <Typography
                      variant="body2"
                      color="warning.main"
                      sx={{
                        gridColumn: "1 / -1",
                        "@container (min-width: 760px)": {
                          gridColumn: "2 / -1",
                        },
                      }}
                    >
                      {reasonText}
                    </Typography>
                  )}
                  {unchecked && r.expected > 0 && (
                    <Typography
                      variant="body2"
                      color="warning.main"
                      sx={{ gridColumn: "1 / -1" }}
                    >
                      {t(
                        "未验证共享目录。请手动选择节点，结果仅代表该节点可见的文件。",
                      )}
                    </Typography>
                  )}
                </Box>
              );
            },
          )}
        </Stack>
        {(error || query.error) && (
          <Alert
            severity="error"
            action={
              <Button
                onClick={() => {
                  setError("");
                  refreshScope();
                  void query.refresh();
                }}
              >
                {t("刷新")}
              </Button>
            }
          >
            {error || query.error}
          </Alert>
        )}
        <Stack
          direction={{ xs: "column", sm: "row" }}
          alignItems={{ sm: "center" }}
          gap={1.5}
          justifyContent="space-between"
        >
          <Typography color="warning.main" variant="body2">
            {risk(mode)}
          </Typography>
          <Button
            variant="contained"
            sx={{ flexShrink: 0, alignSelf: "end" }}
            onClick={() => submit()}
            disabled={
              blocked ||
              rows.some((r) => r.needsNode) ||
              !rows.some((r) => r.target.expected > 0 && !r.offline)
            }
          >
            {complete ? t("重新比对") : t("比对全部目标")}
          </Button>
        </Stack>
      </Stack>
    </Paper>
  );
}
