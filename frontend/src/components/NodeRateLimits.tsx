import { groupedCardRadius, radii } from "../theme";
import { useNodeLabels } from "../lib/workerStatus";
import { t, useI18n, formatNumber } from "../lib/i18n";
import { Link as RouterLink } from "react-router-dom";
import {
  Alert,
  Box,
  Button,
  Chip,
  LinearProgress,
  Stack,
  Typography,
} from "@mui/material";
import type {
  RateType,
  Rate,
  Adjustment,
  RateLimitSnapshot,
} from "../lib/rateStatus";
import { autoAdjustedRate, isBandwidthRate } from "../lib/rateStatus";
export type { RateType, Rate, Adjustment } from "../lib/rateStatus";
export const rateTypes: RateType[] = [
  "list",
  "put",
  "head",
  "bandwidth",
  "localOps",
  "localBandwidth",
];
/** Agents before local storage limits report no row for them. */
export const localRateTypes: RateType[] = ["localOps", "localBandwidth"];
export const rateNames: Record<RateType, string> = {
  get list() {
    return t("LIST 请求");
  },
  get put() {
    return t("PUT 请求");
  },
  get head() {
    return t("HEAD 请求");
  },
  get bandwidth() {
    return t("传输带宽");
  },
  get localOps() {
    return t("本地文件操作");
  },
  get localBandwidth() {
    return t("本地读写带宽");
  },
};
export const rateText = (
  value: number | null | undefined,
  bandwidth = false,
) =>
  value == null
    ? "—"
    : value <= 0
      ? t("不限速")
      : bandwidth
        ? `${formatNumber(value / 1_000_000, { maximumFractionDigits: 2 })} Mbps`
        : t("{value1} 次/秒", { value1: formatNumber(value) });
const currentText = (value: number | null | undefined, bandwidth: boolean) =>
  value == null
    ? "—"
    : bandwidth
      ? `${formatNumber(value / 1_000_000, { maximumFractionDigits: 2 })} Mbps`
      : t("{value1} 次/秒", { value1: formatNumber(value) });
export const rateTarget = (rate: Rate | undefined, type: RateType) =>
  isBandwidthRate(type) ? rate?.manualLimitBps : rate?.manualLimitQps;
export const adjustmentPhase = (event: Adjustment) => {
  if (event.manual || event.reasonCode === "MANUAL_SET") return t("手动设置");
  switch (event.reasonCode) {
    case "OSS_503":
      return t("自动降速");
    case "RECOVERY_STEP":
      return t("逐步恢复");
    case "RECOVERED":
      return t("已恢复目标");
    case "RAISE_STEP":
      return t("逐步提升");
    case "RAISED":
      return t("已达到新目标");
    default:
      return t("自动调整");
  }
};
export const adjustmentReason = (event: Adjustment) => {
  switch (event.reasonCode) {
    case "MANUAL_SET":
      return t("用户修改上限，保存后立即生效。");
    case "OSS_503":
      if (event.throttleCount != null && event.throttleWindowMs != null)
        return t(
          "OSS 限流响应（HTTP 503、429 或 SlowDown 等）：{value1} 秒内 {value2} 次，占该类请求的 {value3}%。",
          {
            value1: formatNumber(event.throttleWindowMs / 1000),
            value2: formatNumber(event.throttleCount),
            value3: percentText(
              (event.throttleCount /
                Math.max(1, event.throttleResponses ?? 0)) *
                100,
            ),
          },
        );
      return event.consecutive503Count != null &&
        event.consecutive503Threshold != null
        ? t("OSS 返回 HTTP 503；计数 {value1}，阈值 {value2}。", {
            value1: formatNumber(event.consecutive503Count),
            value2: formatNumber(event.consecutive503Threshold),
          })
        : t("OSS 返回 HTTP 503，触发节点降速。");
    case "RECOVERY_STEP":
      return t("定时恢复，提高运行上限；仍低于目标。");
    case "RECOVERED":
      return t("定时恢复，运行上限已达到目标。");
    case "RAISE_STEP":
      return t(
        "目标已调高（如修改 service.json 后重启），运行上限逐步提升；仍低于目标。未出现限流。",
      );
    case "RAISED":
      return t("运行上限已达到调高后的目标。");
    case "AUTO_ADJUST":
      return t("自动调整；未记录更具体的原因。");
    default:
      return t("历史记录未保存调整原因。");
  }
};
export const adjustmentDetailsPath = (workerIp: string, eventId: string) =>
  `/nodes/adjustments?${new URLSearchParams({ workerIp, eventId }).toString()}`;
