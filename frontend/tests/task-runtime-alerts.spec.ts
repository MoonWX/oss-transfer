import { expect, test, type Locator, type Page } from "@playwright/test";
import { mockApi, tasks } from "./fixtures";
import { advanceUntilVisible, installPausedClock } from "./clock";
import { runtimeMessageRules } from "../src/lib/runtimeMessages";
import { buildCatalog } from "../src/locales/index.ts";

type Json = Record<string, any>;

const RETIRED = "this node is permanently retired from the parent task";
const LEASE =
  "Waiting for the execution lease of unavailable node scanner (10.0.1.12) to expire";
const SCANNER =
  "Waiting for scanning node scanner (10.0.1.12) to reconnect; existing child tasks remain assigned to their original nodes";
const OLD_LEASE = "Waiting for an unavailable node's execution lease to expire";
// What the runtime records when a task's shared directory is not what it was.
const SKIP_UPGRADE =
  "Upgrade Agent planned-b (10.0.1.13) to run a task whose shared directory check was skipped";
const NOT_SAME_SOURCE =
  "Agent planned-b (10.0.1.13) does not expose the same source directory: context deadline exceeded";

/**
 * The task detail polls /api/master/status every second on a paused clock.
 * `row(n)` describes task #1048 in the n-th response; every response carries
 * its number as the storage ID, so a test knows which one is on screen.
 */
async function setup(
  page: Page,
  row: (n: number) => Json,
  refresh = "1",
  routes?: () => Promise<void>,
) {
  await installPausedClock(page);
  await page.addInitScript(
    (seconds) => localStorage.setItem("oss-transfer-refresh-seconds", seconds),
    refresh,
  );
  await mockApi(page);
  let responses = 0;
  await page.route("**/api/master/status", (route) => {
    const n = ++responses;
    return route.fulfill({
      json: {
        success: true,
        totalTasks: tasks.length,
        tasks: tasks.map((task) =>
          task.taskIndex === 1048
            ? { ...task, storageId: `snapshot-${n}`, ...row(n) }
            : task,
        ),
      },
    });
  });
  await routes?.();
  await page.goto("/tasks?taskId=1048");
  return { responses: () => responses };
}

/** Advance to a new response and wait for the latest snapshot to render. */
async function nextRefresh(
  page: Page,
  responses: () => number,
  marker = (n: number) => page.getByText(`snapshot-${n}`, { exact: true }),
) {
  const target = responses() + 1;
  await expect
    .poll(async () => {
      if (responses() < target) await page.clock.runFor(250);
      // A second mount can supersede the first response before it renders.
      // Keep the clock paused once a request arrives and follow its replacement.
      const n = responses();
      return n >= target && (await marker(n).isVisible()) && responses() === n;
    })
    .toBe(true);
}

const alert = (page: Page) => page.getByTestId("task-runtime-alert");

/** Advances the paused clock one second at a time until the target shows. */
async function secondsUntilVisible(page: Page, target: Locator, limit = 20) {
  for (let second = 0; second < limit; second++) {
    if (await target.isVisible()) return second;
    await page.clock.runFor(1000);
  }
  await expect(target).toBeVisible();
  return limit;
}

test("a runtime error from a single refresh never flashes", async ({
  page,
}) => {
  const { responses } = await setup(page, (n) =>
    n === 4 ? { errorMessage: RETIRED } : { errorMessage: "" },
  );
  for (let i = 0; i < 10; i++) {
    await nextRefresh(page, responses);
    await expect(alert(page)).toHaveCount(0);
  }
  expect(responses()).toBeGreaterThan(5);
});

