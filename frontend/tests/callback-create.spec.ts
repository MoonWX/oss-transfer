import { test, expect, type Page } from "@playwright/test";
import { mockApi } from "./fixtures";
import {
  callbackSources,
  issuedCallback,
  type Provider,
} from "../src/lib/callback";
import { DRAFT_KEY, freshForm } from "../src/lib/transferDraft";

const id = "a7".repeat(16);
const secret = "z".repeat(43);
const nextId = "b1".repeat(16);
const replacementSecret = "k".repeat(43);
const endpoint = "/api/master/callback-drafts";
const form = (page: Page) => page.getByTestId("create-callback");
const field = (page: Page, name: string) =>
  page.getByRole("combobox", { name });
const button = (page: Page, name: string) =>
  page.getByRole("button", { name, exact: true });
const select = async (page: Page, name: string, value: string) => {
  await field(page, name).click();
  await page.getByRole("option", { name: value, exact: true }).click();
};

function response(provider: Provider, rule?: string) {
  const header = callbackSources()[provider].auth === "header";
  return {
    callback: {
      id,
      provider,
      ruleId: provider === "jdcloud" ? rule || "oss-transfer-777" : undefined,
      accepted: 0,
      ignored: 0,
    },
    provider,
    sourceS3Alias: "production",
    sourceBucket: "source",
    path: "/api/hooks/" + provider + "/r" + id + (header ? "" : "/" + secret),
    headerName: header ? "X-Oss-Transfer-Token" : undefined,
    headerValue: header ? secret : undefined,
    expiresAt: "2030-02-01T10:00:00Z",
    pending: 0,
  };
}
async function setup(page: Page, wait?: Promise<void>, loseRotation = false) {
  const requests = await mockApi(page);
  const posts: Record<string, string>[] = [];
  let count = 0;
  let rotations = 0;
  let saved: ReturnType<typeof response> | undefined;
  await page.route("**" + endpoint + "**", async (route) => {
    const request = route.request();
    switch (request.method()) {
      case "POST": {
        const data = request.postDataJSON();
        if (
          new URL(request.url()).pathname ===
          endpoint + "/" + id + "/rotate"
        ) {
          expect(data).toEqual({});
          rotations++;
          if (!saved) throw new Error("missing draft");
          saved = {
            ...saved,
            callback: { ...saved.callback, id: nextId },
            pending: 7,
            path: saved.path
              .replace(id, nextId)
              .replace(secret, replacementSecret),
            headerValue: saved.headerValue ? replacementSecret : undefined,
          };
          if (loseRotation) await route.abort();
          else await route.fulfill({ json: { success: true, data: saved } });
          return;
        }
        posts.push(data);
        if (wait) await wait;
        saved = {
          ...response(data.provider, data.ruleId),
          sourceBucket: data.sourceBucket,
          ...data,
        };
        await route.fulfill({ json: { success: true, data: saved } });
        break;
      }
      case "GET": {
        if (!saved) {
          await route.fulfill({
            status: 404,
            json: { success: false, message: "已过期" },
          });
          return;
        }
        const { path, headerName, headerValue, ...info } = saved;
        const query = new URL(request.url());
        const recovering =
          info.callback.id === nextId && query.pathname.endsWith("/" + id);
        if (recovering) expect(query.searchParams.get("recover")).toBe("1");
        await route.fulfill({
          json: {
            success: true,
            data: {
              ...info,
              replaces: recovering ? id : undefined,
              callback: {
                ...info.callback,
                confirmedAt: "2026-12-16T08:30:00Z",
              },
            },
          },
        });
        break;
      }
      case "DELETE": {
        count++;
        saved = undefined;
        await route.fulfill({ json: { success: true } });
        break;
      }
      default:
        throw new Error("unexpected method");
    }
  });
  await page.addInitScript(() =>
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: {
        writeText: async (value: string) => {
          document.documentElement.dataset.copied = value;
        },
      },
    }),
  );
  await page.goto("/create");
  await select(page, "源存储连接", "production");
  await field(page, "源存储桶").fill("source");
  await select(page, "目标存储连接", "backup");
  await field(page, "目标存储桶").fill("target");
  await select(page, "执行方式", "持续同步");
  return {
    posts,
    removed: () => count,
    rotations: () => rotations,
    creates: () =>
      requests.filter(
        (r) => r.method === "POST" && r.path === "/api/master/add-buckets",
      ),
  };
}

