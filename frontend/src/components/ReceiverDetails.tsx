import type { ReactNode } from "react";
import {
  Alert,
  Box,
  IconButton,
  Stack,
  Tooltip,
  Typography,
} from "@mui/material";
import { DnsOutlined, InfoOutlined, RefreshRounded } from "@mui/icons-material";
import { t as tr, formatDate } from "../lib/i18n";
import {
  drivers,
  queueFields,
  type Driver,
  type QueuePoint,
  type QueueStatus,
  type ReceiverStatus,
} from "../lib/queues";
import { formatNumber, HelpDetails } from "./Common";
import { ReadyLabel, ReceiverOptions, StatusDot } from "./ReceiverSetup";

function time(at?: number) {
  return at
    ? formatDate(at, { hour: "2-digit", minute: "2-digit", second: "2-digit" })
    : "—";
}

function explanation(driver: Driver) {
  switch (driver) {
    case "kafka":
      return tr(
        "各分区末尾与消费组位点的差值之和。未提交的分区从最早可读位点起算。",
      );
    case "redis":
      return tr("消费组未读和待确认的消息总数。");
    case "jetstream":
      return tr("持久消费者未读和待确认的消息总数。");
    case "rabbitmq":
      return tr("可投递的消息数，不含待确认消息。");
    case "sqs":
    case "smq":
      return tr("估算值，含处理中和延迟消息。");
    case "servicebus":
      return tr("队列中的活动消息数。");
    default:
      return tr("该队列暂不提供积压读数。");
  }
}

function History({ points }: { points: QueuePoint[] }) {
  // Keep gaps in the series visible. Never turn a missing reading into a zero.
  if (points.length < 2)
    return (
      <Typography color="text.secondary" variant="caption">
        {tr("等待更多采样")}
      </Typography>
    );
  const last = points[points.length - 1],
    first = points[0];
  const peak = points.reduce((high, p) => (high.lag > p.lag ? high : p));
  const x = (p: QueuePoint) =>
    (100 * (p.at - first.at)) / Math.max(1, last.at - first.at);
  const chunks: QueuePoint[][] = [];
  points.forEach((p, i) => {
    if (!i || p.at - points[i - 1].at > 15000) chunks.push([]);
    chunks[chunks.length - 1].push(p);
  });
  return (
    <Box sx={{ minWidth: 0 }}>
      <Typography
        component="div"
        color="primary.main"
        variant="caption"
        sx={{ textAlign: "right", fontWeight: 600 }}
      >
        {tr("峰值 {n}", { n: formatNumber(peak.lag) })}
      </Typography>
      <Box
        sx={{
          height: 40,
          position: "relative",
          borderBottom: "1px solid",
          borderColor: "divider",
          color: "primary.main",
        }}
      >
        <svg
          width="100%"
          height="100%"
          viewBox="0 0 100 40"
          role="img"
          aria-label={tr("队列积压趋势")}
          preserveAspectRatio="none"
        >
          {chunks.map((segment) => {
            const coords = segment
              .map(
                (p) => x(p) + "," + (38 - (35 * p.lag) / Math.max(peak.lag, 1)),
              )
              .join(" ");
            return (
              <g key={segment[0].at}>
                <polygon
                  points={
                    x(segment[0]) +
                    ",40 " +
                    coords +
                    " " +
                    x(segment[segment.length - 1]) +
                    ",40"
                  }
                  fill="currentColor"
                  fillOpacity={0.12}
                />
                <polyline
                  fill="none"
                  stroke="currentColor"
                  strokeWidth={1.7}
                  vectorEffect="non-scaling-stroke"
                  points={coords}
                />
              </g>
            );
          })}
        </svg>
        {points.map((p) => (
          <Tooltip
            key={p.at}
            title={
              time(p.at) + " · " + tr("{n} 条", { n: formatNumber(p.lag) })
            }
            enterTouchDelay={0}
          >
            <Box
              component="span"
              sx={{
                position: "absolute",
                top: 38 - (35 * p.lag) / Math.max(peak.lag, 1),
                left: x(p) + "%",
                transform: "translate(-50%,-50%)",
                p: 0.4,
                cursor: "crosshair",
                "&::before": {
                  content: '""',
                  display: "block",
                  bgcolor: "currentColor",
                  borderRadius: 8,
                  width: 6,
                  height: 6,
                  opacity:
                    points.length < 18 ||
                    p === peak ||
                    p === last ||
                    p === first
                      ? 1
                      : 0,
                },
                "&:hover::before": { opacity: 1 },
              }}
            />
          </Tooltip>
        ))}
      </Box>
      <Stack
        direction="row"
        justifyContent="space-between"
        color="text.secondary"
        mt={0.75}
      >
        <Typography variant="caption">{time(first.at)}</Typography>
        <Typography variant="caption">{time(last.at)}</Typography>
      </Stack>
    </Box>
  );
}

