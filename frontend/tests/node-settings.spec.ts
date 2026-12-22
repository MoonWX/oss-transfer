import { expect, test, type Page } from "@playwright/test";
import { mockApi } from "./fixtures";

async function fixture(page: Page) {
  await mockApi(page);
  await page.addInitScript(() =>
    localStorage.setItem("oss-transfer-refresh-seconds", "1"),
  );
  let reachable = true;
  let children = 32;
  let objects = 4;
  const roots = ["/mnt/data", "C:\\Archive"];
  const writes: Record<string, unknown>[] = [];
  await page.route("**/api/master/nodes**", async (route) => {
    if (route.request().method() === "PUT") {
      const body = route.request().postDataJSON();
      writes.push(body);
      if (body.maxConcurrentChildren !== undefined)
        children = body.maxConcurrentChildren;
      if (body.objectsPerChild !== undefined) objects = body.objectsPerChild;
    }
    await route.fulfill({
      json: {
        success: true,
        data: {
          nodes: [
            {
              address: "storage-node",
              label: "Storage",
              agent: true,
              online: reachable,
            },
          ],
          port: 1685,
        },
      },
    });
  });
  await page.route("**/api/master/worker-status", (route) =>
    route.fulfill({
      json: {
        success: true,
        workers: {
          "storage-node": reachable
            ? {
                success: true,
                executionStatus: {
                  activeScans: 1,
                  maxConcurrentScans: 2,
                  activeChildren: 4,
                  maxConcurrentChildren: children,
                  objectsPerChild: objects,
                  unfinishedChildren: 80,
                  maxUnfinishedChildren: 1024,
                },
                localStorage: { advertisedLocalRoots: roots },
              }
            : { success: false, message: "Agent disconnected" },
        },
      },
    }),
  );
  return {
    writes,
    offline: () => {
      reachable = false;
    },
  };
}

test("node workload remains visible and renaming preserves legacy directory settings", async ({
  page,
}) => {
  const state = await fixture(page);
  await page.goto("/nodes");
  const region = page.getByRole("region", {
    name: "执行节点 Storage",
    exact: true,
  });
  await expect(region.getByText("80 / 1,024", { exact: true })).toBeVisible();
  for (const label of ["扫描并发", "子任务并发", "未完成子任务"]) {
    await expect(
      region.getByRole("progressbar", { name: label, exact: true }),
    ).toBeVisible();
  }
  await expect(region.getByText("队列占用", { exact: true })).toHaveCount(0);
  await expect(region.getByRole("progressbar")).toHaveCount(3);
  await region.getByRole("button", { name: "编辑节点", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "编辑节点", exact: true });
  await expect(
    dialog.getByRole("textbox", { name: "节点标识", exact: true }),
  ).toHaveCount(0);
  await expect(dialog.getByLabel("本地根目录", { exact: true })).toHaveCount(0);
  await dialog.getByLabel("节点名称", { exact: true }).fill("Archive");
  await dialog.getByRole("button", { name: "保存节点", exact: true }).click();
  await expect(dialog).toBeHidden();
  expect(state.writes[0]).toEqual({
    address: "storage-node",
    label: "Archive",
  });
  await expect(region.getByText("本地根目录", { exact: true })).toHaveCount(0);
  await expect(region.getByText("/mnt/data", { exact: true })).toHaveCount(0);
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(region.getByText("80 / 1,024", { exact: true })).toBeVisible();
  expect(
    await page.evaluate(() => document.documentElement.scrollWidth),
  ).toBeLessThanOrEqual(390);
});

