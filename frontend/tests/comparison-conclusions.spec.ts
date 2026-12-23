import { expect, test } from "@playwright/test";
import { mockApi } from "./fixtures";
import {
  historyItem,
  pageOf,
  progress,
  routeComparisons,
  rows,
} from "./object-comparison-fixtures";

const nothing = {
  ...progress,
  compared: 0,
  matched: 0,
  different: 0,
  etagMismatch: 0,
  missing: 0,
  extra: 0,
  rows: 0,
};

test("a task result link focuses the existing result above the form without submitting", async ({
  page,
}) => {
  await page.setViewportSize({ width: 360, height: 700 });
  await mockApi(page);
  const calls = await routeComparisons(page, {
    list: () => ({ items: [historyItem()], complete: true }),
    page: (_, query) => pageOf(progress, rows, query),
  });
  await page.goto("/tools?comparison=comparison-1#result");
  const panel = page.getByRole("region", { name: "比对结果" });
  await expect(
    panel.getByRole("heading", { name: "比对完成" }),
  ).toBeInViewport();
  await expect(panel).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(
    page.getByRole("list", { name: "比对历史" }).getByText("有差异"),
  ).toHaveCount(1);
  expect(
    calls.some((call) => call.kind === "page" && call.id === progress.id),
  ).toBe(true);
  expect(calls.every((call) => call.request.method() === "GET")).toBe(true);
});

for (const width of [1440, 360]) {
  test(
    "history separates completed, different and unverified comparisons at " +
      width,
    async ({ page }) => {
      await page.setViewportSize({ width, height: 850 });
      await mockApi(page);
      const matched = { ...nothing, compared: 5, matched: 5 };
      const results = [
        matched,
        progress,
        { ...matched, selection: { taskId: 5, sharedUnchecked: true } },
        {
          ...matched,
          selection: { taskId: 6, partition: { targetTaskId: 7, expected: 6 } },
        },
        { ...matched, matched: 4, errors: 1 },
        { ...matched, matched: 4, changed: 1 },
        { ...matched, matched: undefined },
        { ...matched, resultLimit: 10000 },
        nothing,
      ];
      await routeComparisons(page, {
        list: () => ({
          items: results.map((r, i) => historyItem({ ...r, id: "run-" + i })),
          complete: true,
        }),
      });
      await page.goto("/tools");
      const history = page.getByRole(width > 1000 ? "table" : "list", {
        name: "比对历史",
      });
      await expect(history.getByText("未核对", { exact: true })).toHaveCount(6);
      await expect(history.getByText("有差异", { exact: true })).toHaveCount(1);
      await expect(history.getByText("比对完成", { exact: true })).toHaveCount(
        1,
      );
      await expect(
        history.getByText("未找到对象", { exact: true }),
      ).toHaveCount(1);
    },
  );
}

// A completed comparison that checked no object found nothing to compare;
// that is not a finding that the objects match.
test("a comparison that checked nothing warns instead of finding no differences", async ({
  page,
}) => {
  await mockApi(page);
  await routeComparisons(page, {
    list: () => ({ items: [historyItem(nothing)], complete: true }),
    page: (_, query) => pageOf(nothing, [], query),
  });
  await page.goto("/tools?comparison=comparison-1");
  await expect(page.getByTestId("comparison-empty")).toHaveText(
    "没有找到任何对象。请检查两端的存储桶和前缀：Key 区分大小写，通常不以 / 开头。",
  );
  await expect(page.getByRole("group", { name: "按结果筛选" })).toHaveCount(0);
  await expect(page.getByText("一致 0", { exact: true })).toHaveCount(0);
  await expect(page.getByText("未发现差异。", { exact: true })).toHaveCount(0);
  const history = page.getByRole("table", { name: "比对历史" });
  await expect(history.getByText("未找到对象", { exact: true })).toBeVisible();
  await expect(history.getByText("比对完成", { exact: true })).toHaveCount(0);
});

// A comparison that did not finish has not established anything about the
// objects it did not reach.
test("an interrupted comparison without differences says it did not finish", async ({
  page,
}) => {
  await mockApi(page);
  let current: Record<string, unknown> = {
    ...nothing,
    status: "INTERRUPTED",
    compared: 120,
    matched: 120,
    resumable: true,
  };
  await routeComparisons(page, {
    list: () => ({ items: [historyItem(current)], complete: true }),
    page: (_, query) => pageOf(current, [], query),
  });
  await page.goto("/tools?comparison=comparison-1");
  await expect(
    page.getByText("比对未完成：已检查的 120 个对象中暂未发现差异。", {
      exact: true,
    }),
  ).toBeVisible();
  await expect(page.getByText("未发现差异。", { exact: true })).toHaveCount(0);
  current = { ...current, compared: 0, matched: 0 };
  await page.getByRole("button", { name: "刷新" }).click();
  await expect(
    page.getByText("比对未完成，尚未检查任何对象。", { exact: true }),
  ).toBeVisible();
});

test("the comparison form points out prefixes that rarely match a key", async ({
  page,
}) => {
  await mockApi(page);
  await routeComparisons(page, { list: () => ({ items: [], complete: true }) });
  await page.goto("/tools");
  const source = page.getByRole("textbox", { name: "源前缀", exact: true });
  await source.fill("/2026/");
  await expect(
    page.getByText("以 / 开头。对象 Key 通常不以 / 开头。", { exact: true }),
  ).toBeVisible();
  const target = page.getByRole("textbox", { name: "目标前缀", exact: true });
  await target.fill("backup/ ");
  await expect(
    page.getByText("首尾有空白字符。Key 按原样匹配，空白也会参与匹配。", {
      exact: true,
    }),
  ).toBeVisible();
  await source.fill("2026/");
  await target.fill("backup/");
  await expect(page.getByText(/以 \/ 开头|首尾有空白字符/)).toHaveCount(0);
});
