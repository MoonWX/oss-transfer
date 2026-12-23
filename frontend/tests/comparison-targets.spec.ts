import { expect, test, type Page } from "@playwright/test";
import { mockApi } from "./fixtures";
import {
  pageOf,
  progress,
  routeComparisons,
} from "./object-comparison-fixtures";

const bindings = [
  { id: "a", address: "a.test", root: "/mnt/jpfs/photos", available: true },
  { id: "b", address: "b.test", root: "/data/shared/photos", available: true },
];
const source = { kind: "S3", ref: "jd", bucket: "photos" };
const scope = {
  sourceBucket: "jd/photos",
  source,
  destination: { kind: "LOCAL" },
  scope: "prefix",
  sourcePrefix: "02/",
  destPrefix: "photos/",
  nodes: bindings,
  sharedDirectory: true,
  selection: { taskId: 2 },
};
const rows = [
  { taskId: 2, nodes: [{ ...bindings[0], root: "/data02" }], expected: 115227 },
  { taskId: 17, nodes: [{ ...bindings[1], root: "/data16" }], expected: 8000 },
  { taskId: 18, bucket: "jd/backup", expected: 5418 },
];

async function setup(
  page: Page,
  options: {
    locale?: string;
    shared?: boolean;
    unchecked?: boolean;
    offline?: boolean;
    error?: boolean;
    child?: boolean;
  } = {},
) {
  const starts: Record<string, unknown>[] = [];
  const singles: unknown[] = [];
  await mockApi(page);
  await page.addInitScript((lang) => {
    localStorage.setItem("oss-transfer-language", lang);
    localStorage.setItem(
      "oss-transfer-theme",
      lang === "ja-JP" ? "dark" : "light",
    );
  }, options.locale || "zh-CN");
  const flags = { offline: !!options.offline };
  await page.route("**/api/master/nodes", (r) =>
    r.fulfill({
      json: {
        data: {
          nodes: bindings.map((n) => ({
            ...n,
            label: "Agent " + n.id.toUpperCase(),
            agent: true,
            online: true,
          })),
        },
      },
    }),
  );
  await page.route("**/api/master/tasks/*/comparison-scope", (r) => {
    if (options.error)
      return r.fulfill({
        status: 409,
        json: {
          success: false,
          message: "补传尚未结束或清单不完整，无法核对全部目标。",
        },
      });
    const nodes = bindings.map((n, i) => ({
      ...n,
      available: i !== 0 || !flags.offline,
      unverified: options.unchecked,
    }));
    return r.fulfill({
      json: {
        success: true,
        data: options.shared
          ? {
              ...scope,
              nodes,
              selection: {
                ...scope.selection,
                sharedUnchecked: options.unchecked,
              },
            }
          : {
              ...scope,
              sharedDirectory: false,
              selection: {
                ...scope.selection,
                filters: [
                  {
                    type: "REGEX",
                    action: "INCLUDE",
                    pattern: "中文/.*[.]jpg$",
                  },
                ],
              },
              group: {
                token: "plan",
                targets: rows.map((row) =>
                  row.taskId === 17
                    ? {
                        ...row,
                        nodes: [
                          { ...row.nodes![0], available: !flags.offline },
                        ],
                      }
                    : row,
                ),
              },
            },
      },
    });
  });
  let active = false;
  let run: Record<string, unknown> | null = null;
  await page.route("**/api/master/tasks/2/comparison-group", (r) => {
    const post = r.request().method() === "POST";
    if (post) {
      const body = r.request().postDataJSON();
      starts.push(body);
      active = starts.length === 1;
      run = {
        id: "run" + starts.length,
        taskId: 2,
        mode: body.mode,
        token: body.token,
        active,
        parts: rows.map((row) => ({
          taskId: row.taskId,
          node: row.nodes?.[0].id,
          id: "result-" + row.taskId,
          status: "COMPLETED",
          compared: row.expected,
          matched: row.expected,
          ...(row.taskId === 17 && flags.offline
            ? { status: "UNVERIFIED", reason: "OFFLINE", id: undefined }
            : {}),
          ...(row.taskId === 18 && starts.length === 1
            ? { matched: row.expected - 2 }
            : {}),
        })),
      };
    }
    if (!post && run && active) {
      active = false;
      run.active = false;
    }
    return r.fulfill({
      status: post ? 202 : 200,
      json: { success: true, data: run },
    });
  });
  const result = {
    ...progress,
    source,
    id: "result-18",
    mode: "content",
    selection: { taskId: 2, partition: { targetTaskId: 18, expected: 5418 } },
  };
  await routeComparisons(page, {
    list: () => ({ items: [], complete: true, unavailableNodes: [] }),
    start: (body) => {
      singles.push(body);
      return { status: 202, json: result };
    },
    page: (_, query) => pageOf(result, [], query),
    remove: (id) => {
      if (run && id === result.id) {
        const parts = run.parts as { taskId: number }[];
        run.parts = parts.map((p) =>
          p.taskId === 18
            ? {
                taskId: 18,
                status: "UNVERIFIED",
                reason: "UNAVAILABLE",
                compared: 0,
                matched: 0,
              }
            : p,
        );
      }
      return { success: true };
    },
  });
  await page.goto(
    options.child ? "/tools?comparisonTask=17" : "/tools?comparisonTask=2",
  );
  return { starts, singles, flags };
}
test("compare all uses the server plan, keeps results on reload and retries just one destination", async ({
  page,
}, info) => {
  const { starts, singles } = await setup(page);
  const start = page.getByRole("button", { name: "比对全部目标" });
  await expect(start).toBeEnabled();
  await expect(
    page.getByText("大小相同的文件，内容也可能不同。"),
  ).toBeVisible();
  for (const [title, path, count] of [
    ["原目标", "/data02/photos/", "115,227"],
    ["补传 #17", "/data16/photos/", "8,000"],
    ["补传 #18", "jd/backup/photos/", "5,418"],
  ]) {
    const row = page.getByRole("group", { name: title });
    await expect(row).toContainText(path);
    await expect(row).toContainText(count);
  }
  expect(starts).toEqual([]);
  await page.getByRole("combobox", { name: "比对方式" }).click();
  await expect(page.getByRole("option", { name: /元数据/ })).toHaveCount(0);
  await page.getByRole("option", { name: /SHA-256/ }).click();
  await expect(page.getByText(/可能产生流量费用/)).toBeVisible();
  if (process.env.CAPTURE_UNITS)
    await page.screenshot({
      path: info.outputPath("before.png"),
      animations: "disabled",
    });
  await start.click();
  const row = page.getByRole("group", { name: "补传 #18" });
  await expect(row).toContainText("2 个差异");
  expect(starts).toEqual([
    { mode: "content", token: "plan", nodes: { 2: "a", 17: "b" } },
  ]);
  await page.reload();
  await expect(row).toContainText("2 个差异");
  await expect(page.getByRole("button", { name: "重新比对" })).toBeEnabled();
  await expect(page.getByText("内容一致", { exact: true })).toHaveCount(2);
  await expect(page.getByRole("combobox", { name: "比对方式" })).toContainText(
    "SHA-256",
  );
  if (process.env.CAPTURE_UNITS)
    await page.screenshot({
      path: info.outputPath("results.png"),
      animations: "disabled",
    });
  await row.getByRole("button", { name: "查看结果" }).click();
  await expect(page.getByText("任务 #2 · 补传 #18")).toBeVisible();
  await row.getByRole("button", { name: "重试" }).click();
  await expect(row).toContainText("内容一致");
  expect(starts[1]).toEqual({
    mode: "content",
    token: "plan",
    nodes: {},
    retryTaskId: 18,
    previous: "run1",
  });
  expect(singles).toEqual([]);
});

