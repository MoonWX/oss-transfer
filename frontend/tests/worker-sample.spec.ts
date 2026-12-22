import { expect, test } from "@playwright/test";
import { advanceUntilVisible, installPausedClock } from "./clock";
import { mockApi } from "./fixtures";

test("registry polls never extend the lifetime of a stalled worker sample", async ({
  page,
}) => {
  await installPausedClock(page);
  await mockApi(page);
  await page.addInitScript(() =>
    localStorage.setItem("oss-transfer-refresh-seconds", "10"),
  );
  let release!: () => void;
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  let held = false;
  let alias = "原节点";
  await page.route("**/api/master/nodes", (r) =>
    r.fulfill({
      json: {
        success: true,
        data: {
          nodes: [
            { address: "agent.one", label: alias, agent: true, online: true },
          ],
          port: 1685,
        },
      },
    }),
  );
  await page.route("**/api/master/worker-status", async (r) => {
    const delayed = held;
    if (delayed) await gate;
    await r.fulfill({
      json: {
        success: true,
        workers: {
          "agent.one": {
            success: true,
            rateLimit: {
              put: {
                currentQps: delayed ? 31 : 24,
                limitQps: 80,
                manualLimitQps: 100,
                state: "RECOVERING",
              },
            },
          },
        },
      },
    });
  });
  const put = page.getByTestId("rate-agent.one-put");
  const recovering = put.getByText("逐步恢复", { exact: true }).first();
  try {
    await page.goto("/nodes");
    await advanceUntilVisible(page, recovering);
    held = true;
    alias = "新节点";
    await page.clock.runFor(20_000);
    await expect(
      page.getByRole("region", { name: "执行节点 新节点", exact: true }),
    ).toBeVisible();
    await expect(recovering).toBeVisible();
    await page.clock.runFor(12_000);
    await expect(put.getByText("状态待确认", { exact: true })).toBeVisible();
    await expect(put.getByRole("progressbar")).toHaveCount(0);
  } finally {
    release();
  }
  await expect(put.getByText("31 次/秒", { exact: true })).toBeVisible();
  await expect(recovering).toBeVisible();
});

test("a disconnected Agent cannot expose old rate samples or editable concurrency", async ({
  page,
}) => {
  await mockApi(page);
  const writes: object[] = [];
  await page.route("**/api/master/nodes**", (r) => {
    if (r.request().method() === "PUT") writes.push(r.request().postDataJSON());
    return r.fulfill({
      json: {
        success: true,
        data: {
          nodes: [
            { address: "agent.one", label: "Blue", agent: true, online: false },
          ],
          port: 1685,
        },
      },
    });
  });
  await page.route("**/api/master/worker-status", (r) =>
    r.fulfill({
      json: {
        success: true,
        workers: {
          "agent.one": {
            success: true,
            executionStatus: { maxConcurrentChildren: 4, objectsPerChild: 6 },
            rateLimit: { put: { currentQps: 190, limitQps: 530 } },
          },
        },
      },
    }),
  );
  await page.goto("/nodes");
  const card = page.getByRole("region", { name: "执行节点 Blue", exact: true });
  await expect(card.getByText("离线", { exact: true })).toBeVisible();
  await expect(
    card.getByText("节点离线，重新连接后显示运行状态。"),
  ).toBeVisible();
  await expect(card.getByTestId("rate-agent.one-put")).toHaveCount(0);
  await card.getByRole("button", { name: "编辑节点", exact: true }).click();
  const editor = page.getByRole("dialog", { name: "编辑节点", exact: true });
  await expect(editor.getByText("节点离线时无法调整并发。")).toBeVisible();
  await expect(editor.getByRole("spinbutton")).toHaveCount(0);
  await editor.getByLabel("节点名称").fill("Green");
  await editor.getByRole("button", { name: "保存节点" }).click();
  await expect(editor).toBeHidden();
  expect(writes).toEqual([{ address: "agent.one", label: "Green" }]);
});
