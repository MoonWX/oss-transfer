import { expect, test, type Page } from "@playwright/test";
import { mockApi, tasks } from "./fixtures";
import {
  routeComparisons,
  progress,
  pageOf,
} from "./object-comparison-fixtures";
import { copyDraft, type TaskTemplate } from "../src/lib/transferDraft";
import { criteriaPayload, parseURLs } from "../src/lib/transferCriteria";

test("download copies retain both prefix rules and legacy file names", () => {
  const local = {
    nodeBindings: [{ executionNodeIp: "10.0.1.12", localPath: "/mnt/archive" }],
  };
  const request: TaskTemplate["request"] = {
    direction: "OSS_TO_LOCAL",
    conflictPolicy: "SKIP",
    destinationEndpoint: local,
    sourceEndpoint: {
      s3Alias: "production",
      bucket: "media-archive",
      prefix: "photos/",
    },
    keyMapping: {
      mode: "REPLACE_PREFIX",
      sourcePrefix: "photos/",
      targetPrefix: "saved/",
    },
  };
  expect(copyDraft({ kind: "local", request })?.form).toMatchObject({
    sourceMode: "prefix",
    sourceSelection: "photos/",
    ossMappingMode: "REPLACE_PREFIX",
    ossTargetPrefix: "saved/",
  });
  delete request.keyMapping;
  request.sourceEndpoint = {
    s3Alias: "production",
    bucket: "media-archive",
    objectKey: "photos/a",
  };
  request.targetRelativePath = "archive/kept.jpg";
  expect(copyDraft({ kind: "local", request })?.form).toMatchObject({
    sourceMode: "object",
    sourceSelection: "photos/a",
    ossMappingMode: "EXACT_KEY",
    ossTargetKey: "archive/kept.jpg",
  });
});

const template: TaskTemplate = {
  kind: "buckets",
  request: {
    direction: "OSS_TO_OSS",
    sourceS3Alias: "production",
    sourceBucket: "media-archive",
    destS3Alias: "backup",
    destBucket: "media-backup",
    prefix: "2026/photos/",
    keyMapping: {
      mode: "REPLACE_PREFIX",
      sourcePrefix: "2026/photos/",
      targetPrefix: "mirror/",
    },
    eligibleWorkerNodes: ["10.0.1.12"],
    distributionMode: "balanced",
    taskBandwidthLimitMbps: 240,
    requestLimits: { scope: "CLUSTER", headQps: 55, putQps: 90 },
    filters: [
      { action: "INCLUDE", type: "GLOB", pattern: "**/*.jpg" },
      { action: "EXCLUDE", type: "REGEX", pattern: "(^|/)tmp/" },
    ],
    dateAfter: "2026-12-01T00:00:00.123456789+08:00",
    conflictPolicy: "OVERWRITE_SIZE",
    sync: { reconcileMinutes: 1440 },
  },
};

async function openTask(
  page: Page,
  seed: TaskTemplate,
  changes: Record<string, unknown> = {},
) {
  const requests = await mockApi(page);
  const record = {
    ...tasks[0],
    ...seed.request,
    scanComplete: true,
    childCount: 0,
    putObjectSize: 10737418240,
    listObjectSize: 10737418240,
    syncState: seed.request.sync
      ? { phase: "LISTENING", ready: true, pending: 0, received: 0 }
      : undefined,
    ...changes,
  };
  await page.route("**/api/master/status", (route) =>
    route.fulfill({ json: { success: true, totalTasks: 1, tasks: [record] } }),
  );
  await page.route("**/api/master/tasks/1048/template", (route) =>
    route.fulfill({ json: { success: true, data: seed } }),
  );
  await page.route("**/api/master/tasks/1048", (route) =>
    route.fulfill({ json: { success: true, data: record } }),
  );
  await page.route("**/api/master/tasks/1048/children**", (route) =>
    route.fulfill({
      json: { success: true, data: { items: [], totalCount: 0 } },
    }),
  );
  await page.goto("/tasks");
  await page
    .getByText("#1048", { exact: true })
    .filter({ visible: true })
    .click();
  return requests;
}

const choose = async (page: Page, field: string, option: string) => {
  await page.getByRole("combobox", { name: field }).click();
  await page.getByRole("option", { name: option, exact: true }).click();
};
const create = (page: Page) =>
  page.getByRole("button", { name: "创建迁移任务", exact: true });
const copy = (page: Page) =>
  page.getByRole("link", { name: "复制任务", exact: true });
