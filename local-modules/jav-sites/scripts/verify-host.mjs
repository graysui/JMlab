// 在独立临时数据库与目录中启动真实 JMlab 宿主，验证 jav-missav Windows ZIP 的
// 读取校验、安装启动、动作、7 个媒体库模板建库、热更新保留设置、启停与重启恢复。
import { spawn } from "node:child_process";
import { once } from "node:events";
import { mkdtemp, readFile, rm } from "node:fs/promises";
import { join, resolve, dirname } from "node:path";
import { fileURLToPath } from "node:url";
import { randomBytes } from "node:crypto";
import { createServer } from "node:net";

const scriptDir = dirname(fileURLToPath(import.meta.url));
const javSitesRoot = resolve(scriptDir, "..");
const jmlabRoot = resolve(javSitesRoot, "../..");
const toolchain = join(jmlabRoot, ".build-temp", "devtoolchain");
const goBin = join(toolchain, "go", "bin", "go.exe");
const tmpBase = join(toolchain, "tmp");
const zipPath = join(javSitesRoot, "dist", "jav-missav-0.1.0-windows-amd64.zip");

const workspace = await mkdtemp(join(tmpBase, "jmlab-missav-verify-"));
const jmlabExe = join(workspace, "jmlab.exe");

async function runCmd(cmd, args, env) {
  const child = spawn(cmd, args, { cwd: jmlabRoot, env, stdio: "inherit" });
  const [code] = await once(child, "exit");
  if (code !== 0) throw new Error(`${cmd} ${args.join(" ")} exited ${code}`);
}

const goEnv = {
  ...process.env,
  GOPATH: join(toolchain, "gopath"),
  GOCACHE: join(toolchain, "gocache"),
  GOTMPDIR: tmpBase,
};

console.log("[1/7] 编译隔离宿主 jmlab.exe ...");
await runCmd(goBin, ["build", "-buildvcs=false", "-o", jmlabExe, "./cmd/jmlab"], goEnv);

const probe = createServer();
probe.listen(0, "127.0.0.1");
await once(probe, "listening");
const port = probe.address().port;
await new Promise((r) => probe.close(r));
const baseURL = `http://127.0.0.1:${port}`;

const hostEnv = {
  ...process.env,
  JMLAB_ENV: "development",
  JMLAB_HTTP_ADDR: `127.0.0.1:${port}`,
  JMLAB_PUBLIC_URL: baseURL,
  JMLAB_DATA_DIR: workspace,
  JMLAB_DATABASE_URL: `sqlite://${join(workspace, "verify.db").replaceAll("\\", "/")}`,
  JMLAB_MODULES_DIR: join(workspace, "modules"),
  JMLAB_MIGRATIONS_DIR: join(jmlabRoot, "migrations"),
  JMLAB_MASTER_KEY: randomBytes(32).toString("hex"),
  JMLAB_SESSION_SECRET: randomBytes(32).toString("hex"),
  JMLAB_BOOTSTRAP_ADMIN_USERNAME: "verify-admin",
  JMLAB_BOOTSTRAP_ADMIN_PASSWORD: "Verify-Password-123!",
};

async function startHost() {
  const child = spawn(jmlabExe, [], { cwd: jmlabRoot, env: hostEnv, stdio: ["ignore", "ignore", "inherit"] });
  for (let i = 0; i < 80; i++) {
    if (child.exitCode !== null) throw new Error(`宿主提前退出: ${child.exitCode}`);
    try {
      const r = await fetch(`${baseURL}/health/ready`, { signal: AbortSignal.timeout(1000) });
      if (r.ok) return child;
    } catch {}
    await new Promise((r) => setTimeout(r, 200));
  }
  child.kill("SIGKILL");
  throw new Error("宿主未能在超时内就绪");
}

