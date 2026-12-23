import { expect, test, type Page } from "@playwright/test";
import { mockApi, tasks } from "./fixtures";
import {
  pageOf,
  progress,
  routeComparisons,
  row,
} from "./object-comparison-fixtures";

const source = { sourceBucket: "jd/photos", sourceKind: "S3", scope: "prefix" };
const bindings = [
  { id: "node-a", address: "a.test", root: "/mnt/jpfs", available: true },
  { id: "node-b", address: "b.test", root: "/data/shared", available: true },
];
const recovery = {
  ...source,
  taskId: 2,
  sourcePrefix: "02/",
  destPrefix: "photos/",
  targets: [
    {
      taskId: 2,
      expected: 115227,
      nodes: [{ ...bindings[0], root: "/data02" }],
    },
    {
      taskId: 17,
      expected: 8000,
      nodes: [{ ...bindings[1], root: "/data16" }],
    },
    { taskId: 18, expected: 5418, bucket: "jd/backup" },
  ],
};
const shared = {
  ...source,
  taskId: 3,
  sourcePrefix: "03/",
  destPrefix: "photos/03/",
  targets: [
    { taskId: 3, nodes: bindings, expected: 101, sharedDirectory: true },
  ],
};
const ordinary = (id: number) => ({
  ...source,
  taskId: id,
  sourcePrefix: id + "/",
  destPrefix: "archive/" + id + "/",
  targets: [{ taskId: id, bucket: "jd/archive", expected: 2 }],
});
const all = Array.from({ length: 16 }, (_, i) => ordinary(i + 1));
const path = "/api/master/comparison-batches";

async function arrange(
  page: Page,
  settings: {
    items?: object[];
    ids?: number[];
    locale?: string;
    stale?: boolean;
    skipped?: object[];
    active?: boolean;
  } = {},
) {
  await mockApi(page);
  const locale = settings.locale ?? "zh-CN";
  await page.addInitScript((lang) => {
    localStorage.setItem("oss-transfer-language", lang);
    localStorage.setItem("oss-transfer-refresh-seconds", "0");
    localStorage.setItem(
      "oss-transfer-theme",
      lang === "ja-JP" ? "dark" : "light",
    );
  }, locale);
  const ids = settings.ids ?? all.map((item) => item.taskId);
  const records = ids.map((taskIndex) => ({
    ...tasks[0],
    status: "COMPLETED",
    taskIndex,
    scanComplete: true,
    putObjectCount: tasks[0].listObjectCount,
    skippedObjectCount: 0,
  }));
  await page.route("**/api/master/status", (r) =>
    r.fulfill({ json: { tasks: records, totalTasks: records.length } }),
  );
  const plans: number[][] = [],
    starts: any[] = [];
  let stopped = false,
    deleted = false;
  const stops: string[] = [];
  const fullSelection = !settings.items && !settings.active;
  const summary = {
    id: "batch-id",
    startedAt: "2026-12-22T04:51:00Z",
    mode: "content",
    tasks: fullSelection ? all.length : 2,
    targets: fullSelection ? all.length : 4,
  };
  const control = { active: !!settings.active, stale: !!settings.stale };
  const calls = await routeComparisons(page, {
    list: () => ({
      items: [],
      complete: true,
      batches: starts.length ? [summary] : [],
    }),
    page: (id, q) =>
      pageOf(
        {
          ...progress,
          id,
          mode: "content",
          compared: 2,
          matched: 1,
          missing: 0,
          extra: 0,
          etagMismatch: 0,
          rows: 1,
        },
        [row(1, "DIFFERENT")],
        q,
      ),
    remove: () => {
      deleted = true;
      return { success: true };
    },
  });
  await page.route("**" + path + "/preview", (r) => {
    plans.push(r.request().postDataJSON().taskIds);
    return r.fulfill({
      json: {
        data: {
          items: settings.items ?? all,
          token: "plan-" + plans.length,
          skipped: settings.skipped,
        },
      },
    });
  });
  await page.route("**" + path, (r) => {
    starts.push(r.request().postDataJSON());
    if (control.stale)
      return r.fulfill({
        status: 409,
        json: {
          success: false,
          message: "比对范围或进度已变化，请刷新后重试。",
        },
      });
    return r.fulfill({ status: 202, json: { data: summary } });
  });
  await page.route("**" + path + "/batch-id/stop", (r) => {
    stops.push(r.request().method());
    stopped = true;
    return r.fulfill({ json: { success: true } });
  });
  await page.route("**" + path + "/batch-id", (r) => {
    const done = { status: "COMPLETED", compared: 2, matched: 2 };
    const groups = fullSelection
      ? all.map(({ taskId, destPrefix }) => ({
          taskId,
          active: false,
          oneWay: !!starts.at(-1)?.oneWay,
          parts: [
            {
              ...done,
              taskId,
              id: "check-" + taskId,
              destination: "jd/archive/" + destPrefix,
            },
          ],
        }))
      : [
          {
            taskId: 2,
            active: false,
            parts: [
              {
                ...done,
                taskId: 2,
                id: "original",
                destination: "/data02/photos/",
              },
              {
                ...done,
                taskId: 17,
                matched: 1,
                id: "recovery",
                destination: "/data16/photos/",
                ...(deleted
                  ? {
                      status: "UNVERIFIED",
                      reason: "UNAVAILABLE",
                      id: "",
                      matched: 0,
                      compared: 0,
                    }
                  : {}),
              },
              {
                taskId: 18,
                status: "UNVERIFIED",
                reason: "OFFLINE",
                destination: "jd/backup/photos/",
              },
            ],
          },
          {
            taskId: 3,
            active: control.active && !stopped,
            parts: [
              {
                ...done,
                taskId: 3,
                destination: "/mnt/jpfs/photos/03/",
                id: "shared",
                ...(control.active
                  ? stopped
                    ? { status: "UNVERIFIED", reason: "CANCELED", id: "" }
                    : { status: "PENDING" }
                  : {}),
              },
            ],
          },
        ];
    return r.fulfill({ json: { data: { ...summary, stopped, groups } } });
  });
  return { plans, starts, stops, calls, control };
}

