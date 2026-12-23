import { expect, test, type Page } from "@playwright/test";
import { mockApi, tasks } from "./fixtures";
import { mockTaskChildren } from "./task-children-fixture";

async function select(page: Page, label: string, option: string) {
  await page.getByRole("combobox", { name: label }).click();
  await page.getByRole("option", { name: option, exact: true }).click();
}

test("the wizard describes the selected conflict policy and submits OVERWRITE_CHANGED", async ({
  page,
}) => {
  const requests = await mockApi(page);
  await page.goto("/create");
  await select(page, "源存储连接", "production");
  await page.getByRole("combobox", { name: "源存储桶" }).fill("media-archive");
  await select(page, "目标存储连接", "backup");
  await page.getByRole("combobox", { name: "目标存储桶" }).fill("media-backup");
  await page.getByRole("button", { name: /迁移选项/ }).click();
  const policy = page.getByRole("combobox", { name: "目标已存在时" });
  await expect(policy).toHaveAccessibleDescription(
    "目标已有同名对象或文件时直接跳过，不比较大小或内容；源端修改过的对象不会更新。",
  );
  await policy.click();
  await expect(page.getByRole("option")).toHaveText([
    "跳过同名对象或文件",
    "覆盖有变化的对象",
    "仅大小不同时覆盖",
    "覆盖同名对象或文件",
  ]);
  await page.getByRole("option", { name: "覆盖同名对象或文件" }).click();
  await expect(policy).toHaveAccessibleDescription(
    "覆盖会替换目标同名对象或文件，所有对象都会重新传输。",
  );
  await select(page, "目标已存在时", "覆盖有变化的对象");
  await expect(policy).toHaveAccessibleDescription(
    "目标不存在、大小不同、MD5 ETag 不同，或源端修改时间晚于目标时覆盖，其余跳过。不读取对象内容，分片上传的 ETag 不参与比较。",
  );
  await expect(page.getByText(/^覆盖有变化的对象 · /)).toBeVisible();
  await page.getByRole("button", { name: "创建迁移任务", exact: true }).click();
  await expect(
    page.getByText("迁移任务已提交", { exact: true }).first(),
  ).toBeVisible();
  const submitted = requests.filter(
    (request) => request.path === "/api/master/add-buckets",
  );
  expect(submitted).toHaveLength(1);
  expect(submitted[0].body[0]).toMatchObject({
    sourceBucket: "media-archive",
    destBucket: "media-backup",
    overwrite: false,
    conflictPolicy: "OVERWRITE_CHANGED",
  });
});

test("continuous overwrite guidance follows the selected rule and keyboard focus", async ({
  page,
}) => {
  await mockApi(page);
  await page.goto("/create");
  const policy = page.getByRole("combobox", { name: "目标已存在时" });
  await select(page, "目标已存在时", "覆盖有变化的对象");
  await select(page, "执行方式", "持续同步");
  const hint = page.getByRole("img", { name: "覆盖规则" });
  const expected =
    "大小不同、MD5 ETag 不同或源端较新时覆盖。分片对象参考上次同步记录。缺少指纹时可能漏掉同大小改写。";
  await expect(policy).toHaveAccessibleDescription(expected);
  await expect(page.getByRole("tooltip")).toHaveCount(0);
  await policy.focus();
  await page.keyboard.press("Tab");
  await expect(hint).toBeFocused();
  await expect(page.getByRole("tooltip")).toHaveText(expected);
  await page.keyboard.press("Escape");
  await select(page, "目标已存在时", "仅大小不同时覆盖");
  await expect(policy).toHaveAccessibleDescription(
    "大小相同就跳过，内容改动可能漏传。",
  );
  await select(page, "执行方式", "一次性迁移");
  await expect(policy).toHaveAccessibleDescription(
    /分片上传的 ETag 不参与比较/,
  );
});

const finished = {
  ...tasks[0],
  taskIndex: 2100,
  status: "COMPLETED",
  scanComplete: true,
  listObjectCount: 2028,
  putObjectCount: 2,
  skippedObjectCount: 2026,
  failedObjectCount: 0,
  prefix: "2026/",
  keyMapping: { mode: "ADD_PREFIX", targetPrefix: "archive/" },
};

