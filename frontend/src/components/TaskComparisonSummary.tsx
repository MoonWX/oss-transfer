import { Box, Button, Stack, Typography, useTheme } from "@mui/material";
import { Link as RouterLink } from "react-router-dom";
import { formatDate, formatNumber, t } from "../lib/i18n";

export type ComparisonSummary = {
  state: "RUNNING" | "MATCHED" | "DIFFERENT";
  mode: "size-only" | "metadata" | "content";
  objects: number;
  targets: number;
  differences: number;
  oneWay?: boolean;
  rootTaskId: number;
  comparisonId?: string;
  batchId?: string;
  createdAt: string;
  finishedAt?: string;
};

/** Never infer a match from missing or contradictory server data. */
export function validComparison(
  value: ComparisonSummary | undefined,
  task: { taskIndex: number; recoveryOf?: number; recoverySummary?: unknown },
): value is ComparisonSummary {
  if (
    !value ||
    !Number.isSafeInteger(value.rootTaskId) ||
    value.rootTaskId <= 0
  )
    return false;
  // A recovery can itself be recovered. The current root can precede its
  // immediate parent, but cannot be newer than it.
  if (task.recoveryOf) {
    if (
      !Number.isSafeInteger(task.recoveryOf) ||
      task.recoveryOf >= task.taskIndex ||
      value.rootTaskId > task.recoveryOf
    )
      return false;
  } else if (value.rootTaskId !== task.taskIndex) return false;
  const grouped = !!(task.recoveryOf || task.recoverySummary);
  if (
    !grouped &&
    (value.targets !== 1 || (value.state !== "RUNNING" && !value.comparisonId))
  )
    return false;
  return (
    (value.comparisonId == null ||
      (typeof value.comparisonId === "string" &&
        !!value.comparisonId.trim())) &&
    (value.batchId == null ||
      (typeof value.batchId === "string" && !!value.batchId.trim())) &&
    ["size-only", "metadata", "content"].includes(value.mode) &&
    value.targets > 0 &&
    value.objects >= value.targets &&
    typeof value.createdAt === "string" &&
    Number.isFinite(Date.parse(value.createdAt)) &&
    [value.objects, value.targets, value.differences].every(
      (n) => Number.isSafeInteger(n) && n >= 0,
    ) &&
    ((value.state === "RUNNING" && value.differences === 0) ||
      (value.state === "MATCHED" && value.differences === 0) ||
      (value.state === "DIFFERENT" && value.differences > 0))
  );
}

function resultsLink(summary: ComparisonSummary) {
  const { targets, rootTaskId, comparisonId, batchId } = summary;
  if (targets === 1 && comparisonId)
    return `/tools?comparison=${encodeURIComponent(comparisonId)}#result`;
  if (targets === 1 && batchId)
    return `/tools?comparisonBatch=${encodeURIComponent(batchId)}&comparisonTask=${rootTaskId}#result`;
  // A recovery can have only one nonempty destination and still be a group.
  return `/tools?comparisonTask=${rootTaskId}#result`;
}

function summaryTime(summary: ComparisonSummary) {
  const end = summary.state !== "RUNNING" && summary.finishedAt;
  const hasEnd = !!end && Date.parse(end) >= Date.parse(summary.createdAt);
  const timestamp = hasEnd ? end : summary.createdAt;
  if (!timestamp || !Number.isFinite(Date.parse(timestamp))) return "";
  const date = new Date(timestamp);
  const time = formatDate(date, {
    year:
      date.getFullYear() === new Date().getFullYear() ? undefined : "numeric",
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  });
  return hasEnd ? time : t("开始于 {time}", { time });
}

export default function TaskComparisonSummary({
  summary,
  onClose,
}: {
  summary: ComparisonSummary;
  onClose: () => void;
}) {
  const { state, mode, oneWay } = summary;
  const warningColor =
    useTheme().palette.mode === "dark" ? "warning.light" : "warning.dark";
  const running = state === "RUNNING";
  const matched = state === "MATCHED";
  const outcome = running
    ? t("比对中")
    : !matched
      ? t("有差异")
      : mode === "metadata"
        ? t("元数据一致")
        : mode === "content"
          ? t("内容一致")
          : t("大小一致");
  const method =
    mode === "metadata"
      ? t("元数据")
      : mode === "content"
        ? "SHA-256"
        : t("仅比较大小");
  const details = [
    summaryTime(summary),
    (!matched || mode === "content") && method,
    t("{objects} 个源对象 · {targets} 个目标", {
      objects: formatNumber(summary.objects),
      targets: formatNumber(summary.targets),
    }),
    state === "DIFFERENT" &&
      t("{n} 个差异", { n: formatNumber(summary.differences) }),
  ].filter(Boolean);
  const risks = [
    mode === "size-only" && t("仅比较大小，可能漏掉同大小的内容改动。"),
    mode === "metadata" && t("元数据一致不代表内容一致。"),
    oneWay && t("仅核对源对象，不含目标端多出的对象。"),
  ]
    .filter(Boolean)
    .join(" ");
  return (
    <Box data-testid="task-comparison-summary" sx={{ mb: 2 }}>
      <Box
        sx={{
          bgcolor: "action.hover",
          borderRadius: 1,
          py: 1.25,
          px: 1.75,
          display: "grid",
          alignItems: "center",
          columnGap: 1,
          gridTemplateColumns: "minmax(0,1fr) auto",
          gridTemplateAreas: {
            xs: '"title link" "details details"',
            sm: '"title link" "details link"',
          },
          overflowWrap: "anywhere",
        }}
      >
        <Stack
          direction="row"
          flexWrap="wrap"
          columnGap={1.5}
          rowGap={0.25}
          sx={{ gridArea: "title" }}
        >
          {!running && (
            <Typography variant="body2" fontWeight={600}>
              {t("上次比对")}
            </Typography>
          )}
          <Typography
            variant="body2"
            fontWeight={600}
            color={state === "DIFFERENT" ? warningColor : "text.primary"}
          >
            {outcome}
          </Typography>
        </Stack>
        <Typography
          color="text.secondary"
          variant="caption"
          sx={{
            gridArea: "details",
            display: "flex",
            flexWrap: "wrap",
            columnGap: "10px",
            wordBreak: "keep-all",
            // Keep separators in the gap and out of the start of wrapped lines.
            overflow: "hidden",
            "& > span": { position: "relative", maxWidth: "100%" },
            "& > span + span::before": {
              content: '"·"',
              position: "absolute",
              right: "100%",
              width: "10px",
              textAlign: "center",
            },
          }}
        >
          {details.map((part, index) => (
            <span key={index}>{part}</span>
          ))}
        </Typography>
        <Button
          component={RouterLink}
          size="small"
          to={resultsLink(summary)}
          onClick={onClose}
          sx={{ gridArea: "link", px: { xs: 0.5, sm: 1 } }}
        >
          {running ? t("查看进度") : t("查看结果")}
        </Button>
      </Box>
      {risks && (
        <Typography
          variant="caption"
          color={warningColor}
          display="block"
          sx={{ mt: 0.75, px: 0.5, overflowWrap: "anywhere" }}
        >
          {risks}
        </Typography>
      )}
    </Box>
  );
}
