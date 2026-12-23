import { expect, test, type Page } from "@playwright/test";
import { installPausedClock, advanceUntilVisible } from "./clock";
import { mockApi, tasks } from "./fixtures";

const task = {
  ...tasks[0],
  status: "COMPLETED",
  scanComplete: true,
  conflictPolicy: "SKIP",
  putObjectCount: 185200,
};
const summary = {
  rootTaskId: 1048,
  comparisonId: "run /+?#1",
  state: "MATCHED",
  mode: "size-only",
  objects: 186400,
  targets: 1,
  differences: 0,
  createdAt: "2026-12-20T10:22:00Z",
  finishedAt: "2026-12-22T11:42:00Z",
};
const taskUrl = "/tasks?taskId=1048";
const resultUrl = "/tools?comparison=run%20%2F%2B%3F%231#result";
async function setup(page: Page, lang = "zh-CN", refresh = "0") {
  await mockApi(page);
  const state = {
    row: { ...task } as Record<string, unknown>,
    detail: { ...task, comparisonSummary: summary } as Record<string, unknown>,
    error: false,
    reads: 0,
    posts: [] as string[],
  };
  page.on("request", (r) => {
    if (r.url().includes("/api/") && r.method() !== "GET")
      state.posts.push(r.method() + " " + r.url());
  });
  await page.addInitScript(
    ({ lang, refresh }) => {
      localStorage.setItem("oss-transfer-language", lang);
      localStorage.setItem(
        "oss-transfer-theme",
        lang === "ja-JP" ? "dark" : "light",
      );
      localStorage.setItem("oss-transfer-refresh-seconds", refresh);
    },
    { lang, refresh },
  );
  await page.route("**/api/master/status", (r) =>
    r.fulfill({ json: { tasks: [state.row], totalTasks: 1 } }),
  );
  await page.route("**/api/master/tasks/1048", (r) => {
    state.reads++;
    return state.error
      ? r.fulfill({ status: 503, json: { message: "详情暂不可用" } })
      : r.fulfill({ json: { success: true, data: state.detail } });
  });
  return state;
}

test("desktop, mobile and overview rows only offer details, even if a cached row has a result", async ({
  page,
}) => {
  const state = await setup(page);
  state.row.comparisonSummary = summary;
  delete state.detail.comparisonSummary;
  for (const path of ["/", "/tasks"]) {
    await page.goto(path);
    for (const width of [1440, 320]) {
      await page.setViewportSize({ width, height: 900 });
      const details = page.getByRole("button", {
        name: width === 320 ? "查看详情" : "查看任务 1048",
        exact: true,
      });
      await expect(details).toBeVisible();
      await expect(page.locator('a[href*="comparison"]')).toHaveCount(0);
      if (width === 1440) {
        const column = page
          .getByRole("table", { name: "迁移任务列表" })
          .locator("th")
          .last();
        expect(
          await column.evaluate((el) => el.getBoundingClientRect().width),
        ).toBeLessThanOrEqual(60);
      }
    }
  }
  expect(state.reads).toBe(0);
  await page.getByRole("button", { name: "查看详情", exact: true }).click();
  await expect(
    page.getByRole("link", { name: "比对源和目标" }),
  ).toHaveAttribute("href", "/tools?comparisonTask=1048");
  await expect(page.getByTestId("task-comparison-summary")).toHaveCount(0);
  expect(state.posts).toEqual([]);
});