const mutations = (requests: { method: string; path: string; body: any }[]) =>
  requests.filter(
    (r) =>
      r.method !== "GET" &&
      [
        "/api/master/add-buckets",
        "/api/master/local-transfers",
        "/api/master/import",
      ].includes(r.path),
  );

test("continuous task copy is editable, preserves original dates, limits, rules and node scope, and requires submit", async ({
  page,
}) => {
  const requests = await openTask(page, template);
  await expect(
    page.getByTestId("sync-volume").filter({ visible: true }),
  ).toContainText("待处理 0");
  await expect(
    page.getByTestId("sync-volume").filter({ visible: true }),
  ).not.toContainText("100%");
  const card = page.getByTestId("sync-summary");
  await expect(card).toContainText("等待变更");
  await expect(card.getByText(/尚未收到事件/)).toBeVisible();
  await expect(
    card.getByText(/oss-transfer-cli task events/),
  ).not.toBeVisible();
  await card.getByText("事件接入").click();
  await expect(
    card.getByText(/oss-transfer-cli task events/),
  ).not.toBeVisible();
  await card.getByText("其他接入方式").click();
  await expect(
    card.getByText(/oss-transfer-cli task events 1048/),
  ).toBeVisible();
  await page.evaluate(() =>
    sessionStorage.setItem("oss-transfer-create-draft", "previous draft"),
  );
  await copy(page).click();
  await expect(page).toHaveURL(/\/create$/);
  await expect(page.getByTestId("criterion")).toHaveCount(3);
  await expect(page.getByRole("combobox", { name: "执行方式" })).toContainText(
    "持续同步",
  );
  await expect(page.getByRole("combobox", { name: "补漏扫描" })).toContainText(
    "每 24 小时",
  );
  await expect(
    page.getByText(/大小相同就跳过，内容改动可能漏传/).first(),
  ).toBeVisible();
  await expect(page.getByLabel("条件 2 · 匹配内容")).toHaveValue("(^|/)tmp/");
  await expect(page.getByText("UTC+08:00", { exact: true })).toBeVisible();
  await page
    .getByRole("combobox", { name: "目标存储桶" })
    .fill("my-new-backup");
  await page.reload();
  await expect(page.getByRole("combobox", { name: "目标存储桶" })).toHaveValue(
    "my-new-backup",
  );
  expect(mutations(requests)).toHaveLength(0);
  await create(page).click();
  await expect.poll(() => mutations(requests).length).toBe(1);
  const { direction, ...expected } = template.request;
  expect(mutations(requests)[0].body[0]).toEqual({
    ...expected,
    destBucket: "my-new-backup",
    overwrite: false,
  });
  expect(
    await page.evaluate(() =>
      sessionStorage.getItem("oss-transfer-create-draft"),
    ),
  ).toBe("previous draft");
});

test("copied local bindings have to pass a new preflight without any skipped-check approval", async ({
  page,
}) => {
  const bindings = ["10.0.1.12", "10.0.1.13"].map((executionNodeIp) => ({
    executionNodeIp,
    localPath: "/mnt/datasets/archive",
  }));
  const seed: TaskTemplate = {
    kind: "local",
    request: {
      direction: "OSS_TO_LOCAL",
      sourceEndpoint: { s3Alias: "production", bucket: "media-archive" },
      destinationEndpoint: { nodeBindings: bindings },
      distributionMode: "balanced",
      rangedDownload: "off",
      conflictPolicy: "OVERWRITE_CHANGED",
    },
  };
  const requests = await openTask(page, seed, { sharedCheckSkipped: true });
  await copy(page).click();
  await expect(page.getByLabel("目标目录绝对路径").first()).toHaveValue(
    "/mnt/datasets/archive",
  );
  await expect(create(page)).toBeDisabled();
  expect(mutations(requests)).toHaveLength(0);
  await page.getByRole("button", { name: "运行预检" }).click();
  await expect
    .poll(
      () =>
        requests.filter(
          (r) => r.path === "/api/master/local-transfers/validate",
        ).length,
    )
    .toBe(1);
  const checked = requests.find(
    (r) => r.path === "/api/master/local-transfers/validate",
  )!.body[0];
  expect(checked.destinationEndpoint.nodeBindings).toEqual(bindings);
  expect(checked.rangedDownload).toBe("off");
  expect(checked).not.toHaveProperty("skipSharedCheck");
  expect(checked).not.toHaveProperty("skipSharedCheckAcknowledged");
});

