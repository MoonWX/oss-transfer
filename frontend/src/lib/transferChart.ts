import { byteOrder, decimal, type ByteUnits } from "./byteUnits";

export type TransferPoint = {
  at: number;
  objects: number;
  bytesPerSecond?: number;
  basis?: string;
  breakBefore?: boolean;
  requests?: Record<"list" | "get" | "head" | "put", number>;
};
export type Metric = "speed" | "objects" | "requests";

export function reading(point: TransferPoint, metric: Metric) {
  const q = point.requests;
  const n =
    metric === "objects"
      ? point.objects
      : metric === "speed"
        ? point.bytesPerSecond
        : q && q.list + q.get + q.head + q.put;
  return n != null && Number.isFinite(n) && n >= 0 ? n : undefined;
}

// Choose a shared unit and readable 1/2/2.5/5 ticks. Keep the true zero
// baseline and never clip an outlier or invent fractional object counts.
export function transferScale(
  peak: number,
  metric: Metric,
  units: ByteUnits = decimal,
) {
  const order = metric === "speed" ? byteOrder(peak, units) : 0;
  const unit = units.base ** order;
  if (!peak) return { top: 0, divisions: 1, unit, order };
  const goal = peak / unit / 5;
  const power = 10 ** Math.floor(Math.log10(goal));
  const step =
    [1, 2, 2.5, 5, 10]
      .map((factor) => factor * power)
      .find(
        (n) => n >= goal && (metric !== "objects" || Number.isInteger(n)),
      ) ?? 1;
  const divisions = Math.max(1, Math.ceil(peak / unit / step - 1e-10));
  return { top: divisions * step * unit, divisions, unit, order };
}

function separated(
  a: TransferPoint,
  b: TransferPoint,
  metric: Metric,
  minutes: boolean,
) {
  return (
    b.breakBefore ||
    b.at - a.at > (minutes ? 120_000 : 10_000) ||
    (metric === "speed" && a.basis !== b.basis)
  );
}

// Weight the trailing window by elapsed time. A delayed refresh should not
// count like several consecutive observations, nor bridge a missing sample.
export function smoothTransfer(points: TransferPoint[], metric: Metric) {
  if (metric === "objects") return points;
  return points.map((p, i) => {
    if (reading(p, metric) == null) return p;
    let weight = 0,
      speed = 0;
    const requests = { list: 0, get: 0, head: 0, put: 0 };
    const start = p.at - 30_000;
    for (let j = i; j >= 0 && points[j].at > start; j--) {
      const v = points[j];
      if (reading(v, metric) == null) break;
      const prev = points[j - 1];
      const boundary =
        !prev ||
        separated(prev, v, metric, false) ||
        reading(prev, metric) == null;
      const elapsed = boundary
        ? Math.min(1000, v.at - start)
        : v.at - Math.max(prev.at, start);
      weight += elapsed;
      if (metric === "speed") speed += v.bytesPerSecond! * elapsed;
      else if (v.requests) {
        for (const key of ["list", "get", "head", "put"] as const)
          requests[key] += v.requests[key] * elapsed;
      }
      if (boundary) break;
    }
    if (!weight) return p;
    if (metric === "speed") return { ...p, bytesPerSecond: speed / weight };
    for (const key of ["list", "get", "head", "put"] as const)
      requests[key] /= weight;
    return { ...p, requests };
  });
}

export function plotTransfer(
  points: TransferPoint[],
  metric: Metric,
  minutes = false,
  units: ByteUnits = decimal,
) {
  const first = points[0]?.at ?? 0,
    span = (points.at(-1)?.at ?? first) - first;
  const values = points.map((p) => reading(p, metric));
  const scale = transferScale(
    values.reduce<number>((a, b) => Math.max(a, b ?? 0), 0),
    metric,
    units,
  );
  const { top } = scale;
  const coordinates = points.map((p, i) => {
    const value = values[i];
    return {
      x: span ? ((p.at - first) * 100) / span : 100,
      y: value == null ? undefined : top ? 100 - (value / top) * 100 : 100,
      value,
    };
  });
  const segments: { start: number; end: number; path: string }[] = [];
  let prev: number | undefined;
  for (const [i, { x, y }] of coordinates.entries()) {
    if (y == null) {
      prev = undefined;
      continue;
    }
    // An idle sync task stops polling. Never interpolate across a missing
    // reading, an expired sample, or a change from source to target bytes.
    if (prev == null || separated(points[prev], points[i], metric, minutes)) {
      segments.push({ start: i, end: i, path: `M${x} ${y}` });
    } else {
      const last = segments[segments.length - 1];
      last.end = i;
      last.path += metric === "objects" ? `H${x}V${y}` : `L${x} ${y}`;
    }
    prev = i;
  }
  return { ...scale, coordinates, segments };
}