async function chooseAll(page: Page, n: number) {
  await page.goto("/tasks");
  await page
    .getByRole("checkbox", { name: "选择任务 " + n, exact: true })
    .check();
  await page.getByRole("button", { name: /选择全部 .* 个结果/ }).click();
  await page.getByRole("button", { name: "批量比对", exact: true }).click();
  return page.getByRole("dialog", { name: "批量比对" });
}

test("one batch covers all 16 results across pages and asks before reading content", async ({
  page,
}) => {
  const a = await arrange(page);
  const dialog = await chooseAll(page, 16);
  await expect(dialog).toContainText("16 个任务 · 16 个目标");
  await expect(dialog).toContainText("大小相同的文件，内容也可能不同。");
  expect(a.plans.at(-1)).toEqual(Array.from({ length: 16 }, (_, i) => 16 - i));
  expect(a.starts).toHaveLength(0);
  await dialog.getByRole("combobox").click();
  await expect(page.getByRole("option", { name: /元数据/ })).toBeVisible();
  await page.getByRole("option", { name: /SHA-256/ }).click();
  await expect(dialog).toContainText("可能产生流量费用");
  await dialog.getByText("更多设置").click();
  await dialog.getByRole("spinbutton").fill("65");
  const start = dialog.getByRole("button", { name: "开始比对" });
  await expect(start).toBeDisabled();
  await dialog.getByRole("spinbutton").fill("8");
  await dialog.getByRole("checkbox").uncheck();
  await start.click();
  await expect(page).toHaveURL(/comparisonBatch=batch-id/);
  await expect(page.getByText(/已结束 16 \/ 16/)).toBeVisible();
  await expect(page.getByText("忽略目标端多出的对象")).toHaveCount(0);
  expect(a.starts).toEqual([
    {
      taskIds: a.plans.at(-1),
      token: "plan-" + a.plans.length,
      mode: "content",
      nodes: {},
      checkers: 8,
    },
  ]);
  expect(a.calls.filter((x) => x.kind === "start")).toHaveLength(0);
});

test("a recovery family and a shared mount share one confirmation and remain accessible in history", async ({
  page,
}) => {
  const a = await arrange(page, {
    ids: [2, 3, 17, 18],
    items: [recovery, shared],
  });
  const dialog = await chooseAll(page, 18);
  await expect(dialog).toContainText("2 个任务 · 4 个目标");
  await dialog.getByText(/原目标 · 补传/).click();
  await expect(dialog).toContainText("/data16/photos/");
  const node = dialog.getByRole("combobox", { name: "执行节点" });
  await node.click();
  await page.getByRole("option", { name: /b.test/ }).click();
  await expect(dialog).toContainText("/data/shared/photos/03/");
  await dialog.getByRole("combobox", { name: "比对方式" }).click();
  await expect(page.getByRole("option", { name: /元数据/ })).toHaveCount(0);
  await page.getByRole("option", { name: /SHA-256/ }).click();
  await dialog.getByRole("button", { name: "开始比对" }).click();
  await expect(page.getByText("1 个差异", { exact: true })).toBeVisible();
  expect(a.starts).toEqual([
    {
      taskIds: [18, 17, 3, 2],
      mode: "content",
      oneWay: true,
      token: "plan-" + a.plans.length,
      nodes: { 2: "node-a", 17: "node-b", 3: "node-b" },
    },
  ]);
  await page.reload();
  await expect(page.getByText("内容一致", { exact: true })).toHaveCount(2);
  await expect(page.getByText("节点离线，无法确认比对结果。")).toBeVisible();
  await page.getByRole("button", { name: /仅看差异和未核对项/ }).click();
  await expect(page.getByText("内容一致", { exact: true })).toHaveCount(0);
  await page
    .getByRole("group", { name: "任务 #2 · 补传 #17" })
    .getByRole("button", { name: "查看结果" })
    .click();
  const panel = page.getByRole("region", { name: "比对结果" });
  await expect(panel).toContainText("file-0001.bin");
  await panel.getByRole("button", { name: "删除比对结果" }).click();
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "删除", exact: true })
    .click();
  await expect(page.getByText("无法读取比对结果。")).toBeVisible();
  await expect(page.getByRole("button", { name: "查看结果" })).toHaveCount(0);
  await page.getByRole("link", { name: "比对历史", exact: true }).click();
  await page.getByRole("button", { name: "批量记录" }).click();
  await page.getByRole("menuitem", { name: /4 个目标/ }).click();
  await expect(page.getByText("无法读取比对结果。")).toBeVisible();
  expect(a.starts).toHaveLength(1);
});

