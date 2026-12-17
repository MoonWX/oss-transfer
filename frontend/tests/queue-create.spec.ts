import { test, expect, type Page } from "@playwright/test";
import { mockApi } from "./fixtures";
import {
  drivers,
  bindingFor,
  queueFields,
  queuePath,
  safeQueue,
  type QueueProfile,
} from "../src/lib/queues";
import { DRAFT_KEY, freshForm, storedForm } from "../src/lib/transferDraft";

const key = "cd".repeat(16);
const draftId = "bc".repeat(16);
const callback = "/api/master/callback-drafts";
const marker = "private-queue-test-only";
const btn = (page: Page, name: string) =>
  page.getByRole("button", { name, exact: true });
const box = (page: Page, name: string) =>
  page.getByRole("combobox", { name });
async function choose(page: Page, name: string, value: string | RegExp) {
  await box(page, name).click();
  await page
    .getByRole("option", { name: value, exact: typeof value === "string" })
    .click();
}

async function setup(
  page: Page,
  available = true,
  profiles: QueueProfile[] = [],
) {
  const calls = await mockApi(page);
  const queueCalls: { method: string; path: string; body?: any }[] = [];
  const drafts: string[] = [];
  const stored = {
    provider: "minio",
    sourceS3Alias: "production",
    sourceBucket: "source",
    callback: { id: draftId, provider: "minio", accepted: 1, ignored: 0 },
    pending: 1,
  };
  await page.route("**" + callback + "**", async (route) => {
    const method = route.request().method();
    drafts.push(method);
    await route.fulfill({
      json: {
        success: true,
        data:
          method === "POST"
            ? {
                ...stored,
                path: "/api/hooks/minio/r" + draftId,
                headerName: "X-Oss-Transfer-Token",
                headerValue: "p".repeat(43),
              }
            : stored,
      },
    });
  });
  await page.route("**" + queuePath + "**", async (route) => {
    const request = route.request();
    const path = new URL(request.url()).pathname;
    const body = request.postDataJSON();
    queueCalls.push({ method: request.method(), path, body });
    if (request.method() === "GET")
      return route.fulfill({
        json: { success: true, data: profiles, available },
      });
    if (path.endsWith("/test")) {
      if (body.address === "broken:9093")
        return route.fulfill({
          status: 502,
          json: { success: false, message: "无法连接队列，请检查地址和凭据" },
        });
      return route.fulfill({
        json: { success: true, transportOnly: body.type === "pulsar" },
      });
    }
    const p = {
      id: key,
      name: body.name,
      type: body.type,
      address: body.address,
    };
    profiles.push(p);
    return route.fulfill({ json: { success: true, data: p } });
  });
  await page.goto("/create");
  await choose(page, "源存储连接", "production");
  await box(page, "源存储桶").fill("source");
  await choose(page, "目标存储连接", "backup");
  await box(page, "目标存储桶").fill("target");
  await choose(page, "执行方式", "持续同步");
  await expect(btn(page, "内置队列")).toHaveAttribute("aria-pressed", "true");
  expect(queueCalls).toEqual([]);
  return {
    queueCalls,
    drafts,
    created: () =>
      calls
        .filter(
          (r) => r.path === "/api/master/add-buckets" && r.method === "POST",
        )
        .map((r) => r.body[0]),
  };
}
const profile: QueueProfile = {
  name: "北京测试",
  id: key,
  type: "kafka",
  address: "mq.example.com:9093",
};
async function selectExternal(page: Page) {
  await btn(page, "外部队列").click();
  await choose(page, "队列连接", /北京测试/);
  await page.getByLabel("主题", { exact: true }).fill("oss-events");
}

test("queue drafts and submit payloads contain only fields for the selected binding", () => {
  const q = {
    connectionId: key,
    mode: "callback" as const,
    channel: "events",
    field: "body",
    group: "a",
    subject: "x",
    token: marker,
  };
  expect(safeQueue(q)).toBe(false);
  expect(
    JSON.stringify(storedForm({ ...freshForm(), queue: q })),
  ).not.toContain(marker);
  expect(
    safeQueue({
      ...q,
      channel: "https://example.org/e?token=" + marker,
      token: undefined,
    }),
  ).toBe(false);
  expect(JSON.parse(JSON.stringify(bindingFor(q, "rabbitmq")))).toEqual({
    mode: "callback",
    connectionId: key,
    channel: "events",
    queueType: "quorum",
  });
});
test("external disabled on a Master without the component, built-in remains usable", async ({
  page,
}) => {
  const app = await setup(page, false);
  await btn(page, "外部队列").click();
  await expect(page.getByText("Master 未安装队列组件。")).toBeVisible();
  await expect(btn(page, "新建连接")).toBeDisabled();
  await expect(btn(page, "创建迁移任务")).toBeDisabled();
  await btn(page, "内置队列").click();
  await btn(page, "创建迁移任务").click();
  await expect.poll(() => app.created().length).toBe(1);
  expect(app.created()[0].sync).toEqual({ reconcileMinutes: 1440 });
});

