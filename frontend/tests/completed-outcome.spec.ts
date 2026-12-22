import { expect, test, type Page } from "@playwright/test";
import { mockApi, tasks } from "./fixtures";

const root = {
  ...tasks[2],
  taskIndex: 2,
  status: "PARTIAL_FAILED",
  generation: 1,
  listObjectCount: 128645,
  putObjectCount: 115227,
  failedObjectCount: 13418,
  skippedObjectCount: 0,
  scanComplete: true,
};
const recovered = {
  status: "RECOVERED",
  total: 13418,
  written: 13418,
  skipped: 0,
  taskIds: [17, 18],
};
const completed = {
  ...root,
  status: "COMPLETED",
  failedObjectCount: 0,
  skippedObjectCount: 13418,
};
const cause = "目标磁盘空间不足";

async function setup(
  page: Page,
  row: typeof root & { recoverySummary?: typeof recovered },
  detail: Record<string, unknown> = {},
  locale = "zh-CN",
) {
  await mockApi(page);
  await page.addInitScript((lang) => {
    localStorage.setItem("oss-transfer-refresh-seconds", "0");
    localStorage.setItem(
      "oss-transfer-theme",
      lang === "ja-JP" ? "dark" : "light",
    );
    localStorage.setItem("oss-transfer-language", lang);
  }, locale);
  await page.route("**/api/master/status", (r) =>
    r.fulfill({
      json: {
        tasks: [row],
        totalTasks: 1,
        partialFailedTasks: row.failedObjectCount ? 1 : 0,
        totalFailedObjectCount: row.failedObjectCount,
        totalPutObjectCount: row.putObjectCount,
        totalPutObjectSize: row.putObjectSize,
      },
    }),
  );
  await page.route("**/api/master/tasks/2", (r) =>
    r.fulfill({
      json: {
        data: {
          ...row,
          ...(row.failedObjectCount
            ? { attention: { code: "OBJECTS_FAILED", message: cause } }
            : {}),
          ...detail,
        },
      },
    }),
  );
}
async function select(page: Page, field: string, label: string) {
  await page.getByRole("combobox", { name: field }).click();
  const list = page.getByRole("listbox");
  await expect(page.locator(".MuiMenu-paper").filter({ has: list })).toHaveCSS(
    "transform",
    "none",
  );
  await list.getByRole("option", { name: label, exact: true }).click();
  await expect(list).toBeHidden();
}

test("verified recovery is filterable, preserves the original result and links to each destination", async ({
  page,
}, info) => {
  await setup(page, { ...root, recoverySummary: recovered });
  await page.goto("/tasks");
  const table = page.getByRole("table", { name: "迁移任务列表" });
  await expect(table.getByText("已补传", { exact: true })).toBeVisible();
  await expect(table.getByRole("link", { name: "比对任务 2" })).toHaveAttribute(
    "href",
    "/tools?comparisonTask=2",
  );
  await expect(table.getByTestId("recovery-progress")).toContainText(
    "128,645 / 128,645",
  );
  await expect(table.getByTestId("recovery-progress")).toContainText("100%");
  await select(page, "任务状态", "部分失败");
  await expect(table.getByTestId("recovery-progress")).toHaveCount(0);
  await select(page, "任务状态", "已补传");
  await table.getByRole("button", { name: "#2", exact: true }).click();
  const summary = page.getByTestId("recovery-outcome");
  await expect(
    page.getByRole("link", { name: "比对全部目标" }),
  ).toHaveAttribute("href", "/tools?comparisonTask=2");
  await expect(summary).toContainText("已向新目标补传 13,418 个对象");
  await expect(summary.getByText(cause, { exact: false })).toBeHidden();
  await expect(
    page
      .getByTestId("task-detail-actions")
      .getByRole("button", { name: /重试|换目标补传|限速/ }),
  ).toHaveCount(0);
  await expect(page.getByTestId("task-attention")).toHaveCount(0);
  await expect(page.getByText("原目标传输统计", { exact: true })).toBeVisible();
  await page.screenshot({
    path: info.outputPath("recovered.png"),
    animations: "disabled",
  });
  await summary.getByText("原目标记录", { exact: true }).click();
  await expect(summary.getByText(cause, { exact: false })).toBeVisible();
  await expect(
    summary.getByRole("link", { name: "查看失败对象" }),
  ).toHaveAttribute("href", /\/exceptions\?taskId=2/);
  await expect(summary.getByRole("link", { name: "任务 #18" })).toHaveAttribute(
    "href",
    "/tasks?taskId=18",
  );
  await summary.getByRole("link", { name: "任务 #17" }).click();
  await expect(page).toHaveURL(/tasks\?taskId=17/);
});

