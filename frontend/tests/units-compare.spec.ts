import { expect, test, type Page } from "@playwright/test";
import { binary, decimal, byteOrder } from "../src/lib/byteUnits";
import { transferScale } from "../src/lib/transferChart";
import { mockApi, tasks } from "./fixtures";
import { routeComparisons } from "./object-comparison-fixtures";

const bytes = 24 * 1000 ** 4;
const done = {
  ...tasks[0],
  status: "COMPLETED",
  scanComplete: true,
  listObjectSize: bytes,
  putObjectSize: bytes,
  transferredBytes: bytes,
  putObjectCount: tasks[0].listObjectCount,
  skippedObjectCount: 0,
  progressBasis: "BYTES",
  progressPercent: 100,
  prefix: "原图/",
  keyMapping: {
    mode: "REPLACE_PREFIX",
    sourcePrefix: "原图/",
    targetPrefix: "备份/",
  },
};

async function arrange(page: Page, rows: object[] = [done], locale = "zh-CN") {
  const requests = await mockApi(page);
  await page.addInitScript((lang) => {
    localStorage.setItem("oss-transfer-language", lang);
    localStorage.setItem("oss-transfer-refresh-seconds", "0");
  }, locale);
  await page.route("**/api/master/status", (r) =>
    r.fulfill({
      json: {
        tasks: rows,
        totalTasks: rows.length,
        totalPutObjectSize: bytes,
        totalTransferredBytes: bytes,
        totalPutObjectCount: done.putObjectCount,
      },
    }),
  );
  await page.route("**/api/master/tasks/1048", (r) =>
    r.fulfill({
      json: {
        success: true,
        data: {
          ...rows[0],
          transferHistory: [1, 2, 3].map((i) => ({
            at: 1800000000000 + i * 1000,
            objects: i,
            bytesPerSecond: 300 * 1024 ** 2,
          })),
        },
      },
    }),
  );
  return requests;
}

test("decimal and binary boundaries and rate ticks follow the same setting", () => {
  for (const units of [decimal, binary]) {
    for (let i = 1; i <= 5; i++) {
      const value = units.base ** i;
      expect(byteOrder(value - 1, units)).toBe(i - 1);
      expect(byteOrder(value, units)).toBe(i);
      expect(transferScale(value, "speed", units).unit).toBe(value);
      expect(transferScale(value, "objects", units).unit).toBe(1);
    }
  }
});

test("default TB and saved TiB update a paused list and a chart in another tab", async ({
  page,
  context,
}, info) => {
  const requests = await arrange(page);
  await page.goto("/tasks");
  const row = page.getByRole("row").filter({ hasText: "#1048" });
  await expect(row).toContainText("24 TB");
  const detail = await context.newPage();
  await arrange(detail);
  await detail.goto("/tasks?taskId=1048");
  const graph = detail.getByTestId("transfer-history");
  await graph.getByRole("slider").press("End");
  await expect(graph.getByTestId("transfer-reading")).toContainText(
    "314.6 MB/s",
  );
  await page.getByRole("button", { name: "账号设置" }).click();
  const bytesOption = page.getByRole("menuitemradio", {
    name: "B",
    exact: true,
  });
  const binaryOption = page.getByRole("menuitemradio", {
    name: "iB",
    exact: true,
  });
  await expect(bytesOption).toHaveAttribute("aria-checked", "true");
  await expect(page.getByText("单位后缀", { exact: true })).toBeVisible();
  await bytesOption.hover();
  await expect(page.getByRole("tooltip", { name: /^KB ·/ })).toHaveText(
    /KB · MB · GB\s+×1000/,
  );
  await page.mouse.move(0, 0);
  await bytesOption.press("ArrowDown");
  await expect(binaryOption).toBeFocused();
  await expect(page.getByRole("tooltip", { name: /^KiB ·/ })).toHaveText(
    /KiB · MiB · GiB\s+×1024/,
  );
  await expect(page.getByRole("tooltip", { name: /^KB ·/ })).toHaveCount(0);
  await expect(page.getByRole("tooltip", { name: /^KiB ·/ })).toBeInViewport({
    ratio: 1,
  });
  await binaryOption.press("Enter");
  await expect(binaryOption).toHaveAttribute("aria-checked", "true");
  if (process.env.CAPTURE_UNITS)
    await page.screenshot({
      path: info.outputPath("desktop.png"),
      animations: "disabled",
    });
  await page.keyboard.press("Escape");
  await expect(row).toContainText("21.8 TiB");
  await expect(graph.getByTestId("transfer-reading")).toContainText(
    "300 MiB/s",
  );
  await expect(graph).not.toContainText(" MB/s");
  if (process.env.CAPTURE_UNITS)
    await page.screenshot({ path: info.outputPath("units.png") });
  await page.reload();
  await expect(row).toContainText("21.8 TiB");
  await page.getByRole("button", { name: "账号设置" }).click();
  await expect(binaryOption).toHaveAttribute("aria-checked", "true");
  await bytesOption.click();
  await page.keyboard.press("Escape");
  await expect(row).toContainText("24 TB");
  await expect(graph.getByTestId("transfer-reading")).toContainText(
    "314.6 MB/s",
  );
  expect(requests.filter((r) => r.method !== "GET")).toEqual([]);
  await detail.close();
});