test("URL source rejects invalid entries and duplicate target names, keeps key spaces and sends no hidden source settings", async ({
  page,
}) => {
  const requests = await mockApi(page);
  await page.goto("/create");
  await choose(page, "源存储连接", "production");
  await page.getByRole("combobox", { name: "源存储桶" }).fill("old");
  await choose(page, "迁移范围", "按对象前缀筛选");
  await page.getByLabel("源对象前缀").fill("old/");
  await page
    .getByRole("group", { name: "迁移源" })
    .getByRole("button", { name: /URL 清单/ })
    .click();
  await expect(
    page
      .getByRole("group", { name: "迁移目标" })
      .getByRole("button", { name: /本地目录/ }),
  ).toBeDisabled();
  await choose(page, "目标存储连接", "backup");
  await page.getByRole("combobox", { name: "目标存储桶" }).fill("media-backup");
  await page.getByRole("button", { name: /迁移选项/ }).click();
  await expect(page.getByRole("combobox", { name: "执行方式" })).toHaveCount(0);
  const list = page.getByLabel("URL 和目标 Key");
  await list.fill("https://example.org/a?x=1\tphotos/a.jpg");
  await create(page).click();
  await expect(page.getByText(/第 1 行需要公开/)).toBeVisible();
  expect(
    await page.evaluate(() =>
      sessionStorage.getItem("oss-transfer-create-draft"),
    ),
  ).not.toContain("?x=1");
  await list.fill("https://example.org/a\tb\nhttps://example.org/b\tb");
  await create(page).click();
  await expect(page.getByText(/第 2 行的目标 Key 重复/)).toBeVisible();
  expect(mutations(requests)).toHaveLength(0);
  await list.fill(
    "https://example.org/01.jpg\tphotos/ 01.jpg \nhttps://example.org/02.jpg\tphotos/02.jpg",
  );
  await choose(page, "目标已存在时", "仅大小不同时覆盖");
  await create(page).click();
  await expect.poll(() => mutations(requests).length).toBe(1);
  const payload = mutations(requests)[0].body[0];
  expect(payload).toMatchObject({
    direction: "URL_TO_OSS",
    sourceEndpoint: {
      type: "URL",
      urls: [
        { url: "https://example.org/01.jpg", key: "photos/ 01.jpg " },
        { url: "https://example.org/02.jpg", key: "photos/02.jpg" },
      ],
    },
    conflictPolicy: "OVERWRITE_SIZE",
  });
  for (const key of [
    "sourceS3Alias",
    "sourceBucket",
    "prefix",
    "objectKey",
    "sync",
  ])
    expect(payload).not.toHaveProperty(key);
});

test("uniform rule rows submit mixed include and exclude expressions with an event-first sync", async ({
  page,
}) => {
  const requests = await mockApi(page);
  await page.goto("/create");
  await choose(page, "源存储连接", "production");
  await page.getByRole("combobox", { name: "源存储桶" }).fill("source");
  await choose(page, "目标存储连接", "backup");
  await page.getByRole("combobox", { name: "目标存储桶" }).fill("target");
  const add = page.getByRole("button", { name: "添加条件" });
  for (let n = 1; n <= 4; n++) await add.click();
  await choose(page, "条件 2 · 匹配方式", "正则表达式");
  await choose(page, "条件 3 · 范围", "包含");
  await choose(page, "条件 3 · 匹配方式", "前缀");
  await page.getByLabel("条件 1 · 匹配内容").fill("**/*.jpg");
  await page.getByLabel("条件 2 · 匹配内容").fill("(^|/)tmp/");
  await page.getByLabel("条件 3 · 匹配内容").fill("reports/");
  await create(page).click();
  await expect(page.getByText("请填写第 4 条筛选条件。")).toBeVisible();
  await page.getByRole("button", { name: "移除条件 4" }).click();
  await page.getByRole("button", { name: /迁移选项/ }).click();
  await choose(page, "执行方式", "持续同步");
  await expect(
    page.getByRole("combobox", { name: "目标已存在时" }),
  ).toContainText("覆盖有变化的对象");
  await choose(page, "补漏扫描", "每 15 分钟");
  await page.getByRole("button", { name: /迁移选项/ }).click();
  await expect(page.getByText(/源端删除不影响目标/).last()).toBeVisible();
  await create(page).click();
  await expect.poll(() => mutations(requests).length).toBe(1);
  expect(mutations(requests)[0].body[0]).toMatchObject({
    sync: { reconcileMinutes: 15 },
    conflictPolicy: "OVERWRITE_CHANGED",
    filters: [
      ...template.request.filters!,
      { action: "INCLUDE", type: "PREFIX", pattern: "reports/" },
    ],
  });
});

