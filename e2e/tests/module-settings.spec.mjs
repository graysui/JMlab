import { expect, test } from "../fixtures/host.mjs";
import { createServer } from "node:http";

test("模块字段排序、隐藏、默认值及就近操作保存与恢复", async ({ page }, testInfo) => {
  test.setTimeout(90000);
  const errors = [];
  page.on("pageerror", (error) => errors.push(error.message));
  let loginCalls = 0;
  let failLogin = false;
  let lastConfig;
  const service = createServer(async (req, res) => {
    res.setHeader("Content-Type", "application/json");
    if (req.url === "/api/v1/caps") return res.end(JSON.stringify({ supportedTypes: ["movie"], supportsStreams: true }));
    if (req.url === "/api/v1/actions/sign-in") {
      loginCalls++;
      lastConfig = JSON.parse(Buffer.from(req.headers["x-jmlab-module-config"], "base64").toString());
      if (failLogin) { res.writeHead(502); return res.end(JSON.stringify({ error: { message: "测试登录失败" } })); }
      return res.end(JSON.stringify({ message: "已使用刚保存的账号登录", configPatch: { session: "fixture-session" } }));
    }
    if (req.url === "/api/v1/actions/logs") return res.end(JSON.stringify({ message: "最近的脱敏记录", items: [{ state: "冷却中" }] }));
    res.writeHead(404).end();
  });
  await new Promise((resolve) => service.listen(0, "127.0.0.1", resolve));
  const id = "settings-layout-fixture";
  const manifest = {
    id, name: "字段布局测试模块", version: "1", type: "stream", supportedItemTypes: ["movie"],
    transport: { type: "http", url: `http://127.0.0.1:${service.address().port}` },
    settingsUI: { hideMediaAccess: true }, mediaAccess: { allowedOrigins: ["https://media.example.test"] },
    configSchema: {
      username: { type: "string", label: "服务用户名", order: 40 },
      internal: { type: "string", label: "内部版本", hidden: true, default: "internal-value" },
      third: { type: "string", label: "第三站镜像", order: 30, default: "third.example.test" },
      password: { type: "password", secret: true, label: "服务密码", order: 50 },
      first: { type: "string", label: "第一站接口", order: 10, default: "https://first.example.test" },
      second: { type: "string", label: "第二站镜像", order: 20, default: "second.example.test" },
      session: { type: "password", secret: true, label: "自动凭据", hidden: true },
    },
    actions: [{ id: "sign-in", name: "登录服务", afterField: "password" }, { id: "logs", name: "查看日志", readOnly: true, columns: { state: "状态" } }],
  };
  try {
    await page.goto("/login");
    await page.getByLabel("用户名").fill(process.env.E2E_USERNAME || "e2e-admin");
    await page.getByLabel("密码", { exact: true }).fill(process.env.E2E_PASSWORD || "E2e-Playwright-Password-123");
    await page.getByRole("button", { name: "登录", exact: true }).click();
    await expect(page.getByRole("button", { name: "退出", exact: true })).toBeVisible();
    const call = (path, method = "GET", body) => page.evaluate(async ({ path, method, body }) => {
      const session = JSON.parse(sessionStorage.getItem("jmlab.session"));
      const response = await fetch(path, { method, headers: { Authorization: `Bearer ${session.accessToken}`, "X-CSRF-Token": session.csrfToken || "", "Content-Type": "application/json" }, body: body && JSON.stringify(body) });
      return { status: response.status, data: await response.json() };
    }, { path, method, body });
    const installed = await call("/api/v1/admin/modules", "POST", { manifest, enabled: true, config: { second: "", internal: "retained-override", session: "saved-session" } });
    expect(installed.status).toBe(201);
    await page.goto(`/manage/modules/${id}`);
    await expect(page.getByLabel("第二站镜像", { exact: true })).toHaveValue("second.example.test");
    await expect(page.getByLabel("第三站镜像", { exact: true })).toHaveValue("third.example.test");
    await expect(page.getByText("内部版本", { exact: true })).toHaveCount(0);
    await expect(page.getByText("自动凭据", { exact: true })).toHaveCount(0);
    await expect(page.getByText("视频服务器授权", { exact: true })).toHaveCount(0);
    const order = await page.locator("form.module-config-form.dashboard-panel:not(#playback-scope) > fieldset > label").evaluateAll((labels) => labels.map((label) => label.firstChild.textContent));
    expect(order.slice(1)).toEqual(["第一站接口", "第二站镜像", "第三站镜像", "服务用户名", "服务密码", "模块连接令牌"]);
    const login = page.getByRole("button", { name: "登录服务", exact: true });
    await expect(login).toHaveCount(1);
    expect(await login.evaluate((button) => button.parentElement.previousElementSibling.textContent.startsWith("服务密码"))).toBe(true);
    await page.getByLabel("服务密码", { exact: true }).fill("fixture-password");
    await page.getByLabel("服务用户名", { exact: true }).fill("new-user");
    await login.click();
    await expect(page.getByRole("status").filter({ hasText: "已使用刚保存的账号登录" })).toBeVisible();
    expect(loginCalls).toBe(1);
    expect(lastConfig).toMatchObject({ username: "new-user", password: "fixture-password", internal: "retained-override", session: "saved-session" });
    await expect(page.getByLabel("服务密码", { exact: false })).toHaveValue("");
    let state = (await call("/api/v1/admin/modules")).data.items.find((item) => item.manifest.id === id);
    expect(state.configuredSecrets).toContain("session");
    expect(state.manifest.mediaAccess.allowedOrigins).toEqual(["https://media.example.test"]);
    await expect(page.getByRole("button", { name: "查看日志", exact: true })).toHaveCount(1);
    await page.getByRole("button", { name: "查看日志", exact: true }).click();
    await expect(page.getByRole("cell", { name: "冷却中", exact: true })).toBeVisible();
    failLogin = true;
    await login.click();
    await expect(page.getByRole("alert")).toContainText("模块操作失败");
    failLogin = false;
    await login.click();
    await expect(page.getByRole("status").filter({ hasText: "已使用刚保存的账号登录" })).toBeVisible();
    expect(loginCalls).toBe(3);
    for (const theme of ["light", "dark"]) {
      await page.evaluate((mode) => { document.documentElement.dataset.theme = mode; }, theme);
      for (const width of [320, 375, 768, 1280]) {
        await page.setViewportSize({ width, height: 900 });
        expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1)).toBe(true);
        if (width === 375 || width === 1280) {
          await page.screenshot({ path: testInfo.outputPath(`module-settings-${theme}-${width}.png`), fullPage: true });
        }
      }
    }
    expect(errors).toEqual([]);
    await call(`/api/v1/admin/modules/${id}`, "DELETE");
  } finally { service.closeAllConnections(); await new Promise((resolve) => service.close(resolve)); }
});