for (const [state, title, text, skipped] of [
  ["RECOVERING", "补传中", "已补传 13,415 / 13,418 个对象", 0],
  ["RECOVERY_INCOMPLETE", "补传未完成", "3 个未完成", 0],
  ["RECOVERY_REVIEW", "待核对", "已跳过 3 个对象，请核对源和新目标。", 3],
  [
    "RECOVERY_REVIEW",
    "待核对",
    "部分对象无法确认写入结果，请检查任务报告。",
    0,
  ],
] as const)
  test(
    "partial recovery shows the right warning: " + text,
    async ({ page }, info) => {
      await setup(page, {
        ...root,
        recoverySummary: {
          ...recovered,
          status: state,
          written: 13415,
          skipped,
        },
      });
      await page.goto("/tasks?taskId=2");
      const summary = page.getByTestId("recovery-outcome");
      await expect(summary).toContainText(text);
      await expect(page.getByText(title, { exact: true }).last()).toBeVisible();
      await expect(
        page.locator("table").getByTestId("recovery-progress"),
      ).not.toContainText("100%");
      await expect(
        page
          .getByTestId("task-detail-actions")
          .getByRole("button", { name: "重试失败项" }),
      ).toHaveCount(0);
      if (skipped) {
        await page.screenshot({
          path: info.outputPath("review.png"),
          animations: "disabled",
        });
        await page
          .getByTestId("task-detail-actions")
          .getByRole("button", { name: "换目标补传" })
          .click();
        await expect(
          page.getByRole("dialog", { name: /换目标补传/ }),
        ).toContainText("按原目标的未传清单重新分配，可能重复补传。");
      }
    },
  );

for (const locale of ["ja-JP", "en-US"])
  test(
    "narrow recovery outcome keeps the warning and all links inside the drawer " +
      locale,
    async ({ page }, info) => {
      await page.setViewportSize({ width: 360, height: 780 });
      await setup(
        page,
        {
          ...root,
          recoverySummary: {
            ...recovered,
            status: "RECOVERY_REVIEW",
            written: 13415,
            skipped: 3,
            taskIds: [17, 18, 19, 20],
          },
        },
        {},
        locale,
      );
      await page.goto("/tasks?taskId=2");
      const summary = page.getByTestId("recovery-outcome");
      await expect(summary.locator("a:visible")).toHaveCount(4);
      await expect(summary).toContainText(locale === "ja-JP" ? "3 件" : "3 ");
      await summary.locator("summary").click();
      await expect(summary.locator("a:visible")).toHaveCount(5);
      expect(
        await summary.evaluate(
          (el) =>
            el.scrollWidth <= el.clientWidth + 1 &&
            el.getBoundingClientRect().right <= window.innerWidth,
        ),
      ).toBe(true);
      await page.screenshot({
        path: info.outputPath("narrow.png"),
        animations: "disabled",
      });
    },
  );

test("a short or older completed task keeps an outcome chart without invented speed samples", async ({
  page,
}, info) => {
  await setup(page, completed, {
    transferHistory: [{ at: 100, objects: 16, bytesPerSecond: 1024 }],
  });
  await page.goto("/tasks?taskId=2");
  const result = page.getByTestId("transfer-result");
  await expect(result).toHaveAccessibleName(
    "已迁移 115,227 个对象 · 已跳过 13,418 个对象",
  );
  await expect(result).toContainText("89.6%");
  await expect(page.getByTestId("transfer-history")).toHaveCount(0);
  await page.screenshot({
    path: info.outputPath("result.png"),
    animations: "disabled",
  });
  await page.route("**/api/master/tasks/2", (r) =>
    r.fulfill({ json: { data: completed } }),
  );
  await page.reload();
  await expect(result).toBeVisible();
  await page.route("**/api/master/tasks/2", (r) =>
    r.fulfill({
      json: {
        data: {
          ...completed,
          transferHistory: [
            { at: 1000, objects: 0, bytesPerSecond: 0 },
            { at: 1028, objects: 115227 },
          ],
        },
      },
    }),
  );
  await page.reload();
  await expect(result).toBeVisible();
  await expect(page.getByTestId("transfer-history")).toHaveCount(0);
});