test("a skipped mount check needs explicit selection and a stale batch cannot silently resubmit", async ({
  page,
}) => {
  const a = await arrange(page, {
    ids: [2, 3, 4],
    items: [
      {
        ...shared,
        targets: [
          {
            ...shared.targets[0],
            sharedUnchecked: true,
            nodes: [{ ...bindings[0], available: false }, bindings[1]],
          },
        ],
      },
    ],
    skipped: [
      { taskId: 2, reason: "UNFINISHED" },
      { taskId: 4, reason: "OFFLINE" },
    ],
    stale: true,
  });
  const dialog = await chooseAll(page, 4);
  await expect(dialog).toContainText("跳过 #2 · 任务未完成");
  await expect(dialog).toContainText("跳过 #4 · 无在线执行节点");
  await expect(dialog).toContainText("结果仅代表该节点可见的文件");
  const start = dialog.getByRole("button", { name: "开始比对" });
  await expect(start).toBeDisabled();
  await dialog.getByRole("combobox", { name: "执行节点" }).click();
  await expect(page.getByRole("option", { name: /a.test/ })).toHaveAttribute(
    "aria-disabled",
    "true",
  );
  await page.getByRole("option", { name: /b.test/ }).click();
  await start.click();
  await expect(dialog.getByRole("alert")).toContainText("比对范围或进度已变化");
  await expect(start).toBeDisabled();
  a.control.stale = false;
  await dialog.getByRole("alert").getByRole("button", { name: "刷新" }).click();
  await expect(dialog.getByRole("alert")).toHaveCount(0);
  await expect(start).toBeDisabled();
  expect(a.starts).toHaveLength(1);
  await dialog.getByRole("button", { name: "取消" }).click();
  await expect(page.getByText("已选 3 项")).toBeVisible();
});

test("the batch scope stays together in a phone result header", async ({
  page,
}) => {
  await page.setViewportSize({ width: 375, height: 810 });
  await arrange(page);
  const dialog = await chooseAll(page, 16);
  await dialog.getByRole("button", { name: "开始比对" }).click();
  await expect(page.getByText(/已结束 16 \/ 16/)).toBeVisible();
  const scope = page.getByText("忽略目标端多出的对象", { exact: true });
  await expect(scope).toBeVisible();
  await page.evaluate(() => document.fonts.ready);
  expect(
    await scope.evaluate((el) => {
      const range = document.createRange();
      range.selectNodeContents(el);
      return new Set(
        Array.from(range.getClientRects(), (rect) => Math.round(rect.top)),
      ).size;
    }),
  ).toBe(1);
});

test("ineligible tasks give reasons without offering a partial or empty run", async ({
  page,
}) => {
  const a = await arrange(page, {
    ids: [2, 3],
    items: [],
    skipped: [
      { taskId: 2, reason: "ACTIVE" },
      { taskId: 3, reason: "STALE" },
    ],
  });
  const dialog = await chooseAll(page, 3);
  await expect(dialog).toContainText("跳过 #2 · 正在比对");
  await expect(dialog).toContainText("跳过 #3 · 补传清单不完整或仍在变更");
  await expect(dialog.getByRole("button", { name: "开始比对" })).toBeDisabled();
  await expect(dialog.getByRole("combobox")).toHaveCount(0);
  await dialog.getByRole("button", { name: "取消" }).click();
  expect(a.starts).toHaveLength(0);
});

