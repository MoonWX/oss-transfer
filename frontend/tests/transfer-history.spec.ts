import { expect, test, type Page } from "@playwright/test";
import { mockApi, tasks } from "./fixtures";
import {
  plotTransfer,
  smoothTransfer,
  type TransferPoint,
} from "../src/lib/transferChart";

const start = Date.UTC(2026, 9, 14, 1, 2, 3);
const points: TransferPoint[] = [
  {
    at: start,
    bytesPerSecond: 0,
    objects: 0,
    requests: { list: 0, get: 0, head: 0, put: 0 },
  },
  {
    at: start + 1000,
    bytesPerSecond: 1024,
    objects: 3,
    requests: { list: 1, get: 2.5, head: 1, put: 3 },
  },
  { at: start + 2000, objects: 3 },
  { at: start + 3000, bytesPerSecond: 0, objects: 5 },
  {
    at: start + 4000,
    bytesPerSecond: 4096,
    objects: 8,
    requests: { list: 0, get: 3, head: 2, put: 4 },
  },
];

async function arrange(
  page: Page,
  opts: {
    locale?: string;
    theme?: string;
    points?: TransferPoint[];
    generation?: number;
    status?: string;
    staleFirstRead?: boolean;
  } = {},
) {
  await mockApi(page);
  const task = {
    ...tasks[0],
    status: opts.status ?? "RUNNING",
    skippedObjectCount: 0,
  };
  await page.addInitScript(({ locale, theme }) => {
    localStorage.setItem("oss-transfer-language", locale ?? "zh-CN");
    localStorage.setItem("oss-transfer-theme", theme ?? "dark");
    localStorage.setItem("oss-transfer-refresh-seconds", "0");
  }, opts);
  await page.route("**/api/master/status", (r) =>
    r.fulfill({ json: { totalTasks: 1, tasks: [task] } }),
  );
  let stale = opts.staleFirstRead;
  await page.route("**/api/master/tasks/1048", (r) => {
    const previous = stale;
    stale = false;
    return r.fulfill({
      json: {
        success: true,
        data: {
          ...task,
          status: previous ? "RUNNING" : task.status,
          generation: opts.generation ?? 1,
          transferHistory: previous ? points : (opts.points ?? points),
        },
      },
    });
  });
  await Promise.all([
    page.waitForResponse(
      (r) => new URL(r.url()).pathname === "/api/master/tasks/1048",
    ),
    page.goto("/tasks?taskId=1048"),
  ]);
  return page.getByTestId("transfer-history");
}

test("a stale last poll is reconciled even with automatic refresh off", async ({
  page,
}) => {
  const chart = await arrange(page, {
    status: "COMPLETED",
    staleFirstRead: true,
    points: [...points, { at: start + 4300, objects: 600 }],
  });
  await chart.getByRole("button", { name: "已迁移对象" }).click();
  const graph = chart.getByRole("slider");
  await expect(graph).toHaveAttribute("aria-valuemax", "5");
  await graph.press("End");
  await expect(chart.getByTestId("transfer-reading")).toContainText("600 个");
});

test("readable speed ticks, smoothing boundaries and minute continuity", () => {
  const unit = 1000 ** 2;
  const peak = plotTransfer(
    [{ at: start, objects: 0, bytesPerSecond: 429 * unit }],
    "speed",
  );
  expect(peak.top / unit).toBe(500);
  expect(peak.divisions).toBe(5);
  expect(peak.coordinates[0].x).toBe(100);
  const smoothed = smoothTransfer(
    [
      ...points,
      { at: start + 5000, objects: 8, bytesPerSecond: 7, basis: "SOURCE" },
      { at: start + 18000, objects: 8, bytesPerSecond: 2, basis: "SOURCE" },
    ],
    "speed",
  );
  expect(smoothed.map((p) => p.bytesPerSecond)).toEqual([
    0,
    512,
    undefined,
    0,
    2048,
    7,
    2,
  ]);
  const aggregated = points.map((p, i) => ({
    ...p,
    at: start + 60_000 * i,
    breakBefore: i === 4,
  }));
  expect(
    plotTransfer(aggregated, "objects", true).segments.map((s) => [
      s.start,
      s.end,
    ]),
  ).toEqual([
    [0, 3],
    [4, 4],
  ]);
});