function ReplicaList({
  replicas,
  stale,
}: {
  replicas: ReceiverStatus["replicas"];
  stale: boolean;
}) {
  const cols = [tr("副本"), tr("接收状态"), tr("队列连接"), tr("最近检查")];
  const labels = {
    ready: [tr("就绪"), "success.main", tr("已连接")],
    unavailable: [tr("未就绪"), "warning.main", tr("连接异常")],
    offline: [tr("离线"), "error.main", "—"],
    updating: [tr("同步配置中"), "info.main", tr("已连接")],
    unknown: [tr("状态未知"), "text.secondary", "—"],
  };
  return (
    <Box
      role="table"
      aria-label={tr("副本状态")}
      sx={{
        "& [role=row]": {
          display: "grid",
          gridTemplateColumns:
            "minmax(0,1.2fr) minmax(0,1.05fr) minmax(0,1fr) minmax(0,.86fr)",
          gap: 1,
          alignItems: "center",
          py: 1,
          overflowWrap: "anywhere",
          "& > :last-child": { textAlign: "right" },
        },
        "& [role=row]+[role=row]": {
          borderTop: "1px solid",
          borderColor: "divider",
        },
        "& [role=cell] small": { display: "none" },
        "@container (max-width: 415px)": {
          "& [role=row]:first-of-type": { display: "none" },
          "& [role=row]": {
            gridTemplateColumns: "minmax(0,1fr) minmax(0,1fr)",
            "& > :nth-of-type(even)": { textAlign: "right" },
          },
          "& [role=cell] small": {
            display: "block",
            color: "text.secondary",
            fontSize: 11,
          },
        },
      }}
    >
      <Box role="row">
        {cols.map((k) => (
          <Typography
            role="columnheader"
            key={k}
            color="text.secondary"
            variant="caption"
          >
            {k}
          </Typography>
        ))}
      </Box>
      {replicas.map((rep) => {
        const [label, color, broker] =
          labels[stale ? "unknown" : rep.state] ?? labels.unknown;
        const values = [
          <Box component="code" sx={{ fontSize: 13 }}>
            {rep.name}
          </Box>,
          <StatusDot color={color}>{label}</StatusDot>,
          broker,
          time(rep.checkedAt),
        ];
        return (
          <Box key={rep.name} role="row">
            {cols.map((k, i) => (
              <Box key={k} role="cell" sx={{ typography: "body2" }}>
                <small>{k}</small>
                {values[i]}
              </Box>
            ))}
          </Box>
        );
      })}
    </Box>
  );
}

function receiverWarning(
  r: ReceiverStatus,
  state: string,
  enabled: boolean,
  stale: boolean,
) {
  if (stale) return tr("状态更新失败，恢复连接后自动刷新。");
  if (!enabled) return tr("回调已停用，新变更仅定期补漏。");
  if (state === "blocked") return tr("事件未能入库，等待重试。");
  if (state === "retrying" || state === "unavailable")
    return tr("队列连接异常，正在重试。");
  if (r.replicas.some((rep) => rep.state === "updating"))
    return tr("等待副本同步回调配置。");
  if (!r.ready) return tr("暂无可用副本，回调可能漏收。");
  if (r.ready === r.replicas.length) return "";
  const offline = r.replicas.find((rep) => rep.state === "offline");
  const available = r.replicas.find((rep) => rep.state === "ready");
  return r.replicas.length === 2 && offline && available
    ? tr("{offline} 已离线，{ready} 可接收事件。", {
        offline: offline.name,
        ready: available.name,
      })
    : tr("部分副本不可用，请检查负载均衡的健康检查。");
}