test("all supported event sources validate credentials and reject substituted addresses", () => {
  const providers = Object.keys(callbackSources()) as Provider[];
  expect(providers.length).toBe(19);
  for (const p of providers) {
    const data = response(p);
    expect(() =>
      issuedCallback(
        { ...data, path: "https://invalid.test/" + data.path },
        p,
        undefined,
      ),
    ).toThrow();
    expect(() =>
      issuedCallback({ ...data, path: data.path + "?other" }, p, undefined),
    ).toThrow();
    expect(() =>
      issuedCallback({ ...data, headerValue: "invalid" }, p, undefined),
    ).toThrow();
    expect(() =>
      issuedCallback(
        { ...data, provider: p === "aws" ? "s3" : "aws" },
        p,
        undefined,
      ),
    ).toThrow();
  }
});

test("click to prepare before creating a task, copy once, then bind without credentials", async ({
  page,
}) => {
  const app = await setup(page);
  await expect(button(page, "生成回调地址")).toBeDisabled();
  await select(page, "迁移范围", "按对象前缀筛选");
  await page.getByRole("textbox", { name: "源对象前缀" }).fill("2026/照片 +%/");
  await select(page, "事件来源", "京东云 OSS");
  await form(page).getByLabel("通知规则 ID").fill("test-rule");
  await expect(button(page, "创建迁移任务")).toBeDisabled();
  await expect(form(page)).not.toContainText("/api/hooks/");
  expect(app.posts).toEqual([]);
  await button(page, "生成回调地址").click();
  await expect(form(page)).toContainText(
    "/api/hooks/jdcloud/r" + id.slice(0, 8),
  );
  await expect(form(page)).not.toContainText(secret);
  await expect(form(page)).toContainText("等待事件");
  await expect(form(page)).toContainText("24 小时后失效");
  expect(app.posts).toEqual([
    {
      provider: "jdcloud",
      sourceS3Alias: "production",
      sourceBucket: "source",
      prefix: "2026/照片 +%/",
      objectKey: "",
      ruleId: "test-rule",
    },
  ]);
  expect(app.creates()).toHaveLength(0);
  await button(page, "复制地址").click();
  const origin = new URL(page.url()).origin;
  await expect(page.locator("html")).toHaveAttribute(
    "data-copied",
    origin + response("jdcloud").path,
  );
  await button(page, "添加条件").click();
  await page.getByLabel("条件 1 · 匹配内容").fill("**/*.jpg");
  await expect(form(page)).toContainText("/api/hooks/");
  expect(
    await page.evaluate(() => JSON.stringify([sessionStorage, localStorage])),
  ).not.toContain(secret);
  await button(page, "创建并开始同步").click();
  await expect.poll(() => app.creates().length).toBe(1);
  const body = app.creates()[0].body[0];
  expect(body).toMatchObject({
    callbackDraftId: id,
    prefix: "2026/照片 +%/",
    sync: { reconcileMinutes: 1440 },
    filters: [{ pattern: "**/*.jpg" }],
  });
  expect(JSON.stringify(body)).not.toMatch(
    /test-rule|zzz|callbackProvider|hooks/,
  );
  await expect(button(page, "继续配置任务")).toBeVisible();
  await expect(page.locator("body")).not.toContainText("/api/hooks/");
  await button(page, "继续配置任务").click();
  await expect(form(page)).toContainText("稍后接入");
  expect(app.removed()).toBe(0);
});