test("save a tested profile, restore only the binding and read events directly", async ({
  page,
}) => {
  const app = await setup(page);
  await btn(page, "外部队列").click();
  await btn(page, "新建连接").click();
  const modal = page.getByRole("dialog");
  await modal.getByLabel("连接名称").fill(profile.name);
  await modal.getByLabel("Broker 地址").fill("broken:9093");
  await modal.getByLabel("用户名").fill("user");
  await modal.getByLabel("密码", { exact: true }).fill(marker);
  await btn(page, "测试连接").click();
  await expect(modal.getByText(/无法连接队列/)).toBeVisible();
  await modal.getByLabel("Broker 地址").fill(profile.address!);
  await btn(page, "测试连接").click();
  await expect(modal.getByText("连接成功")).toBeVisible();
  expect(app.queueCalls.at(-1)?.body.password).toBe(marker);
  expect(
    await page.evaluate(() => JSON.stringify(sessionStorage)),
  ).not.toContain(marker);
  await btn(page, "保存并使用").click();
  await expect(modal).toHaveCount(0);
  await expect(box(page, "队列连接")).toContainText(profile.name);
  await page.getByLabel("主题", { exact: true }).fill("oss-events");
  await choose(page, "接入方式", "队列直读");
  await expect(btn(page, "生成回调地址")).toHaveCount(0);
  await expect(btn(page, "创建并开始同步")).toBeDisabled();
  await choose(page, "消息格式", "MinIO");
  await page.getByRole("textbox", { name: "消费组" }).fill("web-group");
  await btn(page, "队列选项").click();
  await page.getByRole("textbox", { name: "异常消息隔离主题" }).fill("invalid");
  await expect(
    page.getByText(/与其他任务共用消费组可能漏收事件/),
  ).toBeVisible();
  await btn(page, "测试连接").click();
  await expect(page.getByText("连接成功")).toBeVisible();
  expect(app.queueCalls.at(-1)?.path).toBe(queuePath + "/" + key + "/test");
  const saved = await page.evaluate(
    (k) => sessionStorage.getItem(k),
    DRAFT_KEY,
  );
  expect(saved).not.toContain(marker);
  expect(saved).not.toContain(profile.address);
  await page.reload();
  await expect(box(page, "消息格式")).toHaveText("MinIO");
  await btn(page, "创建并开始同步").click();
  await expect.poll(() => app.created().length).toBe(1);
  expect(app.created()[0].sync.queue).toEqual({
    connectionId: key,
    mode: "direct",
    channel: "oss-events",
    format: "minio",
    group: "web-group",
    quarantine: "invalid",
  });
  expect(JSON.stringify(app.created())).not.toMatch(
    /password|callbackDraftId|private-queue-test-only/,
  );
  expect(app.drafts).toEqual([]);
});
for (const direct of [false, true]) {
  test(
    "callback draft is retained through an external binding, direct = " +
      direct,
    async ({ page }) => {
      const app = await setup(page, true, [profile]);
      await selectExternal(page);
      await choose(page, "事件来源", "MinIO");
      expect(app.drafts).toEqual([]);
      await btn(page, "生成回调地址").click();
      await expect(page.getByText(/24 小时后失效/)).toBeVisible();
      await choose(page, "接入方式", "队列直读");
      await expect(page.getByText(/已收到的事件会保留/)).toBeVisible();
      await btn(page, "取消").click();
      await expect(btn(page, "复制地址")).toBeVisible();
      if (direct) {
        await choose(page, "接入方式", "队列直读");
        await btn(page, "继续").click();
        await choose(page, "消息格式", "MinIO");
        await expect(btn(page, "复制地址")).toHaveCount(0);
      }
      await btn(page, "创建并开始同步").click();
      await expect.poll(() => app.created().length).toBe(1);
      expect(app.created()[0]).toMatchObject({
        callbackDraftId: draftId,
        sync: {
          queue: {
            connectionId: key,
            mode: direct ? "direct" : "callback",
            channel: "oss-events",
          },
        },
      });
      expect(app.drafts.filter((m) => m !== "GET")).toEqual(["POST"]);
    },
  );
}
test("all managed driver forms fit a narrow screen and change credential fields", async ({
  page,
}) => {
  await page.setViewportSize({ width: 375, height: 812 });
  await setup(page, true, [profile]);
  await selectExternal(page);
  await btn(page, "新建连接").click();
  const dialog = page.getByRole("dialog");
  for (const d of drivers) {
    const meta = queueFields(d);
    await choose(page, "队列类型", meta.name);
    if (meta.address)
      await expect(
        dialog.getByLabel(meta.address, { exact: true }),
      ).toBeVisible();
    await expect(dialog.locator("input[type=password]").first()).toHaveCount(
      ["sqs", "pubsub"].includes(d) ? 0 : 1,
    );
    expect(
      await dialog.evaluate((el) => el.scrollWidth <= el.clientWidth + 1),
    ).toBe(true);
  }
  await btn(page, "取消").click();
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth + 1,
    ),
  ).toBe(true);
});