test("a persistent runtime error appears translated, one line per problem, and survives a single clean refresh", async ({
  page,
}) => {
  let clean = new Set<number>();
  let cleared = Infinity;
  const { responses } = await setup(page, (n) => ({
    errorMessage:
      n >= 3 && n < cleared && !clean.has(n) ? `${LEASE}\n${SCANNER}` : "",
  }));
  while (!(await alert(page).isVisible())) {
    await nextRefresh(page, responses);
    expect(responses()).toBeLessThan(20);
  }
  const lines = alert(page).locator("p");
  await expect(lines).toHaveText([
    "等待不可用节点 scanner (10.0.1.12) 的执行租约到期",
    "等待扫描节点 scanner (10.0.1.12) 重新连接；已分配的子任务仍保留在原节点",
  ]);
  await expect(alert(page)).not.toContainText("Waiting");
  // One refresh without the problem does not hide it.
  clean = new Set([responses() + 1]);
  for (let i = 0; i < 3; i++) {
    await nextRefresh(page, responses);
    await expect(alert(page)).toBeVisible();
  }
  // Once it stays away, the alert goes.
  cleared = responses() + 1;
  while (await alert(page).isVisible()) {
    await nextRefresh(page, responses);
    expect(responses()).toBeLessThan(cleared + 15);
  }
  expect(responses()).toBeGreaterThan(cleared);
});

test("a connected scanner that cannot prepare is awaited with its cause, not as a reconnect", async ({
  page,
}) => {
  const cause =
    "Agent scanner (10.0.1.12) is unavailable; its assigned work remains on that node: storage snapshot is older than the applied revision";
  const awaited =
    "Waiting for scanning node scanner (10.0.1.12) to become available; existing child tasks remain assigned to their original nodes";
  const { responses } = await setup(page, (n) => ({
    errorMessage: n >= 3 ? `${cause}\n${awaited}` : "",
  }));
  while (!(await alert(page).isVisible())) {
    await nextRefresh(page, responses);
    expect(responses()).toBeLessThan(20);
  }
  await expect(alert(page).locator("p")).toHaveText([
    "执行节点 scanner (10.0.1.12) 不可用，已分配的工作仍保留在该节点：storage snapshot is older than the applied revision",
    "等待扫描节点 scanner (10.0.1.12) 恢复可用；已分配的子任务仍保留在原节点",
  ]);
  await expect(alert(page)).not.toContainText("重新连接");
  await expect(alert(page)).not.toContainText("租约");
});

test("an ended task's error is final and shows at once", async ({ page }) => {
  const { responses } = await setup(page, () => ({
    status: "FAILED",
    errorMessage: "AccessDenied: listing source bucket",
  }));
  await advanceUntilVisible(page, page.getByText(/^snapshot-\d+$/));
  await expect(alert(page)).toHaveText(
    "错误详情：AccessDenied: listing source bucket",
  );
  expect(responses()).toBeLessThan(3);
});

test("a storage failure shows its cause and action first and keeps the original error", async ({
  page,
}) => {
  const raw =
    'operation error S3: ListObjectsV2, exceeded maximum number of attempts, 3, https response error StatusCode: 0, RequestID: , HostID: , request send failed, Get "http://src.host.docker.internal:18333/?list-type=2": dial tcp: lookup src.host.docker.internal on 127.0.0.11:53: no such host';
  await setup(page, () => ({ status: "FAILED", errorMessage: raw }));
  await advanceUntilVisible(page, page.getByText(/^snapshot-\d+$/));
  await expect(alert(page).locator("p")).toHaveText([
    "无法解析主机名 src.host.docker.internal。如果它是“存储桶名.Endpoint 主机名”，说明连接使用了 Virtual-hosted 寻址，自建 S3（MinIO、SeaweedFS、Ceph 等）请把存储连接的寻址方式改为 Path-style；否则请检查 Endpoint 地址和执行节点的 DNS 设置。",
  ]);
  await expect(alert(page).getByTestId("runtime-message-detail")).toHaveText(
    `原始错误：${raw}`,
  );
});