export function ReceiverDetails({
  queue,
  enabled,
  stale,
  refresh,
  children,
}: {
  queue: QueueStatus;
  enabled: boolean;
  stale: boolean;
  refresh: () => void;
  children: ReactNode;
}) {
  const r = queue.receiver;
  if (
    !r ||
    !drivers.includes(queue.type) ||
    !Array.isArray(r.replicas) ||
    !r.replicas.length
  )
    return (
      <Alert severity="warning" action={<ButtonRefresh refresh={refresh} />}>
        {tr("接收器状态不可用。")}
      </Alert>
    );
  const sample = stale ? undefined : r.sample;
  const at = Math.max(...r.replicas.map((p) => p.checkedAt ?? 0));
  const hint = explanation(queue.type);
  const warn = receiverWarning(r, queue.state, enabled, stale);
  return (
    <Stack
      spacing={1}
      data-testid="receiver-details"
      sx={{
        minWidth: 0,
        containerType: "inline-size",
        fontVariantNumeric: "tabular-nums",
      }}
    >
      <Stack direction="row" gap={1} alignItems="center" flexWrap="wrap">
        <DnsOutlined sx={{ fontSize: 18 }} />
        <Typography
          variant="body2"
          fontWeight={600}
          sx={{ overflowWrap: "anywhere" }}
        >
          {r.name}
        </Typography>
        {stale ? (
          <StatusDot color="text.secondary">{tr("未连接")}</StatusDot>
        ) : (
          <ReadyLabel ready={r.ready} total={r.replicas.length} />
        )}
        <Stack
          ml="auto"
          direction="row"
          gap={0.75}
          alignItems="center"
          color="text.secondary"
        >
          {!!at && (
            <Typography variant="caption">
              {stale
                ? tr("上次更新 {time}", { time: time(at) })
                : tr("更新于 {time}", { time: time(at) })}
            </Typography>
          )}
          <ButtonRefresh refresh={refresh} />
        </Stack>
      </Stack>
      <ReplicaList replicas={r.replicas} stale={stale} />
      <Box
        sx={{
          display: "grid",
          gridTemplateColumns: "minmax(0,.65fr) minmax(0,1.5fr)",
          alignItems: "center",
          gap: 2,
          bgcolor: "action.hover",
          borderRadius: "18px",
          p: 2,
          "@container (max-width: 355px)": {
            gridTemplateColumns: "minmax(0,1fr)",
            gap: 0.75,
          },
        }}
      >
        <Box sx={{ minWidth: 0, overflowWrap: "anywhere" }}>
          <Stack
            direction="row"
            alignItems="center"
            gap={0.5}
            color="text.secondary"
          >
            <Typography variant="body2">{tr("队列积压")}</Typography>
            <Tooltip title={hint} arrow describeChild enterTouchDelay={0}>
              <Box
                component="span"
                tabIndex={0}
                role="img"
                aria-label={tr("队列积压")}
                sx={{ display: "flex" }}
              >
                <InfoOutlined sx={{ fontSize: 15 }} />
              </Box>
            </Tooltip>
          </Stack>
          <Typography
            component="div"
            data-testid="queue-lag"
            color={sample?.lag ? "warning.main" : undefined}
            fontSize={28}
            fontWeight={550}
          >
            {sample ? formatNumber(sample.lag) : "—"}{" "}
            {sample && (
              <Typography component="span" variant="body2">
                {tr("条")}
              </Typography>
            )}
          </Typography>
          <Typography variant="caption" color="text.secondary">
            {queueFields(queue.type).name} · {queue.name}
          </Typography>
        </Box>
        {sample ? (
          <History points={r.history ?? [sample]} />
        ) : (
          <Typography variant="body2" color="text.secondary">
            {stale
              ? tr("等待重新连接")
              : ["amqp10", "rocketmq", "pubsub", "pulsar"].includes(queue.type)
                ? hint
                : tr("暂无有效采样")}
          </Typography>
        )}
      </Box>
      {warn && (
        <Alert severity="warning" sx={{ py: 0, overflowWrap: "anywhere" }}>
          {warn}
        </Alert>
      )}
      <Box
        sx={{
          display: "flex",
          alignItems: "start",
          flexWrap: "wrap",
          gap: 1.5,
          pt: 0.4,
          minWidth: 0,
          "& details[open]": { width: "100%" },
        }}
      >
        <HelpDetails summary={tr("队列详情")}>
          <ReceiverOptions profile={queue} queue={queue}>
            {sample && (
              <Typography variant="body2">
                {tr("采样时间")}　{time(sample.at)}
              </Typography>
            )}
            {sample?.end != null && sample.committed != null && (
              <Typography variant="body2">
                {tr("消费位点")}　{formatNumber(sample.committed)} /{" "}
                {formatNumber(sample.end)}
              </Typography>
            )}
            <Typography variant="body2">{hint}</Typography>
          </ReceiverOptions>
        </HelpDetails>
        <HelpDetails summary={tr("回调设置")}>
          <Stack spacing={1.25} pt={1}>
            {children}
          </Stack>
        </HelpDetails>
        {(queue.quarantine || sample?.quarantine != null) && (
          <Typography
            variant="caption"
            color="text.secondary"
            sx={{ ml: "auto", py: 0.5 }}
          >
            {tr("隔离消息")}　
            {sample?.quarantine != null
              ? tr("{n} 条", { n: formatNumber(sample.quarantine) })
              : "—"}
          </Typography>
        )}
      </Box>
    </Stack>
  );
}
function ButtonRefresh({ refresh }: { refresh: () => void }) {
  return (
    <Tooltip title={tr("刷新")}>
      <IconButton aria-label={tr("刷新")} size="small" onClick={refresh}>
        <RefreshRounded sx={{ fontSize: 17 }} />
      </IconButton>
    </Tooltip>
  );
}