test("renaming and unavailable-node editing do not send an empty root replacement", async ({
  page,
}) => {
  const state = await fixture(page);
  await page.goto("/nodes");
  const edit = page.getByRole("button", { name: "编辑节点", exact: true });
  await edit.click();
  let dialog = page.getByRole("dialog", { name: "编辑节点", exact: true });
  await dialog.getByLabel("节点名称", { exact: true }).fill("Renamed");
  await dialog.getByRole("button", { name: "保存节点", exact: true }).click();
  await expect(dialog).toBeHidden();
  expect(state.writes[0]).toEqual({
    address: "storage-node",
    label: "Renamed",
  });
  state.offline();
  await expect(
    page.getByText("节点离线，重新连接后显示运行状态。", { exact: true }),
  ).toBeVisible();
  await edit.click();
  dialog = page.getByRole("dialog", { name: "编辑节点", exact: true });
  await expect(dialog.getByLabel("本地根目录", { exact: true })).toHaveCount(0);
  await dialog.getByLabel("节点名称", { exact: true }).fill("Offline name");
  await dialog.getByRole("button", { name: "保存节点", exact: true }).click();
  await expect(dialog).toBeHidden();
  expect(state.writes[1]).toEqual({
    address: "storage-node",
    label: "Offline name",
  });
});

test("disconnecting while editing blocks stale concurrency changes", async ({
  page,
}) => {
  const state = await fixture(page);
  await page.goto("/nodes");
  await expect(page.getByText("4 / 32", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "编辑节点", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "编辑节点", exact: true });
  await dialog
    .getByRole("spinbutton", { name: "子任务并发", exact: true })
    .fill("16");
  state.offline();
  await expect(dialog.getByText("节点离线时无法调整并发。")).toBeVisible();
  await expect(dialog.getByRole("spinbutton")).toHaveCount(0);
  await expect(dialog.getByRole("button", { name: "保存节点" })).toBeDisabled();
  expect(state.writes).toEqual([]);
});

test("node concurrency applies through the settings dialog and is retained when reopened", async ({
  page,
}) => {
  const state = await fixture(page);
  await page.goto("/nodes");
  await page.getByRole("button", { name: "编辑节点", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "编辑节点", exact: true });
  await expect(
    dialog.getByRole("spinbutton", { name: "子任务并发", exact: true }),
  ).toHaveValue("32");
  await expect(
    dialog.getByRole("spinbutton", {
      name: "每个子任务的对象并发",
      exact: true,
    }),
  ).toHaveValue("4");
  await dialog
    .getByRole("spinbutton", { name: "子任务并发", exact: true })
    .fill("12");
  await dialog
    .getByRole("spinbutton", { name: "每个子任务的对象并发", exact: true })
    .fill("6");
  await dialog.getByRole("button", { name: "保存节点", exact: true }).click();
  await expect(dialog).toBeHidden();
  expect(state.writes).toEqual([
    {
      address: "storage-node",
      label: "Storage",
      maxConcurrentChildren: 12,
      objectsPerChild: 6,
    },
  ]);
  await expect(page.getByText("4 / 12", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "编辑节点", exact: true }).click();
  await expect(
    dialog.getByRole("spinbutton", { name: "子任务并发", exact: true }),
  ).toHaveValue("12");
  await expect(
    dialog.getByRole("spinbutton", {
      name: "每个子任务的对象并发",
      exact: true,
    }),
  ).toHaveValue("6");
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(
    dialog.getByRole("spinbutton", {
      name: "每个子任务的对象并发",
      exact: true,
    }),
  ).toBeVisible();
  expect(
    await page.evaluate(() => document.documentElement.scrollWidth),
  ).toBeLessThanOrEqual(390);
});

test("out-of-range concurrency stays in the editor without submitting", async ({
  page,
}) => {
  const state = await fixture(page);
  await page.goto("/nodes");
  await page.getByRole("button", { name: "编辑节点", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "编辑节点", exact: true });
  await dialog
    .getByRole("spinbutton", { name: "子任务并发", exact: true })
    .fill("256");
  await dialog
    .getByRole("spinbutton", { name: "每个子任务的对象并发", exact: true })
    .fill("65");
  await dialog.getByRole("button", { name: "保存节点", exact: true }).click();
  await expect(dialog.getByRole("alert")).toContainText(
    "子任务并发为 1–256，对象并发为 1–64。",
  );
  expect(state.writes).toEqual([]);
});