test("comparison inherits the task selection without exposing patterns in the URL", async ({
  page,
}) => {
  await openTask(page, template, { status: "COMPLETED", syncState: undefined });
  const selection = {
    taskId: 1048,
    filters: template.request.filters,
    modifiedFrom: template.request.dateAfter,
    startKey: "2026/photos/aaa",
    endKey: "2026/photos/zzz",
  };
  await page.route("**/api/master/tasks/1048/comparison-scope", (route) =>
    route.fulfill({
      json: {
        success: true,
        data: {
          sourceBucket: "production/media-archive",
          destBucket: "backup/media-backup",
          sourcePrefix: "2026/photos/",
          destPrefix: "mirror/",
          scope: "prefix",
          selection,
        },
      },
    }),
  );
  const bodies: unknown[] = [];
  const result = {
    ...progress,
    selection,
    mode: "content",
    compared: 1,
    matched: 1,
    different: 0,
    etagMismatch: 0,
    missing: 0,
    extra: 0,
    rows: 0,
  };
  await routeComparisons(page, {
    list: () => ({ items: [], complete: true, unavailableNodes: [] }),
    start: (input) => {
      bodies.push(input);
      return { status: 202, json: result };
    },
    page: (_, query) => pageOf(result, [], query),
  });
  const link = page.getByRole("link", { name: "比对源和目标", exact: true });
  await expect(link).toHaveAttribute("href", "/tools?comparisonTask=1048");
  await link.click();
  await expect(page.getByText("**/*.jpg", { exact: true })).toBeVisible();
  await expect(page.getByText("(^|/)tmp/", { exact: true })).toBeVisible();
  await expect(page.getByText(/123456789\+08:00/)).toBeVisible();
  await expect(page.getByText("Key > 2026/photos/aaa")).toBeVisible();
  await expect(page.getByText("Key ≤ 2026/photos/zzz")).toBeVisible();
  await page.reload();
  await expect(page.getByLabel("目标前缀")).toHaveValue("mirror/");
  await expect(page.getByLabel("源前缀")).not.toBeEditable();
  await expect(page.getByRole("combobox", { name: "比对范围" })).toBeDisabled();
  await choose(page, "比对方式", "内容 SHA-256（流式）");
  await page.getByRole("button", { name: "开始比对" }).click();
  const resultPanel = page.getByRole("region", { name: "比对结果" });
  await expect(
    resultPanel.getByText("**/*.jpg", { exact: true }),
  ).toBeVisible();
  expect(bodies).toEqual([{ taskId: 1048, mode: "content" }]);
});

test("a deleted task cannot silently become a whole-bucket comparison", async ({
  page,
}) => {
  await mockApi(page);
  await page.route("**/api/master/tasks/1048/comparison-scope", (route) =>
    route.fulfill({
      status: 404,
      json: { success: false, message: "任务不存在" },
    }),
  );
  await page.goto("/tools?comparisonTask=1048&sourceBucket=other");
  await expect(page.getByText("任务不存在", { exact: true })).toBeVisible();
  await expect(page.getByRole("button", { name: "开始比对" })).toHaveCount(0);
});

test("advanced task copies use editable import JSON and preserve fields with no wizard control", async () => {
  const seed = {
    ...template,
    kind: "tasks" as const,
    request: {
      ...template.request,
      startKey: "A",
      endKey: "Z",
      sync: undefined,
    },
  };
  expect(copyDraft(seed)?.tab).toBe(1);
  expect(JSON.parse(copyDraft(seed)!.batchText)).toEqual([
    JSON.parse(JSON.stringify(seed.request)),
  ]);
  expect(
    copyDraft({
      ...template,
      request: {
        ...template.request,
        requestLimits: { scope: "PER_NODE", headQps: 8 },
      },
    })?.tab,
  ).toBe(1);
  expect(() => parseURLs("https://example.org/a\tb\n".repeat(2))).toThrow();
  expect(() =>
    criteriaPayload(
      Array(101).fill({ action: "INCLUDE", type: "GLOB", pattern: "**" }),
    ),
  ).toThrow();
});