for (const [lang, title, result, again, warning] of [
  ["zh-CN", "大小一致", "查看结果", "重新比对", "可能漏掉同大小的内容改动"],
  [
    "en-US",
    "Sizes match",
    "View results",
    "Compare again",
    "Size-only checks can miss",
  ],
  ["ja-JP", "サイズ一致", "結果を表示", "再比較", "内容変更を検出できません"],
]) {
  test(
    "a size-only result preserves SKIP and scope warnings and fits at 320px in " +
      lang,
    async ({ page }, info) => {
      await page.setViewportSize({ width: 320, height: 812 });
      const state = await setup(page, lang);
      state.detail.comparisonSummary = { ...summary, oneWay: true };
      await page.goto(taskUrl);
      const panel = page.getByTestId("task-comparison-summary");
      await expect(panel.getByText(title, { exact: true })).toBeVisible();
      await expect(panel).toContainText(warning);
      await expect(panel).toContainText("186,400");
      const link = panel.getByRole("link", { name: result, exact: true });
      await expect(link).toHaveAttribute("href", resultUrl);
      const repeat = page.getByRole("link", { name: again, exact: true });
      await expect(repeat).toHaveAttribute(
        "href",
        "/tools?comparisonTask=1048",
      );
      if (lang === "zh-CN") {
        await expect(panel).toContainText("不含目标端多出的对象");
        await expect(page.getByText(/同名对象未比较大小或内容/)).toBeVisible();
      }
      for (const item of [panel, link, repeat]) {
        await expect(item).toBeInViewport({ ratio: 1 });
        expect(
          await item.evaluate((el) => el.scrollWidth <= el.clientWidth + 1),
        ).toBe(true);
      }
      // The narrow toolbar should not wrap the utility icons onto a row of their own.
      const toolbar = page.getByTestId("task-detail-actions");
      expect(await toolbar.evaluate((el) => el.clientHeight)).toBeLessThan(60);
      if (process.env.CAPTURE_DETAIL)
        await page.screenshot({
          path: info.outputPath(lang + "-detail.png"),
          animations: "disabled",
        });
      expect(state.posts).toEqual([]);
    },
  );
}

test("recovery details keep original failures and open the assigned group, not just one child", async ({
  page,
}, info) => {
  const state = await setup(page);
  state.row = {
    ...task,
    status: "PARTIAL_FAILED",
    failedObjectCount: 13418,
    skippedObjectCount: 0,
    recoverySummary: {
      status: "RECOVERED",
      total: 13418,
      written: 13418,
      skipped: 0,
      taskIds: [17, 18],
    },
  };
  state.detail = {
    ...state.row,
    comparisonSummary: {
      ...summary,
      mode: "content",
      state: "DIFFERENT",
      targets: 3,
      differences: 132,
      comparisonId: undefined,
      batchId: "batch-1",
      finishedAt: undefined,
    },
  };
  await page.goto(taskUrl);
  const panel = page.getByTestId("task-comparison-summary");
  await expect(panel).toContainText("有差异");
  await expect(panel).toContainText("SHA-256");
  await expect(panel).toContainText("开始于");
  await expect(panel).toContainText("132 个差异");
  await expect(panel).toContainText("3 个目标");
  await expect(panel.getByRole("link", { name: "查看结果" })).toHaveAttribute(
    "href",
    "/tools?comparisonTask=1048#result",
  );
  await expect(page.getByTestId("recovery-outcome")).toContainText(
    "已向新目标补传 13,418 个对象",
  );
  await expect(page.getByText("原目标传输统计")).toBeVisible();
  if (process.env.CAPTURE_DETAIL)
    await page.screenshot({
      path: info.outputPath("recovery.png"),
      animations: "disabled",
    });
  expect(state.posts).toEqual([]);
});

test("a recovery child with one nonempty destination opens its original group", async ({
  page,
}) => {
  const state = await setup(page);
  state.row = { ...task, recoveryOf: 2, inventoryManifestId: "child" };
  state.detail = {
    ...state.row,
    comparisonSummary: {
      ...summary,
      mode: "content",
      rootTaskId: 2,
      comparisonId: undefined,
    },
  };
  await page.goto(taskUrl);
  await expect(page.getByText("内容一致", { exact: true })).toBeVisible();
  await expect(page.getByRole("link", { name: "查看结果" })).toHaveAttribute(
    "href",
    "/tools?comparisonTask=2#result",
  );
  await expect(page.getByRole("link", { name: "重新比对" })).toHaveAttribute(
    "href",
    "/tools?comparisonTask=2",
  );
  expect(state.posts).toEqual([]);
});