async function stopHost(child) {
  if (child && child.exitCode === null) {
    child.kill("SIGTERM");
    const force = setTimeout(() => child.kill("SIGKILL"), 5000);
    force.unref();
    await once(child, "exit");
    clearTimeout(force);
  }
}

async function api(token, method, path, body) {
  const headers = { Authorization: `Bearer ${token}` };
  let payload;
  if (body instanceof FormData) {
    payload = body;
  } else if (body !== undefined) {
    headers["Content-Type"] = "application/json";
    payload = JSON.stringify(body);
  }
  const resp = await fetch(`${baseURL}${path}`, { method, headers, body: payload });
  const text = await resp.text();
  let json;
  try { json = JSON.parse(text); } catch { json = text; }
  if (!resp.ok) throw new Error(`${method} ${path} -> ${resp.status}: ${text}`);
  return json;
}

async function login() {
  const resp = await fetch(`${baseURL}/api/v1/auth/login`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({
      username: hostEnv.JMLAB_BOOTSTRAP_ADMIN_USERNAME,
      password: hostEnv.JMLAB_BOOTSTRAP_ADMIN_PASSWORD,
      clientName: "missav-verify",
      deviceId: "missav-verify-device",
    }),
  });
  if (!resp.ok) throw new Error(`登录失败: ${resp.status} ${await resp.text()}`);
  return (await resp.json()).accessToken;
}

async function getModule(token, id) {
  const list = await api(token, "GET", "/api/v1/admin/modules");
  return (list.items || []).find((m) => (m.id || m.manifest?.id) === id);
}

async function inspectZip(token) {
  const zipBytes = await readFile(zipPath);
  const fd = new FormData();
  fd.append("file", new Blob([zipBytes], { type: "application/zip" }), "jav-missav-0.1.0-windows-amd64.zip");
  return api(token, "POST", "/api/v1/admin/modules/packages/inspect", fd);
}