test("a concurrency the node refuses keeps the editor open with the reason", async ({
  page,
}) => {
  const state = await fixture(page);
  const reason =
    "此节点的打开文件数上限最多支持 2048 个对象同时传输，请先调高该上限";
  await page.route("**/api/master/nodes/storage-node", async (route) => {
    if (route.request().method() !== "PUT") return route.fallback();
    state.writes.push(route.request().postDataJSON());
    await route.fulfill({
      status: 409,
      json: { success: false, message: reason },
    });
  });
  await page.goto("/nodes");
  await page.getByRole("button", { name: "编辑节点", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "编辑节点", exact: true });
  await dialog
    .getByRole("spinbutton", { name: "子任务并发", exact: true })
    .fill("256");
  await dialog
    .getByRole("spinbutton", { name: "每个子任务的对象并发", exact: true })
    .fill("64");
  await dialog.getByRole("button", { name: "保存节点", exact: true }).click();
  await expect(dialog.getByRole("alert")).toHaveText(reason);
  await expect(dialog).toBeVisible();
  expect(state.writes).toHaveLength(1);
});

const scanHelp = "扫描并发 1–16，默认 2。使用 NFS 时，调高并发可能拖慢传输。";
const scanLowering = "正在运行的扫描会继续，低于新上限后才启动新扫描。";
const scanFixed = "当前 Agent 的扫描并发固定为 2，升级后可修改。";
const scanOverLimit = "扫描数已超过新上限，降至上限以下后再启动新扫描。";

/** One Agent whose scan concurrency the console may edit when protocol is set. */
async function scanFixture(
  page: Page,
  options: {
    protocol?: number;
    active?: number;
    scans?: number;
    finalizations?: number;
    adaptive?: boolean;
  } = {},
) {
  await mockApi(page);
  await page.addInitScript(() =>
    localStorage.setItem("oss-transfer-refresh-seconds", "1"),
  );
  let scans = options.scans ?? 2;
  let finalizations = options.finalizations;
  let adaptive = options.adaptive;
  const writes: Record<string, unknown>[] = [];
  await page.route("**/api/master/nodes**", async (route) => {
    if (route.request().method() === "PUT") {
      const body = route.request().postDataJSON();
      writes.push(body);
      if (body.maxConcurrentScans !== undefined)
        scans = body.maxConcurrentScans;
      if (body.maxConcurrentFinalizations !== undefined)
        finalizations = body.maxConcurrentFinalizations;
      if (body.adaptiveConcurrency !== undefined)
        adaptive = body.adaptiveConcurrency;
    }
    await route.fulfill({
      json: {
        success: true,
        data: {
          nodes: [
            {
              address: "storage-node",
              label: "Storage",
              agent: true,
              online: true,
            },
          ],
          port: 1685,
        },
      },
    });
  });
  await page.route("**/api/master/worker-status", (route) =>
    route.fulfill({
      json: {
        success: true,
        workers: {
          "storage-node": {
            success: true,
            executionStatus: {
              activeScans: options.active ?? 1,
              maxConcurrentScans: scans,
              activeChildren: 4,
              maxConcurrentChildren: 32,
              objectsPerChild: 4,
              unfinishedChildren: 80,
              maxUnfinishedChildren: 1024,
              ...(options.protocol === undefined
                ? {}
                : { scanConcurrencyProtocol: options.protocol }),
              ...(adaptive === undefined
                ? {}
                : {
                    adaptiveConcurrencyProtocol: 1,
                    adaptiveConcurrency: adaptive,
                    activeTransfers: 15,
                    transferLimit: adaptive ? 16 : 128,
                  }),
              ...(finalizations === undefined
                ? {}
                : {
                    finalizationConcurrencyProtocol: 1,
                    finalizationConcurrency: finalizations,
                    maxConcurrentFinalizations: finalizations || 64,
                  }),
            },
          },
        },
      },
    }),
  );
  return { writes };
}

