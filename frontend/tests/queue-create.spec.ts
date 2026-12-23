import { test, expect, type Page } from "@playwright/test";
import { mockApi } from "./fixtures";
import { setLocale } from "../src/lib/i18n";
import { issuedCallback } from "../src/lib/callback";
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
const box = (page: Page, name: string | RegExp) =>
  page.getByRole("combobox", { name });
async function choose(
  page: Page,
  name: string | RegExp,
  value: string | RegExp,
) {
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

test("queue fields fit beside the sidebar and rule errors wait for input", async ({
  page,
}) => {
  const layoutWarnings: string[] = [];
  page.on("console", (message) => {
    if (message.text().includes('pseudo class ":nth-child"'))
      layoutWarnings.push(message.text());
  });
  await page.setViewportSize({ width: 900, height: 1050 });
  await setup(page, true, [{ ...profile, name: "Kafka · 北京测试" }]);
  const panel = page.getByTestId("create-callback");
  const panelWidth = await panel.evaluate((el) => el.clientWidth);
  await expect
    .poll(() => btn(page, "生成回调地址").evaluate((el) => el.offsetWidth))
    .toBe(panelWidth);
  await selectExternal(page);
  await choose(page, "接入方式", "队列直读");
  await choose(page, "消息格式", "京东云 OSS");
  const rule = panel.getByLabel("通知规则 ID");
  await expect(rule).toHaveAttribute("required", "");
  await expect(rule).toHaveAttribute("aria-invalid", "false");
  await expect(box(page, "队列连接")).toHaveText("Kafka · 北京测试");
  await page.evaluate(() => document.fonts.ready);
  for (const select of await panel.getByRole("combobox").all()) {
    expect(
      await select.evaluate((el) =>
        [el, ...el.querySelectorAll("span")].every(
          (item) => item.scrollWidth <= item.clientWidth + 1,
        ),
      ),
    ).toBe(true);
  }
  const channel = panel.getByLabel("主题", { exact: true });
  expect(
    await channel.evaluate(
      (el) => el.closest<HTMLElement>(".MuiTextField-root")!.offsetWidth,
    ),
  ).toBe(panelWidth);
  expect(await channel.evaluate((el) => el.clientWidth)).toBeGreaterThan(
    await rule.evaluate((el) => el.clientWidth),
  );
  expect(layoutWarnings).toEqual([]);
  await rule.focus();
  await rule.blur();
  await expect(rule).toHaveAttribute("aria-invalid", "true");
  await rule.fill("../bad");
  await expect(panel.getByText(/限 1 至 128 位/)).toBeVisible();
  await rule.fill("oss-transfer.1");
  await expect(rule).toHaveAttribute("aria-invalid", "false");
  await panel
    .getByRole("textbox", { name: "消费组", exact: true })
    .fill("shared");
  await expect(
    page.getByRole("alert").filter({ hasText: "源端删除不影响目标。" }),
  ).toContainText("与其他任务共用消费组可能漏收事件。");
});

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
  // queueFields runs in Node, whose locale may differ from the browser.
  setLocale("zh-CN");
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
const receiverId = "af".repeat(16);
const receiverOrigin = "https://events.example.com";
const receiverPath = "/api/master/receivers";
const receiverQueue = {
  connectionId: key,
  mode: "receiver",
  receiverId,
  channel: "ot-events",
  quarantine: "ot-dead",
};
function group(id = receiverId, name = "北京接收组", ready = 2) {
  return {
    id,
    name,
    ready,
    publicUrl: receiverOrigin,
    provider: "jdcloud",
    sourceS3Alias: "production",
    sourceBucket: "source",
    replicas: ["receiver-a", "receiver-b"],
    queue: { ...receiverQueue, receiverId: id },
  };
}
const recipient = { id: receiverId, publicUrl: receiverOrigin };
function draftForReceiver(id = draftId) {
  return {
    sourceS3Alias: "production",
    sourceBucket: "source",
    provider: "jdcloud" as const,
    receiverId,
    receiverReady: 2,
    pending: 0,
    callback: {
      id,
      receiverId,
      ruleId: "test-photos",
      accepted: 0,
      ignored: 0,
    },
  };
}
test("receiver issuance pins the selected origin and group, including header credentials", () => {
  const base = {
    ...draftForReceiver(),
    path: "/events/" + "a".repeat(43),
    receiverOrigin,
  };
  const parse = (info: typeof base) =>
    issuedCallback(info, "jdcloud", "", undefined, recipient);
  expect(parse(base).url).toBe(receiverOrigin + base.path);
  for (const change of [
    { receiverOrigin: "https://other.invalid" },
    { receiverId: key },
    { callback: { ...base.callback, receiverId: key } },
    { path: "/api/hooks/jdcloud/r" + draftId + "/" + "a".repeat(43) },
  ])
    expect(() => parse({ ...base, ...change })).toThrow();
  expect(() => issuedCallback(base, "jdcloud", "")).toThrow();
  for (const bad of [
    "http://events.example.com",
    "https://a@b",
    "https://example.org/path",
    "https://a\\b",
    "https://example.org?auth=a",
  ])
    expect(() =>
      issuedCallback(
        { ...base, receiverOrigin: bad },
        "jdcloud",
        "",
        undefined,
        { id: receiverId, publicUrl: bad },
      ),
    ).toThrow();
  const header = {
    ...base,
    provider: "minio" as const,
    callback: { ...base.callback, ruleId: undefined },
    headerName: "X-Oss-Transfer-Token",
    headerValue: "h".repeat(43),
    path: "/events",
  };
  expect(
    issuedCallback(header, "minio", "", undefined, recipient).secret,
  ).toEqual(header.headerValue);
  expect(() =>
    issuedCallback(
      { ...header, path: base.path },
      "minio",
      "",
      undefined,
      recipient,
    ),
  ).toThrow();
});

test("receiver picker scopes groups, waits for confirmation, rotates and submits only a routing reference", async ({
  page,
}) => {
  const app = await setup(page, true, [profile]);
  const other = { ...group("f1".repeat(16), "其他前缀"), prefix: "private/" };
  const groups = [
    group(),
    other,
    group("aa".repeat(16), "未连接", 0),
    group("ac".repeat(16), "上海接收组", 1),
  ];
  await page.route("**" + receiverPath, (r) =>
    r.fulfill({ json: { success: true, data: groups } }),
  );
  const writes: unknown[] = [];
  let live = draftForReceiver();
  const secret = "v".repeat(43);
  await page.route("**" + callback + "**", async (r) => {
    const request = r.request();
    if (request.method() === "POST") {
      writes.push(request.postDataJSON());
      if (request.url().endsWith("/rotate"))
        live = draftForReceiver("31".repeat(16));
      return r.fulfill({
        json: {
          success: true,
          data: {
            ...live,
            path: "/events/" + secret,
            receiverOrigin,
            receiverReady: 0,
          },
        },
      });
    }
    return r.fulfill({ json: { success: true, data: live } });
  });
  await btn(page, "外部队列").click();
  await choose(page, "接入方式", "独立接收器");
  await choose(page, "事件来源", "京东云 OSS");
  await box(page, /^接收器/).click();
  await expect(page.getByRole("option", { name: /其他前缀/ })).toHaveCount(0);
  await expect(page.getByRole("option", { name: /未连接/ })).toBeDisabled();
  await page.getByRole("option", { name: /上海接收组/ }).click();
  await expect(page.getByText(/部分副本不可用/)).toBeVisible();
  await choose(page, /^接收器/, /北京接收组/);
  await expect(page.getByTestId("create-callback")).toContainText("2/2 就绪");
  expect(writes).toHaveLength(0);
  await btn(page, "生成回调地址").click();
  await expect(btn(page, "复制地址")).toBeEnabled();
  await expect(page.getByText("等待验证")).toBeVisible();
  await expect(page.getByText(/请勿泄露地址/)).toBeVisible();
  await expect(page.locator("body")).not.toContainText(secret);
  await btn(page, "显示完整内容").click();
  await expect(page.getByTestId("create-callback")).toContainText(
    receiverOrigin + "/events/" + secret,
  );
  expect(writes).toEqual([
    {
      sourceS3Alias: "production",
      sourceBucket: "source",
      provider: "jdcloud",
      prefix: "",
      objectKey: "",
      receiverId,
    },
  ]);
  await btn(page, "回调操作").click();
  await page.getByRole("menuitem", { name: "重置地址" }).click();
  await expect(page.getByRole("dialog")).toContainText("离线副本最长 24 小时");
  await btn(page, "重置地址").click();
  await expect(btn(page, "复制地址")).toBeEnabled();
  await expect(page.locator("body")).not.toContainText(secret);
  await btn(page, "内置队列").click();
  await expect(page.getByRole("dialog")).toContainText(
    "已入队的事件不会随新地址同步",
  );
  await btn(page, "取消").click();
  await expect
    .poll(() =>
      page.evaluate(
        (key) =>
          JSON.stringify([
            localStorage,
            sessionStorage,
            localStorage.getItem(key),
          ]),
        DRAFT_KEY,
      ),
    )
    .not.toContain(secret);
  await btn(page, "创建并开始同步").click();
  await expect.poll(() => app.created().length).toBe(1);
  expect(app.created()[0].sync.queue).toEqual(receiverQueue);
  expect(app.created()[0].callbackDraftId).toEqual(live.callback.id);
  expect(JSON.stringify(app.created())).not.toContain(secret);
});

test("receiver address remains recoverable in narrow mode when pending and removes only after confirmation", async ({
  page,
}) => {
  await page.setViewportSize({ width: 375, height: 812 });
  await setup(page, true, [profile]);
  const list: ReturnType<typeof group>[] = [];
  await page.route("**" + receiverPath, (r) =>
    r.fulfill({ json: { success: true, data: list } }),
  );
  await btn(page, "外部队列").click();
  await choose(page, "接入方式", "独立接收器");
  await expect(page.getByText(/联系管理员注册接收器/)).toBeVisible();
  await expect(btn(page, "生成回调地址")).toBeDisabled();
  await btn(page, "内置队列").click();
  list.push(group());
  await btn(page, "外部队列").click();
  await choose(page, "接入方式", "独立接收器");
  await choose(page, /^接收器/, /北京接收组/);
  const writes: string[] = [];
  await page.route("**" + callback + "**", async (r) => {
    const method = r.request().method();
    if (method !== "GET") writes.push(method);
    const row = {
      ...draftForReceiver(),
      receiverReady: 1,
      receiverUpdating: true,
    };
    return r.fulfill({
      json: {
        success: true,
        data:
          method === "POST"
            ? { ...row, receiverOrigin, path: "/events/" + "w".repeat(43) }
            : row,
      },
    });
  });
  await btn(page, "生成回调地址").click();
  await expect(btn(page, "复制地址")).toBeDisabled();
  await expect(page.getByText("等待副本就绪")).toBeVisible();
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth + 1,
    ),
  ).toBe(true);
  await page.reload();
  await expect(page.getByText(/未保存地址或密钥/)).toBeVisible();
  await btn(page, "回调操作").click();
  await page.getByRole("menuitem", { name: "移除回调" }).click();
  expect(writes).toEqual(["POST"]);
  await btn(page, "移除回调").click();
  await expect(btn(page, "生成回调地址")).toBeEnabled();
  expect(writes).toEqual(["POST", "DELETE"]);
});