test("a missing bucket, which the SDK reports without 'api error', is explained", async ({
  page,
}) => {
  const raw =
    "operation error S3: ListObjectsV2, https response error StatusCode: 404, RequestID: 18E67EBE0619C75DC8DA4BE2, HostID: , NoSuchBucket: The specified bucket does not exist [storage response: http=404, content-type=application/xml, request-id=18E67EBE0619C75DC8DA4BE2, protocol=HTTP/1.1, connection=reused, idle-ms=11455, request-length=0, body=xml]";
  await setup(page, () => ({ status: "FAILED", errorMessage: raw }));
  await advanceUntilVisible(page, page.getByText(/^snapshot-\d+$/));
  await expect(alert(page).locator("p")).toHaveText([
    "存储桶不存在，请检查存储桶名称和 Endpoint。",
  ]);
  await expect(alert(page).getByTestId("runtime-message-detail")).toHaveText(
    `原始错误：${raw}`,
  );
});

test("shared directory problems of a running task are translated", async ({
  page,
}) => {
  await setup(page, () => ({
    status: "FAILED",
    errorMessage: `${SKIP_UPGRADE}\n${NOT_SAME_SOURCE}`,
  }));
  await advanceUntilVisible(page, page.getByText(/^snapshot-\d+$/));
  await expect(alert(page).locator("p")).toHaveText([
    "请先升级执行节点 planned-b (10.0.1.13)，才能运行已跳过共享目录校验的任务",
    // A timeout is no evidence that the directories differ.
    "无法确认执行节点 planned-b (10.0.1.13) 看到的源目录与其他节点相同：请求超时",
  ]);
  await expect(alert(page)).not.toContainText("错误详情");
});

test("storage error text is classified only in storage context", async ({
  page,
}) => {
  await setup(page, () => ({
    status: "FAILED",
    errorMessage: [
      "operation error S3: ListBuckets, https response error StatusCode: 403, api error InvalidAccessKeyId: The access key does not exist",
      'Get "http://seaweed:8333/src?list-type=2": EOF',
      "dial tcp 10.0.0.5:9000: connect: connection refused",
      "unexpected EOF",
    ].join("\n"),
  }));
  await advanceUntilVisible(page, page.getByText(/^snapshot-\d+$/));
  await expect(alert(page).locator("p")).toHaveText([
    "Access Key 不存在，请检查存储连接的 Access Key。",
    "seaweed:8333 关闭了连接（EOF）。请检查 Endpoint 地址、端口和协议（http 或 https）；自建 S3 请确认存储连接的寻址方式为 Path-style。",
    "10.0.0.5:9000 拒绝了连接，请检查 Endpoint 地址和端口，并确认存储服务已启动。",
    "错误详情：unexpected EOF",
  ]);
  await expect(alert(page).getByTestId("runtime-message-detail")).toHaveCount(
    3,
  );
});

test.describe("English", () => {
  test.use({ locale: "en-US" });

  test("known runtime messages use the catalog and unknown ones keep a translated label", async ({
    page,
  }) => {
    const { responses } = await setup(page, () => ({
      errorMessage: `Agent planned-b (10.0.1.13) is unavailable; its assigned work remains on that node: context deadline exceeded\n${OLD_LEASE}\nunexpected EOF`,
    }));
    while (!(await alert(page).isVisible())) {
      await nextRefresh(page, responses);
      expect(responses()).toBeLessThan(20);
    }
    await expect(alert(page).locator("p")).toHaveText([
      "Agent planned-b (10.0.1.13) is unavailable; its assigned work stays on it: The request timed out",
      OLD_LEASE,
      "Details: unexpected EOF",
    ]);
  });

  test("shared directory problems say what could not be confirmed", async ({
    page,
  }) => {
    await setup(page, () => ({
      status: "FAILED",
      errorMessage: `${SKIP_UPGRADE}\n${NOT_SAME_SOURCE}`,
    }));
    await advanceUntilVisible(page, page.getByText(/^snapshot-\d+$/));
    await expect(alert(page).locator("p")).toHaveText([
      SKIP_UPGRADE,
      "Cannot confirm that Agent planned-b (10.0.1.13) sees the same source directory as the other nodes: The request timed out",
    ]);
  });
});