const percentText = (value: number) =>
  formatNumber(value, { maximumFractionDigits: 1 });
export default function NodeRateLimits({
  ip,
  rateLimit,
  refreshMs,
  stale,
  onEdit,
}: {
  ip: string;
  rateLimit?: RateLimitSnapshot;
  refreshMs: number;
  stale: boolean;
  onEdit: (ip: string, type: RateType, target?: number) => void;
}) {
  useI18n();
  const nodeLabel = useNodeLabels();
  const uncertain = stale || refreshMs === 0;
  const activeAdjustments = [
    rateLimit?.list,
    rateLimit?.put,
    rateLimit?.head,
  ].filter((rate) => rate?.state === "REDUCED" || rate?.state === "RECOVERING");
  const latestAdjustment = activeAdjustments
    .map((rate) => rate?.lastAdjustment)
    .filter((event): event is Adjustment => Boolean(event))
    .sort(
      (a, b) =>
        (b.timestamp ?? 0) - (a.timestamp ?? 0) ||
        (b.sequence ?? 0) - (a.sequence ?? 0),
    )[0];
  return (
    <Stack spacing={2}>
      <Typography variant="subtitle2">{t("请求与带宽")}</Typography>
      {refreshMs === 0 && (
        <Alert severity="info">
          {t("自动刷新已暂停。以下状态为最近一次读取结果。")}
        </Alert>
      )}
      {stale && (
        <Alert severity="warning">
          {t("节点状态未更新。以下为上次读取值，当前限速与恢复进度待确认。")}
        </Alert>
      )}
      {!uncertain && activeAdjustments.length > 0 && (
        <Alert severity="warning" data-testid={`rate-notice-${ip}`}>
          <Stack spacing={0.5} alignItems="flex-start">
            <Typography variant="body2">
              {t("节点可能遭遇限速，已自动调整运行上限。")}
            </Typography>
            {latestAdjustment?.id &&
              latestAdjustment.detailsAvailable !== false && (
                <Button
                  component={RouterLink}
                  to={adjustmentDetailsPath(ip, latestAdjustment.id)}
                  color="inherit"
                  size="small"
                  sx={{ minWidth: 0, p: 0 }}
                >
                  {t("查看详情")}
                </Button>
              )}
          </Stack>
        </Alert>
      )}
      <Stack spacing={0.5}>
        {rateTypes.map((type, index) => {
          const rate = rateLimit?.[type];
          if (!rate && localRateTypes.includes(type)) return null;
          const bandwidth = isBandwidthRate(type);
          const current = bandwidth ? rate?.currentBps : rate?.currentQps;
          const limit = bandwidth ? rate?.limitBps : rate?.limitQps;
          const target = rateTarget(rate, type);
          const reduced =
            rate?.state === "REDUCED" || rate?.state === "RECOVERING";
          const configuredTarget = bandwidth
            ? rate?.configuredLimitBps
            : rate?.configuredLimitQps;
          const usesConfiguredTarget =
            rate?.limitSource === "CONFIG" ||
            (target != null &&
              configuredTarget != null &&
              target === configuredTarget);
          const hasRecoveryStatus = autoAdjustedRate(type);
          const recovered = !uncertain && rate?.state === "RECOVERED";
          const recovering = !uncertain && rate?.state === "RECOVERING";
          // A target raised in service.json is reached in steps; nothing
          // throttled the node.
          const raising = rate?.state === "RAISING";
          const stateLabel = uncertain
            ? t("状态待确认")
            : reduced
              ? rate?.state === "RECOVERING"
                ? t("逐步恢复")
                : t("自动降速")
              : raising
                ? t("按新目标逐步提升")
                : recovered
                  ? t("已恢复目标")
                  : target !== undefined && target <= 0
                    ? t("不限速")
                    : rate?.state === "NORMAL"
                      ? t("按目标运行")
                      : undefined;
          const showProgress =
            hasRecoveryStatus &&
            !uncertain &&
            target !== undefined &&
            target > 0 &&
            limit !== undefined &&
            (reduced || raising);
          const percentage =
            target && target > 0 && limit !== undefined
              ? Math.max(0, Math.min(100, (limit / target) * 100))
              : 0;
          return (
            <Box
              key={type}
              data-testid={`rate-${ip}-${type}`}
              sx={{
                containerType: "inline-size",
                border: 1,
                borderColor:
                  reduced && !uncertain
                    ? recovering
                      ? "info.main"
                      : "warning.main"
                    : raising && !uncertain
                      ? "info.main"
                      : "divider",
                borderRadius: groupedCardRadius(index, rateTypes.length),
                p: { xs: 2, sm: 2.5 },
                minWidth: 0,
              }}
            >
              <Stack
                direction="row"
                justifyContent="space-between"
                alignItems="center"
                spacing={1}
              >
                <Stack
                  direction="row"
                  spacing={1}
                  useFlexGap
                  flexWrap="wrap"
                  alignItems="center"
                  sx={{ minWidth: 0 }}
                >
                  <Typography variant="subtitle2">{rateNames[type]}</Typography>
                  {stateLabel && (
                    <Chip
                      label={stateLabel}
                      size="small"
                      variant="outlined"
                      color={
                        uncertain
                          ? "default"
                          : reduced
                            ? recovering
                              ? "info"
                              : "warning"
                            : raising
                              ? "info"
                              : recovered
                                ? "success"
                                : "default"
                      }
                    />
                  )}
                </Stack>
                <Button
                  size="small"
                  onClick={() => onEdit(ip, type, target)}
                  aria-label={t("调整 {value1} 的 {value2} 限速", {
                    value1: nodeLabel(ip),
                    value2: rateNames[type],
                  })}
                  sx={{ flexShrink: 0 }}
                >
                  {t("调整")}
                </Button>
              </Stack>
              <Box
                sx={{
                  display: "grid",
                  gridTemplateColumns: "repeat(3, minmax(0, 1fr))",
                  gap: 1.25,
                  mt: 2,
                  "@container (max-width: 360px)": {
                    gridTemplateColumns: "minmax(0,1fr)",
                    gap: 0.5,
                    mt: 1.25,
                    "& > *": {
                      display: "flex",
                      flexWrap: "wrap",
                      columnGap: 1.25,
                      alignItems: "center",
                      justifyContent: "space-between",
                    },
                  },
                }}
              >
                {[
                  {
                    label: t("运行上限"),
                    value: rateText(limit, bandwidth),
                  },
                  {
                    label: usesConfiguredTarget
                      ? t("配置目标")
                      : rate?.limitSource === "PERSISTED_MANUAL"
                        ? t("已保存目标")
                        : t("目标上限"),
                    value: rateText(target, bandwidth),
                  },
                  {
                    label: t("实测速率"),
                    value: currentText(current, bandwidth),
                  },
                ].map(({ label, value }) => (
                  <Box key={label}>
                    <Typography variant="caption" color="text.secondary">
                      {label}
                    </Typography>
                    <Typography
                      variant="body2"
                      sx={{
                        fontVariantNumeric: "tabular-nums",
                        overflowWrap: "anywhere",
                      }}
                    >
                      {value}
                    </Typography>
                  </Box>
                ))}
              </Box>
              {showProgress && (
                <Box sx={{ mt: 1.75 }}>
                  <Stack
                    direction="row"
                    justifyContent="space-between"
                    alignItems="baseline"
                    spacing={1}
                    sx={{ mb: 0.75 }}
                  >
                    <Typography variant="caption" color="text.secondary">
                      {t("运行上限 / 目标上限")}
                    </Typography>
                    <Typography variant="caption">
                      {percentText(percentage)}%
                    </Typography>
                  </Stack>
                  <LinearProgress
                    variant="determinate"
                    value={percentage}
                    color={
                      recovered
                        ? "success"
                        : recovering || raising
                          ? "info"
                          : "warning"
                    }
                    aria-label={t("{value1}运行上限占目标比例", {
                      value1: rateNames[type],
                    })}
                    aria-valuetext={t("{value1}%，运行上限占目标上限比例", {
                      value1: percentText(percentage),
                    })}
                    sx={{ height: 6, borderRadius: radii.pill }}
                  />
                </Box>
              )}
            </Box>
          );
        })}
      </Stack>
    </Stack>
  );
}
