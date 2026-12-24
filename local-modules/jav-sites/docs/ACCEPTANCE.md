# 验收报告：jav-missav 0.1.0（含 jav-sites 共享底座）

日期：2026-12-09。
目标宿主：当前工作区 JMlab（基线 `bc5c359` 含本地未提交工作树）。
开发环境：Windows amd64，缓存工具链 Go `1.26.10`（`.build-temp/devtoolchain/go/bin/go.exe`），Node `v22.23.4`，Python `3.15.2`；本机无 C 编译器。

---

## 一、已实现

### 1. 共享 Go 底座（`local-modules/jav-sites/pkg/`）
- `pkg/httpx`：`utls` Chrome TLS 指纹（ALPN 固定 `http/1.1`）、HTTP/HTTPS/SOCKS5 代理、4 MiB 响应上限、Cloudflare/限流识别、站点级串行节流（1.5 秒间隔）、403 单镜像冷却与 429/503 全站退避冷却（遵循 `Retry-After`，1～16 分钟指数退避）。
- `pkg/mirrors`：有序镜像清洗、粘性镜像记忆与按序回退。
- `pkg/cache`：有界 TTL 缓存与 singleflight 并发合并（调用方短超时不取消共享上游任务）。
- `pkg/unpack`：纯静态 `eval(function(p,a,c,k,e,d)...)` 字典解包，不执行 JS。
- `pkg/code`：番号提取规范化与字幕/无码版本识别。
- `pkg/jmlab`：JMlab HTTP 协议服务外壳、Bearer 鉴权、按请求 `X-JMlab-Module-Config` 不可变配置隔离、`424 Failed Dependency` 中文业务错误透传、有界 `pending` 后台队列与脱敏 JSONL 轮转日志（最近 200 条）。

### 2. `jav-missav` 复合模块（`local-modules/jav-sites/modules/missav/`）
- 清单与配置：`id: "jav-missav"`、`type: "composite"`、`supportedItemTypes: ["movie"]`、`settingsUI.hideMediaAccess: true`；配置 `missavMirror`、`upstreamProxy`、`streamTtlMinutes`。
- 7 个静态分类榜单（`maxPages: 2`，多页 `rank` 顺延不重复）与 7 个独立预设媒体库模板（无 `hasPlayableSource` 过滤）：
  - `today-hot`（今日热门）、`weekly-hot`（本周热门）、`new`（最近更新）、`release`（最新上市）、`chinese-subtitle`（中文字幕）、`uncensored-leak`（无码流出）、`uncensored`（无码）。
- 搜索、详情解析（演员/题材/片商/导演、简介、时长、发布日期、封面、番号 `providerIds`）、后台详情预取与详情失败摘要兜底。
- 视频链路：**仅解析本模块自己入库的作品**（依据 `providerIds.missav`，非本模块作品直接返回空列表、不跨站搜索）；`detail` 阶段同步预缓存流解析；**仅保留最高清晰度单一播放源**（优先直取解包得到的最高分辨率 `.m3u8`，仅得主清单 `playlist.m3u8` 时自动拉取解析 `#EXT-X-STREAM-INF` 选择最高分辨率子流），附带 `User-Agent`/`Referer`/`Origin` 与 `expiresAt`，并支持 `pending/retryAfterMs`。
- 只读管理动作：`check`（镜像连通与单样本解析诊断）、`logs`（最近 200 条脱敏日志）。

### 3. 双平台交付物（`local-modules/jav-sites/dist/`）
- `jav-missav-0.1.0-windows-amd64.zip`（3,822,309 字节，约 3.65 MiB）
  - SHA256：`713c631c57a6fef78f58cb766209fe45c1d2f390462b9cd284fac13f3c3e934e`
- `jav-missav-0.1.0-linux-amd64.zip`（3,755,932 字节，约 3.58 MiB）
  - SHA256：`d5e57b92dc9cd73692c417f49602ee2e330dabadd92e202c1bf14b2da7f5bcd0`

---

## 二、已验证

1. **模块单元测试、协议集成测试与静态检查**
   - 命令：`go test -buildvcs=false -count=3 ./...` 与 `go vet ./...`（覆盖 `pkg/cache`、`pkg/code`、`pkg/httpx`、`pkg/jmlab`、`pkg/mirrors`、`pkg/unpack`、`modules/missav/internal/missav`、`modules/missav/internal/service`，含 `http_e2e_test.go` 全接口回环 HTTP 协议联调）。
   - 结果：全部通过，无静态检查告警。
2. **隔离临时 JMlab 宿主端到端验证（`scripts/verify-host.mjs`）**
   - 使用独立临时目录与 SQLite 数据库启动当前工作区编译的 `jmlab.exe`（未触碰任何用户部署数据）：
     - `packages/inspect` 上传校验 `jav-missav-0.1.0-windows-amd64.zip` 通过（SHA256 一致、7 榜单、7 模板、`settingsUI.hideMediaAccess: true`）；
     - `packages/install` 安装并拉起 `bin/provider.exe`，通过 `/api/v1/caps` 进入 `active`；
     - `actions/logs` 调用返回 `200` 脱敏结果；
     - 读取 `library-templates` 并使用全部 7 个预设模板成功创建 7 个虚拟媒体库；
     - 配置 `libraryScope` 后再次通过 `inspect` + `install` 热更新，确认 `missavMirror`、`streamTtlMinutes` 与 `libraryScope` 均完整保留；
     - 停用、重新启用及重启宿主后模块自动恢复 `active`；卸载清理正常。
3. **主仓库公开边界检查**
   - `python scripts/check-public.py` 通过；`local-modules/jav-sites/` 完全处于 `.gitignore` 忽略范围，未修改主程序公开代码、未创建提交或推送。

---

## 三、阶段 0 真实站点探测记录

- 执行 `go run -buildvcs=false ./scripts/smoke-missav`（本机无系统代理环境变量，直连）：
  - `missav.ai`、`missav.ws`、`missav123.com`、`missav.live` 访问 `/cn/today-hot` 均返回 `HTTP 403`（约 5,381～5,391 字节 Cloudflare 拦截页）。
- 按约定停止重复外网请求，保留 `scripts/smoke-missav` 供你在可用代理环境下通过 `-proxy http://127.0.0.1:<端口>` 随时复测。

---

## 四、尚待真实环境与客户端验证

- **真实 MissAV 上游联通与路由确认**：需在可访问 MissAV 的代理/出口 IP 下运行 `smoke-missav -proxy ...` 或在模块页配置 `upstreamProxy` 后点击 **检查连接**，确认 7 个分类路径（尤其 `/cn/uncensored`）当前 HTML 结构、真实 `playlist.m3u8` 最高清晰度子流、宿主无 `utls` 中继拉流及无 `Referer` 封面直连是否 200。
- **Linux 包原生运行**：`jav-missav-0.1.0-linux-amd64.zip` 为静态交叉编译产物，已在 Windows 完成 ZIP 结构与 SHA256 校验，尚未在 Linux / Docker 宿主容器中原生启动验证。
- **真实客户端播放与拖动**：需在真实 Web / Jellyfin 兼容客户端验证 H.264/AAC 解码、HLS 拖动与选源显示。
- **Go 竞态检测（`-race`）**：本机无 C 编译器，未运行 `go test -race`，已用 `-count=3` 辅助验证。
