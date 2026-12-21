import { Alert, Box, Link, Stack, Typography } from "@mui/material";
import { Link as RouterLink } from "react-router-dom";
import { t, useI18n } from "../lib/i18n";
import type { RecoverySummary } from "../lib/taskStatus";
import { formatNumber, statusLabels } from "./Common";

export default function RecoveryOutcome({
  summary,
  originalStatus,
  originalMessage,
  exceptionLink,
}: {
  summary: RecoverySummary;
  originalStatus: string;
  originalMessage?: string;
  exceptionLink?: string;
}) {
  useI18n();
  const done = summary.status === "RECOVERED";
  const running = summary.status === "RECOVERING";
  const review = summary.status === "RECOVERY_REVIEW";
  const written = formatNumber(summary.written);
  const remaining = formatNumber(Math.max(0, summary.total - summary.written));
  const title = done
    ? t("已向新目标补传 {n} 个对象", { n: written })
    : running
      ? t("已补传 {written} / {total} 个对象", {
          written,
          total: formatNumber(summary.total),
        })
      : review
        ? t("已补传 {written} 个对象，{remaining} 个待核对", {
            written,
            remaining,
          })
        : t("已补传 {written} 个对象，{remaining} 个未完成", {
            written,
            remaining,
          });
  return (
    <Alert
      data-testid="recovery-outcome"
      severity={done ? "success" : running ? "info" : "warning"}
      sx={{
        mb: 2,
        overflowWrap: "anywhere",
        "& .MuiAlert-message": { minWidth: 0, flexGrow: 1 },
      }}
    >
      <Typography variant="body2" fontWeight={600}>
        {title}
      </Typography>
      {summary.skipped > 0 && (
        <Typography variant="caption" display="block">
          {t("已跳过 {n} 个对象，请核对源和新目标。", {
            n: formatNumber(summary.skipped),
          })}
        </Typography>
      )}
      {review && summary.total - summary.written > summary.skipped && (
        <Typography variant="caption" display="block">
          {t("部分对象无法确认写入结果，请检查任务报告。")}
        </Typography>
      )}
      <Stack
        direction="row"
        alignItems="baseline"
        flexWrap="wrap"
        columnGap={1.5}
        rowGap={0.5}
        mt={0.5}
      >
        {summary.taskIds.length > 0 && (
          <Typography variant="body2">{t("补传任务")}</Typography>
        )}
        {summary.taskIds.map((id) => (
          <Link
            component={RouterLink}
            underline="hover"
            key={id}
            to={"/tasks?taskId=" + id}
            aria-label={t("任务 #{id}", { id })}
            fontWeight={600}
          >
            #{id}
          </Link>
        ))}
        <Box
          component="details"
          sx={{
            "&[open]": { flexBasis: "100%" },
            "& summary": {
              cursor: "pointer",
              color: "inherit",
              fontSize: "0.8125rem",
              width: "fit-content",
            },
          }}
        >
          <summary>{t("原目标记录")}</summary>
          <Typography variant="body2" sx={{ mt: 0.75 }}>
            {statusLabels[originalStatus] || originalStatus}
            {originalMessage ? " · " + originalMessage : ""}
          </Typography>
          {exceptionLink && (
            <Link
              component={RouterLink}
              underline="hover"
              to={exceptionLink}
              variant="body2"
            >
              {t("查看失败对象")}
            </Link>
          )}
        </Box>
      </Stack>
    </Alert>
  );
}