test("header credentials stay out of a restored form and are cleared on source change", async ({
  page,
}) => {
  const app = await setup(page);
  await select(page, "事件来源", "火山引擎 TOS");
  await expect(form(page).getByLabel("通知规则 ID")).toHaveCount(0);
  await button(page, "生成回调地址").click();
  await expect(form(page)).toContainText("X-Oss-Transfer-Token");
  await expect(form(page)).not.toContainText(secret);
  await button(page, "复制密钥").click();
  await expect(page.locator("html")).toHaveAttribute("data-copied", secret);
  await button(page, "复制地址").click();
  await expect(page.locator("html")).toHaveAttribute(
    "data-copied",
    new URL(page.url()).origin + response("volcengine").path,
  );
  await form(page).locator("summary").click();
  await expect(form(page).getByText(/Kafka/)).toBeVisible();
  const stored = await page.evaluate(() =>
    JSON.stringify([sessionStorage, localStorage]),
  );
  expect(stored).toContain(id);
  expect(stored).not.toContain("/api/hooks/");
  expect(stored).not.toContain(secret);
  await page.reload();
  await expect(button(page, "创建并开始同步")).toBeEnabled();
  await expect(form(page)).toContainText("已生成");
  await expect(button(page, "复制密钥")).toHaveCount(0);
  await field(page, "源存储桶").fill("changed");
  const remove = page.getByRole("dialog", { name: "移除回调？" });
  await expect(remove).toContainText("暂存的事件将清空");
  await remove.getByRole("button", { name: "取消" }).click();
  await expect(field(page, "源存储桶")).toHaveValue("source");
  expect(app.removed()).toBe(0);
  await field(page, "源存储桶").fill("changed");
  await remove.getByRole("button", { name: "移除回调" }).click();
  await expect.poll(app.removed).toBe(1);
  await expect(field(page, "源存储桶")).toHaveValue("changed");
  await expect(button(page, "创建迁移任务")).toBeDisabled();
  await expect(form(page)).not.toContainText("已生成");
  await select(page, "事件来源", "稍后接入");
  await button(page, "创建迁移任务").click();
  await expect.poll(() => app.creates().length).toBe(1);
  expect(app.creates()[0].body[0]).not.toHaveProperty("callbackDraftId");
  expect(app.posts).toHaveLength(1);
});

test("switching mode while waiting for generation discards only the late address", async ({
  page,
}) => {
  let resolve!: () => void;
  const wait = new Promise<void>((r) => {
    resolve = r;
  });
  const app = await setup(page, wait);
  await select(page, "事件来源", "阿里云 OSS");
  await button(page, "生成回调地址").click();
  await expect.poll(() => app.posts.length).toBe(1);
  await select(page, "执行方式", "一次性迁移");
  resolve();
  await expect.poll(app.removed).toBe(1);
  await expect(form(page)).toHaveCount(0);
  await select(page, "执行方式", "持续同步");
  await expect(form(page)).toContainText("稍后接入");
  expect(app.creates()).toHaveLength(0);
});

test("a lost creation reply can be retried without reissuing a credential", async ({
  page,
}) => {
  const app = await setup(page);
  await select(page, "事件来源", "AWS S3");
  await button(page, "生成回调地址").click();
  const commits: { key: string | undefined; raw: string | null }[] = [];
  await page.route("**/api/master/add-buckets", async (route) => {
    const req = route.request();
    commits.push({
      key: req.headers()["idempotency-key"],
      raw: req.postData(),
    });
    if (commits.length === 1) {
      await route.abort();
      return;
    }
    await route.fulfill({
      json: { success: true, addedCount: 1, taskIds: [777] },
    });
  });
  await button(page, "创建并开始同步").click();
  await expect(page.getByText("任务提交失败", { exact: true })).toBeVisible();
  await page.reload();
  await button(page, "创建并开始同步").click();
  await expect(button(page, "继续配置任务")).toBeVisible();
  expect(commits[0].key).toBeTruthy();
  expect(commits[0].raw).toContain(id);
  expect(commits[0].raw).not.toContain(secret);
  expect(commits[1]).toEqual(commits[0]);
  expect(app.posts).toHaveLength(1);
});