test("zoom stays local and longer ranges request minute summaries only on demand", async ({
  page,
}) => {
  const series = Array.from({ length: 121 }, (_, i) => ({
    at: start + 5000 * i,
    bytesPerSecond: 1024 * i,
    objects: i,
    requests: { list: 0, get: i, head: 0, put: 0 },
  }));
  const reads: string[] = [];
  const chart = await arrange(page, { points: series });
  await page.route("**/api/master/tasks/1048?historyMinutes=*", (route) => {
    reads.push(route.request().url());
    return route.fulfill({
      json: {
        data: {
          taskIndex: 1048,
          generation: 1,
          transferHistory: series.map((p, i) => ({
            ...p,
            at: start + 60_000 * i,
          })),
        },
      },
    });
  });
  const select = async (name: string, option: string) => {
    await chart.getByRole("combobox", { name }).click();
    await page.getByRole("option", { name: option, exact: true }).click();
  };
  const graph = chart.getByRole("slider");
  await expect(graph).toHaveAttribute("aria-valuemax", "120");
  await select("时间范围", "最近 1 分钟");
  await expect(graph).toHaveAttribute("aria-valuemax", "12");
  await select("平均时长", "30 秒均值");
  await graph.press("End");
  await expect(chart.getByTestId("transfer-reading")).toContainText(
    "120.3 KB/s",
  );
  expect(reads).toHaveLength(0);
  await select("时间范围", "最近 24 小时");
  await expect(graph).toHaveAttribute("aria-valuemax", "120");
  await expect(graph).toBeVisible();
  expect(reads).toHaveLength(1);
  expect(reads[0]).toContain("historyMinutes=1440");
  await expect(chart.getByText("1 分钟均值")).toBeVisible();
  await select("时间范围", "最近 10 分钟");
  await expect(chart.getByRole("combobox", { name: "平均时长" })).toHaveText(
    "30 秒均值",
  );
  expect(reads).toHaveLength(1);
});

test("a short completed run keeps the full timeline when the minute rollup only covers its tail", async ({
  page,
}) => {
  const chart = await arrange(page, { status: "COMPLETED" });
  const graph = chart.getByRole("slider");
  const range = chart.getByRole("combobox", { name: "时间范围" });
  // The final sample and the aggregate can share the same clock label.
  // The longer range must still be used when it adds earlier history.
  for (const [hours, offset, expectedLast] of [
    [24, 506, 4],
    [6, 1500, 4],
    [1, 60_000, 1],
  ] as const) {
    let release!: () => void;
    const pending = new Promise<void>((done) => (release = done));
    await page.route(
      `**/api/master/tasks/1048?historyMinutes=${hours * 60}`,
      async (route) => {
        await pending;
        await route.fulfill({
          json: {
            data: {
              taskIndex: 1048,
              generation: 1,
              transferHistory: [
                { at: start + 4000 - offset, objects: 5, bytesPerSecond: 900 },
                { at: start + 4000, objects: 8 },
              ],
            },
          },
        });
      },
    );
    await range.click();
    await page
      .getByRole("option", { name: `结束前 ${hours} 小时`, exact: true })
      .click();
    try {
      await expect(chart.locator('[aria-busy="true"]')).toBeVisible();
    } finally {
      release();
    }
    await expect(chart.locator('[aria-busy="false"]')).toBeVisible();
    await expect(graph).toHaveAttribute("aria-valuemax", String(expectedLast));
    if (expectedLast === 4) {
      await expect(graph).toHaveAccessibleName("传输速度");
      await graph.press("Home");
      await expect(chart.getByTestId("transfer-reading")).toContainText(
        "0 B/s",
      );
    } else {
      await expect(graph).toHaveAccessibleName("已迁移对象");
    }
  }
});

test("task rows show real zero and a reliable ETA without polling each detail", async ({
  page,
}) => {
  const requests = await mockApi(page);
  const row = {
    ...tasks[0],
    scanComplete: true,
    currentSpeedBytesPerSecond: 142 * 1024 ** 2,
    estimatedRemainingSeconds: 302,
    liveProgress: "LIVE",
  };
  await page.route("**/api/master/status", (r) =>
    r.fulfill({
      json: {
        tasks: [
          row,
          { ...row, taskIndex: 1047, currentSpeedBytesPerSecond: 0 },
          {
            ...row,
            taskIndex: 1046,
            liveProgress: "PARTIAL",
            currentSpeedBytesPerSecond: null,
          },
          { ...row, taskIndex: 1045, status: "COMPLETED" },
          { ...row, taskIndex: 1044, scanComplete: false },
        ],
      },
    }),
  );
  await page.goto("/tasks");
  const pace = page.locator('[data-testid="task-pace"]:visible');
  await expect(pace).toHaveCount(3);
  await expect(pace.filter({ hasText: "剩余约 5 分钟" })).toHaveCount(1);
  await expect(pace.filter({ hasText: "148.9 MB/s" })).toHaveCount(2);
  await expect(pace.filter({ hasText: "0 B/s" })).toHaveCount(1);
  expect(requests.some((r) => /^\/api\/master\/tasks\/\d+/.test(r.path))).toBe(
    false,
  );
});