test("a node-limit mismatch from a single refresh never flashes", async ({
  page,
}) => {
  await installPausedClock(page);
  await page.addInitScript(() =>
    localStorage.setItem("oss-transfer-refresh-seconds", "1"),
  );
  await mockApi(page);
  let reads = 0;
  await page.route("**/api/master/tasks/1048/bandwidth-limit", (route) => {
    const n = ++reads;
    return route.fulfill({
      json: {
        success: true,
        data: {
          limitMbps: 100 + n,
          applied: n !== 3,
          pending: false,
          sharedTaskCount: 1,
          canEdit: true,
          nodes: [
            {
              address: "10.0.1.13",
              applied: n !== 3,
              pending: false,
              message: n === 3 ? "未生效" : undefined,
            },
          ],
        },
      },
    });
  });
  await page.goto("/tasks?taskId=1048");
  for (let i = 0; i < 8; i++) {
    await nextRefresh(
      page,
      () => reads,
      (n) => page.getByText(`带宽上限 ${100 + n} Mbps`),
    );
    await expect(page.getByText("部分节点未生效")).toHaveCount(0);
  }
});

test("a scan that waits for an upgraded node says so", async ({ page }) => {
  const { responses } = await setup(page, () => ({
    errorMessage:
      "Waiting for an upgraded Agent to continue the scan; the remaining nodes are too old to resume it",
  }));
  while (!(await alert(page).isVisible())) {
    await nextRefresh(page, responses);
    expect(responses()).toBeLessThan(20);
  }
  await expect(alert(page).locator("p")).toHaveText([
    "等待升级后的执行节点接续扫描；其余节点版本较旧，无法接续此扫描",
  ]);
});

const NO_ROOM =
  "Agent storage (10.0.1.12) has no room for more unfinished child tasks for now (stopped tasks count until deleted); more work is sent as room frees";

for (const [language, expected] of [
  [
    "zh-CN",
    "执行节点 storage (10.0.1.12) 暂时没有空位接收更多未完成的子任务（已停止任务的子任务在删除前也计入），有空位后继续下发",
  ],
  ["en-US", NO_ROOM],
  [
    "ja-JP",
    "Agent storage (10.0.1.12) には、未完了のサブタスクを受け入れる空きが今はありません（停止したタスクのサブタスクも削除するまで数えます）。空きができると続きを配布します",
  ],
] as const) {
  test(`a node without room for more child tasks is a translated wait (${language})`, async ({
    page,
  }) => {
    await page.addInitScript(
      (value) => localStorage.setItem("oss-transfer-language", value),
      language,
    );
    const { responses } = await setup(page, () => ({ errorMessage: NO_ROOM }));
    while (!(await alert(page).isVisible())) {
      await nextRefresh(page, responses);
      expect(responses()).toBeLessThan(20);
    }
    await expect(alert(page).locator("p")).toHaveText([expected]);
  });
}

test("every runtime message rule has a complete catalog entry", () => {
  for (const language of ["en", "ja"] as const) {
    const catalog = buildCatalog(language);
    for (const rule of runtimeMessageRules) {
      expect(
        Object.hasOwn(catalog, rule.message),
        `${language}: ${rule.message}`,
      ).toBe(true);
      for (const name of rule.values || [])
        expect(catalog[rule.message]).toContain(`{${name}}`);
    }
  }
});