test("rotation keeps the draft queue and a separate confirmed removal discards it", async ({
  page,
}) => {
  const app = await setup(page);
  await select(page, "事件来源", "京东云 OSS");
  await button(page, "生成回调地址").click();
  await expect(form(page).getByLabel("通知规则 ID")).toHaveValue(
    "oss-transfer-777",
  );
  await button(page, "重置地址").click();
  const confirm = page.getByRole("dialog", { name: "重置回调地址？" });
  await expect(confirm).toContainText("已收到的事件会保留");
  await expect(confirm).toContainText("旧地址立即失效");
  await expect(confirm).not.toContainText("清空");
  const inactive = await confirm.evaluate(async (dialog) => {
    const [cancel, reset] = Array.from(dialog.querySelectorAll("button"));
    cancel.click();
    await new Promise<void>((resolve) =>
      requestAnimationFrame(() => resolve()),
    );
    // Even a second click on the outgoing dialog cannot revoke the draft.
    reset.click();
    return !reset.isConnected || reset.disabled;
  });
  expect(inactive).toBe(true);
  await expect(confirm).toHaveCount(0);
  expect(app.removed()).toBe(0);
  await form(page).getByRole("button", { name: "重置地址" }).click();
  await confirm.getByRole("button", { name: "重置地址" }).click();
  await expect(form(page)).toContainText(
    "/api/hooks/jdcloud/r" + nextId.slice(0, 8),
  );
  await expect(form(page).getByLabel("通知规则 ID")).toHaveValue(
    "oss-transfer-777",
  );
  expect(app.rotations()).toBe(1);
  expect(app.removed()).toBe(0);
  expect(app.posts).toHaveLength(1);
  await button(page, "移除回调").click();
  const remove = page.getByRole("dialog", { name: "移除回调？" });
  await expect(remove).toContainText("暂存的事件将清空");
  await remove.getByRole("button", { name: "取消" }).click();
  await expect(remove).toHaveCount(0);
  expect(app.removed()).toBe(0);
  await button(page, "移除回调").click();
  await remove.getByRole("button", { name: "移除回调" }).click();
  await expect.poll(app.removed).toBe(1);
  await expect(field(page, "事件来源")).toHaveText("稍后接入");
  await expect(button(page, "创建迁移任务")).toBeEnabled();
});

for (const lost of [false, true]) {
  test(`a rotated draft binds the new ID without storing the secret, response lost = ${lost}`, async ({
    page,
  }) => {
    const app = await setup(page, undefined, lost);
    await select(page, "事件来源", "AWS S3");
    await button(page, "生成回调地址").click();
    await button(page, "重置地址").click();
    const confirm = page.getByRole("dialog", { name: "重置回调地址？" });
    await expect(confirm).toContainText("旧地址和密钥立即失效");
    await confirm.getByRole("button", { name: "重置地址" }).click();
    await expect
      .poll(() =>
        page.evaluate(() =>
          sessionStorage.getItem("oss-transfer-create-draft"),
        ),
      )
      .toContain(nextId);
    const stored = await page.evaluate(() =>
      JSON.stringify([sessionStorage, localStorage]),
    );
    expect(stored).not.toContain(secret);
    expect(stored).not.toContain(replacementSecret);
    expect(stored).not.toContain("/api/hooks/");
    if (lost) {
      await expect(form(page)).toContainText("已生成");
      await expect(button(page, "复制密钥")).toHaveCount(0);
    } else {
      await button(page, "复制密钥").click();
      await expect
        .poll(() =>
          page.evaluate(() => document.documentElement.dataset.copied),
        )
        .toBe(replacementSecret);
    }
    await button(page, "创建并开始同步").click();
    await expect.poll(() => app.creates().length).toBe(1);
    expect(app.creates()[0].body[0].callbackDraftId).toBe(nextId);
    expect(app.removed()).toBe(0);
    expect(app.rotations()).toBe(1);
  });
}

test("URL help has no floating element between the cards or clipped build label", async ({
  page,
}) => {
  await mockApi(page);
  await page.setViewportSize({ width: 1440, height: 1050 });
  await page.addInitScript(() =>
    localStorage.setItem(
      "oss-transfer-sidebar",
      JSON.stringify({ width: 216, collapsed: false }),
    ),
  );
  await page.goto("/create");
  await page
    .getByRole("group", { name: "迁移源" })
    .getByRole("button", { name: /URL 清单/ })
    .click();
  const cards = page.getByTestId("transfer-endpoints");
  await expect(cards.locator(":scope > *")).toHaveCount(2);
  const help = cards.locator("summary", { hasText: "清单格式" });
  await expect(help).toBeVisible();
  await page.evaluate(() => document.fonts.ready);
  const measure = () =>
    cards.evaluate((e) => {
      const [a, b] = Array.from(e.children).map((c) =>
        c.getBoundingClientRect(),
      );
      return [a.left, a.right, a.top, b.left, b.top, b.right];
    });
  const first = await measure();
  await help.click();
  await expect(cards.locator("details")).toHaveAttribute("open", "");
  const second = await measure();
  expect(first).toEqual(second);
  expect(first[3]).toBeGreaterThan(first[1]);
  expect(first[2]).toEqual(first[4]);
  const code = page.locator("footer code").filter({ visible: true }).first();
  expect(
    await code.evaluate((e) => e.scrollWidth - e.clientWidth),
  ).toBeLessThanOrEqual(1);
});

