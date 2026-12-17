import { expect, test, type Page } from "@playwright/test";
import { mockApi } from "./fixtures";
import {
  historyItem,
  progress,
  pageOf,
  routeComparisons,
} from "./object-comparison-fixtures";

test("refreshing history during a resize keeps the comparison form mounted", async ({
  page,
}) => {
  await mockApi(page);
  let refreshed = false;
  await routeComparisons(page, {
    list: () => ({
      items: [historyItem({ nodeName: refreshed ? "agent-b" : "agent-a" })],
      complete: true,
    }),
  });
  await page.setViewportSize({ width: 1440, height: 960 });
  await page.goto("/tools");
  const history = page.getByRole("table", { name: "比对历史" });
  await expect(history).toContainText("agent-a");
  const refresh = page.getByRole("button", { name: "刷新", exact: true });
  await expect(refresh).toBeEnabled();
  const prefix = page.getByLabel("源前缀");
  await prefix.fill("images/");
  // A refresh can re-render the table before ResizeObserver reports the
  // smaller container. Trigger the two changes in the same browser turn.
  refreshed = true;
  await refresh.evaluate((button: HTMLButtonElement) => {
    const panel = button.closest<HTMLElement>(".MuiPaper-root")!;
    panel.style.width = "380px";
    button.click();
  });
  await expect(page.getByRole("list", { name: "比对历史" })).toContainText(
    "agent-b",
  );
  await expect(prefix).toHaveValue("images/");
  await expect(page.getByRole("button", { name: "开始比对" })).toBeVisible();
});