test("a task result link focuses a saved group without submitting or stealing focus on refresh", async ({
  page,
}) => {
  await page.setViewportSize({ width: 360, height: 720 });
  const { starts, singles } = await setup(page);
  let running = true;
  const requests: string[] = [];
  await page.route("**/api/master/tasks/2/comparison-group", (route) => {
    requests.push(route.request().method());
    return route.fulfill({
      json: {
        data: {
          id: "saved",
          taskId: 2,
          mode: "size-only",
          token: "plan",
          active: running,
          parts: rows.map((row) => ({
            taskId: row.taskId,
            id: "result-" + row.taskId,
            node: row.nodes?.[0].id,
            status: row.taskId === 18 && running ? "RUNNING" : "COMPLETED",
            compared: row.expected,
            matched: row.expected,
          })),
        },
      },
    });
  });
  await page.goto("/tools?comparisonTask=2#result");
  const group = page.getByRole("region", { name: "比对结果" });
  const row = group.getByRole("group", { name: "补传 #18" });
  await expect(row.getByRole("button", { name: "查看进度" })).toBeVisible();
  await expect(group).toBeFocused();
  await expect(group.getByText("任务 #2 · 3 个目标")).toBeInViewport();
  await expect(group.getByRole("button", { name: "重新比对" })).toHaveCount(0);
  const other = group
    .getByRole("group", { name: "原目标" })
    .getByRole("button", { name: "查看结果" });
  await other.focus();
  running = false;
  await expect(row.getByRole("button", { name: "查看结果" })).toBeVisible();
  await expect(other).toBeFocused();
  await expect(group.getByRole("button", { name: "重新比对" })).toBeEnabled();
  await expect(
    group.getByText("大小相同的文件，内容也可能不同。"),
  ).toBeVisible();
  await page.route("**/api/master/tasks/2/comparison-group", (route) =>
    route.fulfill({
      status: 503,
      json: { success: false, message: "无法读取比对结果。" },
    }),
  );
  await page.getByRole("button", { name: "刷新", exact: true }).click();
  await expect(group.getByText("无法读取比对结果。")).toBeVisible();
  await expect(group.getByText("大小一致")).toHaveCount(0);
  await expect(group.getByRole("button", { name: "重新比对" })).toHaveCount(0);
  expect(requests.every((method) => method === "GET")).toBe(true);
  expect([starts, singles]).toEqual([[], []]);
});

