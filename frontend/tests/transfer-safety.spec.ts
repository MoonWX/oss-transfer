import { test, expect, type Page } from "@playwright/test";
import { mockApi } from "./fixtures";
const chosen = (p: Page, name: string) => p.getByRole("combobox", { name });
const change = async (p: Page, name: string, option: string) => {
  await chosen(p, name).click();
  await p.getByRole("option", { name: option, exact: true }).click();
};
const submit = (p: Page) =>
  p.getByRole("button", { name: "创建迁移任务", exact: true });
async function base(p: Page) {
  await mockApi(p);
  await p.goto("/create");
  await change(p, "源存储连接", "production");
  await chosen(p, "源存储桶").fill("media-archive");
  await change(p, "目标存储连接", "backup");
  await chosen(p, "目标存储桶").fill("media-backup");
}
const rejected = {
  success: true,
  partial: true,
  taskIds: [],
  addedCount: 0,
  rejectedCount: 1,
  validationErrors: [
    "1: filter 2: error parsing regexp: missing closing ): `(001|003`",
  ],
};
for (const [exit, option] of [
  ["once", "一次性迁移"],
  ["url", "URL 清单"],
  ["local", "本地目录"],
  ["reloaded", "一次性迁移"],
]) {
  test("once policy after sync / " + exit, async ({ page }) => {
    await base(page);
    await page.getByRole("button", { name: "迁移选项" }).click();
    await expect(chosen(page, "目标已存在时")).toContainText(
      "跳过同名对象或文件",
    );
    await change(page, "执行方式", "持续同步");
    await expect(chosen(page, "目标已存在时")).toContainText(
      "覆盖有变化的对象",
    );
    if (exit === "reloaded") {
      await page.reload();
      await expect(chosen(page, "执行方式")).toContainText("持续同步");
    }
    if (exit === "once" || exit === "reloaded")
      await change(page, "执行方式", option);
    else
      await page
        .getByRole("group", { name: "迁移源" })
        .getByRole("button", { name: new RegExp("^" + option) })
        .click();
    await expect(chosen(page, "目标已存在时")).toContainText(
      "跳过同名对象或文件",
    );
    if (exit === "once" || exit === "reloaded") {
      const sent = page.waitForRequest(
        (r) => r.url().endsWith("/add-buckets") && r.method() === "POST",
      );
      await submit(page).click();
      const [body] = (await sent).postDataJSON();
      expect(body.overwrite).toBe(false);
      expect(body).not.toHaveProperty("conflictPolicy");
      expect(body).not.toHaveProperty("sync");
      expect(body).not.toHaveProperty("onceConflictPolicy");
    }
  });
}
test("rejected before creation stays editable", async ({ page }) => {
  await base(page);
  await page.route("**/api/master/add-buckets", (r) =>
    r.fulfill({ json: rejected }),
  );
  for (let i = 1; i <= 2; i++)
    await page.getByRole("button", { name: "添加条件" }).click();
  await change(page, "条件 2 · 匹配方式", "正则表达式");
  await page.getByLabel("条件 1 · 匹配内容").fill("objects/00?");
  await page.getByLabel("条件 2 · 匹配内容").fill("(001|003");
  await submit(page).click();
  await expect(page.getByRole("alert").first()).toBeVisible();
  const alerts = await page.getByRole("alert").allTextContents();
  expect(alerts.join(" ")).not.toContain("部分任务可能已受理");
  await expect(submit(page)).toBeEnabled();
  await expect(page.getByText("任务未创建", { exact: true })).toBeVisible();
  await expect(
    page.getByText(/第 2 条筛选条件的正则表达式缺少右括号/),
  ).toBeVisible();
  const raw = page.getByText(/error parsing regexp/);
  await expect(raw).not.toBeVisible();
  await page.getByText("错误详情", { exact: true }).click();
  await expect(raw).toBeVisible();
  await page.reload();
  await expect(page.getByLabel("条件 2 · 匹配内容")).toHaveValue("(001|003");
  await expect(submit(page)).toBeEnabled();
});
test("an uncertain retry keeps a warning even if the repeated request fails validation", async ({
  page,
}) => {
  await base(page);
  const ids: string[] = [];
  await page.route("**/api/master/add-buckets", async (r) => {
    ids.push(r.request().headers()["idempotency-key"]);
    if (ids.length === 1) await r.abort();
    else
      await r.fulfill({
        json: { ...rejected, validationErrors: ["1: node offline"] },
      });
  });
  await submit(page).click();
  await expect(page.getByText("任务提交失败", { exact: true })).toBeVisible();
  await page.reload();
  await submit(page).click();
  await expect(page.getByText(/避免重复提交/)).toBeVisible();
  expect(ids.length).toBe(2);
  expect(ids[0]).toBe(ids[1]);
});
for (const unsafe of [false, true]) {
  test(
    "URL batch reload / " + (unsafe ? "query" : "public"),
    async ({ page }) => {
      await mockApi(page);
      await page.goto("/create");
      await page.getByRole("tab", { name: "批量导入" }).click();
      const payload = JSON.stringify([
        {
          direction: "URL_TO_OSS",
          sourceEndpoint: {
            type: "URL",
            urls: [
              {
                url:
                  "https://example.org/demo" + (unsafe ? "?token=qa-only" : ""),
                key: "demo.txt",
              },
            ],
          },
          destS3Alias: "backup",
          destBucket: "media-backup",
        },
      ]);
      const input = page.getByLabel("任务数据");
      await input.fill(payload);
      await page.reload();
      const tab = page.getByRole("tab", { name: "批量导入" });
      await tab.click();
      if (unsafe)
        expect(await input.inputValue()).not.toContain("token=qa-only");
      else await expect(input).toHaveValue(payload);
    },
  );
}
test("mismatched mounts block creation without exposing probe filename by default", async ({
  page,
}) => {
  await mockApi(page);
  const reason =
    "节点 west (10.253.67.187) 无法读取同一测试文件：statat .oss-transfer-shared-probe-" +
    "b".repeat(64) +
    ".probe: no such file or directory";
  await page.route("**/api/master/local-transfers/validate", (route) =>
    route.fulfill({
      json: {
        success: true,
        data: {
          valid: false,
          validationErrors: ["1: " + reason],
          nodeBindings: [
            {
              executionNodeIp: "10.0.1.12",
              localPath: "/mnt/first",
              valid: false,
              code: "SHARED_STORAGE_PROBE_FAILED",
              message: "共享存储验证未通过",
            },
            {
              executionNodeIp: "10.0.1.13",
              localPath: "/mnt/second",
              valid: false,
              code: "SHARED_STORAGE_PROBE_FAILED",
              message: reason,
            },
          ],
        },
      },
    }),
  );
  await page.goto("/create");
  await page.getByRole("button", { name: /对象存储 → 本地/ }).click();
  await change(page, "源存储连接", "production");
  await chosen(page, "源存储桶").fill("source");
  await page.getByRole("combobox", { name: "执行节点", exact: true }).click();
  await page.getByRole("option", { name: /10\.0\.1\.12/ }).click();
  await page.getByLabel("目标目录绝对路径").fill("/mnt/first");
  await page.getByRole("button", { name: "添加共享存储节点" }).click();
  await page.getByLabel("目标目录绝对路径").nth(1).fill("/mnt/second");
  await page.getByRole("button", { name: "运行预检" }).click();
  await expect(page.getByText("节点预检未通过", { exact: true })).toBeVisible();
  await expect(submit(page)).toBeDisabled();
  const raw = page.getByText(/\.oss-transfer-shared-probe-/);
  await expect(raw).toHaveCount(1);
  await expect(raw).not.toBeVisible();
  await expect(page.getByText(/west .*找不到测试文件/)).toBeVisible();
  await page.getByText("错误详情", { exact: true }).click();
  await expect(raw).toBeVisible();
});

