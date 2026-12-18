import { expect, test } from "@playwright/test";
import { mockApi } from "./fixtures";

// "Failed objects" is described as transfers between object storages, next to
// a separate "Local transfer failures" tab. Its records, task picker and
// cleanup therefore ask for OSS_TO_OSS only, so a local failure is neither
// counted on both tabs nor cleared from the wrong one.
test("the failed-objects tab lists only transfers between object storages", async ({
  page,
}) => {
  const requests = await mockApi(page);
  const catalogs: URLSearchParams[] = [];
  await page.route("**/api/master/exceptions/tasks?**", (route) => {
    catalogs.push(new URL(route.request().url()).searchParams);
    return route.fulfill({
      json: { data: { items: [{ taskIndex: 41 }], hasMore: false } },
    });
  });
  await page.goto("/exceptions");
  await expect(
    page.getByRole("tab", { name: "失败对象", selected: true }),
  ).toBeVisible();
  await expect
    .poll(() => requests.filter((item) => item.path === "/api/master/failed"))
    .not.toHaveLength(0);
  for (const item of requests.filter(
    (request) => request.path === "/api/master/failed",
  ))
    expect(item.body.direction).toBe("OSS_TO_OSS");
  await page.getByRole("combobox", { name: "所属任务", exact: true }).click();
  await expect(
    page.getByRole("option", { name: "任务 #41", exact: true }),
  ).toBeVisible();
  expect(catalogs.at(-1)?.get("type")).toBe("failed");
  expect(catalogs.at(-1)?.get("direction")).toBe("OSS_TO_OSS");

  // The local tab keeps both local directions.
  await page.keyboard.press("Escape");
  await page.getByRole("tab", { name: "本地迁移失败" }).click();
  await expect
    .poll(() =>
      requests.filter((item) =>
        item.path.startsWith("/api/master/local-transfers/failures"),
      ),
    )
    .not.toHaveLength(0);
  for (const item of requests.filter((request) =>
    request.path.startsWith("/api/master/local-transfers/failures"),
  ))
    expect(new URL(item.path, "http://x").searchParams.has("direction")).toBe(
      false,
    );
});

test("empty results omit dead controls but keep a warning and cleanup outside the filter", async ({
  page,
}) => {
  await mockApi(page);
  await page.setViewportSize({ width: 320, height: 760 });
  let clearableCount = 0;
  await page.route("**/api/master/failed", (route) =>
    route.fulfill({
      json: {
        success: true,
        failedKeys: { "10.0.1.12": [], "10.0.1.12Count": 0 },
        clearableCount,
        queriedWorkers: ["10.0.1.12"],
        complete: clearableCount === 0,
      },
    }),
  );
  await page.goto("/exceptions");
  const records = page.getByRole("region", { name: "失败对象" });
  await expect(
    records.getByRole("heading", { name: "暂无匹配记录" }),
  ).toBeVisible();
  await expect(records).toHaveText("暂无匹配记录");
  await expect(records.getByRole("button")).toHaveCount(0);
  await expect(records.getByRole("navigation")).toHaveCount(0);
  clearableCount = 3;
  await page.getByRole("button", { name: "刷新", exact: true }).click();
  await expect(
    page.getByRole("alert").filter({ hasText: "当前结果不完整" }),
  ).toBeVisible();
  await expect(
    records.getByRole("button", { name: "清理已处理记录" }),
  ).toBeEnabled();
  await expect(
    records.getByRole("button", { name: "导出已加载记录" }),
  ).toHaveCount(0);
  await expect(records.getByRole("navigation")).toHaveCount(0);
});