test("final counts are preferred to an isolated rate and a sparse long range keeps the real chart", async ({
  page,
}) => {
  await setup(page, completed, {
    transferHistory: [
      { at: 1000, objects: 16, bytesPerSecond: 0 },
      { at: 2000, objects: 115227 },
    ],
  });
  await page.route("**/api/master/tasks/2?historyMinutes=*", (r) =>
    r.fulfill({
      json: {
        data: {
          ...completed,
          transferHistory: [{ at: 2000, objects: 115227 }],
        },
      },
    }),
  );
  await page.goto("/tasks?taskId=2");
  const chart = page.getByTestId("transfer-history");
  await expect(chart.getByRole("combobox", { name: "时间范围" })).toHaveText(
    "结束前 10 分钟",
  );
  await expect(chart.getByRole("slider")).toHaveAccessibleName("已迁移对象");
  await select(page, "时间范围", "结束前 24 小时");
  await expect(chart.getByRole("slider")).toHaveAttribute("aria-valuemax", "1");
  await expect(chart.getByRole("slider")).toBeVisible();
});

test("minute history retained after an older task completes opens on a usable range", async ({
  page,
}, info) => {
  const history = Array.from({ length: 61 }, (_, i) => ({
    at: Date.UTC(2026, 9, 14, 0, i),
    objects: i * 1500,
    bytesPerSecond: (150 + 5 * i + 36 * Math.sin(i)) * 1024 ** 2,
  }));
  history.push({
    at: history.at(-1)!.at + 1000,
    objects: 115227,
    bytesPerSecond: 0,
  });
  await setup(page, completed, {
    transferHistoryMinutes: 1440,
    transferHistory: history,
  });
  await page.goto("/tasks?taskId=2");
  const chart = page.getByTestId("transfer-history");
  await expect(chart.getByRole("combobox", { name: "时间范围" })).toHaveText(
    "结束前 24 小时",
  );
  await expect(chart.getByRole("slider")).toHaveAccessibleName("传输速度");
  await expect(chart.getByText("1 分钟均值")).toBeVisible();
  await select(page, "时间范围", "结束前 30 分钟");
  await expect(chart.getByRole("slider")).toHaveAttribute(
    "aria-valuemax",
    "30",
  );
  await chart.scrollIntoViewIfNeeded();
  await page.screenshot({
    path: info.outputPath("final.png"),
    animations: "disabled",
  });
});

test("build time always stays beneath the version after expanding the widest sidebar", async ({
  page,
}, info) => {
  await mockApi(page);
  await page.goto("/tasks");
  const nav = page.getByRole("navigation", { name: "主导航" });
  const handle = nav.getByRole("separator", { name: "调整侧栏宽度" });
  await expect(handle).toBeVisible();
  const bounds = (await handle.boundingBox())!;
  await page.mouse.move(bounds.x + bounds.width / 2, 240);
  await page.mouse.down();
  await page.mouse.move(bounds.x + 600, 240);
  await page.mouse.up();
  const max = await handle.getAttribute("aria-valuemax");
  await expect(handle).toHaveAttribute("aria-valuenow", String(max));
  await nav.getByRole("button", { name: "折叠侧栏", exact: true }).click();
  await nav.getByRole("button", { name: "展开侧栏", exact: true }).click();
  await expect(nav).toHaveCSS("width", max + "px");
  const code = nav.locator("footer code"),
    time = nav.locator("footer time");
  await expect(time).toBeVisible();
  const version = (await code.boundingBox())!,
    age = (await time.boundingBox())!;
  expect(age.y).toBeGreaterThanOrEqual(version.y + version.height - 0.5);
  expect(age.x).toBeCloseTo(version.x);
  await nav
    .locator("footer")
    .screenshot({ path: info.outputPath("footer.png") });
});

test("original exception records link back to the recovered task without offering another retry", async ({
  page,
}) => {
  await setup(page, { ...root, recoverySummary: recovered });
  await page.goto("/tasks?taskId=2");
  const summary = page.getByTestId("recovery-outcome");
  await summary.locator("summary").click();
  await summary.getByRole("link", { name: "查看失败对象" }).click();
  await expect(page).toHaveURL(/exceptions\?taskId=2&type=local/);
  const actions = page.getByRole("region", { name: "任务操作", exact: true });
  await expect(actions.getByText("已补传", { exact: true })).toBeVisible();
  await expect(actions.getByRole("link", { name: "任务 #2" })).toHaveAttribute(
    "href",
    "/tasks?taskId=2",
  );
  await expect(
    actions.getByRole("button", { name: /继续传输|重试|处理中/ }),
  ).toHaveCount(0);
});
