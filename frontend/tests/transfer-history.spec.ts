import { expect, test, type Page } from "@playwright/test";
import { mockApi, tasks } from "./fixtures";
import { plotTransfer, type TransferPoint } from "../src/lib/transferChart";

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
  await expect(tip).toContainText("4 KiB/s");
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
      "4 KiB/s",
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