test("mode changes preserve an explicit size policy even after a different sync choice", async ({
  page,
}) => {
  await base(page);
  await page.getByRole("button", { name: "迁移选项" }).click();
  await change(page, "目标已存在时", "仅大小不同时覆盖");
  await change(page, "执行方式", "持续同步");
  await change(page, "目标已存在时", "覆盖有变化的对象");
  await change(page, "执行方式", "一次性迁移");
  await expect(chosen(page, "目标已存在时")).toContainText("仅大小不同时覆盖");
});
test("unsafe batch URLs never enter either saved draft or network request", async ({
  page,
}) => {
  const sent = await mockApi(page);
  await page.goto("/create");
  await page.getByRole("tab", { name: "批量导入" }).click();
  for (const url of [
    "https://example.org/x?token=fixture",
    "https://fixture@example.org/x",
    "https://example.org/x#fixture",
    "https://name:fixture@example.org/x",
  ]) {
    const payload = JSON.stringify([
      {
        direction: "URL_TO_OSS",
        sourceEndpoint: { type: "URL", urls: [{ url, key: "x" }] },
        destS3Alias: "backup",
        destBucket: "media-backup",
      },
    ]);
    await page.getByLabel("任务数据").fill(payload.replace("?", "\\u003f"));
    await page.getByRole("button", { name: "导入任务", exact: true }).click();
    await expect(page.getByText(/第 1 行需要公开/)).toBeVisible();
    const saved = await page.evaluate(
      () => sessionStorage.getItem("oss-transfer-create-draft") || "",
    );
    expect(saved).not.toContain("fixture");
  }
  expect(sent.filter((r) => r.path === "/api/master/add-buckets")).toHaveLength(
    0,
  );
});
test("recovering an older draft cleans both URL JSON and the duplicate saved fingerprint", async ({
  page,
}) => {
  await base(page);
  await page.evaluate(() => {
    const k = "oss-transfer-create-draft";
    const d = JSON.parse(sessionStorage.getItem(k)!);
    const row = {
      direction: "URL_TO_OSS",
      sourceEndpoint: {
        type: "URL",
        urls: [{ url: "https://example.org/x?token=fixture", key: "x" }],
      },
      destS3Alias: "backup",
      destBucket: "media-backup",
    };
    d.tab = 1;
    d.batchText = JSON.stringify([row]);
    d.pendingRequest = {
      id: "a".repeat(32),
      fingerprint: JSON.stringify({
        path: "/api/master/add-buckets",
        payload: [row],
      }),
    };
    sessionStorage.setItem(k, JSON.stringify(d));
  });
  await page.reload();
  await expect(page.getByLabel("任务数据")).toHaveValue("");
  const saved = await page.evaluate(
    () => sessionStorage.getItem("oss-transfer-create-draft") || "",
  );
  expect(saved).not.toContain("fixture");
  expect(saved).not.toContain("pendingRequest");
});
test("a partial batch still points to the accepted task and retains the duplicate warning", async ({
  page,
}) => {
  await base(page);
  await page.route("**/api/master/add-buckets", (r) =>
    r.fulfill({
      json: {
        ...rejected,
        addedCount: 1,
        taskIds: [103],
        validationErrors: [
          "2: filter 1: error parsing regexp: missing closing ): `(`",
        ],
      },
    }),
  );
  await page.getByRole("tab", { name: "批量导入" }).click();
  await page.getByLabel("任务数据").fill(
    JSON.stringify([
      { sourceBucket: "a", destBucket: "b" },
      { sourceBucket: "a", destBucket: "c" },
    ]),
  );
  await page.getByRole("button", { name: "导入任务", exact: true }).click();
  await expect(page.getByText("提交结果待核对", { exact: true })).toBeVisible();
  await expect(page.getByText(/第 2 项：第 1 条筛选条件/)).toBeVisible();
  await expect(page.getByText(/避免重复提交/)).toBeVisible();
  await expect(
    page.getByRole("link", { name: "查看任务", exact: true }),
  ).toHaveAttribute("href", "/tasks?taskId=103");
});