// The local report covers every local task, whether or not it is complete,
// and the Master refuses it while any of them runs. Its button names that
// scope instead of a "full report", and the caption says when it can be
// exported and where completeness is recorded.
test("the local report button names its scope, not completeness", async ({
  page,
}) => {
  await mockApi(page);
  await page.goto("/exceptions?type=local");
  await expect(
    page.getByRole("button", { name: "导出全部本地任务报告", exact: true }),
  ).toBeVisible();
  await expect(
    page.getByText("dataset/part-018.bin", { exact: true }),
  ).toBeVisible();
  await expect(page.getByRole("table")).not.toContainText("— → —");
  const actions = page.getByRole("region", { name: "任务操作" });
  const task = actions.getByRole("link", { name: "任务 #1046", exact: true });
  await expect(task).toHaveAttribute("href", "/tasks?taskId=1046");
  await expect(actions.getByRole("link")).toHaveCount(1);
  await expect(page.getByRole("button", { name: /完整迁移报告/ })).toHaveCount(
    0,
  );
  await expect(
    page.getByText(
      "报告包含全部本地任务，不受筛选影响。全部结束或停止后可导出，超过 1 万个请按任务导出。",
      { exact: true },
    ),
  ).toBeVisible();
  const metadata = page.getByText(
    "查看 report-metadata.json 的 complete 字段。报告不完整时，文件会列出原因，例如节点不可达或仍有对象未处理。",
    { exact: true },
  );
  await expect(metadata).toBeHidden();
  await page.getByText("检查报告完整性", { exact: true }).click();
  await expect(metadata).toBeVisible();
});

test("local exports and cleanup stay together and unavailable status stays by the task", async ({
  page,
}) => {
  await mockApi(page);
  await page.addInitScript(() =>
    localStorage.setItem("oss-transfer-language", "en-US"),
  );
  await page.setViewportSize({ width: 768, height: 1000 });
  await page.goto("/exceptions?type=local");
  const records = page.getByRole("region", { name: "Local transfer failures" });
  const tools = records.getByRole("button", {
    name: /^(Export current page|Report for all local tasks|Clear resolved records)$/,
  });
  await expect(tools).toHaveCount(3);
  const task = records.getByRole("region", { name: "Task actions" });
  const status = task.getByRole("button", { name: "Status unavailable" });
  await expect(status).toBeDisabled();
  await page.evaluate(() => document.fonts.ready.then(() => true));
  const positions = () =>
    tools.evaluateAll((items) =>
      items.map((item) => {
        const { x, y, width, height } = item.getBoundingClientRect();
        return { x, center: y + height / 2, width };
      }),
    );
  const tablet = await positions();
  for (const item of tablet)
    expect(Math.abs(item.center - tablet[0].center)).toBeLessThan(2);

  await page.setViewportSize({ width: 320, height: 850 });
  const mobile = await positions();
  for (const item of mobile) {
    expect(item.x).toBe(mobile[0].x);
    expect(item.width).toBe(mobile[0].width);
  }
  const link = await task
    .getByRole("link", { name: "Task #1046" })
    .boundingBox();
  const state = await status.boundingBox();
  expect(link).toBeTruthy();
  expect(state).toBeTruthy();
  expect(state!.y).toBeLessThan(link!.y + link!.height);
  expect(state!.x).toBeGreaterThanOrEqual(link!.x + link!.width);
});

test("an empty local filter still offers the report for all tasks", async ({
  page,
}) => {
  await mockApi(page);
  await page.route("**/api/master/local-transfers/failures?**", (route) =>
    route.fulfill({ json: { success: true, data: { total: 0, items: [] } } }),
  );
  await page.goto("/exceptions?type=local");
  const local = page.getByRole("region", { name: "本地迁移失败" });
  await expect(
    local.getByRole("heading", { name: "暂无匹配记录" }),
  ).toBeVisible();
  await expect(local.getByRole("navigation")).toHaveCount(0);
  await expect(local.getByRole("button", { name: "导出当前页" })).toHaveCount(
    0,
  );
  await expect(
    local.getByRole("button", { name: "导出全部本地任务报告" }),
  ).toBeEnabled();
});