test("adaptive concurrency shows the live limit and preserves manual settings", async ({
  page,
}) => {
  const identity = { address: "storage-node", label: "Storage" };
  const state = await scanFixture(page, {
    protocol: 1,
    finalizations: 9,
    adaptive: false,
  });
  await page.goto("/nodes");
  const edit = page.getByRole("button", { name: "编辑节点", exact: true });
  const dialog = page.getByRole("dialog", { name: "编辑节点", exact: true });
  const save = dialog.getByRole("button", { name: "保存节点", exact: true });
  const adaptive = dialog.getByRole("button", { name: "自适应", exact: true });
  const manual = dialog.getByRole("button", { name: "手动", exact: true });
  const load = page.getByRole("progressbar", { name: "传输并发 · 自适应" });
  await edit.click();
  await expect(manual).toHaveAttribute("aria-pressed", "true");
  await adaptive.click();
  await adaptive.click();
  await expect(adaptive).toHaveAttribute("aria-pressed", "true");
  await expect(dialog.getByText("最多 128 个对象")).toBeVisible();
  const objects = dialog.getByRole("spinbutton", {
    name: "每个子任务的对象并发",
  });
  await objects.fill("8");
  await expect(dialog.getByText("最多 256 个对象")).toBeVisible();
  await objects.fill("4");
  await save.click();
  await expect(load).toBeVisible();
  await expect(page.getByText("15 / 16", { exact: true })).toBeVisible();
  expect(state.writes).toEqual([{ ...identity, adaptiveConcurrency: true }]);
  await edit.click();
  await expect(adaptive).toHaveAttribute("aria-pressed", "true");
  await expect(
    dialog.getByRole("spinbutton", { name: "节点确认并发" }),
  ).toHaveValue("9");
  await expect(objects).toHaveValue("4");
  await manual.click();
  await expect(dialog.getByText("最多 128 个对象")).toBeHidden();
  await save.click();
  await expect(dialog).toBeHidden();
  await expect(load).toHaveCount(0);
  expect(state.writes[1]).toEqual({ ...identity, adaptiveConcurrency: false });
});

test("node finalization concurrency keeps automatic mode separate from its effective limit", async ({
  page,
}) => {
  const state = await scanFixture(page, { protocol: 1, finalizations: 0 });
  await page.goto("/nodes");
  const edit = page.getByRole("button", { name: "编辑节点", exact: true });
  const dialog = page.getByRole("dialog", { name: "编辑节点", exact: true });
  const limit = dialog.getByRole("spinbutton", { name: "节点确认并发" });
  const save = dialog.getByRole("button", { name: "保存节点", exact: true });
  await edit.click();
  await expect(dialog.getByRole("group", { name: "传输并发" })).toHaveCount(0);
  await expect(limit).toHaveValue("");
  await expect(limit).toHaveAttribute("placeholder", "自动（64）");
  await expect(dialog.getByText(/确认名额已满/)).toBeVisible();
  for (const invalid of ["-1", "0", "1.5", "129"]) {
    await limit.fill(invalid);
    await save.click();
    await expect(dialog.getByText(/确认并发须为/)).toBeVisible();
    expect(state.writes).toHaveLength(0);
  }
  await limit.fill("12");
  await save.click();
  await expect(dialog).toBeHidden();
  const identity = { address: "storage-node", label: "Storage" };
  expect(state.writes).toEqual([
    { ...identity, maxConcurrentFinalizations: 12 },
  ]);
  await edit.click();
  await expect(limit).toHaveValue("12");
  await limit.press("End");
  await limit.press("e");
  await save.click();
  await expect(dialog.getByText(/确认并发须为/)).toBeVisible();
  expect(state.writes).toHaveLength(1);
  await limit.fill("12");
  await limit.fill("");
  await save.click();
  await expect(dialog).toBeHidden();
  expect(state.writes[1]).toEqual({
    ...identity,
    maxConcurrentFinalizations: 0,
  });
  await edit.click();
  await expect(limit).toHaveValue("");
  await save.click();
  await expect(dialog).toBeHidden();
  expect(state.writes[2]).toEqual(identity);
});