for (const [locale, caption] of [
  ["en-US", "Copy task"],
  ["ja-JP", "タスクを複製"],
  ["zh-CN", "复制任务"],
]) {
  test("copy fits a narrow screen in " + locale, async ({ page }) => {
    await page.setViewportSize({ width: 375, height: 812 });
    await page.addInitScript(
      (lang) => localStorage.setItem("oss-transfer-language", lang),
      locale,
    );
    await openTask(page, template);
    await page.getByRole("link", { name: caption }).click();
    await expect(page.getByTestId("criterion")).toHaveCount(3);
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth,
      ),
    ).toBeTruthy();
    const widths = await page
      .getByTestId("criterion")
      .evaluateAll((rows) =>
        rows.map((r) =>
          Array.from(r.querySelectorAll(".MuiFormControl-root")).map(
            (el) => el.getBoundingClientRect().width,
          ),
        ),
      );
    expect(widths[0]).toEqual(widths[1]);
    expect(widths[1]).toEqual(widths[2]);
  });
}

test("a sync retry checks only unresolved objects and does not claim to reopen historic children", async ({
  page,
}) => {
  await openTask(page, template, {
    generation: 7,
    status: "RUNNING",
    failedObjectCount: 1,
    failedChildCount: 0,
    syncState: {
      ready: true,
      phase: "LISTENING",
      pending: 0,
      received: 2,
      unresolved: 1,
      failedAttempts: 4,
      lastProblem: "write refused",
    },
  });
  await expect(page.getByTestId("sync-summary")).toContainText(
    "1 个对象仍未同步。",
  );
  let sent = 0;
  await page.route("**/api/master/tasks/1048/retry-failed", async (route) => {
    expect(route.request().postDataJSON()).toEqual({ expectedGeneration: 7 });
    sent++;
    await route.fulfill({
      json: {
        success: true,
        data: {
          mode: "SYNC_OBJECTS",
          accepted: 1,
          retriedObjects: 1,
          ignored: 0,
          failed: 0,
          hasMore: false,
        },
      },
    });
  });
  await page
    .locator(".MuiDrawer-paper")
    .getByRole("button", { name: "重试失败项", exact: true })
    .click();
  const dialog = page.getByRole("dialog", { name: "重试运行中任务的失败项？" });
  await expect(dialog).toContainText("按源端当前版本复查 1 个失败对象。");
  await dialog.getByRole("button", { name: "确认重试" }).click();
  await expect(page.getByText("已安排复查 1 个失败对象。")).toBeVisible();
  expect(sent).toBe(1);
});

test("an upload source is not reused as a download path through an intermediate direction", async ({
  page,
}) => {
  await mockApi(page);
  await page.goto("/create");
  const source = page.getByRole("group", { name: "迁移源" });
  const target = page.getByRole("group", { name: "迁移目标" });
  await source.getByRole("button", { name: /本地目录/ }).click();
  await page
    .getByRole("textbox", { name: /源文件或目录绝对路径/ })
    .fill("/data/source");
  await source
    .getByRole("button", { name: /对象存储/ })
    .filter({ hasText: /^对象存储$/ })
    .click();
  await target.getByRole("button", { name: /本地目录/ }).click();
  await expect(page.getByLabel("目标目录绝对路径")).toHaveValue("");
});

