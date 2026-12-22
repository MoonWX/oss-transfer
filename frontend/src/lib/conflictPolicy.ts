import { t as tr } from "./i18n";
import { mapDestinationKey, type OssKeyMapping } from "./ossKeyMapping";

export type ConflictPolicy =
  "SKIP" | "OVERWRITE" | "OVERWRITE_CHANGED" | "OVERWRITE_SIZE";

export const conflictPolicies: ConflictPolicy[] = [
  "SKIP",
  "OVERWRITE_CHANGED",
  "OVERWRITE_SIZE",
  "OVERWRITE",
];

export function isConflictPolicy(value: unknown): value is ConflictPolicy {
  return conflictPolicies.includes(value as ConflictPolicy);
}

/** The policy a task row stores; older rows only carry `overwrite`. */
export function taskConflictPolicy(task: Record<string, any>): string | null {
  if (typeof task.conflictPolicy === "string" && task.conflictPolicy)
    return task.conflictPolicy;
  if (task.overwrite == null) return null;
  return task.overwrite ? "OVERWRITE" : "SKIP";
}

/** The wizard's name for a policy; an unknown value is shown as is. */
export function conflictPolicyLabel(policy: string): string {
  switch (policy) {
    case "SKIP":
      return tr("跳过同名对象或文件");
    case "OVERWRITE":
      return tr("覆盖同名对象或文件");
    case "OVERWRITE_CHANGED":
      return tr("覆盖有变化的对象");
    case "OVERWRITE_SIZE":
      return tr("仅大小不同时覆盖");
    default:
      return policy;
  }
}

/** What the selected policy does, for the wizard's helper text. */
export function conflictPolicyHelp(
  policy: ConflictPolicy,
  syncing = false,
): string {
  switch (policy) {
    case "SKIP":
      return tr(
        "目标已有同名对象或文件时直接跳过，不比较大小或内容；源端修改过的对象不会更新。",
      );
    case "OVERWRITE":
      return tr("覆盖会替换目标同名对象或文件，所有对象都会重新传输。");
    case "OVERWRITE_SIZE":
      return tr("大小相同就跳过，内容改动可能漏传。");
    case "OVERWRITE_CHANGED":
      if (syncing)
        return tr(
          "大小不同、MD5 ETag 不同或源端较新时覆盖。分片对象参考上次同步记录。缺少指纹时可能漏掉同大小改写。",
        );
      return tr(
        "目标不存在、大小不同、MD5 ETag 不同，或源端修改时间晚于目标时覆盖，其余跳过。不读取对象内容，分片上传的 ETag 不参与比较。",
      );
  }
}

/** Resolve task filters, URL lists and per-node directories at the Master.
 * Keep direct links for unfiltered bucket pairs. */
export function taskComparisonLink(
  task: Record<string, any>,
  sourceObjectKey?: string,
  sourcePrefix?: string,
): string | null {
  if (
    task.legacy ||
    task.legacyHistorical ||
    task.migrationRecoveryRequired ||
    task.recoverySummary?.status === "RECOVERING"
  )
    return null;
  if (task.inventoryId || task.inventoryManifestId) {
    // Only the Master can prove that this manifest belongs to the current
    // allocation. Never infer endpoints from a recovery child.
    return task.recoveryOf > 0 &&
      (task.status === "COMPLETED" || task.recoverySummary) &&
      Number.isSafeInteger(task.taskIndex) &&
      task.taskIndex > 0
      ? "/tools?comparisonTask=" + task.taskIndex
      : null;
  }
  const bound = ["LOCAL_TO_OSS", "OSS_TO_LOCAL", "URL_TO_OSS"].includes(
    task.direction,
  );
  if (!bound && task.direction && task.direction !== "OSS_TO_OSS") return null;
  if (!bound && (!task.sourceBucket || !task.destBucket)) return null;
  if (
    bound ||
    task.recoverySummary ||
    task.filters?.length ||
    task.dateAfter ||
    task.dateBefore ||
    task.startKey ||
    task.endKey
  ) {
    // The Master resolves the original definition. Do not place unbounded
    // expressions or rounded timestamps in the URL.
    const id = task.parentTaskId ?? task.taskIndex;
    return Number.isSafeInteger(id) && id > 0
      ? "/tools?comparisonTask=" + id
      : null;
  }
  const bucket = (alias: unknown, name: string) =>
    alias ? `${alias}/${name}` : name;
  const mapping = task.keyMapping as OssKeyMapping | undefined;
  const query = new URLSearchParams({
    sourceBucket: bucket(task.sourceS3Alias, task.sourceBucket),
    destBucket: bucket(task.destS3Alias, task.destBucket),
  });
  if (sourceObjectKey) {
    query.set("sourceKey", sourceObjectKey);
    query.set("destKey", mapDestinationKey(sourceObjectKey, mapping));
  } else {
    const prefix = sourcePrefix || "";
    const destination = mapDestinationKey(prefix, mapping);
    if (prefix) query.set("sourcePrefix", prefix);
    if (destination) query.set("destPrefix", destination);
  }
  return `/tools?${query}`;
}