test("scan concurrency is saved on its own and explains lowering", async ({
  page,
}) => {
  const state = await scanFixture(page, { protocol: 1 });
  await page.goto("/nodes");
  const region = page.getByRole("region", {
    name: "执行节点 Storage",
    exact: true,
  });
  await expect(region.getByText("1 / 2", { exact: true })).toBeVisible();
  await expect(page.getByText(scanOverLimit, { exact: true })).toHaveCount(0);
  await region.getByRole("button", { name: "编辑节点", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "编辑节点", exact: true });
  const field = dialog.getByRole("spinbutton", {
    name: "扫描并发",
    exact: true,
  });
  await expect(field).toHaveValue("2");
  await expect(field).toBeEditable();
  await expect(
    dialog.getByRole("spinbutton", { name: "节点确认并发" }),
  ).toHaveCount(0);
  await expect(dialog.getByText(scanHelp, { exact: true })).toBeVisible();
  const summary = dialog.getByText("扫描资源占用", { exact: true });
  const detail = dialog.getByText(/16 个清单 HEAD 请求/);
  await expect(detail).toBeHidden();
  await summary.press("Enter");
  await expect(detail).toBeVisible();
  await summary.press("Space");
  await expect(detail).toBeHidden();
  await expect(dialog.getByText(scanFixed, { exact: true })).toHaveCount(0);
  await field.fill("6");
  await expect(dialog.getByText(scanLowering, { exact: true })).toHaveCount(0);
  await dialog.getByRole("button", { name: "保存节点", exact: true }).click();
  await expect(dialog).toBeHidden();
  expect(state.writes).toEqual([
    { address: "storage-node", label: "Storage", maxConcurrentScans: 6 },
  ]);
  await expect(region.getByText("1 / 6", { exact: true })).toBeVisible();
  await region.getByRole("button", { name: "编辑节点", exact: true }).click();
  await expect(field).toHaveValue("6");
  await field.fill("1");
  await expect(dialog.getByText(scanLowering, { exact: true })).toBeVisible();
  await dialog.getByRole("button", { name: "保存节点", exact: true }).click();
  await expect(dialog).toBeHidden();
  expect(state.writes[1]).toEqual({
    address: "storage-node",
    label: "Storage",
    maxConcurrentScans: 1,
  });
  // A rename leaves the scan concurrency out of the change.
  await region.getByRole("button", { name: "编辑节点", exact: true }).click();
  await dialog.getByLabel("节点名称", { exact: true }).fill("Archive");
  await dialog.getByRole("button", { name: "保存节点", exact: true }).click();
  await expect(dialog).toBeHidden();
  expect(state.writes[2]).toEqual({
    address: "storage-node",
    label: "Archive",
  });
});

test("invalid scan concurrency stays in the editor without submitting", async ({
  page,
}) => {
  const state = await scanFixture(page, { protocol: 1 });
  await page.goto("/nodes");
  await page.getByRole("button", { name: "编辑节点", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "编辑节点", exact: true });
  const field = dialog.getByRole("spinbutton", {
    name: "扫描并发",
    exact: true,
  });
  for (const value of ["0", "17", "2.5", ""]) {
    await field.fill(value);
    await dialog.getByRole("button", { name: "保存节点", exact: true }).click();
    await expect(dialog.getByRole("alert")).toHaveText(
      "扫描并发必须是 1–16 的整数。",
    );
  }
  expect(state.writes).toEqual([]);
  // The subtask product limit does not count the scans.
  await field.fill("16");
  await dialog
    .getByRole("spinbutton", { name: "子任务并发", exact: true })
    .fill("256");
  await dialog.getByRole("button", { name: "保存节点", exact: true }).click();
  await expect(dialog).toBeHidden();
  expect(state.writes).toEqual([
    {
      address: "storage-node",
      label: "Storage",
      maxConcurrentChildren: 256,
      objectsPerChild: 4,
      maxConcurrentScans: 16,
    },
  ]);
});

