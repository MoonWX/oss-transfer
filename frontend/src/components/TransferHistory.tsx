import { useId, useMemo, useState } from "react";
import { alpha, Box, ToggleButton, ToggleButtonGroup } from "@mui/material";
import { formatDate, formatNumber, t, useI18n } from "../lib/i18n";
import { speedBasisNote } from "../lib/taskProgress";
import {
  type Metric,
  type TransferPoint,
  plotTransfer,
  reading,
} from "../lib/transferChart";
import { formatBytes } from "./Common";

const time = (at: number) =>
  formatDate(at, { hour: "2-digit", minute: "2-digit", second: "2-digit" });
const count = (n: number) => formatNumber(n, { maximumFractionDigits: 1 });

function label(metric: Metric, value?: number) {
  if (value == null) return "—";
  if (metric === "objects") return t("{n} 个", { n: formatNumber(value) });
  if (metric === "requests") return t("{n} 次/秒", { n: count(value) });
  return value > 0 && value < 1
    ? count(value) + " B/s"
    : formatBytes(value) + "/s";
}

export default function TransferHistory({
  points,
}: {
  points?: TransferPoint[];
}) {
  if (
    !points ||
    points.length < 2 ||
    points[0].at >= points[points.length - 1].at
  )
    return null;
  return <Trends points={points} />;
}

function Trends({ points }: { points: TransferPoint[] }) {
  useI18n();
  const [selected, setSelected] = useState<Metric>("speed");
  const [at, setAt] = useState<number>();
  const fill = useId();
  const options = [
    ["speed", t("传输速度")],
    ["objects", t("已迁移对象")],
    ["requests", t("请求速率")],
  ] as const;
  const available = options.filter(([key]) =>
    points.some((p) => reading(p, key) != null),
  );
  const metric =
    available.find(([key]) => key === selected)?.[0] ??
    available[0]?.[0] ??
    "speed";
  const { top, coordinates, segments } = useMemo(
    () => plotTransfer(points, metric),
    [points, metric],
  );
  if (!available.length) return null;
  const first = points[0],
    last = points[points.length - 1];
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
          mt: 2.75,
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
          <span>{top ? label(metric, top) : ""}</span>
          <span>{top ? label(metric, top / 2) : ""}</span>
          <span>0</span>
        </Box>
        <Box
          role="slider"
          tabIndex={0}
          aria-label={title}
          aria-valuemin={0}
          aria-valuemax={points.length - 1}
          aria-valuenow={active >= 0 ? active : points.length - 1}
          aria-valuetext={
            time((focus ?? last).at) +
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
            height: 105,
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
              d="M0 0H100 M0 50H100 M0 100H100"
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
                <Box sx={{ color: "text.secondary" }}>{time(focus.at)}</Box>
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
            display: "flex",
            justifyContent: "space-between",
            mr: 0.5,
          }}
        >
          <span>{time(first.at)}</span>
          <Box
            component="span"
            sx={{ "@container (max-width: 340px)": { display: "none" } }}
          >
            {time((first.at + last.at) / 2)}
          </Box>
          <span>{time(last.at)}</span>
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