test("incomplete data from the child page is observed even without a new task snapshot", async ({
  page,
}) => {
  // Real time: scrolling the child region into view needs running timers.
  // Automatic refresh is off, so the task snapshot never changes afterwards.
  await page.addInitScript(() =>
    localStorage.setItem("oss-transfer-refresh-seconds", "0"),
  );
  await mockApi(page);
  let responses = 0;
  await page.route("**/api/master/status", (route) => {
    responses++;
    return route.fulfill({
      json: {
        success: true,
        totalTasks: tasks.length,
        tasks: tasks.map((task) =>
          task.taskIndex === 1048 ? { ...task, ossTaskGroup: true } : task,
        ),
      },
    });
  });
  let release: () => void = () => {};
  const held = new Promise<void>((resolve) => (release = resolve));
  let childReads = 0;
  await page.route("**/api/master/tasks/1048/children*", async (route) => {
    childReads++;
    await held;
    await route.fulfill({
      json: {
        success: true,
        data: {
          parentTaskId: 1048,
          offset: 0,
          limit: 25,
          items: [],
          totalCount: 0,
          partial: true,
        },
      },
    });
  });
  await page.goto("/tasks?taskId=1048");
  await page.getByTestId("task-children-region").scrollIntoViewIfNeeded();
  await expect.poll(() => childReads).toBeGreaterThan(0);
  const before = responses;
  release();
  // After the four-second stable period; the timeout is only a hang guard.
  await expect(
    page.getByText("任务信息不完整，请刷新或检查执行节点。"),
  ).toBeVisible({ timeout: 20_000 });
  // Only the child page changed; no new task snapshot arrived meanwhile.
  expect(responses).toBe(before);
});

test("re-renders do not count as refreshes for the incomplete-data warning", async ({
  page,
}) => {
  await installPausedClock(page);
  await page.addInitScript(() =>
    localStorage.setItem("oss-transfer-refresh-seconds", "1"),
  );
  await mockApi(page);
  // Only the second status answer reports incomplete data (the development
  // build may discard the first); every later read stalls. So incomplete data
  // is observed in exactly one task snapshot.
  let responses = 0;
  await page.route("**/api/master/status", async (route) => {
    const n = ++responses;
    if (n > 2) return; // never answered
    await route.fulfill({
      json: {
        success: true,
        partial: n === 2,
        totalTasks: tasks.length,
        tasks: tasks.map((task) =>
          task.taskIndex === 1048
            ? { ...task, ossTaskGroup: true, storageId: `snapshot-${n}` }
            : task,
        ),
      },
    });
  });
  await page.goto("/tasks?taskId=1048");
  await advanceUntilVisible(
    page,
    page.getByText("snapshot-2", { exact: true }),
  );
  await page.clock.runFor(1000); // the detail panel's opening transition
  // Load the child page, whose data object is rebuilt on every render.
  await page.getByTestId("task-children-region").scrollIntoViewIfNeeded();
  for (let second = 0; second < 10; second++) await page.clock.runFor(1000);
  expect(responses).toBeGreaterThan(2);
  await expect(
    page.getByText("任务信息不完整，请刷新或检查执行节点。"),
  ).toHaveCount(0);
});

test("an ended task's node-limit mismatch shows at once", async ({ page }) => {
  await installPausedClock(page);
  await mockApi(page);
  await page.route("**/api/master/status", (route) =>
    route.fulfill({
      json: {
        success: true,
        totalTasks: tasks.length,
        tasks: tasks.map((task) =>
          task.taskIndex === 1048 ? { ...task, status: "STOPPED" } : task,
        ),
      },
    }),
  );
  await page.route("**/api/master/tasks/1048/bandwidth-limit", (route) =>
    route.fulfill({
      json: {
        success: true,
        data: {
          limitMbps: 101,
          applied: false,
          pending: false,
          sharedTaskCount: 1,
          canEdit: true,
          nodes: [{ address: "10.0.1.13", applied: false, pending: false }],
        },
      },
    }),
  );
  await page.goto("/tasks?taskId=1048");
  await advanceUntilVisible(page, page.getByText("带宽上限 101 Mbps"));
  // No further clock time: the warning must not wait for a stable period.
  await expect(page.getByText("部分节点未生效")).toBeVisible();
});