async function openTask(page: Page, task: Record<string, unknown>) {
  await mockApi(page);
  await page.addInitScript(() =>
    localStorage.setItem("oss-transfer-refresh-seconds", "0"),
  );
  await page.route("**/api/master/status", (route) =>
    route.fulfill({ json: { totalTasks: 1, tasks: [task] } }),
  );
  await mockTaskChildren(page, () => ({ parentTaskId: 2100, items: [] }));
  await page.goto("/tasks?taskId=2100");
  const panel = page.locator(".MuiDrawer-paper").filter({
    has: page.getByRole("heading", { name: /#2100/ }),
  });
  await expect(panel.getByRole("heading", { name: /#2100/ })).toBeVisible();
  return panel;
}

const note = "同名对象未比较大小或内容，目标端可能仍是旧版本。";

test("a finished SKIP task with skipped objects explains them and links to a prefilled comparison", async ({
  page,
}) => {
  const panel = await openTask(page, {
    ...finished,
    ossTaskGroup: true,
    conflictPolicy: "SKIP",
  });
  await expect(
    panel.getByText("跳过同名对象或文件", { exact: true }),
  ).toBeVisible();
  await expect(panel.getByText("SKIP", { exact: true })).toHaveCount(0);
  await expect(panel.getByText(note, { exact: true })).toBeVisible();
  const details = panel.locator("details").filter({ hasText: "跳过规则" });
  await expect(details).not.toHaveAttribute("open");
  await details.locator("summary").click();
  await expect(details).toContainText(
    "扫描后在源端删除的对象也会跳过，报告中标记为 SOURCE_DELETED",
  );
  await expect(
    panel.getByRole("link", { name: "对象比对", exact: true }),
  ).toHaveCount(0);
  const link = panel
    .getByTestId("task-detail-actions")
    .getByRole("link", { name: "比对源和目标", exact: true });
  await expect(link).toHaveAttribute("href", "/tools?comparisonTask=2100");
  await page.route("**/api/master/tasks/2100/comparison-scope", (r) =>
    r.fulfill({
      json: {
        success: true,
        data: {
          sourceBucket: "production/media-archive",
          destBucket: "backup/media-backup",
          sourcePrefix: "2026/",
          destPrefix: "archive/2026/",
          scope: "prefix",
          selection: { taskId: 2100 },
        },
      },
    }),
  );
  await link.click();
  await expect(page).toHaveURL(/\/tools\?/);
  await expect(page.getByLabel("源存储桶")).toHaveValue(
    "production/media-archive",
  );
  await expect(page.getByLabel("目标存储桶")).toHaveValue(
    "backup/media-backup",
  );
  await expect(page.getByLabel("源前缀")).toHaveValue("2026/");
  await expect(page.getByLabel("目标前缀")).toHaveValue("archive/2026/");
  await expect(page.getByLabel("目标前缀")).not.toBeEditable();
});

for (const [name, task, label] of [
  [
    "an OVERWRITE_CHANGED task",
    { ...finished, conflictPolicy: "OVERWRITE_CHANGED" },
    "覆盖有变化的对象",
  ],
  [
    "a legacy overwrite task",
    { ...finished, conflictPolicy: undefined, overwrite: true },
    "覆盖同名对象或文件",
  ],
  [
    "a SKIP task without skipped objects",
    { ...finished, conflictPolicy: "SKIP", skippedObjectCount: 0 },
    "跳过同名对象或文件",
  ],
  [
    "a running SKIP task",
    { ...finished, conflictPolicy: "SKIP", status: "RUNNING" },
    "跳过同名对象或文件",
  ],
] as const) {
  test(`${name} shows its policy name and no skip note`, async ({ page }) => {
    const panel = await openTask(page, task);
    await expect(panel.getByText(label, { exact: true })).toBeVisible();
    await expect(panel.getByText(note, { exact: true })).toHaveCount(0);
  });
}

test("a local SKIP task links to the original node and directory by task ID", async ({
  page,
}) => {
  const panel = await openTask(page, {
    ...tasks[2],
    taskIndex: 2100,
    status: "COMPLETED",
    conflictPolicy: "SKIP",
    skippedObjectCount: 3,
    failedObjectCount: 0,
  });
  await expect(panel.getByText(note, { exact: true })).toBeVisible();
  await panel.getByText("跳过规则", { exact: true }).click();
  await expect(
    panel
      .getByTestId("task-detail-actions")
      .getByRole("link", { name: "比对源和目标", exact: true }),
  ).toHaveAttribute("href", "/tools?comparisonTask=2100");
});

test.describe("English", () => {
  test.use({ locale: "en-US" });
  test("policy names and the skip note are translated", async ({ page }) => {
    const panel = await openTask(page, { ...finished, conflictPolicy: "SKIP" });
    await expect(
      panel.getByText("Skip existing objects or files", { exact: true }),
    ).toBeVisible();
    await expect(
      panel.getByText(
        "Objects with matching names were skipped without comparing size or content. The destination may have older versions.",
      ),
    ).toBeVisible();
    await panel.getByText("Skip rules", { exact: true }).click();
    await expect(
      panel.locator("details").filter({ hasText: "Skip rules" }),
    ).toContainText(
      "Objects deleted at the source after the scan are also skipped and marked SOURCE_DELETED in the report.",
    );
    await expect(
      panel.getByRole("link", {
        name: "Compare source and target",
        exact: true,
      }),
    ).toBeVisible();
  });
});

test.describe("Japanese", () => {
  test.use({ locale: "ja-JP" });
  test("the changed policy is translated", async ({ page }) => {
    const panel = await openTask(page, {
      ...finished,
      conflictPolicy: "OVERWRITE_CHANGED",
    });
    await expect(
      panel.getByText("変更されたオブジェクトを上書き", { exact: true }),
    ).toBeVisible();
  });
});
