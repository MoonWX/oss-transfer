import { useEffect, useId, useMemo, useRef, useState } from "react";
import { useApi } from "../lib/api";
import { useByteUnits } from "../lib/byteUnits";
import {
  alpha,
  Box,
  MenuItem,
  Select,
  ToggleButton,
  ToggleButtonGroup,
} from "@mui/material";
import { formatDate, formatNumber, t, useI18n } from "../lib/i18n";
import { speedBasisNote, speedText } from "../lib/taskProgress";
import {
  type Metric,
  type TransferPoint,
  plotTransfer,
  smoothTransfer,
  reading,
} from "../lib/transferChart";
import { formatBytes } from "./Common";

const time = (at: number, withDate = false, seconds = true) =>
  formatDate(at, {
    ...(withDate ? { month: "2-digit", day: "2-digit" } : {}),
    hour: "2-digit",
    minute: "2-digit",
    ...(seconds ? { second: "2-digit" } : {}),
  });
const ranges = [1, 5, 10, 30, 60, 360, 1440];
const rangeLabel = (m: number, ended: boolean) =>
  ended
    ? m < 60
      ? t("结束前 {n} 分钟", { n: m })
      : t("结束前 {n} 小时", { n: m / 60 })
    : m < 60
      ? t("最近 {n} 分钟", { n: m })
      : t("最近 {n} 小时", { n: m / 60 });
const menuStyle = {
  fontSize: 12.5,
  color: "primary.main",
  "& .MuiSelect-icon": { color: "inherit", fontSize: 20 },
  "& .MuiSelect-select": { py: 0.75, pl: 0.5 },
};
const count = (n: number) => formatNumber(n, { maximumFractionDigits: 1 });

function label(metric: Metric, value?: number) {
  if (value == null) return "—";
  if (metric === "objects") return t("{n} 个", { n: formatNumber(value) });
  if (metric === "requests") return t("{n} 次/秒", { n: count(value) });
  return speedText(value, formatBytes);
}

type HistoryProps = {
  points?: TransferPoint[];
  taskId: number;
  generation?: number;
  refreshMs: number;
  active: boolean;
  initialMinutes?: number;
  result?: { written: number; skipped: number };
};

// Very short jobs and older tasks may have no usable rate samples. Display
// their durable outcome instead of inventing a time series from an average.
function CompletedResult({
  written,
  skipped,
}: NonNullable<HistoryProps["result"]>) {
  useI18n();
  const total = written + skipped;
  if (!(total > 0))
    return (
      <Box sx={{ mb: 3, typography: "body2", color: "text.secondary" }}>
        {t("没有可迁移的对象")}
      </Box>
    );
  const label = t("已迁移 {transferred} 个对象 · 已跳过 {skipped} 个对象", {
    transferred: formatNumber(written),
    skipped: formatNumber(skipped),
  });
  return (
    <Box
      data-testid="transfer-result"
      role="img"
      aria-label={label}
      sx={{ mb: 3 }}
    >
      <Box
        sx={{
          display: "flex",
          height: 10,
          borderRadius: 5,
          overflow: "hidden",
          mb: 1,
          gap: written && skipped ? "2px" : 0,
        }}
      >
        {written > 0 && (
          <Box sx={{ flex: written, minWidth: 2, bgcolor: "primary.main" }} />
        )}
        {skipped > 0 && (
          <Box sx={{ flex: skipped, minWidth: 2, bgcolor: "text.disabled" }} />
        )}
      </Box>
      <Box
        sx={{
          display: "flex",
          alignItems: "center",
          gap: 2,
          flexWrap: "wrap",
          typography: "caption",
          color: "text.secondary",
        }}
      >
        {[
          [t("已迁移"), written, "primary.main"],
          [t("已跳过"), skipped, "text.disabled"],
        ].map(
          ([name, n, color]) =>
            Number(n) > 0 && (
              <Box
                key={name}
                sx={{ display: "flex", alignItems: "center", gap: 0.65 }}
              >
                <Box
                  sx={{
                    height: 8,
                    width: 8,
                    bgcolor: color,
                    borderRadius: "50%",
                  }}
                />
                {name}{" "}
                {formatNumber((100 * Number(n)) / total, {
                  maximumFractionDigits: 1,
                })}
                %
              </Box>
            ),
        )}
      </Box>
    </Box>
  );
}
export default function TransferHistory({ points, ...props }: HistoryProps) {
  if (
    !points ||
    points.length < 2 ||
    points[0].at >= points[points.length - 1].at ||
    // Only the initial count and the commit can land inside a single
    // sampling interval. Two identical clock labels obscure the result.
    (props.result && points.length === 2 && points[1].at - points[0].at < 1000)
  )
    return props.result ? <CompletedResult {...props.result} /> : null;
  return <Trends key={props.initialMinutes ?? 10} points={points} {...props} />;
}

