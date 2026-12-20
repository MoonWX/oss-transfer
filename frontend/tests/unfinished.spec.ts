import { expect, test, type Page } from "@playwright/test";
import { mockApi, tasks } from "./fixtures";
const label = "换目标补传";
const planId = "a".repeat(64);
const base = "**/api/master/task-recovery/";
const first = {
  ...tasks[2],
  executionNodeIp: undefined,
  nodeBindings: [{ executionNodeIp: "10.0.1.12", localPath: "/data01" }],
  prefix: "photos-02/",
  taskIndex: 2,
  failedObjectCount: 13418,
  putObjectCount: 31782,
  sourceBucket: "photos",
};
const second = {
  ...tasks[2],
  direction: "OSS_TO_OSS",
  ossTaskGroup: true,
  creationStatus: "COMPLETED",
  destinationEndpoint: undefined,
  taskIndex: 8,
  failedObjectCount: 1206,
  putObjectCount: 43994,
  sourceBucket: "archive-02",
};
async function setup(page: Page, language = "zh-CN") {
  await mockApi(page);
  await page.addInitScript((locale) => {
    localStorage.setItem("oss-transfer-language", locale);
    localStorage.setItem("oss-transfer-refresh-seconds", "0");
  }, language);
  await page.route("**/api/master/status", (r) =>
    r.fulfill({
      json: { tasks: [second, first], totalTasks: 2, success: true },
    }),
  );
  await page.route("**/api/master/tasks/2", (r) =>
    r.fulfill({
      json: {
        data: {
          ...first,
          attention: {
            code: "OBJECTS_FAILED",
            severity: "error",
            message: "按编号最小的子任务中的 1000 条失败记录统计。",
          },
          failureSummary: {
            sampled: 1000,
            failed: 13418,
            truncated: true,
            causes: [
              { code: "NO_SPACE", message: "目标磁盘空间不足", count: 1000 },
            ],
          },
        },
      },
    }),
  );
}
test("multi-task recovery routes disjoint lists, warns and replays only the same plan", async ({
  page,
}, info) => {
  await setup(page);
  const exports: number[][] = [];
  const commits: unknown[] = [];
  const previews: any[] = [];
  await page.route(base + "export", async (r) => {
    exports.push(r.request().postDataJSON().taskIds);
    await r.fulfill({
      headers: {
        "Content-Type": "application/zip",
        "X-Recovery-Files": "14623",
        "X-Recovery-Review": "1",
      },
      body: "fixture",
    });
  });
  await page.route(base + "preview", async (r) => {
    const body = r.request().postDataJSON();
    previews.push(body);
    await r.fulfill({
      json: {
        success: true,
        data: {
          planId,
          taskCount: 3,
          groups: body.groups.map((g: any) => ({
            taskId: g.taskId,
            files: g.taskId === 2 ? 13417 : 1206,
            bytes: g.taskId === 2 ? 600 * 1024 ** 3 : 1024 ** 3,
            review: g.taskId === 2 ? 1 : 0,
            unassigned: 0,
            targets:
              g.taskId === 2
                ? [
                    {
                      files: 11000,
                      bytes: 500 * 1024 ** 3,
                      freeBytes: 700 * 1024 ** 3,
                    },
                    {
                      files: 2417,
                      bytes: 100 * 1024 ** 3,
                      freeBytes: 400 * 1024 ** 3,
                    },
                  ]
                : [{ files: 1206, bytes: 1024 ** 3 }],
          })),
        },
      },
    });
  });
  await page.route(base + "create", async (r) => {
    commits.push(r.request().postDataJSON());
    if (commits.length === 1) return r.abort();
    await r.fulfill({ json: { success: true, taskIds: [17, 18, 19] } });
  });
  await page.goto("/tasks");
  for (const id of [2, 8])
    await page
      .getByRole("checkbox", { name: "选择任务 " + id, exact: true })
      .check();
  const download = page.waitForEvent("download");
  await page.getByRole("button", { name: "导出未传清单" }).click();
  expect((await download).suggestedFilename()).toBe("unfinished.zip");
  expect(exports[0].sort()).toEqual([2, 8]);
  await expect(page.getByText(/另有 1 个需复核/)).toBeVisible();
  await page.getByRole("button", { name: label }).click();
  const dialog = page.getByRole("dialog");
  const group = (id: number) =>
    dialog.getByRole("region", { name: "任务 #" + id, exact: true });
  const local = group(2),
    other = group(8);
  await expect(local.getByText(/photos-02/)).toBeVisible();
  await local.getByLabel("目标目录").fill("/data02/photos");
  await local.getByLabel("上限 GiB").fill("500");
  await local.getByRole("button", { name: "添加目标" }).click();
  await local.getByLabel("目标目录").nth(1).fill("/data03/photos");
  await other.getByRole("combobox", { name: "目标存储连接" }).click();
  await page.getByRole("option", { name: "backup", exact: true }).click();
  await other.getByRole("combobox", { name: "目标存储桶" }).fill("archive-02");
  await other.getByText("任务 #8", { exact: true }).click();
  await expect(dialog.getByText(/跳过目标已有文件/)).toBeVisible();
  await dialog.screenshot({
    path: info.outputPath("edit.png"),
    animations: "disabled",
  });
  await dialog.getByRole("button", { name: "预览分配" }).click();
  await expect(dialog.getByText(/review.jsonl/)).toBeVisible();
  expect(commits).toHaveLength(0);
  expect(previews[0].groups.find((g: any) => g.taskId === 2).targets).toEqual([
    {
      type: "LOCAL",
      executionNodeIp: "10.0.1.12",
      localPath: "/data02/photos",
      limitBytes: 500 * 1024 ** 3,
    },
    {
      type: "LOCAL",
      executionNodeIp: "10.0.1.12",
      localPath: "/data03/photos",
    },
  ]);
  expect(previews[0].groups.find((g: any) => g.taskId === 8).targets).toEqual([
    { type: "OSS", s3Alias: "backup", bucket: "archive-02" },
  ]);
  await dialog.screenshot({
    path: info.outputPath("confirm.png"),
    animations: "disabled",
  });
  await dialog.getByRole("button", { name: "创建 3 个任务" }).click();
  await expect(dialog.getByText(/提交结果待确认/)).toBeVisible();
  await dialog.getByRole("button", { name: "确认提交结果" }).click();
  await expect(dialog).toHaveCount(0);
  expect(commits).toEqual([
    { ...previews[0], planId },
    { ...previews[0], planId },
  ]);
});
test("detail shows the true total and blocks insufficient capacity", async ({
  page,
}, info) => {
  await setup(page);
  await page.route(base + "preview", (r) =>
    r.fulfill({
      json: {
        success: true,
        data: {
          groups: [
            {
              taskId: 2,
              files: 13418,
              bytes: 9000,
              review: 0,
              unassigned: 8,
              unassignedBytes: 800,
              targets: [{ files: 13410, bytes: 8200 }],
            },
          ],
          taskCount: 1,
        },
      },
    }),
  );
  await page.goto("/tasks?taskId=2");
  const alert = page.getByTestId("task-attention");
  await expect(alert).toContainText("13,418 个对象失败");
  await expect(alert).toContainText("抽样的 1,000 条均为目标磁盘空间不足");
  await expect(
    alert.getByRole("button", { name: "导出未传清单" }),
  ).toBeEnabled();
  await page.screenshot({
    path: info.outputPath("detail.png"),
    animations: "disabled",
  });
  await page.getByRole("button", { name: label }).click();
  const dlg = page.getByRole("dialog", { name: /换目标补传/ });
  await dlg.getByLabel("目标目录").fill("/new");
  await dlg.getByLabel("上限 GiB").fill("-1");
  await expect(dlg.getByRole("button", { name: "预览分配" })).toBeDisabled();
  await dlg.getByLabel("上限 GiB").fill("0.5");
  await dlg.getByRole("button", { name: "预览分配" }).click();
  await expect(dlg.getByText(/8 个文件.*未分配/)).toBeVisible();
  await expect(dlg.getByRole("button", { name: /创建/ })).toBeDisabled();
  await dlg.getByRole("button", { name: "调整目标" }).click();
  await expect(dlg.getByLabel("目标目录")).toHaveValue("/new");
});
for (const [locale, action] of [
  ["zh-CN", label],
  ["en-US", "Retry elsewhere"],
  ["ja-JP", "別の転送先に再転送"],
]) {
  test("narrow recovery dialog fits " + locale, async ({ page }, info) => {
    await setup(page, locale);
    await page.setViewportSize({ width: 375, height: 760 });
    await page.goto("/tasks?taskId=2");
    await page.getByRole("button", { name: action }).click();
    const dialog = page.getByRole("dialog", { name: new RegExp(action) });
    await expect(dialog).toBeVisible();
    await dialog
      .getByRole("button", { name: /添加目标|Add destination|転送先を追加/ })
      .click();
    await expect(dialog.getByRole("group", { name: /1|2/ })).toHaveCount(2);
    expect(
      await dialog.evaluate((el) =>
        [
          el,
          ...el.querySelectorAll(".MuiDialogContent-root,fieldset[aria-label]"),
        ].every((n) => n.scrollWidth <= n.clientWidth + 1),
      ),
    ).toBe(true);
    const top = await dialog
      .getByRole("heading", { name: action })
      .boundingBox();
    const close = await dialog
      .getByRole("button", { name: /关闭|Close|閉じる/ })
      .boundingBox();
    expect(
      Math.abs(top!.y + top!.height / 2 - close!.y - close!.height / 2),
    ).toBeLessThan(2);
    const warn = dialog.getByRole("alert").last();
    await expect(warn).toBeInViewport({ ratio: 0.99 });
    await dialog.screenshot({
      path: info.outputPath("mobile-" + locale + ".png"),
      animations: "disabled",
    });
  });
}

test("recovery tasks never offer a full-bucket comparison or copy", async ({
  page,
}) => {
  await setup(page);
  const row = { ...first, inventoryManifestId: "c".repeat(64), recoveryOf: 1 };
  await page.route("**/api/master/status", (r) =>
    r.fulfill({ json: { tasks: [row], totalTasks: 1, success: true } }),
  );
  await page.route("**/api/master/tasks/2", (r) =>
    r.fulfill({ json: { data: row } }),
  );
  await page.goto("/tasks?taskId=2");
  await expect(page.getByRole("button", { name: label })).toBeVisible();
  await expect(page.getByText("比对源和目标", { exact: true })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "复制任务" })).toHaveCount(0);
});