test("an older Agent shows its fixed scan concurrency read-only", async ({
  page,
}) => {
  const state = await scanFixture(page);
  await page.goto("/nodes");
  await page.getByRole("button", { name: "编辑节点", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "编辑节点", exact: true });
  const field = dialog.getByRole("spinbutton", {
    name: "扫描并发",
    exact: true,
  });
  await expect(field).toHaveValue("2");
  await expect(field).not.toBeEditable();
  await expect(dialog.getByText(scanFixed, { exact: true })).toBeVisible();
  await expect(dialog.getByText(scanHelp, { exact: true })).toHaveCount(0);
  await dialog.getByLabel("节点名称", { exact: true }).fill("Archive");
  await dialog.getByRole("button", { name: "保存节点", exact: true }).click();
  await expect(dialog).toBeHidden();
  expect(state.writes).toEqual([{ address: "storage-node", label: "Archive" }]);
});

test("a node running more scans than its lowered limit says what happens", async ({
  page,
}) => {
  await scanFixture(page, { protocol: 1, active: 3, scans: 1 });
  await page.goto("/nodes");
  const region = page.getByRole("region", {
    name: "执行节点 Storage",
    exact: true,
  });
  await expect(region.getByText("3 / 1", { exact: true })).toBeVisible();
  await expect(region.getByText(scanOverLimit, { exact: true })).toBeVisible();
});

test.describe("scan concurrency in English", () => {
  test.use({ locale: "en-US" });
  test("the field, its help and its checks are translated", async ({
    page,
  }) => {
    const state = await scanFixture(page, { protocol: 1, scans: 4 });
    await page.goto("/nodes");
    await page.getByRole("button", { name: "Edit node", exact: true }).click();
    const dialog = page.getByRole("dialog", { name: "Edit node", exact: true });
    const field = dialog.getByRole("spinbutton", {
      name: "Scan concurrency",
      exact: true,
    });
    await expect(field).toHaveValue("4");
    await expect(
      dialog.getByText(
        "Run 1–16 scans at once (default 2). More scans can slow down transfers on NFS.",
        { exact: true },
      ),
    ).toBeVisible();
    await field.fill("3");
    await expect(
      dialog.getByText(
        "Active scans continue. New scans start once the active count falls below the new limit.",
        { exact: true },
      ),
    ).toBeVisible();
    await field.fill("20");
    await dialog
      .getByRole("button", { name: "Save node", exact: true })
      .click();
    await expect(dialog.getByRole("alert")).toHaveText(
      "Scan concurrency must be a whole number from 1 to 16.",
    );
    expect(state.writes).toEqual([]);
  });
});

test.describe("scan concurrency in Japanese", () => {
  test.use({ locale: "ja-JP" });
  test("an older Agent and an over-limit node are explained", async ({
    page,
  }) => {
    await scanFixture(page, { active: 3, scans: 2 });
    await page.goto("/nodes");
    await expect(
      page.getByText(
        "実行中のスキャン数が新しい上限を超えています。上限を下回ると次のスキャンを開始します。",
        { exact: true },
      ),
    ).toBeVisible();
    await page
      .getByRole("button", { name: "ノードを編集", exact: true })
      .click();
    const dialog = page.getByRole("dialog", {
      name: "ノードを編集",
      exact: true,
    });
    await expect(
      dialog.getByRole("spinbutton", { name: "スキャン並列数", exact: true }),
    ).not.toBeEditable();
    await expect(
      dialog.getByText(
        "この Agent のスキャン並列数は 2 に固定されています。変更するにはアップグレードしてください。",
        { exact: true },
      ),
    ).toBeVisible();
  });
});