test("an unknown preference or blocked storage does not disable the picker", async ({
  page,
}) => {
  await arrange(page);
  await page.addInitScript(() => {
    localStorage.setItem("oss-transfer-byte-units", "unknown");
    const setter = Storage.prototype.setItem;
    Storage.prototype.setItem = function (k, v) {
      if (k === "oss-transfer-byte-units")
        throw new DOMException("blocked", "SecurityError");
      setter.call(this, k, v);
    };
  });
  await page.goto("/tasks");
  await expect(page.getByText(/24 TB/).first()).toBeVisible();
  await page.getByRole("button", { name: "账号设置" }).click();
  await page.getByRole("menuitemradio", { name: "iB", exact: true }).click();
  await page.keyboard.press("Escape");
  await expect(page.getByText(/21.8 TiB/).first()).toBeVisible();
});

test("comparison starts from task details and resolves the saved scope without starting a request", async ({
  page,
}) => {
  await arrange(page, [
    done,
    { ...done, taskIndex: 1047, status: "RUNNING" },
    { ...done, taskIndex: 1046, inventoryManifestId: "keys" },
    { ...done, taskIndex: 1045, legacyHistorical: true },
  ]);
  const calls = await routeComparisons(page, {
    list: () => ({ items: [], complete: true, unavailableNodes: [] }),
  });
  await page.goto("/tasks");
  await expect(
    page.getByRole("button", { name: "查看任务 1048" }),
  ).toBeVisible();
  await expect(page.locator("a[href*='comparisonTask']")).toHaveCount(0);
  await page.route("**/api/master/tasks/1048/comparison-scope", (r) =>
    r.fulfill({
      json: {
        success: true,
        data: {
          sourceBucket: "production/media-archive",
          destBucket: "backup/media-backup",
          sourcePrefix: "原图/",
          destPrefix: "备份/",
          scope: "prefix",
          selection: { taskId: 1048 },
        },
      },
    }),
  );
  await page.getByRole("button", { name: "查看任务 1048" }).click();
  const link = page.getByRole("link", { name: "比对源和目标" });
  await expect(link).toHaveAttribute("href", "/tools?comparisonTask=1048");
  await link.click();
  await expect(page.getByLabel("源前缀")).toHaveValue("原图/");
  await expect(page.getByLabel("目标前缀")).toHaveValue("备份/");
  await page.getByRole("combobox", { name: "比对方式" }).click();
  await page.getByRole("option", { name: "仅比较大小" }).click();
  await expect(page.getByText(/大小相同的文件/)).toBeVisible();
  await page.getByRole("combobox", { name: "比对方式" }).click();
  await page.getByRole("option", { name: /SHA-256/ }).click();
  await expect(page.getByText(/可能产生流量费用/)).toBeVisible();
  expect(calls.filter((c) => c.kind === "start")).toEqual([]);
});

for (const [locale, account, compare, suffix, detail] of [
  ["zh-CN", "账号设置", "比对源和目标", "单位后缀", "查看详情"],
  [
    "en-US",
    "Account settings",
    "Compare source and target",
    "Unit suffix",
    "View details",
  ],
  [
    "ja-JP",
    "アカウント設定",
    "転送元と転送先を比較",
    "単位の表記",
    "詳細を表示",
  ],
]) {
  test(
    "the unit picker and detail-only comparison fit phone screens in " + locale,
    async ({ page }, info) => {
      await page.setViewportSize({ width: 320, height: 722 });
      await arrange(
        page,
        [
          {
            ...done,
            filters: [{ action: "INCLUDE", type: "REGEX", pattern: "^图片/" }],
          },
        ],
        locale,
      );
      await page.goto("/tasks");
      const open = page.getByRole("button", { name: detail, exact: true });
      await expect(open).toBeVisible();
      await expect(page.locator("a[href*='comparisonTask']")).toHaveCount(0);
      const link = page.getByRole("link", { name: compare });
      const fits = () =>
        page.evaluate(() => document.documentElement.scrollWidth <= innerWidth);
      expect(await fits()).toBe(true);
      await page.getByRole("button", { name: account }).click();
      await expect(page.getByText(suffix, { exact: true })).toBeVisible();
      await expect(
        page.getByRole("menuitemradio", { name: "iB", exact: true }),
      ).toBeInViewport({ ratio: 1 });
      expect(
        await page
          .getByRole("menu")
          .evaluate((el) => el.scrollWidth <= el.clientWidth),
      ).toBe(true);
      if (process.env.CAPTURE_UNITS)
        await page.screenshot({
          path: info.outputPath("phone.png"),
          animations: "disabled",
        });
      await page.keyboard.press("Escape");
      await open.click();
      await expect(link).toHaveAttribute("href", "/tools?comparisonTask=1048");
      await link.scrollIntoViewIfNeeded();
      await expect(link).toBeInViewport({ ratio: 1 });
      if (process.env.CAPTURE_UNITS)
        await page.screenshot({
          path: info.outputPath("row.png"),
          animations: "disabled",
        });
      for (const width of [1100, 1240, 1280, 1440]) {
        await page.setViewportSize({ width, height: 940 });
        await expect(link).toBeInViewport({ ratio: 1 });
        expect(await fits()).toBe(true);
        if (process.env.CAPTURE_UNITS && width === 1240)
          await page.screenshot({
            path: info.outputPath("laptop.png"),
            animations: "disabled",
          });
      }
    },
  );
}
