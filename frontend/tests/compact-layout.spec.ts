import { test, expect } from "@playwright/test";
import { mockApi } from "./fixtures";

for (const [locale, refresh, restore, remove] of [
  ["zh-CN", "刷新", "还原", "永久删除"],
  ["en-US", "Refresh", "Restore", "Delete permanently"],
  ["ja-JP", "更新", "復元", "完全に削除"],
]) {
  test(`${locale} recycle actions stay distinct at phone width`, async ({
    page,
  }) => {
    await mockApi(page);
    await page.addInitScript(
      (language) => localStorage.setItem("oss-transfer-language", language),
      locale,
    );
    await page.route("**/api/master/deleted-tasks", (route) =>
      route.fulfill({
        json: {
          success: true,
          complete: true,
          queriedWorkers: ["10.0.1.12"],
          deletedTasks: {
            "10.0.1.12": [
              {
                taskIndex: 77,
                sourceBucket: "source",
                destBucket: "dest",
                status: "STOPPED",
              },
            ],
          },
        },
      }),
    );
    await page.setViewportSize({ width: 320, height: 850 });
    await page.goto("/tools?tab=recycle");
    const button = (name: string) =>
      page.getByRole("main").getByRole("button", { name, exact: true });
    await expect(button(restore)).toBeDisabled();
    await expect(button(remove)).toBeDisabled();
    await expect(button(refresh)).toBeEnabled();
    await page.evaluate(async () => {
      await document.fonts.ready;
    });
    for (const width of [320, 375]) {
      await page.setViewportSize({ width, height: 850 });
      const boxes = [];
      for (const name of [refresh, restore, remove]) {
        const action = button(name);
        await expect(action).toBeInViewport({ ratio: 0.99 });
        expect(
          await action.evaluate((el) => el.scrollWidth - el.clientWidth),
        ).toBeLessThanOrEqual(2);
        const r = (await action.boundingBox())!;
        for (const prev of boxes)
          expect(
            r.y >= prev.y + prev.height || r.x >= prev.x + prev.width,
          ).toBe(true);
        boxes.push(r);
      }
    }
  });
}

for (const [locale, path, buttons] of [
  ["en-US", "/tools?tab=updates", ["Check for updates"]],
  ["en-US", "/tools", ["Refresh"]],
  ["ja-JP", "/exceptions", ["絞り込む", "リセット"]],
] as const) {
  test(`${locale} actions fit ${path} at 320px`, async ({ page }) => {
    await mockApi(page);
    await page.addInitScript(
      (language) => localStorage.setItem("oss-transfer-language", language),
      locale,
    );
    await page.setViewportSize({ width: 320, height: 800 });
    await page.goto(path);
    const main = page.getByRole("main");
    for (const name of buttons) {
      const action = main.getByRole("button", { name, exact: true });
      await expect(action).toBeVisible();
      await page.evaluate(async () => {
        await document.fonts.ready;
      });
      await expect
        .poll(() => action.evaluate((el) => el.scrollWidth - el.clientWidth))
        .toBeLessThanOrEqual(2);
    }
    const tabs = main.getByRole("tab");
    await expect(tabs).toHaveCount(3);
    for (const tab of await tabs.all()) {
      await expect(tab).toBeInViewport({ ratio: 0.99 });
      expect(
        await tab.evaluate((el) => el.scrollWidth <= el.clientWidth + 1),
      ).toBe(true);
    }
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth,
      ),
    ).toBe(true);
  });
}

for (const [locale, labels, warning] of [
  ["en-US", ["Live status", "History", "Updates"], "Some nodes unreachable"],
  ["ja-JP", ["現在の状態", "制限履歴", "更新"], "一部のノードが応答なし"],
] as const) {
  test(`${locale} narrow navigation keeps the title, all node tabs and the warning readable`, async ({
    page,
  }) => {
    await mockApi(page);
    await page.addInitScript(
      (value) => localStorage.setItem("oss-transfer-language", value),
      locale,
    );
    await page.setViewportSize({ width: 320, height: 860 });
    await page.goto("/nodes");
    const brand = page
      .getByRole("banner")
      .getByText("OSS Transfer", { exact: true });
    await expect(brand).toBeVisible();
    await page.evaluate(async () => {
      await document.fonts.ready;
    });
    expect(
      await brand.evaluate(
        (el) => el.parentElement!.scrollWidth <= el.parentElement!.clientWidth,
      ),
    ).toBe(true);
    const tabs = page.getByRole("main").getByRole("tab");
    await expect(tabs).toHaveText([...labels]);
    for (const tab of await tabs.all()) {
      await expect(tab).toBeInViewport({ ratio: 1 });
      expect(
        await tab.evaluate((el) => el.scrollWidth <= el.clientWidth + 1),
      ).toBe(true);
    }
    const alert = page.getByText(warning, { exact: true });
    await expect(alert).toBeVisible();
    expect(
      await alert.evaluate(
        (el) =>
          el.scrollHeight <= parseFloat(getComputedStyle(el).lineHeight) + 6,
      ),
    ).toBe(true);
    await page.setViewportSize({ width: 1280, height: 900 });
    await expect(brand).toBeHidden();
    await expect(tabs.nth(1)).toHaveText(
      locale === "en-US" ? "Limit history" : "制限の変更履歴",
    );
  });
}

