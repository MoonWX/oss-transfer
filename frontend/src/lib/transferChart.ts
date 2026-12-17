export type TransferPoint = {
  at: number;
  objects: number;
  bytesPerSecond?: number;
  basis?: string;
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

// Use a common unit and two equal divisions. An all-zero series belongs at
// the baseline, with no invented upper reading. The object axis is integral.
function ceiling(peak: number, metric: Metric) {
  if (peak === 0) return 0;
  const unit =
    metric === "speed"
      ? 1024 ** Math.max(0, Math.floor(Math.log2(peak) / 10))
      : 1;
  const power = Math.pow(10, Math.floor(Math.log10(peak / unit / 2)));
  const step = unit * Math.max(power, metric === "objects" ? 1 : 0.1);
  return Math.ceil(peak / (step * 2)) * step * 2;
}

export function plotTransfer(points: TransferPoint[], metric: Metric) {
  const first = points[0].at,
    span = points[points.length - 1].at - first;
  const values = points.map((p) => reading(p, metric));
  const top = ceiling(
    values.reduce<number>((a, b) => Math.max(a, b ?? 0), 0),
    metric,
  );
  const coordinates = points.map((p, i) => {
    const value = values[i];
    return {
      x: ((p.at - first) * 100) / span,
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
    if (
      prev == null ||
      points[i].at - points[prev].at > 10_000 ||
      (metric === "speed" && points[i].basis !== points[prev].basis)
    ) {
      segments.push({ start: i, end: i, path: `M${x} ${y}` });
    } else {
      const last = segments[segments.length - 1];
      last.end = i;
      last.path += metric === "objects" ? `H${x}V${y}` : `L${x} ${y}`;
    }
    prev = i;
  }
  return { top, coordinates, segments };
}