const nodes = [
  {
    id: "p",
    address: "oss-transfer-master",
    label: "oss-transfer-master",
    master: true,
    agent: true,
    online: true,
  },
  {
    id: "s",
    address: "oss-transfer-slave",
    label: "oss-transfer-slave",
    agent: true,
    master: false,
    online: true,
  },
  {
    id: "off",
    address: "offline.example",
    label: "offline.example",
    agent: true,
    master: false,
    online: false,
  },
];
async function setup(page: Page) {
  await mockApi(page);
  await page.route("**/api/master/nodes", (route) =>
    route.fulfill({ json: { success: true, data: { nodes } } }),
  );
  const starts: unknown[] = [];
  const result = {
    ...progress,
    scope: "prefix",
    mode: "size-only",
    oneWay: true,
    checkers: 4,
    compared: 1,
    matched: 1,
    rows: 0,
    different: 0,
    extra: 0,
    missing: 0,
    etagMismatch: 0,
    source: { kind: "S3", ref: "jd", bucket: "photos" },
    destination: { kind: "LOCAL", root: "/data" },
    selection: {
      taskId: 0,
      filters: [{ action: "INCLUDE", type: "REGEX", pattern: "[.]jpg$" }],
    },
  };
  await routeComparisons(page, {
    list: () => ({ items: [], complete: true }),
    start: (body) => {
      starts.push(body);
      return { status: 202, json: result };
    },
    page: (_, query) => pageOf(result, [], query),
  });
  return starts;
}
function side(page: Page, name: string, kind: string) {
  return page
    .getByRole("group", { name, exact: true })
    .getByRole("button", { name: kind, exact: true });
}
for (const locale of ["en-US", "ja-JP", "zh-CN"]) {
  test(
    "endpoint choices fit compact columns in " + locale,
    async ({ page }) => {
      await setup(page);
      await page.addInitScript(
        (language) => localStorage.setItem("oss-transfer-language", language),
        locale,
      );
      await page.goto("/tools");
      const buttons = page.locator("form [role=group] button");
      await expect(buttons).toHaveCount(5);
      await page.evaluate(async () => {
        await document.fonts.ready;
      });
      for (const width of [900, 375, 320]) {
        await page.setViewportSize({ width, height: 880 });
        const overflow = await buttons.evaluateAll((elements) =>
          elements
            .filter((b) => b.scrollWidth > b.clientWidth + 1)
            .map((b) => b.textContent),
        );
        expect(overflow).toEqual([]);
      }
    },
  );
}
async function choose(page: Page, field: string, option: string) {
  await page.getByRole("combobox", { name: field }).click();
  await page.getByRole("option", { name: option, exact: true }).click();
}
test("size-only and one-way use the selected local node, rules and checkers", async ({
  page,
}) => {
  const starts = await setup(page);
  await page.goto("/tools");
  await page.getByLabel("源存储桶").fill("jd/photos");
  await page.getByLabel("源前缀").fill("2026/");
  await side(page, "目标端", "本地目录").click();
  await expect(page.getByRole("combobox", { name: "比对方式" })).toHaveText(
    "仅比较大小",
  );
  await expect(
    page.getByText("大小相同的文件，内容也可能不同。"),
  ).toBeVisible();
  await page.getByLabel("目标目录").fill("/data");
  await page.getByLabel("目标前缀").fill("backup/");
  const submit = page.getByRole("button", { name: "开始比对", exact: true });
  await expect(submit).toBeDisabled();
  await page.getByRole("combobox", { name: "执行节点" }).click();
  await expect(
    page.getByRole("option", { name: /offline.example/ }),
  ).toHaveAttribute("aria-disabled", "true");
  await page.getByRole("option", { name: /oss-transfer-slave/ }).click();
  await page.getByRole("checkbox", { name: "忽略目标端多出的对象" }).check();
  await page.getByRole("button", { name: "更多选项" }).click();
  await page.getByLabel("比对并发数").fill("4");
  await page.getByRole("button", { name: "添加条件" }).click();
  await choose(page, "条件 1 · 匹配方式", "正则表达式");
  await page.getByLabel("条件 1 · 匹配内容").fill("[.]jpg$");
  await page.getByRole("button", { name: "添加条件" }).click();
  await page.getByLabel("条件 2 · 匹配内容").fill("tmp/**");
  await page.getByRole("button", { name: "更多选项" }).click();
  await expect(page.getByText(/并发 4 · 2 条筛选条件/)).toBeVisible();
  await submit.click();
  const result = page.getByRole("region", { name: "比对结果" });
  await expect(
    result.getByText(/jd\/photos\/2026\/.*\/data\/backup\//),
  ).toBeVisible();
  await expect(result.getByText("忽略目标端多出的对象")).toBeVisible();
  await expect(result.getByText("大小一致，未校验内容。")).toBeVisible();
  await expect(result.getByRole("group", { name: "按结果筛选" })).toHaveCount(
    0,
  );
  await expect(result.getByText("未发现差异。", { exact: true })).toHaveCount(
    0,
  );
  await expect(result.getByText(/任务 #0/)).toHaveCount(0);
  expect(starts).toEqual([
    {
      sourceBucket: "jd/photos",
      sourcePrefix: "2026/",
      destinationEndpoint: { type: "LOCAL", localPath: "/data" },
      destPrefix: "backup/",
      node: "s",
      scope: "prefix",
      mode: "size-only",
      oneWay: true,
      checkers: 4,
      filters: [
        { action: "INCLUDE", type: "REGEX", pattern: "[.]jpg$" },
        { action: "EXCLUDE", type: "GLOB", pattern: "tmp/**" },
      ],
    },
  ]);
});
test("URL comparison only sends public URLs in the body and ignores unrelated targets by default", async ({
  page,
}) => {
  const starts = await setup(page);
  await page.goto("/tools");
  await side(page, "源端", "URL 清单").click();
  await page.getByLabel("目标存储桶").fill("jd/archive");
  const urls = page.getByLabel("URL 和对应 Key");
  await urls.fill("http://127.0.0.1/private\timages/a");
  await page.getByRole("button", { name: "开始比对" }).click();
  await expect(
    page.getByRole("alert").filter({ hasText: /HTTP|URL|公开/ }),
  ).toBeVisible();
  expect(starts).toHaveLength(0);
  await urls.fill("https://example.org/p1\timages/中文 + a.bin");
  await expect(
    page.getByRole("checkbox", { name: "忽略目标端多出的对象" }),
  ).toBeChecked();
  await choose(page, "比对方式", "内容 SHA-256（流式）");
  await page.getByRole("button", { name: "开始比对" }).click();
  await expect(page).toHaveURL(/comparison=comparison-1/);
  expect(page.url()).not.toContain("example.org");
  expect(starts).toEqual([
    {
      sourceEndpoint: {
        type: "URL",
        urls: [{ url: "https://example.org/p1", key: "images/中文 + a.bin" }],
      },
      sourcePrefix: "",
      destPrefix: "",
      destBucket: "jd/archive",
      scope: "prefix",
      mode: "content",
      oneWay: true,
    },
  ]);
});
test("inherited local mappings stay bound to the selected node and the task filters", async ({
  page,
}) => {
  const starts = await setup(page);
  await page.route("**/api/master/tasks/88/comparison-scope", (route) =>
    route.fulfill({
      json: {
        data: {
          sourceBucket: "",
          source: { kind: "LOCAL", root: "/first" },
          destination: { kind: "S3", ref: "jd", bucket: "photos" },
          destBucket: "jd/photos",
          sourcePrefix: "",
          destPrefix: "mirror/",
          scope: "prefix",
          nodes: [
            { id: "p", address: nodes[0].address, root: "/first" },
            { id: "s", address: nodes[1].address, root: "/second" },
          ],
          selection: {
            taskId: 88,
            filters: [{ action: "EXCLUDE", type: "GLOB", pattern: "**/*.tmp" }],
          },
        },
      },
    }),
  );
  await page.goto("/tools?comparisonTask=88&sourceBucket=other/bucket");
  await expect(page.getByLabel("源目录")).not.toBeEditable();
  await expect(page.getByRole("button", { name: "开始比对" })).toBeDisabled();
  await choose(page, "执行节点", "oss-transfer-slave");
  await expect(page.getByLabel("源目录")).toHaveValue("/second");
  await expect(page.getByLabel("目标前缀")).toHaveValue("mirror/");
  await expect(page.getByText("**/*.tmp", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "更多选项" }).click();
  await expect(page.getByRole("button", { name: "添加条件" })).toHaveCount(0);
  await page.getByRole("button", { name: "开始比对" }).click();
  await expect(page).toHaveURL(/comparison=comparison-1/);
  expect(starts).toEqual([{ taskId: 88, mode: "size-only", node: "s" }]);
});
test("local directories stay on the same Agent and use separate relative keys", async ({
  page,
}) => {
  const starts = await setup(page);
  await page.goto("/tools");
  await side(page, "目标端", "本地目录").click();
  await side(page, "源端", "本地目录").click();
  await choose(page, "执行节点", "oss-transfer-master");
  await choose(page, "比对范围", "单个对象");
  await page.getByLabel("源目录").fill("/a");
  await page.getByLabel("目标目录").fill("/b");
  await page.getByLabel("源相对路径").fill("中文/a");
  await page.getByLabel("目标相对路径").fill("archive/b");
  await choose(page, "比对方式", "内容 SHA-256（流式）");
  await expect(
    page.getByRole("checkbox", { name: "忽略目标端多出的对象" }),
  ).toHaveCount(0);
  await page.getByRole("button", { name: "开始比对" }).click();
  await expect(page).toHaveURL(/comparison=comparison-1/);
  expect(starts).toEqual([
    {
      node: "p",
      sourceEndpoint: { type: "LOCAL", localPath: "/a" },
      destinationEndpoint: { type: "LOCAL", localPath: "/b" },
      sourcePrefix: "中文/a",
      destPrefix: "archive/b",
      scope: "object",
      mode: "content",
    },
  ]);
});