test("queued work advances through a stalled poll to a confirmed result and stops polling", async ({
  page,
}) => {
  await installPausedClock(page);
  const state = await setup(page, "zh-CN", "5");
  state.detail.comparisonSummary = {
    ...summary,
    state: "RUNNING",
    comparisonId: undefined,
    batchId: "batch/? +",
    finishedAt: undefined,
  };
  await page.goto(taskUrl);
  const panel = page.getByTestId("task-comparison-summary");
  await advanceUntilVisible(page, panel);
  const progress = panel.getByRole("link", { name: "查看进度" });
  await expect(progress).toHaveAttribute(
    "href",
    "/tools?comparisonBatch=batch%2F%3F%20%2B&comparisonTask=1048#result",
  );
  await expect(
    page.getByRole("link", { name: /重新比对|比对源和目标|对象比对/ }),
  ).toHaveCount(0);
  state.error = true;
  await page.clock.fastForward(5000);
  await expect(page.getByText("详情暂不可用", { exact: true })).toBeVisible();
  await expect(panel).toHaveCount(0);
  state.error = false;
  state.detail.comparisonSummary = {
    ...summary,
    state: "RUNNING",
    finishedAt: undefined,
  };
  await page.clock.fastForward(5000);
  await expect(progress).toHaveAttribute("href", resultUrl);
  state.detail.comparisonSummary = { ...summary, mode: "metadata" };
  await page.clock.fastForward(5000);
  await expect(panel.getByText("元数据一致", { exact: true })).toBeVisible();
  await expect(panel).toContainText("元数据一致不代表内容一致");
  await expect(panel.getByRole("link", { name: "查看结果" })).toHaveAttribute(
    "href",
    resultUrl,
  );
  const reads = state.reads;
  await page.clock.fastForward(15000);
  expect(state.reads).toBe(reads);
  expect(state.posts).toEqual([]);
});

test("a new task generation invalidates the last confirmed result", async ({
  page,
}) => {
  await installPausedClock(page);
  const state = await setup(page, "zh-CN", "5");
  await page.goto(taskUrl);
  const panel = page.getByTestId("task-comparison-summary");
  await advanceUntilVisible(page, panel);
  state.row.generation = 2;
  await page.clock.fastForward(5000);
  await expect(panel).toHaveCount(0);
  await expect.poll(() => state.reads).toBeGreaterThanOrEqual(2);
  await expect(panel).toHaveCount(0);
  expect(state.posts).toEqual([]);
});

test("empty, contradictory and unrelated results never mark a standalone task as checked", async ({
  page,
}) => {
  const state = await setup(page);
  for (const malformed of [
    { objects: 0 },
    { targets: 0 },
    { objects: Number.MAX_SAFE_INTEGER + 1 },
    { rootTaskId: 1047 },
    { comparisonId: undefined, batchId: "expired" },
    { differences: 1 },
  ]) {
    state.detail.comparisonSummary = { ...summary, ...malformed };
    await Promise.all([
      page.waitForResponse(
        (r) => new URL(r.url()).pathname === "/api/master/tasks/1048",
      ),
      page.goto(taskUrl),
    ]);
    await expect(
      page.getByRole("link", { name: "比对源和目标" }),
    ).toHaveAttribute("href", "/tools?comparisonTask=1048");
    await expect(page.getByTestId("task-comparison-summary")).toHaveCount(0);
  }
  expect(state.posts).toEqual([]);
});

test("a failed detail request can be retried while paused and opening the result is read only", async ({
  page,
}) => {
  const state = await setup(page);
  state.error = true;
  await page.goto(taskUrl);
  const warning = page.getByRole("alert").filter({ hasText: "详情暂不可用" });
  await expect(warning).toBeVisible();
  await expect(page.getByTestId("task-comparison-summary")).toHaveCount(0);
  state.error = false;
  await warning.getByRole("button", { name: "重试" }).click();
  const result = page.getByRole("link", { name: "查看结果" });
  await expect(result).toHaveAttribute("href", resultUrl);
  await result.click();
  await expect(page).toHaveURL(
    new RegExp("/tools\\?comparison=run%20%2F%2B%3F%231#result$"),
  );
  expect(state.posts).toEqual([]);
});
