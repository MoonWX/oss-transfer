import { expect, test, type Page } from "@playwright/test";
import { mockApi, tasks } from "./fixtures";

const stopText = "已完成的对象会保留。继续任务时，未传完的对象将从头传输。";

async function openStop(page: Page, task: Record<string, unknown>) {
  await mockApi(page);
  await page.addInitScript(() =>
    localStorage.setItem("oss-transfer-refresh-seconds", "0"),
  );
  await page.route("**/api/master/status", (route) =>
    route.fulfill({ json: { tasks: [task] } }),
  );
  await page.route(`**/api/master/tasks/${task.taskIndex}`, (route) =>
    route.fulfill({ json: { success: true, data: task } }),
  );
  await page.goto(`/tasks?taskId=${task.taskIndex}`);
  await page.getByRole("button", { name: "停止任务", exact: true }).click();
  return page.getByRole("dialog", { name: "停止 1 个任务？", exact: true });
}

// A stop keeps completed objects but discards the bytes of objects in
// transfer; the confirmation must not promise that progress is kept.
test("the stop confirmation says objects in transfer start over and how much they sent", async ({
  page,
}) => {
  const dialog = await openStop(page, {
    ...tasks[0],
    status: "RUNNING",
    liveProgress: "LIVE",
    transferBasis: "TARGET",
    inFlightBytes: 3 * 2 ** 30,
    inFlightObjectCount: 12,
    inFlightObjectBytes: 3 * 2 ** 30,
  });
  await expect(dialog).toContainText(stopText);
  await expect(dialog.getByTestId("stop-in-flight")).toHaveText(
    "正在传输 12 个对象，已发送 3.2 GB。",
  );
  await expect(dialog).not.toContainText("保留已完成的对象与进度");
});

test("without a live sample the stop confirmation states the rule but no counts", async ({
  page,
}) => {
  const dialog = await openStop(page, {
    ...tasks[0],
    status: "RUNNING",
    liveProgress: "STALE",
    inFlightBytes: null,
  });
  await expect(dialog).toContainText(stopText);
  await expect(dialog.getByTestId("stop-in-flight")).toHaveCount(0);
});

for (const [locale, button, rule, count] of [
  [
    "en-US",
    "Stop task",
    "Completed objects are kept. Incomplete objects restart from the beginning when you resume.",
    "Transferring 1 object. 536.9 MB sent.",
  ],
  [
    "ja-JP",
    "タスクを停止",
    "再開時、未完了のオブジェクトは最初から転送し直します。",
    "1 個のオブジェクトを転送中です。536.9 MB を送信済みです。",
  ],
]) {
  test(`the stop confirmation reads correctly in ${locale}`, async ({
    page,
  }) => {
    await page.addInitScript(
      (value) => localStorage.setItem("oss-transfer-language", value),
      locale,
    );
    await mockApi(page);
    await page.addInitScript(() =>
      localStorage.setItem("oss-transfer-refresh-seconds", "0"),
    );
    const task = {
      ...tasks[0],
      status: "RUNNING",
      liveProgress: "LIVE",
      transferBasis: "TARGET",
      inFlightObjectCount: 1,
      inFlightObjectBytes: 512 * 2 ** 20,
    };
    await page.route("**/api/master/status", (route) =>
      route.fulfill({ json: { tasks: [task] } }),
    );
    await page.route(`**/api/master/tasks/${task.taskIndex}`, (route) =>
      route.fulfill({ json: { success: true, data: task } }),
    );
    await page.goto(`/tasks?taskId=${task.taskIndex}`);
    await page.getByRole("button", { name: button, exact: true }).click();
    const dialog = page.getByRole("dialog");
    await expect(dialog).toContainText(rule);
    await expect(dialog).toContainText(count);
  });
}

for (const basis of ["SOURCE", "MIXED", undefined]) {
  test(`stopping a task does not claim source reads were sent (${basis ?? "unknown"})`, async ({
    page,
  }) => {
    const dialog = await openStop(page, {
      ...tasks[0],
      status: "RUNNING",
      liveProgress: "LIVE",
      transferBasis: basis,
      inFlightObjectCount: 2,
      inFlightObjectBytes: 512 * 2 ** 20,
    });
    await expect(dialog.getByTestId("stop-in-flight")).toHaveText(
      "正在传输 2 个对象，节点上报进度为 536.9 MB。",
    );
  });
}