const callbackEndpoint = "**/api/master/tasks/1048/callback";
async function mockCallback(page: Page) {
  const writes: Record<string, string>[] = [];
  let binding: Record<string, unknown> | undefined;
  const current = () => ({
    provider: "jdcloud",
    sourceBucket: "media-archive",
    prefix: "2026/photos/",
    enabled: Boolean(binding),
    callback: binding,
  });
  await page.route(callbackEndpoint, async (route) => {
    const req = route.request();
    let path: string | undefined;
    if (req.method() === "POST") {
      const b = req.postDataJSON();
      writes.push(b);
      if (b.expectedId !== binding?.id) {
        await route.fulfill({
          status: 409,
          json: { success: false, message: "规则已更新" },
        });
        return;
      }
      if (b.action === "disable") binding = undefined;
      else {
        binding = {
          ruleId: b.ruleId,
          id: "binding" + writes.length,
          accepted: 0,
          ignored: 0,
        };
        path =
          "/api/hooks/jdcloud/1048/" +
          (writes.length === 1 ? "A" : "B").repeat(43);
      }
    }
    await route.fulfill({
      json: { success: true, data: { ...current(), path } },
    });
  });
  return {
    writes,
    set: (next: Record<string, unknown>) => {
      binding = next;
    },
  };
}
test("native callback is opt-in and the secret is visible only on issue", async ({
  page,
}) => {
  await openTask(page, template);
  const mock = await mockCallback(page);
  const panel = page.getByTestId("sync-summary");
  const toggle = panel.getByRole("button", { name: "事件接入" });
  await expect(toggle).toHaveAttribute("aria-expanded", "false");
  await toggle.click();
  await expect(panel.getByText("未配置")).toBeVisible();
  const input = panel.getByLabel("通知规则 ID");
  const create = panel.getByRole("button", { name: "生成回调地址" });
  await expect(input).toHaveValue("oss-transfer-1048");
  await input.fill("../bad");
  await expect(create).toBeDisabled();
  await input.fill("test-r1");
  await expect(panel).toContainText("地址仅显示一次");
  await create.click();
  const issued = page.getByRole("dialog", { name: "京东云回调地址" });
  await expect(issued).toBeVisible();
  await expect(issued).toContainText("2026/photos/");
  await expect(issued).toContainText("s3:ObjectCreated:*");
  await expect(issued).toContainText("A".repeat(43));
  await expect(issued).toContainText("地址仅显示一次");
  await expect(issued).toContainText("建议改用 HTTPS");
  await page.evaluate(() =>
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: {
        writeText: async (s: string) => {
          document.documentElement.dataset.copied = String(
            s === location.origin + "/api/hooks/jdcloud/1048/" + "A".repeat(43),
          );
        },
      },
    }),
  );
  await issued.getByRole("button", { name: "复制地址" }).click();
  await expect(page.locator("html")).toHaveAttribute("data-copied", "true");
  await issued.getByRole("button", { name: "关闭" }).click();
  await expect(panel.getByText("待验证")).toBeVisible();
  await expect(page.locator("body")).not.toContainText("A".repeat(43));
  expect(
    await page.evaluate(() => JSON.stringify([localStorage, sessionStorage])),
  ).not.toContain("A".repeat(43));
  await toggle.click();
  await toggle.click();
  await expect(panel).toContainText("test-r1");
  await expect(panel).not.toContainText("A".repeat(43));
  await panel.getByRole("button", { name: "重置地址" }).click();
  const confirm = page.getByRole("dialog", { name: "重置回调地址？" });
  await expect(confirm).toContainText("旧地址立即失效");
  await confirm.getByRole("button", { name: "取消" }).click();
  expect(mock.writes).toEqual([{ action: "create", ruleId: "test-r1" }]);
  await panel.getByRole("button", { name: "重置地址" }).click();
  await confirm.getByRole("button", { name: "重置地址" }).click();
  await expect(issued).toContainText("B".repeat(43));
  await issued.getByRole("button", { name: "关闭" }).click();
  await panel.getByRole("button", { name: "停用" }).click();
  const disable = page.getByRole("dialog", { name: "停用回调？" });
  await expect(disable).toContainText("已入队的事件会保留");
  await disable.getByRole("button", { name: "停用" }).click();
  await expect(panel.getByText("未配置")).toBeVisible();
  expect(mock.writes.slice(1)).toEqual([
    { action: "rotate", ruleId: "test-r1", expectedId: "binding1" },
    { action: "disable", expectedId: "binding2" },
  ]);
});
test("callback rotation cannot replace a newer binding while confirming", async ({
  page,
}) => {
  await openTask(page, template);
  const mock = await mockCallback(page);
  mock.set({ id: "first", ruleId: "before", accepted: 1 });
  const panel = page.getByTestId("sync-summary");
  await panel.getByRole("button", { name: "事件接入" }).click();
  await expect(panel).toContainText("已收到事件");
  await panel.getByRole("button", { name: "重置地址" }).click();
  mock.set({
    id: "new",
    ruleId: "after",
    ignored: 1,
    accepted: 0,
    lastReceived: "2026-12-16T11:22:33Z",
  });
  await page
    .getByRole("dialog", { name: "重置回调地址？" })
    .getByRole("button", { name: "重置地址" })
    .click();
  await expect(panel).toContainText("after");
  await expect(panel).toContainText("事件已过滤");
  await expect(
    page.getByRole("dialog", { name: "京东云回调地址" }),
  ).toHaveCount(0);
  expect(mock.writes).toEqual([
    { action: "rotate", ruleId: "before", expectedId: "first" },
  ]);
});
for (const [locale, label, button, title] of [
  ["zh-CN", "事件接入", "生成回调地址", "京东云回调地址"],
  ["en-US", "Connect events", "Create callback URL", "JD Cloud callback URL"],
  ["ja-JP", "イベント連携", "URL を発行", "JD Cloud コールバック URL"],
]) {
  test(
    "callback panel and address fit a small screen in " + locale,
    async ({ page }) => {
      await page.setViewportSize({ width: 375, height: 812 });
      await page.addInitScript(
        (lang) => localStorage.setItem("oss-transfer-language", lang),
        locale,
      );
      await openTask(page, template);
      await mockCallback(page);
      const panel = page.getByTestId("sync-summary");
      await panel.getByRole("button", { name: label }).click();
      await expect(panel.getByRole("button", { name: button })).toBeEnabled();
      expect(
        await panel.evaluate((e) => e.scrollWidth - e.clientWidth),
      ).toBeLessThanOrEqual(1);
      await panel.getByRole("button", { name: button }).click();
      const dialog = page.getByRole("dialog", { name: title });
      await expect(dialog).toContainText("/api/hooks/jdcloud/");
      expect(
        await dialog
          .locator(".MuiDialogContent-root")
          .evaluate((e) => e.scrollWidth - e.clientWidth),
      ).toBeLessThanOrEqual(1);
      expect(
        await page.evaluate(
          () => document.documentElement.scrollWidth - innerWidth,
        ),
      ).toBeLessThanOrEqual(1);
    },
  );
}