test("sampler holes and changes in byte accounting separate segments, zero stays visible", () => {
  const result = plotTransfer(
    [
      ...points,
      { at: start + 5000, objects: 9, bytesPerSecond: 10, basis: "SOURCE" },
      { at: start + 25000, objects: 10, bytesPerSecond: 0, basis: "SOURCE" },
    ],
    "speed",
  );
  expect(result.segments.map(({ start, end }) => [start, end])).toEqual([
    [0, 1],
    [3, 4],
    [5, 5],
    [6, 6],
  ]);
  expect(result.coordinates[0].y).toBe(100);
  expect(result.coordinates[2].y).toBeUndefined();
  expect(
    plotTransfer(points, "requests").coordinates.map((c) => c.value),
  ).toEqual([0, 7.5, undefined, undefined, 9]);
  const objects = plotTransfer(points, "objects");
  expect(objects.segments).toHaveLength(1);
  expect(objects.segments[0].path).toContain("H25V");
  expect(
    plotTransfer(
      points.map((p) => ({ ...p, bytesPerSecond: 0 })),
      "speed",
    ).segments[0].path,
  ).not.toMatch(/NaN|Infinity/);
});

test("the chart can be inspected by keyboard and pointer without closing the drawer", async ({
  page,
}) => {
  const chart = await arrange(page);
  const graph = chart.getByRole("slider");
  const tip = chart.getByTestId("transfer-reading");
  await expect(graph).toHaveAccessibleName("传输速度");
  await graph.focus();
  await expect(tip).toContainText("4.1 KB/s");
  await graph.press("ArrowLeft");
  await expect(tip).toContainText("0 B/s");
  await graph.press("ArrowLeft");
  await expect(tip).toContainText("—");
  await graph.press("Escape");
  await expect(tip).toBeHidden();
  await chart.getByRole("button", { name: "已迁移对象" }).click();
  await graph.press("End");
  await expect(tip).toContainText("8 个");
  await chart.getByRole("button", { name: "请求速率" }).click();
  await graph.press("Home");
  await graph.press("ArrowRight");
  await expect(tip).toContainText("7.5 次/秒");
  await expect(tip).toContainText("GET2.5");
  await graph.hover();
  await expect(tip).toContainText("—");
  await page.mouse.move(0, 0);
  await expect(tip).toBeHidden();
});

test("a previous generation or a single observation leaves no empty chart", async ({
  page,
}) => {
  const chart = await arrange(page, { generation: 0 });
  await expect(page.getByText("传输统计", { exact: true })).toBeVisible();
  await expect(chart).toHaveCount(0);
  await page.route("**/api/master/tasks/1048", (r) =>
    r.fulfill({
      json: { data: { ...tasks[0], transferHistory: points.slice(0, 1) } },
    }),
  );
  await page.reload();
  await expect(page.getByText("传输统计", { exact: true })).toBeVisible();
  await expect(chart).toHaveCount(0);
});

for (const [locale, theme, label] of [
  ["zh-CN", "dark", "传输速度"],
  ["en-US", "light", "Speed"],
  ["ja-JP", "dark", "転送速度"],
]) {
  test(`finished task chart stays aligned at phone width in ${locale}`, async ({
    page,
  }) => {
    await page.setViewportSize({ width: 320, height: 760 });
    const chart = await arrange(page, {
      locale,
      theme,
      points: points.map(({ at, objects, bytesPerSecond }) => ({
        at,
        objects,
        bytesPerSecond,
      })),
      status: "COMPLETED",
    });
    const graph = chart.getByRole("slider");
    await expect(graph).toHaveAccessibleName(label);
    await expect(chart.getByRole("button").last()).toBeDisabled();
    await graph.press("End");
    await expect(chart.getByTestId("transfer-reading")).toContainText(
      "4.1 KB/s",
    );
    const rects = await chart
      .getByRole("button")
      .evaluateAll((els) => els.map((el) => el.getBoundingClientRect().top));
    expect(new Set(rects).size).toBe(1);
    expect(
      await chart.evaluate(
        (el) =>
          el.scrollWidth <= el.clientWidth + 1 &&
          [...el.querySelectorAll("button")].every(
            (b) => b.scrollWidth <= b.clientWidth + 1,
          ),
      ),
    ).toBe(true);
  });
}