test("offline part is not an all-clear, and can be retried after reconnection", async ({
  page,
}) => {
  const { flags, starts } = await setup(page, { offline: true });
  const row = page.getByRole("group", { name: "补传 #17" });
  await expect(row).toContainText("节点离线");
  await page.getByRole("button", { name: "比对全部目标" }).click();
  await expect(row).toContainText("未核对");
  await expect(page.getByRole("button", { name: "重新比对" })).toHaveCount(0);
  const retry = row.getByRole("button", { name: "重试" });
  await expect(retry).toHaveCount(0);
  flags.offline = false;
  await page.getByRole("button", { name: "刷新节点" }).click();
  await expect(retry).toBeEnabled();
  await retry.click();
  await expect(row).toContainText("大小一致");
  expect(starts[1]).toMatchObject({ retryTaskId: 17, nodes: { 17: "b" } });
});

test("missing manifest never falls back to an ordinary comparison", async ({
  page,
}) => {
  const { starts, singles } = await setup(page, { error: true });
  await expect(page.getByText(/清单不完整/)).toBeVisible();
  await expect(
    page.getByRole("button", { name: /开始比对|比对全部目标/ }),
  ).toHaveCount(0);
  expect([starts, singles]).toEqual([[], []]);
});

test("a shared mount is checked on exactly one bound node, respecting each root", async ({
  page,
}, info) => {
  const { singles } = await setup(page, { shared: true });
  await expect(page.getByText("任务 #2 · 共享目录")).toBeVisible();
  await expect(page.getByLabel("目标目录")).toHaveValue(bindings[0].root);
  const node = page.getByRole("combobox", { name: "执行节点" });
  await node.click();
  await page.getByRole("option", { name: /Agent B/ }).click();
  await expect(page.getByLabel("目标目录")).toHaveValue(bindings[1].root);
  if (process.env.CAPTURE_UNITS)
    await page.screenshot({
      path: info.outputPath("shared.png"),
      animations: "disabled",
    });
  await page.getByRole("button", { name: "开始比对" }).click();
  await expect
    .poll(() => singles)
    .toEqual([{ mode: "size-only", taskId: 2, node: "b" }]);
});