test("manual reconciliation confirms cost, sends the exact generation and round, and merges duplicate clicks", async ({
  page,
}) => {
  const state = {
    phase: "LISTENING",
    ready: true,
    pending: 0,
    rounds: 6,
    received: 2,
    lastReceived: Date.now(),
    nextReconcile: Date.now() + 3600000,
  };
  await openTask(page, template, {
    status: "RUNNING",
    generation: 7,
    syncState: state,
  });
  const summary = page.getByTestId("sync-summary");
  const action = summary.getByRole("button", { name: "立即补漏" });
  const confirm = page.getByRole("dialog", { name: "立即补漏？" });
  let calls = 0;
  await page.route("**/api/master/tasks/1048/reconcile", async (route) => {
    calls++;
    expect(route.request().method()).toBe("POST");
    expect(route.request().postDataJSON()).toEqual({
      expectedGeneration: 7,
      expectedRounds: 6,
    });
    await route.fulfill({
      json: {
        success: true,
        data: { taskId: 1048, generation: 7, rounds: 6, accepted: true },
      },
    });
  });
  await action.click();
  await expect(confirm).toContainText("可能产生请求费用");
  await confirm.getByRole("button", { name: "取消" }).click();
  await expect(confirm).toHaveCount(0);
  expect(calls).toBe(0);
  await action.click();
  await confirm.getByRole("button", { name: "开始补漏" }).dblclick();
  await expect(
    summary.getByRole("button", { name: "已安排补漏" }),
  ).toBeDisabled();
  await expect(summary.getByRole("button", { name: "事件接入" })).toBeEnabled();
  expect(calls).toBe(1);
});
test("a stale or malformed reconciliation response cannot mark another task as scheduled", async ({
  page,
}) => {
  await openTask(page, template, {
    status: "RUNNING",
    generation: 4,
    syncState: {
      phase: "PENDING",
      ready: true,
      pending: 2,
      rounds: 0,
      received: 2,
    },
  });
  const action = page.getByRole("button", { name: "立即补漏" });
  await page.route("**/api/master/tasks/1048/reconcile", (route) =>
    route.fulfill({
      json: {
        success: true,
        data: { taskId: 22, generation: 4, rounds: 0, accepted: true },
      },
    }),
  );
  await action.click();
  await page.getByRole("button", { name: "开始补漏" }).click();
  await expect(page.getByText(/无法确认任务 #1048 的当前状态/)).toBeVisible();
  await expect(action).toBeEnabled();
});
for (const phase of ["INITIAL", "STOPPED", "RECONCILING"]) {
  test(
    "manual reconciliation does not interrupt " + phase,
    async ({ page }) => {
      await openTask(page, template, {
        status: phase === "STOPPED" ? "STOPPED" : "RUNNING",
        generation: 1,
        syncState: {
          phase,
          ready: phase !== "INITIAL",
          pending: 0,
          rounds: 0,
          received: 0,
        },
      });
      await expect(page.getByTestId("sync-summary")).toBeVisible();
      await expect(page.getByRole("button", { name: "立即补漏" })).toHaveCount(
        0,
      );
    },
  );
}
test("receiver status distinguishes backlog, stale observations and task objects", async ({
  page,
}) => {
  await openTask(page, template);
  const id = "ca".repeat(16);
  let mode: "ok" | "degraded" | "unknown" | "unreachable" = "ok";
  const available = () => mode === "ok" || mode === "degraded";
  const at = Date.now();
  await page.route(callbackEndpoint, (r) => {
    if (mode === "unreachable")
      return r.fulfill({
        status: 503,
        json: { success: false, message: "offline" },
      });
    const history = [0, 24, 73, 88, 103, 131, 0].map((lag, i) => ({
      at: at - (6 - i) * 5000,
      lag,
      end: 131,
      committed: 131 - lag,
      quarantine: 0,
    }));
    const receiver = {
      id,
      name: "北京测试",
      publicUrl: "https://events.example.com",
      provider: "jdcloud",
      ready: mode === "ok" ? 2 : 1,
      replicas: [
        { name: "receiver-a", state: "ready", checkedAt: at },
        {
          name: "receiver-b",
          state: mode === "ok" ? "ready" : "offline",
          checkedAt: at - 34000,
        },
      ],
      history: available() ? history : undefined,
      sample: available() ? history[history.length - 1] : undefined,
    };
    return r.fulfill({
      json: {
        success: true,
        data: {
          provider: "jdcloud",
          sourceBucket: "media-archive",
          prefix: "2026/photos/",
          enabled: true,
          queue: {
            mode: "receiver",
            name: "测试环境",
            type: "kafka",
            state: "ready",
            channel: "receiver-photos",
            group: "transfer-photos",
            quarantine: "failed-events",
            receiverId: id,
            receiver,
          },
          callback: {
            id: "12".repeat(16),
            provider: "jdcloud",
            ruleId: "photos",
            accepted: 1,
            ignored: 0,
            receiverId: id,
          },
        },
      },
    });
  });
  const panel = page.getByTestId("sync-summary");
  await panel.getByRole("button", { name: "事件接入" }).click();
  const details = panel.getByTestId("receiver-details");
  await expect(panel).toContainText("待处理对象");
  await expect(details).toContainText("2/2 就绪");
  await expect(details.getByTestId("queue-lag")).toContainText("0 条");
  await expect(details.getByText("峰值 131")).toBeVisible();
  await expect(details.getByText("transfer-photos")).toBeHidden();
  await details.getByText("队列详情", { exact: true }).click();
  await expect(details.getByText("transfer-photos")).toBeVisible();
  await details.getByText("队列详情", { exact: true }).click();
  await details.getByText("回调设置", { exact: true }).click();
  await details.getByRole("button", { name: "重置地址" }).click();
  await expect(
    page.getByRole("dialog", { name: "重置回调地址？" }),
  ).toContainText("24 小时");
  await page.getByRole("button", { name: "取消", exact: true }).click();
  await details.getByText("回调设置", { exact: true }).click();
  const refresh = details.getByRole("button", { name: "刷新", exact: true });
  mode = "degraded";
  await refresh.click();
  await expect(details).toContainText("1/2 就绪");
  await expect(
    details.getByRole("row").filter({ hasText: "receiver-b" }),
  ).toContainText("离线");
  await expect(
    details.getByText("receiver-b 已离线，receiver-a 可接收事件。"),
  ).toBeVisible();
  await page.setViewportSize({ width: 375, height: 812 });
  expect(
    await details.evaluate((el) => el.scrollWidth <= el.clientWidth + 1),
  ).toBe(true);
  mode = "unknown";
  await refresh.click();
  await expect(details.getByTestId("queue-lag")).toHaveText("—");
  await expect(details.getByText("暂无有效采样")).toBeVisible();
  mode = "unreachable";
  await refresh.click();
  await expect(details.getByText(/状态更新失败/)).toBeVisible();
  await expect(details.getByText("状态未知")).toHaveCount(2);
  await expect(details.getByText("未连接", { exact: true })).toBeVisible();
  await expect(details.getByText("等待重新连接")).toBeVisible();
  await expect(details.getByText("1/2 就绪")).toHaveCount(0);
  mode = "ok";
  await refresh.click();
  await expect(details).toContainText("2/2 就绪");
});
