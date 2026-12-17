import { t } from "../lib/i18n";
import type { Criterion } from "../lib/transferCriteria";
import { HelpDetails } from "./Common";

// On a replay, validation may fail before the Master looks up the request
// identity. Such a response cannot rule out an earlier successful creation.
export function definitelyRejected(
  result: Record<string, unknown>,
  count: unknown,
  rows: number,
  replay: boolean,
) {
  return (
    !replay &&
    rows > 0 &&
    result.success === true &&
    count === 0 &&
    result.rejectedCount === rows &&
    (result.unknownCount === undefined || result.unknownCount === 0) &&
    Array.isArray(result.taskIds) &&
    [
      "taskIds",
      "parentTaskIds",
      "creationIds",
      "pendingScheduleTaskIds",
      "acceptedNodeBindings",
    ].every((key) => {
      const list = result[key];
      return list === undefined || (Array.isArray(list) && list.length === 0);
    }) &&
    Array.isArray(result.validationErrors) &&
    result.validationErrors.length === rows &&
    result.validationErrors.every(
      (v, i) =>
        typeof v === "string" &&
        v.startsWith(i + 1 + ": ") &&
        v.slice(v.indexOf(": ") + 2).trim(),
    )
  );
}

export function hasProbeDetail(text?: string) {
  return !!text && /\.oss-transfer-(?:shared|write)-probe-/i.test(text);
}

export function problemSummary(message: string, criteria?: Criterion[]) {
  const filter =
    /^(.*?)filter (\d+): (error parsing regexp: .+|incomplete escape in glob)/s.exec(
      message,
    );
  if (filter) {
    // Times are separate API fields, but share the numbered list in the editor.
    const number = Number(filter[2]);
    const n =
      criteria?.flatMap((row, i) => (row.action === "TIME" ? [] : [i + 1]))[
        number - 1
      ] ?? number;
    return (
      filter[1] +
      (filter[3].startsWith("incomplete escape")
        ? t("第 {n} 条筛选条件的通配符转义不完整。", { n })
        : filter[3].startsWith("error parsing regexp: missing closing )")
          ? t("第 {n} 条筛选条件的正则表达式缺少右括号。", { n })
          : t("第 {n} 条筛选条件的正则表达式无效。", { n }))
    );
  }
  if (!hasProbeDetail(message)) return message;
  if (/cleanup failed|清理失败|削除できません/i.test(message))
    return t("测试文件清理失败，请检查目录权限。");
  const read =
    /^(.*?)(?:节点 |Node |ノード )(.+?)(?: 无法读取同一测试文件：| could not read the shared test file: | から共有テストファイルを読み取れません：)/.exec(
      message,
    );
  if (read) {
    const node = read[2];
    return (
      read[1] +
      (/no such file|cannot find the (?:file|path)/i.test(message)
        ? t("{node} 找不到测试文件。请检查各节点是否挂载了同一目录。", { node })
        : t("{node} 无法读取测试文件。请检查挂载和读取权限。", { node }))
    );
  }
  return t("目录校验失败，请检查挂载和读写权限。");
}

export function TransferProblem({
  message,
  criteria,
}: {
  message: string;
  criteria?: Criterion[];
}) {
  const summary = problemSummary(message, criteria);
  if (summary === message) return <>{message}</>;
  return (
    <>
      {summary}
      <HelpDetails summary={t("错误详情")}>{message}</HelpDetails>
    </>
  );
}
