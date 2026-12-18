import { test, expect, type Page } from "@playwright/test";
import { mockApi } from "./fixtures";

const sourceList = "**/api/master/s3-config/production/buckets";
const field = (p: Page, name = "源存储桶") => p.getByRole("combobox", { name });
const option = (p: Page, name: string) =>
  p.getByRole("option", { name, exact: true });
async function select(p: Page, side: string, alias: string) {
  await field(p, side + "存储连接").click();
  await option(p, alias).click();
}

test("bucket choices load once on opening, filter by typing, and refresh without overwriting input", async ({
  page,
}) => {
  await mockApi(page);
  let lists = 0;
  await page.route(sourceList, (route) =>
    route.fulfill({
      json: {
        success: true,
        buckets:
          ++lists === 1
            ? ["photos", "archive", "originals", "movies", "music"]
            : ["photos", "new-archive"],
      },
    }),
  );
  await page.goto("/create");
  await field(page, "源存储连接").click();
  await expect(option(page, "production")).toContainText(
    "https://s3.example.test",
  );
  await option(page, "production").click();
  await expect(page.getByText("https://s3.example.test")).toHaveCount(0);
  await expect(page.getByRole("button", { name: "源连接地址" })).toHaveCount(0);
  expect(lists).toBe(0);
  const bucket = field(page);
  const scope = field(page, "迁移范围");
  const before = await scope.boundingBox();
  await bucket.click();
  await expect(option(page, "archive")).toBeVisible();
  await expect(page.getByText("5 个可选")).toHaveCount(0);
  await bucket.fill("arch");
  await expect(option(page, "archive")).toBeVisible();
  await expect(option(page, "movies")).toHaveCount(0);
  await bucket.press("ArrowDown");
  await bucket.press("Enter");
  await expect(bucket).toHaveValue("archive");
  expect(await scope.boundingBox()).toEqual(before);
  await bucket.click();
  await expect(option(page, "photos")).toBeVisible();
  expect(lists).toBe(1);
  await option(page, "刷新列表").click();
  await expect(option(page, "new-archive")).toBeVisible();
  await expect(bucket).toHaveValue("archive");
  expect(lists).toBe(2);
  await option(page, "new-archive").click();
  await expect(bucket).toHaveValue("new-archive");
  await select(page, "目标", "backup");
  const dest = field(page, "目标存储桶");
  await dest.focus();
  await expect(option(page, "media-backup")).toBeVisible();
  await option(page, "media-backup").click();
  await expect(dest).toHaveValue("media-backup");
  await expect(bucket).toHaveValue("new-archive");
});
test("the highlighted bucket survives a late worker list and selecting it twice closes the list", async ({
  page,
}) => {
  await mockApi(page);
  let release!: () => void;
  const nodes = new Promise<void>((resolve) => (release = resolve));
  await page.route("**/api/master/local-nodes", async (route) => {
    await nodes;
    await route.fallback();
  });
  await page.goto("/create");
  await page.getByRole("button", { name: /迁移选项/ }).click();
  const reload = page.getByRole("button", { name: "刷新执行节点" });
  await expect(reload).toBeDisabled();
  await select(page, "源", "production");
  const bucket = field(page);
  await bucket.click();
  const archive = option(page, "media-archive");
  await expect(archive).toBeVisible();
  await bucket.fill("arch");
  await expect(option(page, "media-backup")).toHaveCount(0);
  await bucket.press("ArrowDown");
  const id = await archive.getAttribute("id");
  await expect(bucket).toHaveAttribute("aria-activedescendant", id!);
  release();
  await expect(reload).toBeEnabled();
  await bucket.press("Enter");
  await expect(bucket).toHaveValue("media-archive");
  await expect(archive).toHaveCount(0);
  await bucket.click();
  await expect(archive).toHaveAttribute("aria-selected", "true");
  await archive.click();
  await expect(archive).toHaveCount(0);
  await expect(bucket).toHaveValue("media-archive");
});
test("ListBuckets denial still allows a complete manual task, without repeated probes", async ({
  page,
}) => {
  const requests = await mockApi(page);
  let count = 0;
  await page.route("**/api/master/s3-config/*/buckets", (route) => {
    count++;
    return route.fulfill({
      json: {
        success: true,
        buckets: [],
        listBucketsDenied: true,
        warning: "technical ListBuckets warning",
      },
    });
  });
  await page.goto("/create");
  await select(page, "源", "production");
  await select(page, "目标", "backup");
  for (const [side, name] of [
    ["源", "private-origin"],
    ["目标", "private-copy"],
  ]) {
    const input = field(page, side + "存储桶");
    await input.click();
    const hint = page.getByText("无权列出存储桶，请输入桶名");
    await expect(hint).toBeVisible();
    await expect(hint).toHaveCSS("opacity", "1");
    await expect(page.getByText("technical ListBuckets warning")).toHaveCount(
      0,
    );
    await input.fill(name);
    await expect(input).toHaveValue(name);
    await input.press("Tab");
    await input.click();
    await expect(option(page, "重试")).toBeVisible();
    await input.press("Escape");
  }
  expect(count).toBe(2);
  await page.getByRole("button", { name: "创建迁移任务", exact: true }).click();
  await expect
    .poll(
      () =>
        requests.find((x) => x.path === "/api/master/add-buckets")?.body?.[0],
    )
    .toMatchObject({
      sourceBucket: "private-origin",
      destBucket: "private-copy",
    });
});
test("empty, failed and restored lists have different states, and late results respect edits", async ({
  page,
}) => {
  await mockApi(page);
  let release!: () => void;
  const gate = new Promise<void>((res) => (release = res));
  let count = 0;
  await page.route(sourceList, async (route) => {
    count++;
    if (count === 1) {
      await route.fulfill({ json: { success: true, buckets: [] } });
      return;
    }
    if (count === 2) {
      await route.fulfill({
        status: 502,
        json: { success: false, message: "node offline" },
      });
      return;
    }
    await gate;
    await route.fulfill({
      json: { success: true, buckets: ["public-bucket"] },
    });
  });
  await page.goto("/create");
  await select(page, "源", "production");
  const input = field(page);
  await input.click();
  await expect(page.getByText("未列出存储桶，请输入桶名")).toBeVisible();
  await option(page, "刷新列表").click();
  await expect(page.getByText("无法获取列表，请输入桶名")).toBeVisible();
  await option(page, "重试").click();
  await expect(page.getByText("正在获取存储桶列表")).toBeVisible();
  await input.fill("manual-bucket");
  release();
  await input.press("Tab");
  await input.click();
  await expect(option(page, "public-bucket")).toBeVisible();
  await expect(input).toHaveValue("manual-bucket");
  expect(count).toBe(3);
});
test("changing the connection aborts an old list and keeps bucket-specific warnings", async ({
  page,
}) => {
  await mockApi(page);
  let release!: () => void;
  const gate = new Promise<void>((res) => (release = res));
  await page.route(sourceList, async (route) => {
    await gate;
    await route.fulfill({ json: { success: true, buckets: ["old-bucket"] } });
  });
  await page.route("**/api/master/s3-config/backup/buckets", (route) =>
    route.fulfill({
      json: {
        success: true,
        buckets: ["new-bucket"],
        warning: "Bucket in another region",
      },
    }),
  );
  await page.goto("/create");
  await select(page, "源", "production");
  await field(page).click();
  await expect(page.getByText("正在获取存储桶列表")).toBeVisible();
  await select(page, "源", "backup");
  await field(page).click();
  await expect(option(page, "new-bucket")).toBeVisible();
  release();
  await option(page, "new-bucket").click();
  await expect(page.getByText("Bucket in another region")).toBeVisible();
  await field(page).click();
  await expect(option(page, "old-bucket")).toHaveCount(0);
  await expect(field(page)).toHaveValue("new-bucket");
});

test("all returned buckets remain reachable with the keyboard past the first hundred", async ({
  page,
}) => {
  await mockApi(page);
  const buckets = Array.from({ length: 185 }, (_, i) => "bucket-" + (1000 + i));
  await page.route(sourceList, (route) =>
    route.fulfill({ json: { success: true, buckets } }),
  );
  await page.goto("/create");
  await select(page, "源", "production");
  const input = field(page);
  await input.focus();
  await expect(option(page, "bucket-1184")).toBeAttached();
  await input.fill("bucket-118");
  await expect(option(page, "bucket-1184")).toBeVisible();
  await input.press("ArrowDown");
  await input.press("Enter");
  await expect(input).toHaveValue("bucket-1180");
  await expect(page.getByRole("listbox")).toHaveCount(0);
});