for (const [locale, label] of [
  ["en-US", "Comparison method"],
  ["ja-JP", "比較方式"],
] as const) {
  test(`${locale} narrow comparison shows the complete metadata choice`, async ({
    page,
  }) => {
    await mockApi(page);
    await page.addInitScript(
      (value) => localStorage.setItem("oss-transfer-language", value),
      locale,
    );
    await page.setViewportSize({ width: 320, height: 860 });
    await page.goto("/tools");
    const method = page.getByRole("combobox", { name: label });
    await expect(method).toBeVisible();
    await page.evaluate(() => document.fonts.ready);
    expect(
      await method.evaluate(
        (el) =>
          el.scrollWidth <= el.clientWidth + 1 &&
          el.scrollHeight <= el.clientHeight + 1,
      ),
    ).toBe(true);
  });
}

test("Japanese sidebar and page size labels fit at the minimum sidebar width", async ({
  page,
}) => {
  await mockApi(page);
  await page.addInitScript(() => {
    localStorage.setItem("oss-transfer-language", "ja-JP");
    localStorage.setItem(
      "oss-transfer-sidebar",
      JSON.stringify({ width: 216, collapsed: false }),
    );
    localStorage.setItem("oss-transfer-task-page-size", "100");
  });
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto("/tasks");
  const name = "サイドバーを折りたたむ";
  const collapse = page.getByRole("button", { name, exact: true });
  const pages = page.locator("nav").filter({ has: page.getByRole("combobox") });
  await expect(collapse).toBeVisible();
  await expect(pages.getByRole("combobox")).toBeVisible();
  await page.evaluate(() => document.fonts.ready.then(() => true));
  expect
    .soft(await collapse.evaluate((el) => el.scrollWidth - el.clientWidth))
    .toBeLessThanOrEqual(0);
  await collapse.hover();
  await expect(page.getByRole("tooltip")).toHaveText(name);
  for (const width of [1440, 320]) {
    await page.setViewportSize({ width, height: 900 });
    await expect(pages.getByRole("combobox")).toBeVisible();
    // The floating label is scaled. Its rounded scrollWidth can be equal
    // to clientWidth even when the last character is replaced by an ellipsis.
    const clipped = await pages.locator("label").evaluate((label) => {
      const text = document.createRange();
      text.selectNodeContents(label);
      return (
        text.getBoundingClientRect().width - label.getBoundingClientRect().width
      );
    });
    expect.soft(clipped).toBeLessThanOrEqual(0.1);
  }
});

test("single-page tasks keep page size but have no unused page jump", async ({
  page,
}) => {
  await mockApi(page);
  await page.goto("/tasks");
  const nav = page.getByRole("navigation", { name: "任务分页" });
  await expect(nav).toContainText("1–4 / 4");
  await expect(nav.getByRole("combobox")).toBeVisible();
  await expect(nav.getByRole("spinbutton")).toHaveCount(0);
  await expect(nav.getByRole("button")).toHaveCount(0);
});

for (const [locale, filter, add] of [
  ["zh-CN", "对象筛选", "添加条件"],
  ["ja-JP", "フィルター", "条件を追加"],
  ["en-US", "Object filters", "Add filter"],
]) {
  test(`${locale} source choices and filter controls fit the same row at phone width`, async ({
    page,
  }) => {
    await mockApi(page);
    await page.addInitScript(
      (language) => localStorage.setItem("oss-transfer-language", language),
      locale,
    );
    await page.setViewportSize({ width: 360, height: 820 });
    await page.goto("/create");
    const group = page.getByRole("group", { name: /^(迁移源|Source|転送元)$/ });
    const choices = group.locator("button[aria-pressed]");
    await expect(choices).toHaveCount(3);
    const geometry = await choices.evaluateAll((els) =>
      els.map((el) => ({
        top: el.getBoundingClientRect().top,
        fits: el.scrollWidth <= el.clientWidth + 1,
      })),
    );
    expect(
      geometry.every((x) => x.fits && x.top === geometry[0].top),
    ).toBeTruthy();
    const header = page.getByTestId("object-criteria");
    const label = await header.getByText(filter, { exact: true }).boundingBox();
    const button = await header
      .getByRole("button", { name: add, exact: true })
      .boundingBox();
    expect(
      label &&
        button &&
        Math.abs(label.y + label.height / 2 - button.y - button.height / 2),
    ).toBeLessThan(2);
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth,
      ),
    ).toBeTruthy();
  });
}

test("node actions share one line without a duplicate refresh badge", async ({
  page,
}) => {
  await mockApi(page);
  await page.setViewportSize({ width: 360, height: 820 });
  await page.goto("/nodes");
  const add = await page
    .getByRole("button", { name: "添加节点", exact: true })
    .boundingBox();
  const limit = await page
    .getByRole("button", { name: "调整限速", exact: true })
    .boundingBox();
  expect(add?.y).toBe(limit?.y);
  await expect(page.getByRole("combobox", { name: /^自动刷新/ })).toBeVisible();
  await expect(page.getByText("每 1 秒刷新", { exact: true })).toHaveCount(0);
  await expect(page.getByText("部分节点不可达", { exact: true })).toBeVisible();
  await expect(
    page.getByRole("button", { name: "编辑节点" }).first(),
  ).toBeVisible();
});