let server = await startHost();
try {
  const token = await login();

  console.log("[2/7] 上传 inspect 校验 jav-missav Windows ZIP ...");
  const inspected = await inspectZip(token);
  const manifest = inspected.manifest;
  if (manifest.id !== "jav-missav") throw new Error(`模块 ID 不符: ${manifest.id}`);
  if ((manifest.rankings || []).length !== 7) throw new Error(`榜单数量应为 7，实际 ${(manifest.rankings || []).length}`);
  if ((manifest.libraryTemplates || []).length !== 7) throw new Error(`模板数量应为 7，实际 ${(manifest.libraryTemplates || []).length}`);
  if (!manifest.settingsUI?.hideMediaAccess) throw new Error("settingsUI.hideMediaAccess 应为 true");
  console.log(`  inspect 通过: id=${manifest.id} version=${manifest.version} rankings=7 templates=7 sha256=${inspected.sha256}`);

  console.log("[3/7] 安装模块并确认进程启动进入 active ...");
  const installed = await api(token, "POST", "/api/v1/admin/modules/packages/install", {
    packageToken: inspected.packageToken,
    moduleId: "jav-missav",
    enabled: true,
    config: {
      missavMirror: "missav.ai,missav.ws",
      streamTtlMinutes: 90,
    },
  });
  if (installed.status !== "installed" || installed.moduleId !== "jav-missav") {
    throw new Error(`安装返回异常: ${JSON.stringify(installed)}`);
  }
  const mod = await getModule(token, "jav-missav");
  if (!mod || mod.status !== "active") throw new Error(`安装后状态应为 active，实际 ${JSON.stringify(mod)}`);
  console.log(`  安装成功: status=${mod.status} revision=${mod.revision}`);

  console.log("[4/7] 验证 logs 动作与 7 个预设媒体库模板建库 ...");
  const logsRes = await api(token, "POST", "/api/v1/admin/modules/jav-missav/actions/logs", {
    revision: mod.revision,
    input: {},
  });
  if (!logsRes.message) throw new Error(`logs 动作未返回消息: ${JSON.stringify(logsRes)}`);
  console.log(`  logs 动作返回正常: ${logsRes.message}`);

  const tplRes = await api(token, "GET", "/api/v1/admin/modules/jav-missav/library-templates");
  if ((tplRes.items || []).length !== 7) throw new Error(`模板接口数量应为 7，实际 ${(tplRes.items || []).length}`);
  const createdLibIds = [];
  for (const tpl of tplRes.items) {
    const scope = tpl.rankingScopes[0];
    const lib = await api(token, "POST", "/api/v1/libraries", {
      name: tpl.name,
      description: tpl.description,
      itemType: tpl.itemType,
      isAdult: tpl.isAdult,
      filter: { ...tpl.filter, rankingType: scope.rankingType, rankingPeriod: scope.rankingPeriod },
      sort: tpl.sort,
      template: { moduleId: "jav-missav", templateId: tpl.id, revision: tplRes.revision },
    });
    createdLibIds.push(lib.id || lib.library?.id);
  }
  console.log(`  全部 7 个预设模板建库成功: ${createdLibIds.length} 个媒体库`);

  console.log("[5/7] 配置适用媒体库并验证热更新保留配置与适用范围 ...");
  await api(token, "PATCH", "/api/v1/admin/modules/jav-missav", {
    libraryScope: { mode: "selected", libraryIds: createdLibIds.slice(0, 2) },
  });
  const scopedMod = await getModule(token, "jav-missav");

  const inspected2 = await inspectZip(token);
  const updated = await api(token, "POST", "/api/v1/admin/modules/packages/install", {
    packageToken: inspected2.packageToken,
    moduleId: "jav-missav",
    revision: inspected2.revision || scopedMod.revision,
    enabled: true,
  });
  if (updated.status !== "installed" || updated.moduleId !== "jav-missav") {
    throw new Error(`热更新返回异常: ${JSON.stringify(updated)}`);
  }
  const d = await getModule(token, "jav-missav");
  if (!d || d.status !== "active") throw new Error(`热更新后状态异常: ${JSON.stringify(d)}`);
  if (d.config?.missavMirror !== "missav.ai,missav.ws" || Number(d.config?.streamTtlMinutes) !== 90) {
    throw new Error(`热更新未保留原有配置: ${JSON.stringify(d.config)}`);
  }
  if (d.libraryScope?.mode !== "selected" || (d.libraryScope?.libraryIds || []).length !== 2) {
    throw new Error(`热更新未保留适用媒体库: ${JSON.stringify(d.libraryScope)}`);
  }
  console.log("  热更新通过：配置与适用媒体库均完整保留");

  console.log("[6/7] 验证停用、启用与宿主重启自动恢复 ...");
  await api(token, "PATCH", "/api/v1/admin/modules/jav-missav", { enabled: false });
  const dd = await getModule(token, "jav-missav");
  if (!dd || dd.status === "active") throw new Error(`停用后状态仍为 active: ${JSON.stringify(dd)}`);
  await api(token, "PATCH", "/api/v1/admin/modules/jav-missav", { enabled: true });

  await stopHost(server);
  server = await startHost();
  const token2 = await login();
  const dr = await getModule(token2, "jav-missav");
  if (!dr || dr.status !== "active") throw new Error(`宿主重启后模块未自动恢复 active: ${JSON.stringify(dr)}`);
  console.log(`  启停与宿主重启恢复通过: status=${dr.status}`);

  console.log("[7/7] 验证卸载清理 ...");
  await api(token2, "DELETE", "/api/v1/admin/modules/jav-missav");
  const afterDel = await getModule(token2, "jav-missav");
  if (afterDel) throw new Error("卸载后模块仍存在于列表");
  console.log("全部 7 项隔离宿主端到端验证通过！");
} finally {
  await stopHost(server);
  await rm(workspace, { recursive: true, force: true }).catch(() => {});
}
