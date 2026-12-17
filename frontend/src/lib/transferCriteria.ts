import { t as tr } from "./i18n";

export type ObjectRule = {
  action: "INCLUDE" | "EXCLUDE";
  type: "GLOB" | "REGEX" | "PREFIX";
  pattern: string;
};
type TimeRule = {
  action: "TIME";
  type: "AFTER" | "BEFORE";
  pattern: string;
  // Keep the exact original offset and fractional seconds on an unedited copy.
  timestamp?: string;
};
export type Criterion = ObjectRule | TimeRule;
export type URLItem = { url: string; key: string };

const size = (value: string) => new TextEncoder().encode(value).length;
const zone = /(?:Z|[+-]\d\d:\d\d)$/;

export const timeRule = (type: TimeRule["type"], value: string): TimeRule => ({
  action: "TIME",
  type,
  pattern: value.replace(zone, "").replace(/\.\d+$/, ""),
  ...(zone.test(value) ? { timestamp: value } : {}),
});

export function filterZone(row: Criterion) {
  if (row.action !== "TIME") return "";
  const offset = row.timestamp?.match(zone)?.[0];
  return offset ? "UTC" + (offset === "Z" ? "" : offset) : "";
}

export function validCriteria(value: unknown): value is Criterion[] {
  return (
    Array.isArray(value) &&
    value.length <= 102 &&
    value.every(
      (row) =>
        typeof row?.pattern === "string" &&
        (row.action === "TIME"
          ? ["AFTER", "BEFORE"].includes(row.type) &&
            (row.timestamp === undefined || typeof row.timestamp === "string")
          : ["INCLUDE", "EXCLUDE"].includes(row.action) &&
            ["REGEX", "PREFIX", "GLOB"].includes(row.type)),
    )
  );
}

export function criteriaPayload(rows: Criterion[]) {
  const filters: ObjectRule[] = [];
  let dateAfter: string | undefined, dateBefore: string | undefined;
  for (const [i, row] of rows.entries()) {
    if (!row.pattern)
      throw new Error(tr("请填写第 {n} 条筛选条件。", { n: i + 1 }));
    if (row.action === "TIME") {
      const value =
        row.pattern.length === 16 ? row.pattern + ":00" : row.pattern;
      const stamp = row.timestamp || value;
      if (row.type === "AFTER") {
        if (dateAfter) throw new Error(tr("修改时间的起止条件各限一条。"));
        dateAfter = stamp;
      } else {
        if (dateBefore) throw new Error(tr("修改时间的起止条件各限一条。"));
        dateBefore = stamp;
      }
      continue;
    }
    if (size(row.pattern) > 1024 || row.pattern.includes("\0"))
      throw new Error(
        tr("第 {n} 条规则须为 1 至 1024 字节，不能包含空字符。", { n: i + 1 }),
      );
    filters.push({ action: row.action, type: row.type, pattern: row.pattern });
  }
  if (filters.length > 100) throw new Error(tr("最多可设置 100 条对象规则。"));
  // A new wall time is interpreted by the Master. If only one end has an
  // explicit offset, let it compare the instants in its own zone.
  if (
    dateAfter &&
    dateBefore &&
    (zone.test(dateAfter) && zone.test(dateBefore)
      ? Date.parse(dateBefore) < Date.parse(dateAfter) ||
        dateAfter === dateBefore
      : !zone.test(dateBefore) &&
        !zone.test(dateAfter) &&
        dateBefore <= dateAfter)
  )
    throw new Error(tr("结束时间必须晚于开始时间。"));
  return {
    dateAfter,
    dateBefore,
    filters: filters.length ? filters : undefined,
  };
}

// Give immediate feedback for local names and obvious non-public literals.
// The Agent checks the complete address policy again after DNS resolution.
function localHost(hostname: string): boolean {
  const host = hostname.replace(/\.$/, "");
  if (host.startsWith("[")) {
    return !/^\[[23][0-9a-f]{3}:/i.test(host);
  }
  if (!host.includes(".") || /\.(local|localhost)$/.test(host)) return true;
  if (!/^\d+\.\d+\.\d+\.\d+$/.test(host)) return false;
  const [a, b] = host.split(".").map(Number);
  return (
    a === 0 ||
    a === 10 ||
    a === 127 ||
    a >= 224 ||
    (a === 169 && b === 254) ||
    (a === 172 && b >= 16 && b <= 31) ||
    (a === 192 && b === 168) ||
    (a === 100 && b >= 64 && b <= 127)
  );
}

export function publicURL(value: unknown): value is string {
  if (
    typeof value !== "string" ||
    size(value) > 4096 ||
    /[\\\s?#\0]/.test(value) ||
    !/^https?:\/\/[^/]+/.test(value)
  )
    return false;
  try {
    const parsed = new URL(value);
    return (
      !parsed.username &&
      !parsed.password &&
      !parsed.port &&
      !!parsed.hostname &&
      !localHost(parsed.hostname) &&
      !value.split("/")[2].includes("@")
    );
  } catch {
    return false;
  }
}

function urlItem(url: unknown, key: unknown, n: number): URLItem {
  if (
    !publicURL(url) ||
    typeof key !== "string" ||
    !key ||
    size(key) > 1024 ||
    /[\t\r\n\0]/.test(key)
  )
    throw new Error(tr("第 {n} 行需要公开 HTTP(S) 地址和目标 Key。", { n }));
  return { url, key };
}

function urlList() {
  const urls: URLItem[] = [];
  const keys = new Set<string>();
  let bytes = 0;
  function add(url: unknown, key: unknown, n: number) {
    const item = urlItem(url, key, n);
    if (keys.has(item.key))
      throw new Error(tr("第 {n} 行的目标 Key 重复。", { n }));
    keys.add(item.key);
    bytes += size(item.url) + size(item.key) + 1 + (urls.length ? 1 : 0);
    urls.push(item);
  }
  function finish() {
    if (!urls.length || urls.length > 128 || bytes > 65536)
      throw new Error(tr("URL 清单需包含 1 至 128 行，最多 64 KiB。"));
    return urls;
  }
  return { add, finish };
}

export function parseURLs(text: string): URLItem[] {
  const list = urlList();
  for (const [index, line] of text.split(/\r?\n/).entries()) {
    if (!line.trim()) continue;
    // A tab is the canonical separator and preserves leading spaces in a key.
    const fields = line.includes("\t")
      ? line.split("\t")
      : line.split(/ +(.+)/).slice(0, 2);
    list.add(fields[0], fields.length === 2 ? fields[1] : undefined, index + 1);
  }
  return list.finish();
}

// JSON items use the same validation as the line editor, without
// reinterpreting tabs or newlines inside a field as list delimiters.
export function validateURLItems(items: unknown[]) {
  const list = urlList();
  for (const [i, entry] of items.entries()) {
    const item = entry as Partial<URLItem> | null;
    list.add(item?.url, item?.key, i + 1);
  }
  list.finish();
}

export function ruleAction(row: Criterion) {
  return row.action === "TIME"
    ? tr("修改时间")
    : row.action === "INCLUDE"
      ? tr("包含")
      : tr("排除");
}

export function ruleType(type: Criterion["type"]) {
  switch (type) {
    case "GLOB":
      return tr("通配符");
    case "REGEX":
      return tr("正则表达式");
    case "PREFIX":
      return tr("前缀");
    case "AFTER":
      return tr("不早于");
    case "BEFORE":
      return tr("早于");
  }
}
