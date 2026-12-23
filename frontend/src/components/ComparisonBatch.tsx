import { useEffect, useRef, useState } from "react";
import { Link as RouterLink } from "react-router-dom";
import {
  Alert,
  Box,
  Button,
  Dialog,
  DialogActions,
  DialogContent,
  DialogContentText,
  DialogTitle,
  Divider,
  LinearProgress,
  Menu,
  MenuItem,
  Paper,
  Stack,
  Typography,
} from "@mui/material";
import {
  ArrowBackRounded,
  ExpandMoreRounded,
  RefreshRounded,
} from "@mui/icons-material";
import { api, useApi } from "../lib/api";
import { formatDate, t, useI18n } from "../lib/i18n";
import { formatNumber } from "./Common";
import {
  checkedPart,
  comparisonStatus,
  comparisonReason,
  useComparisonAnchor,
  type Part,
} from "./ComparisonTargets";
import ListPagination from "./ListPagination";

export type BatchSummary = {
  id: string;
  startedAt: string;
  tasks: number;
  targets: number;
  mode: string;
  stopped?: boolean;
};
type Batch = BatchSummary & {
  groups: {
    taskId: number;
    active: boolean;
    oneWay?: boolean;
    parts: Part[];
  }[];
};
const batchPath = "/api/master/comparison-batches/";

function method(mode: string) {
  return mode === "content"
    ? "SHA-256"
    : mode === "metadata"
      ? t("元数据")
      : t("仅比较大小");
}

// This menu is absent until the first real batch. Individual comparisons
// keep their ordinary history and links to differences and exports.
export function BatchHistory({ batches }: { batches?: BatchSummary[] }) {
  const [anchor, setAnchor] = useState<HTMLElement | null>(null);
  if (!batches?.length) return null;
  return (
    <>
      <Button
        size="small"
        aria-haspopup="menu"
        aria-expanded={!!anchor}
        onClick={(e) => setAnchor(e.currentTarget)}
        endIcon={<ExpandMoreRounded />}
      >
        {t("批量记录")}
      </Button>
      <Menu
        open={!!anchor}
        anchorEl={anchor}
        onClose={() => setAnchor(null)}
        slotProps={{ paper: { sx: { maxHeight: 380 } } }}
      >
        {batches.map((b) => (
          <MenuItem
            key={b.id}
            component={RouterLink}
            to={"/tools?comparisonBatch=" + encodeURIComponent(b.id)}
            onClick={() => setAnchor(null)}
          >
            <Box py={0.5}>
              <Typography variant="body2">
                {formatDate(new Date(b.startedAt))}
              </Typography>
              <Typography variant="caption" color="text.secondary">
                {method(b.mode)} ·{" "}
                {t("{tasks} 个任务 · {targets} 个目标", {
                  tasks: formatNumber(b.tasks),
                  targets: formatNumber(b.targets),
                })}
              </Typography>
            </Box>
          </MenuItem>
        ))}
      </Menu>
    </>
  );
}

function finished(p: Part) {
  return p.status !== "PENDING" && p.status !== "RUNNING";
}
function needsReview(p: Part) {
  return (
    finished(p) &&
    p.reason !== "CANCELED" &&
    (!checkedPart(p) || p.compared !== p.matched)
  );
}
function title(root: number, part: Part, multiple: boolean) {
  if (!multiple) return t("任务 #{id}", { id: root });
  return part.taskId === root
    ? t("任务 #{id} · 原目标", { id: root })
    : t("任务 #{id} · 补传 #{target}", { id: root, target: part.taskId });
}