test("a batch result link focuses the queued task on a later page and opens only progress", async ({
  page,
}) => {
  await page.setViewportSize({ width: 375, height: 710 });
  const a = await arrange(page);
  const requests: string[] = [];
  await page.route("**" + path + "/batch-id", (route) => {
    requests.push(route.request().method());
    return route.fulfill({
      json: {
        data: {
          id: "batch-id",
          mode: "content",
          groups: Array.from({ length: 44 }, (_, index) => {
            const taskId = index + 1;
            return {
              taskId,
              active: true,
              parts: [
                {
                  taskId,
                  status: taskId === 37 ? "RUNNING" : "PENDING",
                  id: "result-" + taskId,
                  compared: 0,
                  matched: 0,
                  destination: "/data/" + taskId,
                },
              ],
            };
          }),
        },
      },
    });
  });
  await page.goto("/tools?comparisonBatch=batch-id&comparisonTask=37#result");
  const row = page.getByRole("group", { name: "任务 #37", exact: true });
  await expect(row).toBeFocused();
  await expect(row).toBeInViewport();
  await expect(row).toHaveAttribute("aria-current", "true");
  const open = row.getByRole("button", { name: "查看进度" });
  await expect(open).toBeInViewport();
  await expect(page.getByRole("button", { name: "查看结果" })).toHaveCount(0);
  await open.click();
  await expect(page).toHaveURL(/comparison=result-37/);
  await expect(page.getByRole("region", { name: "比对结果" })).toBeFocused();
  expect(requests.every((method) => method === "GET")).toBe(true);
  expect(a.starts).toHaveLength(0);
  expect(a.stops).toHaveLength(0);
  expect(a.plans).toHaveLength(0);
});

test("stopping a queue requires confirmation and preserves completed results", async ({
  page,
}) => {
  const a = await arrange(page, { active: true });
  await page.goto("/tools?comparisonBatch=batch-id#result");
  await expect(page.getByText("等待比对")).toBeVisible();
  await expect(page.getByRole("region", { name: "比对结果" })).toBeFocused();
  const stop = page.getByRole("button", { name: "取消排队" });
  await stop.click();
  await expect(page.getByRole("dialog")).toContainText("已开始的比对会继续");
  await page.getByRole("dialog").getByRole("button", { name: "返回" }).click();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  expect(a.stops).toHaveLength(0);
  await stop.click();
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "取消排队" })
    .click();
  await expect(page.getByText("已取消", { exact: true })).toBeVisible();
  expect(a.stops).toEqual(["POST"]);
  await expect(page.getByText("已结束 4 / 4", { exact: false })).toBeVisible();
  await expect(page.getByText("内容一致", { exact: true })).toHaveCount(1);
  expect(a.starts).toHaveLength(0);
});

test("an empty completed part remains unverified in the batch review filter", async ({
  page,
}) => {
  await arrange(page);
  await page.route("**" + path + "/batch-id", (route) =>
    route.fulfill({
      json: {
        data: {
          id: "batch-id",
          mode: "size-only",
          groups: [0, 4].map((count) => ({
            taskId: count + 1,
            active: false,
            parts: [
              {
                taskId: count + 1,
                status: "COMPLETED",
                compared: count,
                matched: count,
              },
            ],
          })),
        },
      },
    }),
  );
  await page.goto("/tools?comparisonBatch=batch-id");
  await expect(page.getByText("大小一致", { exact: true })).toHaveCount(1);
  await page.getByRole("button", { name: /仅看差异和未核对项/ }).click();
  await expect(page.getByRole("group", { name: "任务 #1" })).toContainText(
    "未核对",
  );
  await expect(page.getByRole("group", { name: "任务 #5" })).toHaveCount(0);
});

for (const [locale, label, submit] of [
  ["en-US", "Batch comparison", "Compare"],
  ["ja-JP", "一括比較", "比較"],
]) {
  test(
    "batch preview and results stay usable on narrow screens " + locale,
    async ({ page }) => {
      await page.setViewportSize({ width: 375, height: 810 });
      await arrange(page, {
        locale,
        items: [shared, recovery],
        ids: [2, 3, 17, 18],
      });
      await page.goto("/tasks");
      await page.getByRole("checkbox").first().check();
      await page.getByRole("button", { name: label, exact: true }).click();
      const dialog = page.getByRole("dialog");
      await expect(dialog.getByRole("combobox").first()).toBeVisible();
      expect(
        await dialog.evaluate((e) => e.scrollWidth - e.clientWidth),
      ).toBeLessThanOrEqual(1);
      const start = dialog.getByRole("button", { name: submit, exact: true });
      await expect(start).toBeInViewport({ ratio: 0.99 });
      await start.click();
      await expect(
        page.getByRole("heading", { name: label, exact: true }),
      ).toBeVisible();
      await expect(page.getByText("/mnt/jpfs/photos/03/")).toBeVisible();
      expect(
        await page.evaluate(
          () => document.documentElement.scrollWidth - innerWidth,
        ),
      ).toBeLessThanOrEqual(1);
    },
  );
}