function Trends({
  points: raw,
  taskId,
  generation,
  active: running,
  initialMinutes = 10,
  refreshMs,
}: HistoryProps & { points: TransferPoint[] }) {
  useI18n();
  const units = useByteUnits();
  const [selected, setSelected] = useState<Metric>("speed");
  const [at, setAt] = useState<number>();
  const [selectedRange, setRange] = useState(initialMinutes);
  const minuteOnly = initialMinutes > 10;
  const canShowRange = (m: number) =>
    (!minuteOnly || m > 10) &&
    (running ||
      (!minuteOnly && m > 10) ||
      raw[raw.length - 2].at >= raw[raw.length - 1].at - m * 60000);
  // A zoom selected while running may no longer contain two observations
  // when the final count arrives after a gap.
  const range = canShowRange(selectedRange) ? selectedRange : initialMinutes;
  const [average, setAverage] = useState(5);
  // The usual detail request already carries ten minutes. Fetch aggregates
  // only for a longer range, at most once a minute, never for a list row.
  const extended = useApi<{
    data: {
      taskIndex: number;
      generation?: number;
      transferHistory?: TransferPoint[];
    };
  }>(
    range > 10 && !minuteOnly
      ? `/api/master/tasks/${taskId}?historyMinutes=${range}`
      : null,
    running && refreshMs ? Math.max(refreshMs, 60_000) : 0,
  );
  // Reconcile a completed run immediately instead of leaving the last
  // minute frozen at the previous poll after refresh stops.
  const previouslyActive = useRef(running);
  const refreshLong = extended.refresh;
  useEffect(() => {
    if (previouslyActive.current && !running && range > 10) void refreshLong();
    previouslyActive.current = running;
  }, [running, range, refreshLong]);
  const series = extended.data?.data;
  const archived =
    range > 10 &&
    series?.taskIndex === taskId &&
    (generation == null || generation === series.generation)
      ? series.transferHistory
      : undefined;
  // A short run can collapse to one rollup plus the final object count.
  // Keep the detailed samples unless those two points extend the timeline.
  const collapsedTail =
    !running &&
    archived?.length === 2 &&
    (archived[1].at - archived[0].at < 1000 ||
      (archived[0].at >= raw[0].at &&
        archived[1].at <= raw[raw.length - 1].at));
  const usable =
    archived &&
    archived.length >= 2 &&
    !collapsedTail &&
    archived[0].at < archived[archived.length - 1].at;
  const minutes = minuteOnly || !!usable;
  const source = usable ? archived : raw;
  const fill = useId();
  const options = [
    ["speed", t("传输速度")],
    ["objects", t("已迁移对象")],
    ["requests", t("请求速率")],
  ] as const;
  const cutoff = source[source.length - 1].at - range * 60_000;
  const available = options.filter(([key]) => {
    // A completion point only records the object count. Do not default
    // to an isolated speed sample when we have a real count progression.
    const first = source.findIndex(
      (p) => p.at >= cutoff && reading(p, key) != null,
    );
    return (
      first >= 0 &&
      (running || source.some((p, i) => i > first && reading(p, key) != null))
    );
  });
  const metric =
    available.find(([key]) => key === selected)?.[0] ??
    available[0]?.[0] ??
    "speed";
  const points = useMemo(() => {
    if (minutes && !minuteOnly) return source;
    const data =
      !minutes && average === 30 ? smoothTransfer(source, metric) : source;
    return data.filter((v) => v.at >= cutoff);
  }, [source, average, metric, cutoff, minutes, minuteOnly]);
  const { top, divisions, order, unit, coordinates, segments } = useMemo(
    () => plotTransfer(points, metric, minutes, units),
    [points, metric, minutes, units],
  );
  const ticks = Array.from({ length: divisions + 1 }, (_, index) => index);
  const unitLabel =
    metric === "speed"
      ? units.labels[order] + "/s"
      : metric === "requests"
        ? t("次/秒")
        : "";
  if (!available.length) return null;
  const first = points[0],
    last = points[points.length - 1];
  const showDate =
    minutes && new Date(first.at).getDate() !== new Date(last.at).getDate();
  const active = at == null ? -1 : points.findIndex((p) => p.at === at);
  const focus = points[active],
    cross = coordinates[active];
  const title = options.find(([key]) => key === metric)![1];
  const detail = focus && label(metric, cross.value);
  const note =
    focus &&
    metric === "speed" &&
    speedBasisNote({ transferBasis: focus.basis });
  return (
    <Box
      data-testid="transfer-history"
      sx={{
        minWidth: 0,
        mb: 3,
        containerType: "inline-size",
        fontVariantNumeric: "tabular-nums",
      }}
    >
      <ToggleButtonGroup
        fullWidth
        exclusive
        size="small"
        aria-label={t("传输趋势")}
        value={metric}
        onChange={(_, key: Metric | null) => {
          if (key) {
            setAt(undefined);
            setSelected(key);
          }
        }}
        sx={{
          "& .MuiToggleButton-root": {
            textTransform: "none",
            fontSize: 13,
            fontWeight: 500,
            px: 0.5,
            minHeight: 36,
            py: 0.5,
            lineHeight: 1.25,
            color: "text.secondary",
            "&&.Mui-selected": {
              bgcolor: (theme) =>
                alpha(
                  theme.palette.primary.main,
                  theme.palette.mode === "dark" ? 0.24 : 0.14,
                ),
              color: "text.primary",
              fontWeight: 600,
            },
            "@container (max-width: 340px)": { fontSize: 12 },
          },
        }}
      >
        {options.map(([key, name]) => (
          <ToggleButton
            value={key}
            key={key}
            disabled={!available.some(([id]) => id === key)}
          >
            {name}
          </ToggleButton>
        ))}
      </ToggleButtonGroup>
      <Box
        sx={{
          display: "flex",
          alignItems: "center",
          justifyContent: "space-between",
          flexWrap: "wrap",
          mt: 0.75,
          mb: 1.25,
          gap: 0.5,
        }}
      >
        {metric === "objects" ? null : minutes ? (
          <Box
            component="span"
            sx={{ color: "text.secondary", fontSize: 12.5, pl: 0.5 }}
          >
            {t("1 分钟均值")}
          </Box>
        ) : (
          <Select
            size="small"
            variant="standard"
            disableUnderline
            inputProps={{ "aria-label": t("平均时长") }}
            value={average}
            onChange={(e) => {
              setAt(undefined);
              setAverage(Number(e.target.value));
            }}
            sx={menuStyle}
          >
            {[5, 30].map((value) => (
              <MenuItem key={value} value={value}>
                {t("{n} 秒均值", { n: value })}
              </MenuItem>
            ))}
          </Select>
        )}
        <Select
          size="small"
          variant="standard"
          disableUnderline
          inputProps={{ "aria-label": t("时间范围") }}
          value={range}
          sx={{ ...menuStyle, ml: "auto" }}
          onChange={(e) => {
            setAt(undefined);
            setRange(Number(e.target.value));
          }}
        >
          {ranges.filter(canShowRange).map((m) => (
            <MenuItem key={m} value={m}>
              {rangeLabel(m, !running)}
            </MenuItem>
          ))}
        </Select>
      </Box>
      {range > 10 && extended.error && (
        <Box
          role="alert"
          sx={{ typography: "caption", color: "error.main", mb: 1 }}
        >
          {extended.error}
        </Box>
      )}
      <Box
        aria-busy={range > 10 && !minutes && extended.loading}
        sx={{
          display: "grid",
          gridTemplateColumns: "max-content minmax(0,1fr)",
          columnGap: 1.25,
          rowGap: 1.1,
          typography: "caption",
          fontSize: 11.5,
          lineHeight: 1.2,
          color: "text.secondary",
        }}
      >
        <Box
          aria-hidden
          sx={{
            my: "-6px",
            display: "flex",
            flexDirection: "column",
            alignItems: "end",
            justifyContent: "space-between",
            minWidth: 50,
          }}
        >
          {ticks.map((i) => (
            <span key={i}>
              {i === divisions
                ? "0"
                : !top
                  ? ""
                  : formatNumber((top * (divisions - i)) / divisions / unit, {
                      maximumSignificantDigits: 5,
                    }) + (i === 0 && unitLabel ? " " + unitLabel : "")}
            </span>
          ))}
        </Box>
        <Box
          role="slider"
          tabIndex={0}
          aria-label={title}
          aria-valuemin={0}
          aria-valuemax={points.length - 1}
          aria-valuenow={active >= 0 ? active : points.length - 1}
          aria-valuetext={
            time((focus ?? last).at, showDate) +
            " " +
            (detail ?? label(metric, coordinates.at(-1)?.value))
          }
          onFocus={() => setAt(last.at)}
          onBlur={() => setAt(undefined)}
          onPointerLeave={(event) => {
            if (event.pointerType === "mouse") setAt(undefined);
          }}
          onPointerCancel={() => setAt(undefined)}
          onPointerMove={inspect}
          onPointerDown={(event) => {
            event.currentTarget.focus({ preventScroll: true });
            inspect(event);
          }}
          onKeyDown={(event) => {
            const i = active < 0 ? points.length - 1 : active;
            switch (event.key) {
              case "Home":
                setAt(first.at);
                break;
              case "End":
                setAt(last.at);
                break;
              case "ArrowLeft":
              case "ArrowDown":
                setAt(points[Math.max(0, i - 1)].at);
                break;
              case "ArrowRight":
              case "ArrowUp":
                setAt(points[Math.min(points.length - 1, i + 1)].at);
                break;
              case "Escape":
                if (!focus) return;
                setAt(undefined);
                event.stopPropagation();
                break;
              default:
                return;
            }
            event.preventDefault();
          }}
          sx={{
            height: 150,
            mr: 0.5,
            position: "relative",
            touchAction: "pan-y",
            cursor: "crosshair",
            color: "primary.main",
            outlineOffset: 3,
          }}
        >
          <svg
            width="100%"
            height="100%"
            viewBox="0 0 100 100"
            aria-hidden
            preserveAspectRatio="none"
            style={{ display: "block", overflow: "visible" }}
          >
            <defs>
              <linearGradient id={fill} x1="0" y1="0" x2="0" y2="1">
                <stop stopColor="currentColor" stopOpacity=".22" />
                <stop offset="1" stopColor="currentColor" stopOpacity=".025" />
              </linearGradient>
            </defs>
            <Box
              component="path"
              d={ticks
                .map((i) => "M0 " + (100 * i) / divisions + "H100")
                .join(" ")}
              vectorEffect="non-scaling-stroke"
              strokeDasharray="4 3"
              sx={{ stroke: (theme) => theme.palette.divider }}
            />
            {segments.map(({ start, end, path }) => (
              <g key={start}>
                <path
                  fill={`url(#${fill})`}
                  d={`${path}V100H${coordinates[start].x}Z`}
                />
                <path
                  d={start === end ? path + "h0" : path}
                  stroke="currentColor"
                  fill="none"
                  strokeWidth={start === end ? 4 : 2}
                  strokeLinejoin="round"
                  strokeLinecap="round"
                  vectorEffect="non-scaling-stroke"
                />
              </g>
            ))}
          </svg>
          {focus && (
            <Box sx={{ pointerEvents: "none", position: "absolute", inset: 0 }}>
              <Box
                sx={{
                  position: "absolute",
                  height: "100%",
                  borderLeft: "1px solid",
                  left: cross.x + "%",
                }}
              >
                {cross.y != null && (
                  <Box
                    sx={{
                      position: "absolute",
                      left: "-5px",
                      top: cross.y + "%",
                      transform: "translateY(-50%)",
                      width: 9,
                      height: 9,
                      borderRadius: "50%",
                      bgcolor: "primary.main",
                      outline: "2px solid",
                      outlineColor: "background.paper",
                    }}
                  />
                )}
              </Box>
              <Box
                data-testid="transfer-reading"
                sx={{
                  position: "absolute",
                  top: 0,
                  ...(cross.x < 50
                    ? { left: cross.x + "%", ml: 1.5 }
                    : { right: 100 - cross.x + "%", mr: 1.5 }),
                  zIndex: 1,
                  bgcolor: "background.paper",
                  color: "text.primary",
                  boxShadow: 3,
                  border: "1px solid",
                  borderColor: "divider",
                  borderRadius: "10px",
                  px: 1.25,
                  py: 0.5,
                  width: "max-content",
                  maxWidth: "min(200px, 58%)",
                  lineHeight: 1.33,
                  overflowWrap: "anywhere",
                }}
              >
                <Box sx={{ color: "text.secondary" }}>
                  {time(focus.at, showDate)}
                </Box>
                <Box sx={{ fontWeight: 600 }}>{detail}</Box>
                {note}
                {metric === "requests" &&
                  focus.requests &&
                  (["list", "get", "head", "put"] as const).map((key) => (
                    <Box
                      key={key}
                      sx={{
                        display: "flex",
                        justifyContent: "space-between",
                        gap: 1,
                      }}
                    >
                      <span>{key.toUpperCase()}</span>
                      {count(focus.requests![key])}
                    </Box>
                  ))}
              </Box>
            </Box>
          )}
        </Box>
        <Box
          aria-hidden
          sx={{
            gridColumn: 2,
            position: "relative",
            minHeight: 14,
            display: "flex",
            justifyContent: "space-between",
            mr: 0.5,
          }}
        >
          {last.at === first.at ? (
            <Box component="span" sx={{ ml: "auto" }}>
              {time(last.at)}
            </Box>
          ) : (
            [0, 1, 2, 3, 4].map((i) => (
              <Box
                key={i}
                component="span"
                sx={{
                  position: "absolute",
                  left: 25 * i + "%",
                  transform:
                    i === 0
                      ? "none"
                      : i === 4
                        ? "translateX(-100%)"
                        : "translateX(-50%)",
                  whiteSpace: "nowrap",
                  ...(i % 2 === 1
                    ? { "@container (max-width: 430px)": { display: "none" } }
                    : i === 2
                      ? { "@container (max-width: 326px)": { display: "none" } }
                      : {}),
                  ...(last.at - first.at < 4000 && i > 0 && i < 4
                    ? { display: "none" }
                    : {}),
                }}
              >
                {time(
                  first.at + ((last.at - first.at) * i) / 4,
                  showDate && (i === 0 || i === 4),
                  !minutes || last.at - first.at < 240000,
                )}
              </Box>
            ))
          )}
        </Box>
      </Box>
    </Box>
  );

  function inspect(event: React.PointerEvent<HTMLElement>) {
    const rect = event.currentTarget.getBoundingClientRect();
    const x = (100 * (event.clientX - rect.left)) / rect.width;
    const nearest = coordinates.reduce(
      (best, p, i) =>
        Math.abs(p.x - x) < Math.abs(coordinates[best].x - x) ? i : best,
      0,
    );
    setAt(points[nearest].at);
  }
}