export function ComparisonBatch({
  id,
  onSelect,
  onChanged,
  reloadToken,
}: {
  id: string;
  onSelect: (id: string) => void;
  onChanged: () => void;
  reloadToken: number;
}) {
  useI18n();
  const [poll, setPoll] = useState(false);
  const path = /^[A-Za-z0-9_-]+$/.test(id)
    ? batchPath + encodeURIComponent(id)
    : null;
  const query = useApi<{ data: Batch }>(path, poll ? 2000 : 0);
  const batch = query.data?.data;
  const [review, setReview] = useState(false);
  const [confirm, setConfirm] = useState(false);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const [page, setPage] = useState<number>();
  const [pageSize, setPageSize] = useState(25);
  const previous = useRef(reloadToken);
  const active = !!batch?.groups?.some((g) => g.active);
  const valid = !query.error && batch?.id === id && Array.isArray(batch.groups);
  const { anchor, task } = useComparisonAnchor(valid);
  useEffect(() => {
    if (!batch) return;
    if (poll && !active) onChanged();
    setPoll(active);
  }, [batch, active, poll, onChanged]);
  useEffect(() => {
    if (previous.current !== reloadToken) {
      previous.current = reloadToken;
      void query.refresh();
    }
  }, [reloadToken, query.refresh]);

  const historyLink = (
    <Button
      component={RouterLink}
      to="/tools"
      size="small"
      startIcon={<ArrowBackRounded />}
    >
      {t("比对历史")}
    </Button>
  );
  if (!batch && query.loading) return <LinearProgress />;
  if (!valid) {
    return (
      <Stack alignItems="flex-start" spacing={1}>
        {historyLink}
        <Alert
          severity="error"
          action={
            path && (
              <Button onClick={() => void query.refresh()}>{t("重试")}</Button>
            )
          }
        >
          {query.error || t("无法读取比对结果。")}
        </Alert>
      </Stack>
    );
  }
  const rows = batch.groups.flatMap((g) =>
    g.parts
      .filter((p) => p.status !== "EMPTY")
      .map((p) => ({
        part: p,
        root: g.taskId,
        name: title(g.taskId, p, g.parts.length > 1),
      })),
  );
  const done = rows.filter((r) => finished(r.part)).length;
  const waiting = rows.filter((r) => r.part.status === "PENDING").length;
  const issues = rows.filter((r) => needsReview(r.part));
  const narrowed = review && issues.length > 0;
  const filtered = narrowed ? issues : rows;
  const target = filtered.findIndex((r) => r.root === task);
  const current = Math.min(
    page ?? Math.floor(Math.max(0, target) / pageSize),
    Math.max(0, Math.ceil(filtered.length / pageSize) - 1),
  );
  const shown = filtered.slice(current * pageSize, (current + 1) * pageSize);
  async function stop() {
    if (!confirm || pending || !path) return;
    setPending(true);
    setError("");
    try {
      await api(path + "/stop", { method: "POST", body: {} });
      await query.refresh();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setPending(false);
      setConfirm(false);
    }
  }
  return (
    <Paper
      {...(target < 0 && anchor)}
      role={target < 0 && anchor ? "region" : undefined}
      aria-label={target < 0 && anchor ? t("比对结果") : undefined}
      variant="outlined"
      sx={{
        p: { xs: 2, md: 3 },
        minWidth: 0,
        containerType: "inline-size",
        scrollMarginTop: { xs: 76, md: 16 },
      }}
    >
      <Stack gap={1.5}>
        <Stack
          direction="row"
          alignItems="center"
          justifyContent="space-between"
          flexWrap="wrap"
          gap={1}
        >
          <Box>
            <Typography component="h2" variant="h6">
              {t("批量比对")}
            </Typography>
            <Typography variant="body2" color="text.secondary">
              {method(batch.mode)} ·{" "}
              {t("已结束 {done} / {total}", {
                done: formatNumber(done),
                total: formatNumber(rows.length),
              })}
              {batch.groups.some((g) => g.oneWay) && (
                <Box
                  component="span"
                  sx={{
                    display: "block",
                    textWrap: "balance",
                    "@container (min-width: 650px)": {
                      display: "inline",
                      "&::before": { content: '" · "' },
                    },
                  }}
                >
                  {t("忽略目标端多出的对象")}
                </Box>
              )}
            </Typography>
          </Box>
          <Stack direction="row" flexWrap="wrap" gap={1}>
            {!!issues.length && (
              <Button
                size="small"
                variant={narrowed ? "outlined" : "text"}
                aria-pressed={narrowed}
                onClick={() => {
                  setReview(!narrowed);
                  setPage(0);
                }}
              >
                {narrowed
                  ? t("显示全部")
                  : t("仅看差异和未核对项（{count}）", {
                      count: formatNumber(issues.length),
                    })}
              </Button>
            )}
            {historyLink}
            <Button
              size="small"
              startIcon={<RefreshRounded />}
              onClick={() => {
                void query.refresh();
                onChanged();
              }}
            >
              {t("刷新")}
            </Button>
            {waiting > 0 && !batch.stopped && (
              <Button size="small" onClick={() => setConfirm(true)}>
                {t("取消排队")}
              </Button>
            )}
          </Stack>
        </Stack>
        {active && (
          <LinearProgress
            variant="determinate"
            value={(100 * done) / Math.max(1, rows.length)}
          />
        )}
        {error && <Alert severity="error">{error}</Alert>}
        <Stack
          divider={<Divider />}
          sx={{ borderTop: 1, borderColor: "divider" }}
        >
          {shown.map(({ part: p, name }, index) => (
            <Box
              {...(target === current * pageSize + index && anchor)}
              role="group"
              aria-label={name}
              aria-current={target === current * pageSize + index || undefined}
              key={p.taskId}
              sx={{
                display: "grid",
                gridTemplateColumns: "minmax(0,1fr) auto",
                gap: 1,
                alignItems: "center",
                scrollMarginTop: { xs: 76, md: 16 },
                py: 1.25,
                "@container (min-width: 650px)": {
                  gridTemplateColumns:
                    "clamp(142px, 18cqi, 204px) minmax(0,1fr) auto 114px",
                  columnGap: 2,
                },
              }}
            >
              <Typography
                variant="body2"
                fontWeight={600}
                sx={{ overflowWrap: "anywhere" }}
              >
                {name}
              </Typography>
              {p.destination && (
                <Typography
                  variant="body2"
                  color="text.secondary"
                  sx={{
                    gridRow: 2,
                    gridColumn: "1/-1",
                    overflowWrap: "anywhere",
                    whiteSpace: "pre-wrap",
                    "@container (min-width: 650px)": {
                      gridColumn: 2,
                      gridRow: 1,
                    },
                  }}
                >
                  {p.destination}
                </Typography>
              )}
              <Box
                sx={{
                  justifySelf: "end",
                  "@container (min-width: 650px)": {
                    gridColumn: 3,
                    gridRow: 1,
                  },
                }}
              >
                {p.reason === "CANCELED" ? (
                  <Typography variant="body2" color="text.secondary">
                    {t("已取消")}
                  </Typography>
                ) : (
                  comparisonStatus(p, batch.mode)
                )}
              </Box>
              {p.reason && p.reason !== "CANCELED" && (
                <Typography
                  variant="body2"
                  color="warning.main"
                  sx={{
                    gridColumn: "1/-1",
                    "@container (min-width: 650px)": {
                      gridColumn: "2/-1",
                      gridRow: 2,
                    },
                  }}
                >
                  {comparisonReason(p.reason)}
                </Typography>
              )}
              {p.unverified && p.status === "COMPLETED" && (
                <Typography
                  variant="body2"
                  color="warning.main"
                  sx={{
                    gridColumn: "1/-1",
                    "@container (min-width: 650px)": { gridColumn: "2/-1" },
                  }}
                >
                  {t("结果仅代表当前节点。")}
                </Typography>
              )}
              {p.id && p.status !== "PENDING" && p.reason !== "OFFLINE" && (
                <Button
                  size="small"
                  onClick={() => onSelect(p.id!)}
                  sx={{
                    justifySelf: "start",
                    "@container (min-width: 650px)": {
                      gridColumn: 4,
                      gridRow: 1,
                      justifySelf: "end",
                    },
                  }}
                >
                  {p.status === "RUNNING" ? t("查看进度") : t("查看结果")}
                </Button>
              )}
            </Box>
          ))}
        </Stack>
        {filtered.length > 10 && (
          <ListPagination
            count={filtered.length}
            page={current}
            pageSize={pageSize}
            onPageChange={setPage}
            onPageSizeChange={(n) => {
              setPageSize(n);
              setPage(0);
            }}
          />
        )}
      </Stack>
      <Dialog
        open={confirm}
        onClose={() => !pending && setConfirm(false)}
        aria-labelledby="comparison-stop-title"
      >
        <DialogTitle id="comparison-stop-title">{t("取消排队")}</DialogTitle>
        <DialogContent>
          <DialogContentText>
            {t("尚未开始的比对将取消，已开始的比对会继续。")}
          </DialogContentText>
        </DialogContent>
        <DialogActions>
          <Button disabled={pending} onClick={() => setConfirm(false)}>
            {t("返回")}
          </Button>
          <Button
            variant="contained"
            disabled={!confirm || pending}
            onClick={stop}
          >
            {t("取消排队")}
          </Button>
        </DialogActions>
      </Dialog>
    </Paper>
  );
}
