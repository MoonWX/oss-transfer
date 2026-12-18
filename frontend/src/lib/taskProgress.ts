import { formatNumber, t } from "./i18n";

type Task = Record<string, any>;

const processedObjects = (task: Task) =>
  Number(task.putObjectCount || 0) + Number(task.skippedObjectCount || 0);

// Master computes the percent so the UI and CLI agree. Older Masters send
// counts only, so keep their count formula as the fallback.
export function taskPercent(task: Task): number {
  if (typeof task.progressPercent === "number") return task.progressPercent;
  const total = Number(task.listObjectCount || 0);
  if (!total) return task.status === "COMPLETED" ? 100 : 0;
  return Math.min(100, (processedObjects(task) / total) * 100);
}

export const transferredBytes = (task: Task): number =>
  typeof task.transferredBytes === "number"
    ? task.transferredBytes
    : Number(task.putObjectSize || 0);

export const byteProgress = (task: Task) =>
  task.progressBasis === "BYTES" && Number(task.listObjectSize) > 0;

// What the current speed and live bytes count (transferBasis): TARGET is
// bytes sent to the destination; SOURCE (every node an older Agent) and
// MIXED (some) count source reads on those nodes. With an Agent that has no
// live progress at all (liveProgress UNSUPPORTED), progress counts completed
// objects only.
export function speedBasisNote(task: Task): string | null {
  const completedOnly = task.liveProgress === "UNSUPPORTED";
  switch (task.transferBasis) {
    case "SOURCE":
      return completedOnly
        ? t("执行节点版本较旧，速度按读取源端计算，进度只计已完成的对象")
        : t("执行节点版本较旧，速度和进度按读取源端计算");
    case "MIXED":
      return completedOnly
        ? t(
            "部分执行节点版本较旧，这些节点的速度按读取源端计算；进度只计已完成的对象",
          )
        : t("部分执行节点版本较旧，这些节点的速度和进度按读取源端计算");
  }
  return null;
}

export function etaText(task: Task) {
  const seconds = task.estimatedRemainingSeconds;
  if (
    task.status !== "RUNNING" ||
    !task.scanComplete ||
    task.syncState?.ready ||
    task.failedObjectCount > 0 ||
    !(task.currentSpeedBytesPerSecond > 0) ||
    !Number.isFinite(seconds) ||
    seconds <= 0
  )
    return null;
  if (seconds < 60) return t("{n} 秒", { n: Math.ceil(seconds) });
  if (seconds < 3600) return t("{n} 分钟", { n: Math.round(seconds / 60) });
  const n = formatNumber(seconds / (seconds < 86400 ? 3600 : 86400), {
    maximumFractionDigits: 1,
  });
  return seconds < 86400 ? t("{n} 小时", { n }) : t("{n} 天", { n });
}

export function speedHint(task: Task): string | undefined {
  return task.transferBasis === "TARGET"
    ? t("发往目标端的速率（最近几秒的平均值），包含请求失败后重新发送的字节。")
    : undefined;
}

export function speedText(speed: number, format: (bytes: number) => string) {
  const bytes =
    speed > 0 && speed < 1
      ? formatNumber(speed, { maximumSignificantDigits: 2 }) + " B"
      : format(speed);
  return bytes + "/s";
}

// The current speed, with a second line when it counts source reads.
export function currentSpeedText(
  task: Task,
  format: (bytes: number) => string,
): string {
  const speed = task.currentSpeedBytesPerSecond;
  if (speed == null) return "—";
  const note = speedBasisNote(task);
  const value = speedText(speed, format);
  return note ? `${value}\n${note}` : value;
}

// The Master's progress includes skips, unlike the transfer statistics.
// A sample can overlap a newly recorded skip. Cap the displayed numerator
// at the total and keep the Master's percentage, including its 99.9% cap.
export function shownProgress(task: Task) {
  const byBytes = byteProgress(task);
  const count = processedObjects(task);
  const found = Number(task.listObjectCount || 0);
  const total = byBytes ? Number(task.listObjectSize) : found;
  const transferred = byBytes
    ? transferredBytes(task)
    : Number(task.putObjectCount || 0);
  const skipped = Number(
    (byBytes ? task.skippedObjectSize : task.skippedObjectCount) || 0,
  );
  return {
    percent: taskPercent(task),
    byBytes,
    count,
    found,
    total,
    processed: Math.min(transferred + skipped, total),
    transferred,
    skipped,
  };
}

export type UnreportedNode = {
  displayLabel?: string;
  executionNodeIp?: string;
};

/** Names of the nodes missing from a PARTIAL live sample, if any. */
export function unreportedNodeNames(task: Task): string | undefined {
  const nodes = task.unreportedNodes as UnreportedNode[] | undefined;
  if (!Array.isArray(nodes) || nodes.length === 0) return undefined;
  return nodes
    .map((node) => node.displayLabel || node.executionNodeIp || "")
    .filter(Boolean)
    .join(t("、"));
}

type RequestKinds = {
  list?: number;
  get?: number;
  head?: number;
  put?: number;
};
export type TaskRequestRates = {
  observed?: RequestKinds | null;
  configured?: RequestKinds | null;
  effective?: RequestKinds | null;
};