for (const lang of ["zh-CN", "en-US", "ja-JP"]) {
  test("all event options fit at 375 px / " + lang, async ({ page }) => {
    await page.setViewportSize({ width: 375, height: 815 });
    await mockApi(page);
    const draft = {
      version: 1,
      form: {
        ...freshForm(),
        mode: "sync",
        conflictPolicy: "OVERWRITE_CHANGED",
        sourceAlias: "production",
        sourceBucket: "source",
        callbackProvider: "volcengine",
      },
      tab: 0,
      batchKind: "buckets",
      batchFormat: "json",
      batchText: "",
    };
    await page.addInitScript(
      ({ draft, key, lang }) => {
        localStorage.setItem("oss-transfer-language", lang);
        sessionStorage.setItem(key, JSON.stringify(draft));
      },
      { draft, key: DRAFT_KEY, lang },
    );
    await page.goto("/create");
    const panel = form(page);
    await expect(panel).toBeVisible();
    const [label, risk] =
      lang === "zh-CN"
        ? ["覆盖规则", "缺少指纹时可能漏掉同大小改写"]
        : lang === "ja-JP"
          ? ["上書き条件", "同じサイズの変更を見逃すことがあります"]
          : ["Overwrite rules", "same-size updates may be missed"];
    await page.getByRole("img", { name: label }).hover();
    const overlay = page.getByRole("tooltip");
    await expect(overlay).toContainText(risk);
    const bounds = await overlay.boundingBox();
    expect(
      bounds && bounds.x >= 0 && bounds.x + bounds.width <= 375,
    ).toBeTruthy();
    await page.mouse.move(1, 1);
    await expect(overlay).toHaveCount(0);
    await panel.locator("summary").click();
    expect(
      await panel.evaluate((e) => e.scrollWidth - e.clientWidth),
    ).toBeLessThanOrEqual(1);
    await panel.getByRole("combobox").click();
    await expect(page.getByRole("option")).toHaveCount(20);
    await page.keyboard.press("Escape");
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth - innerWidth,
      ),
    ).toBeLessThanOrEqual(1);
  });
}

test("an accepted creation is recovered after reload without another POST", async ({
  page,
}) => {
  const app = await setup(page);
  await select(page, "事件来源", "AWS S3");
  await button(page, "生成回调地址").click();
  let requests = 0;
  await page.route("**/api/master/add-buckets", async (route) => {
    requests++;
    await route.abort();
  });
  await button(page, "创建并开始同步").click();
  await expect(page.getByText("任务提交失败", { exact: true })).toBeVisible();
  await page.route("**" + endpoint + "/" + id + "?recover=1", async (route) => {
    const { path, headerName, headerValue, expiresAt, ...info } =
      response("aws");
    await route.fulfill({
      json: { success: true, data: { ...info, taskId: 778 } },
    });
  });
  await page.reload();
  await expect(
    page.getByRole("alert").filter({ hasText: "回调已绑定任务 #778。" }),
  ).toBeVisible();
  await expect(
    page.getByRole("link", { name: "查看任务", exact: true }),
  ).toHaveAttribute("href", "/tasks?taskId=778");
  await expect(button(page, "继续配置任务")).toBeVisible();
  expect(requests).toBe(1);
  expect(app.posts).toHaveLength(1);
  expect(
    await page.evaluate((key) => sessionStorage.getItem(key), DRAFT_KEY),
  ).toBeNull();
});