test("automatic choice skips unavailable bindings and skipped proof requires explicit selection", async ({
  page,
}) => {
  await setup(page, { shared: true, offline: true });
  await expect(page.getByLabel("目标目录")).toHaveValue(bindings[1].root);
  const { singles } = await setup(page, { shared: true, unchecked: true });
  await expect(page.getByText(/未验证共享目录/)).toBeVisible();
  await expect(page.getByRole("button", { name: "开始比对" })).toBeDisabled();
  await page.getByRole("combobox", { name: "执行节点" }).click();
  await page.getByRole("option", { name: /Agent A/ }).click();
  await page.getByRole("button", { name: "开始比对" }).click();
  await expect
    .poll(() => singles)
    .toEqual([{ taskId: 2, node: "a", mode: "size-only" }]);
});

for (const [locale, label] of [
  ["zh-CN", "比对全部目标"],
  ["en-US", "Compare all destinations"],
  ["ja-JP", "すべての転送先を比較"],
]) {
  test(
    "target rows fit a narrow screen in " + locale,
    async ({ page }, info) => {
      await page.setViewportSize({ width: 360, height: 940 });
      await setup(page, { locale, offline: true });
      await page.getByRole("button", { name: label }).click();
      await expect(
        page.getByRole("button", { name: /重试|Retry|再試行/ }).first(),
      ).toBeVisible();
      expect(
        await page.evaluate(
          () => document.documentElement.scrollWidth <= innerWidth,
        ),
      ).toBe(true);
      if (process.env.CAPTURE_UNITS)
        await page.screenshot({
          path: info.outputPath("phone.png"),
          animations: "disabled",
          fullPage: true,
        });
    },
  );
}

test("a completed recovery links back to its active allocation and selects the right destination", async ({
  page,
}) => {
  const { starts } = await setup(page, { child: true });
  await expect(page.getByRole("group", { name: "补传 #17" })).toHaveAttribute(
    "aria-current",
    "true",
  );
  await expect(page.getByText("任务 #2 · 3 个目标")).toBeVisible();
  await page.getByRole("button", { name: "比对全部目标" }).click();
  await expect.poll(() => starts.length).toBe(1);
});

test("deleting an individual result refreshes the target without starting another comparison", async ({
  page,
}) => {
  const { starts } = await setup(page);
  const requests: string[] = [];
  page.on("request", (request) => {
    if (new URL(request.url()).pathname === "/api/master/comparisons/result-18")
      requests.push(request.method());
  });
  await page.getByRole("button", { name: "比对全部目标" }).click();
  const row = page.getByRole("group", { name: "补传 #18" });
  await row.getByRole("button", { name: "查看结果" }).click();
  await page.getByRole("button", { name: "删除比对结果" }).click();
  await page
    .getByRole("dialog", { name: "删除比对结果？" })
    .getByRole("button", { name: "删除", exact: true })
    .click();
  await expect(row).toContainText("未核对");
  await expect(row.getByRole("button", { name: "查看结果" })).toHaveCount(0);
  await expect(row.getByRole("button", { name: "重试" })).toBeEnabled();
  await expect(page.getByText("大小一致", { exact: true })).toHaveCount(2);
  expect(starts).toHaveLength(1);
  expect(requests).toContain("GET");
  expect(requests.slice(requests.indexOf("DELETE"))).toEqual(["DELETE"]);
});
test("an unavailable binding on reload cannot show a cached all-clear", async ({
  page,
}) => {
  const { flags, starts } = await setup(page);
  const row = page.getByRole("group", { name: "补传 #17" });
  await page.getByRole("button", { name: "比对全部目标" }).click();
  await expect(row).toContainText("大小一致");
  flags.offline = true;
  await page.reload();
  await expect(row).toContainText("未核对");
  await expect(row).not.toContainText("大小一致");
  flags.offline = false;
  await row.getByRole("button", { name: "刷新节点" }).click();
  await expect(row).toContainText("大小一致");
  expect(starts).toHaveLength(1);
});
