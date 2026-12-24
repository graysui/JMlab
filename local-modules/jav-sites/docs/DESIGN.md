# jav-sites 与 jav-missav 模块设计方案

状态：`jav-missav` 0.1.0 已实现并通过自动化与隔离宿主验证（详见 [ACCEPTANCE.md](ACCEPTANCE.md)）；其余 3 站预留复用共享底座。
适用宿主：当前工作区 JMlab（基线提交 `bc5c359` 含当前未提交工作树）。宿主行为以 `internal/module/`、`internal/catalog/`、`internal/playback/`、`internal/image/` 实际代码为准。
存放位置：`local-modules/jav-sites/`（已被主仓库 `.gitignore` 忽略，不进入公开仓库或镜像）。

---

## 1. 整体范围与多模块规划

本工作区按「**共享 Go 底座 + 4 个独立模块**」组织，为 `local-modules/site_analysis.md` 第 6 节（`jav` 类 4 站）提供独立可安装 ZIP 模块，本轮先交付 `jav-missav`，后续依次扩展其余 3 站：

| 模块 ID | 站点 | 状态 | 目标位置 |
| --- | --- | --- | --- |
| `jav-missav` | MissAV（`missav.ai` 等镜像） | **本轮优先实现** | `modules/missav/` |
| `jav-jable` | JableTV（`jable.tv`、`fs1.app`） | 预留复用底座 | `modules/jable/` |
| `jav-123av` | 123AV（`123av.com`、`sadie-shop.site`） | 预留复用底座 | `modules/av123/` |
| `jav-supjav` | SupJav（`supjav.com`、`lk1.supremejav.com`） | 预留复用底座 | `modules/supjav/` |

### `jav-missav` 核心规格

| 项 | 决定 |
| --- | --- |
| 模块 ID | `jav-missav` |
| 模块类型 | `composite`（复合模块），`transport: {"type": "http"}`，本地 ZIP `runtime` |
| 媒体类型 | `supportedItemTypes: ["movie"]`，全部条目 `isAdult: true` |
| 语言与平台 | Go 1.26（本机工具链 `.build-temp/devtoolchain/go/bin/go.exe`，`1.26.10`），同时打包 **`windows/amd64`** 与 **`linux/amd64`** 双平台 ZIP + `.sha256` |
| 分类与媒体库 | **7 个静态榜单 + 7 个独立预设媒体库模板**，每榜 `maxPages: 2`，模板不过滤 `hasPlayableSource` |
| 视频解析策略 | **仅解析本模块自己入库的作品**（不做跨模块/跨站按番号搜索）；**仅保留最高清晰度单一播放源** |
| 网页登录 / 收藏 | 本版不做 MissAV 账号 Cookie 登录与站内收藏互动 |

---

## 2. 已核对的宿主契约约束

以下约束均核对自当前工作区宿主源码与 [javdb-jav-streams](file:///c:/Users/gray/Desktop/vibecoding/JMlab/local-modules/javdb-jav-streams/docs/DESIGN.md) 实测经验：

| 约束 | 宿主位置 | 对设计的影响 |
| --- | --- | --- |
| 榜单与模板必须在 `manifest.json` 静态声明；最多 32 榜单/128 周期、`maxPages` 1～10；最多 32 模板；模板 `filter` 不支持按标签/分类名筛选 | `internal/module/rankings.go`<br>`internal/module/library_templates.go`<br>`internal/catalog/library.go` | 将 4 个主栏目 + 3 个核心语言/版本分类静态声明为 7 个 `rankings` 与 7 个独立 `libraryTemplates`；其余题材/演员通过 `entities` 写入元数据 |
| 榜单任务限时 **5 分钟**，条目上限 250；随后串行调 `detail` 并触发视频发现；**任一项 `detail` 失败即整榜失败**并保留旧快照 | `internal/catalog/module_rankings.go` | 榜单返回后触发有限后台详情预取；`detail` 失败时用榜单列表缓存的摘要字段兜底返回合法 `MediaDetail`（保留 `sourceId`） |
| 作品按 `(metadata_module_id, source_id)` 唯一标识；入库条目自动进 `library-default` 并同步模板成员；重复刷新会覆盖未锁定字段 | `internal/catalog/module_metadata.go` | `sourceId` 使用稳定的 MissAV 规范 slug（如 `abc-123`、`abc-123-chinese-subtitle`），同时在 `providerIds` 写入 `missav` 与规范 `code` |
| `discover` 与单个 `resolve` 各 **2 秒**预算；支持返回 `pending: true` + `retryAfterMs` 由宿主异步队列（1～30 秒轮询，最长 15 分钟）补齐 | `internal/playback/module_discovery.go` | `discover`/`resolve` 控制在 `1.8s` 内响应；`detail` 已抓页面时同步缓存解析结果使入库后发现即时命中，缓存未命中则入后台有界队列并返回 `pending` |
| 宿主复用已解析地址直至 `expiresAt` 前 30 秒（缺省 10 分钟）；到期用 `encryptedPayload` 重调 `resolve` | `internal/playback/module_sources.go` | `encryptedPayload` 只存稳定站点路径/slug（不存流 URL）；显式返回与配置 `streamTtlMinutes` 一致的 `expiresAt`（若流参数含更早过期时间则取较早者） |
| 未声明 `mediaAccess` 时，宿主调用 `ValidatePublicHTTPSURL` 放行公开 HTTPS（443）；`settingsUI.hideMediaAccess: true` 隐藏表单授权区且不清空服务端策略 | `internal/playback/module_network.go:96-100`<br>`internal/module/manifest.go` | 清单不声明 `mediaAccess`，配合 `settingsUI.hideMediaAccess: true` 适配动态 CDN 主机 |
| 宿主中继拉流**不会自动补 `User-Agent`**，也不使用模块代理；跨来源仅转发 `Accept`/`User-Agent`/`Referer`/`Origin` | `internal/playback/module_network.go:137-141,200-206` | `resolve` 必须在 `requiredHeaders` 显式提供 `User-Agent`、`Referer`、`Origin` |
| 宿主拉取海报只带固定 `Chrome UA` 与 `Accept`，**不带 `Referer`、不走 `utls`、不走模块代理** | `internal/image/service.go:351-369` | 阶段 0 实测 MissAV 封面（`fourhoi.com` 等）无 `Referer` 直连是否 200；若受阻需明确标记封面能力限制 |
| `424 Failed Dependency` + `{"error":{"message":"..."}}` 在当前工作树榜单/详情任务中可透传中文原因且**不计入模块熔断**；`401/403` 与 `5xx` 连续 3 次触发熔断 | `internal/module/transport_http.go`<br>`internal/catalog/module_rankings.go` | 上游 403/429 风控冷却或业务受阻时映射为 `424` 中文提示（或 `ActionResult`），严禁将上游拦截映射为 `401/403` 或 `5xx` |

---

## 3. 目录结构设计

提炼 [javdb-jav-streams](file:///c:/Users/gray/Desktop/vibecoding/JMlab/local-modules/javdb-jav-streams) 经过验证的底层组件到共享 `pkg/`，各站点模块保持独立入口、独立清单与独立构建产物：

```text
local-modules/jav-sites/
├── go.mod                              # Go 1.26，依赖 utls、golang.org/x/net 等
├── go.sum
├── docs/
│   ├── DESIGN.md                       # 本设计文档
│   ├── PLAN.md                         # 实施与验收计划
│   └── ACCEPTANCE.md                   # 验收报告（完成后补充）
├── pkg/                                # 4 站共享基础设施
│   ├── httpx/                          # utls Chrome TLS(ALPN http/1.1)、HTTP/SOCKS5 代理、串行节流、403/429/503 冷却与 Retry-After 退避
│   ├── mirrors/                        # 有序镜像列表、主镜像记忆、单镜像 403 冷却与回退
│   ├── cache/                          # LRU/TTL 缓存与 singleflight 并发合并
│   ├── unpack/                         # eval(function(p,a,c,k,e,d)...) 字典解包（纯静态替换，不执行 JS）
│   ├── code/                           # 番号提取、规范化与版本后缀识别
│   └── jmlab/                          # JMlab HTTP 服务框架：Bearer 校验、X-JMlab-Module-Config 不可变解码、
│                                       # pending 有界队列、动作路由、脱敏 JSONL 轮转日志
├── modules/
│   └── missav/                         # jav-missav 模块
│       ├── manifest.json               # 源清单（通用配置，打包脚本分平台填充 runtime）
│       ├── cmd/provider/main.go        # 进程入口（读 JMLAB_MODULE_LISTEN_ADDR/TOKEN/DATA_DIR）
│       ├── internal/missav/            # 站点 HTML 解析、榜单、搜索、详情、最高清晰度挑选、check 探针
│       ├── internal/service/           # 适配 jmlab 协议（caps/search/detail/rankings/discover/resolve/probe/actions）
│       ├── README.md                   # 模块使用与排障说明
│       └── testdata/                   # 离线脱敏 HTML/m3u8 夹具
├── scripts/
│   ├── zipdir/main.go                  # 跨平台无秘密 ZIP 打包器（正斜杠、大小写去重检查）
│   ├── smoke-missav/main.go            # 阶段 0 单样本只读外网探测工具（不写凭据）
│   ├── build-windows.ps1               # 构建 windows/amd64 ZIP + SHA256
│   └── build.sh                        # 构建 linux/amd64 ZIP + SHA256
└── dist/                               # 输出 jav-missav-<ver>-windows-amd64.zip / linux-amd64.zip 及 .sha256
```

---

## 4. `jav-missav` 清单、配置与管理动作

### 4.1 静态榜单（`rankings`）与预设模板（`libraryTemplates`）

`rankings` 定义 7 个独立类型（每类 `periods: [{"value": "all", "label": "全部"}]`，`maxPages: 2`），对应 MissAV 站点路由（阶段 0 实测确认确切路径）：

| 榜单 ID / 模板 ID | 中文名称 | 上游路径（待阶段 0 核实） | 预设模板属性 |
| --- | --- | --- | --- |
| `today-hot` | MissAV 今日热门 | `/cn/today-hot` | `itemType: "movie"`, `scope: "metadata"`, `isAdult: true`, `filter: {}`, `sort: createdAt desc` |
| `weekly-hot` | MissAV 本周热门 | `/cn/weekly-hot` | 同上 |
| `new` | MissAV 最近更新 | `/cn/new` | 同上 |
| `release` | MissAV 最新上市 | `/cn/release` | 同上 |
| `chinese-subtitle` | MissAV 中文字幕 | `/cn/chinese-subtitle` | 同上 |
| `uncensored-leak` | MissAV 无码流出 | `/cn/uncensored-leak` | 同上 |
| `uncensored` | MissAV 无码 | `/cn/uncensored`（若站点路径为 `/cn/fc2` 或 `/cn/genres/...` 依实测修正） | 同上 |

- 每个模板各自绑定对应 `rankingScopes`（`rankingType` 为榜单 ID，`rankingPeriod: "all"`），不加 `hasPlayableSource: true` 过滤。
- **排重与有序页号**：列表页解析按页面顺序提取卡片；第 2 页 `rank` 顺延第 1 页总数（1..N，上限 250），防止多页排名重复。

### 4.2 配置表单（`configSchema`）

| 字段 | 类型 | `order` | 默认值 | 说明 |
| --- | --- | --- | --- | --- |
| `missavMirror` | `string` | `10` | `missav.ai,missav.ws,missav123.com,missav.live` | 镜像域名列表（仅主机名，逗号分隔，按优先级回退） |
| `upstreamProxy` | `string` | `20` | 空 | 可选 HTTP/HTTPS/SOCKS5 代理；仅作用于模块页面请求，宿主拉流不走该代理 |
| `streamTtlMinutes` | `number` | `30` | `120` | 流地址缓存时长（分钟，最小 1，上限 1440） |

- 设置 `settingsUI: {"hideMediaAccess": true}`。
- 不依赖环境变量或全局配置；每次请求独立解码 `X-JMlab-Module-Config` 生成不可变配置指纹。

### 4.3 管理动作（`actions`）

| 动作 ID | `readOnly` | 功能与返回 |
| --- | --- | --- |
| `check` | `true` | 检查镜像连通性（主列表探测）及单样本页面解析、最高清晰度提取和封面可达性，返回结构化中文诊断表 |
| `logs` | `true` | 读取最近 200 条倒序脱敏日志（时间、类型、站点、主机、状态码、耗时 ms、结果、冷却秒数、slug） |

---

## 5. 元数据与最高清晰度视频链路设计

### 5.1 搜索、详情与容错
- **搜索（`POST /api/v1/search`）**：请求 `/cn/search/<query>?page=<n>` 解析卡片（`sourceId` 为页面规范 slug，提取 `title`、`posterUrl`、`sourceUrl`、`providerIds: {"missav": slug, "code": workCode}`），统计分页得近似 `total`；空结果返回 `items: []`, `total: 0`。
- **详情（`POST /api/v1/detail`）**：请求 `/cn/<slug>`，解析：
  - `title`（优先 `<h1>`，兜底 `og:title`）、`overview`（`og:description`）、`releaseDate`（`time[datetime]`）、`productionYear`、`runtimeSeconds`（`og:video:duration`）；
  - `entities`：演员（`actor`）、标签/题材（`genre`）、系列/片商/导演（`tag`/`studio`/`director`）；
  - `images`：封面 `og:image`（`type: "poster"`）；
  - `providerIds`：`{"missav": slug, "code": workCode}`（无番号如素人类留空 `code`）；
  - **页面流同步预提取**：拿到详情页 HTML 时顺便解包提取流信息存入共享流缓存（带当前配置指纹），使宿主入库后紧接着触发的 `stream/discover` 命中内存缓存、无需二次抓取页面。
  - **兜底**：若详情请求失败且内存中存有近期榜单/搜索摘要（30 分钟 TTL），回退构造合法 `MediaDetail`（保证 `sourceId` 一致）避免整榜任务失败；既无详情又无摘要且属于受阻冷却时返回 `424` 中文错误。

### 5.2 视频发现、最高清晰度选择与解析
1. **`POST /api/v1/stream/discover`**：
   - **只服务本模块条目**：仅从 `req.ProviderIDs["missav"]` 识别目标 slug（严格校验为合法 `^[a-z0-9][a-z0-9-]{1,120}$`）；若缺失（说明该条目并非本模块导入，或不属于 MissAV），**直接返回 `{"candidates": []}`**，不发起站内搜索。
   - **快速路径**：查本配置指纹的流缓存；命中且确认有可用最高源 → 直接返回单一候选；命中为「确定无源」→ 返回空 `candidates`；未命中或处于冷却 → 若能在 `1.8s` 内通过后台有界队列完成抓取则返回结果，超时未完成则保持后台任务继续跑并立即返回 `{"candidates": [], "pending": true, "retryAfterMs": 3000}`。
   - **候选结构**：
     - `candidateId`: `"missav:" + slug + ":best"`（稳定，不含会过期的 URL 或签名）
     - `label`: 如 `"MissAV 1080P"` / `"MissAV 最高画质"`（若 slug/页面含中文字幕标则拼入 `"MissAV 1080P · 中字"`）
     - `protocol`: `"hls"`
     - `quality`: 如 `"1080p"` / `"720p"`（未知时省略或按实际解析值）
     - `language`: 识别到中文字幕时 `"zh"`
     - `encryptedPayload`: `{"s":"missav","slug":"<slug>"}`
2. **最高清晰度提取逻辑（纯静态解析，不执行 JS）**：
   - 先用 `unpack` 对 `<script>` 中的 `eval(function(p,a,c,k,e,d)...)` 解包。
   - **策略 A（直接存在多清晰度子清单 URL）**：若解包文本中包含带清晰度标识的 `.m3u8`（如 `.../1080p/video.m3u8`、`.../720p/video.m3u8`、`.../480p/video.m3u8` 等，`240 <= q <= 2160`），直接取**分辨率数值最大**的那一条，作为唯一最高清晰度源（同时记录 `quality` 字符串如 `"1080p"`）。
   - **策略 B（仅存在 `playlist.m3u8` 主清单）**：若解包文本只给出 `playlist.m3u8`（或 `source='...m3u8'`），由模块附带浏览器请求头拉取该 `playlist.m3u8`（复用同一请求治理/TLS），解析 `#EXT-X-STREAM-INF`（按 `RESOLUTION` 高度优先、其次 `BANDWIDTH` 降序）选出最高清晰度子流绝对 URL；若主清单本身就是媒体分片清单（不含 `#EXT-X-STREAM-INF`）或解析无子流，则直接返回该 `m3u8` 地址。
3. **`POST /api/v1/stream/resolve`**：
   - 从 `encryptedPayload` 取 `slug`，优先读未过期的解析缓存；若未命中则在 `1.8s` 预算内现抓 `/cn/<slug>` 并选最高清晰度。
   - 返回 `streamUrl`、`protocol: "hls"`、`requiredHeaders`（`User-Agent`、`Referer: https://<host>/`、`Origin: https://<host>`）、`expiresAt`（当前时间 + `streamTtlMinutes`，若 URL 查询参数含更早过期时间戳则取较早者）、`directPlay: false`、`requiresProxy: true`。
4. **`POST /api/v1/stream/probe`**：
   - 对当前已解析最高清晰度 `.m3u8`（附 `requiredHeaders`）执行有界轻量 GET（限前 64 KiB，校验 `#EXTM3U`），返回 `{healthy, statusCode, durationMs, error}`。

---

## 6. 请求治理、安全与可观测性

- **节流与退避**：MissAV 站点级串行节流（相邻 HTTP 请求间隔 `>= 1.5s`）；跨不同配置实例共享站点节流与冷却状态，任务结果缓存按配置指纹隔离。
- **镜像与错误分类**：按配置顺序尝试镜像并记住最近成功镜像；遇到 `403` / Cloudflare challenge 特征页面时冷却当前镜像并回退下一镜像；遇到 `429` / `503` 遵守 `Retry-After` 并按 `1m -> 2m -> 4m -> 8m -> 16m` 指数退避冷却全站，冷却期不发无效请求。
- **日志脱敏**：轮转写入 `JMLAB_MODULE_DATA_DIR/requests.jsonl`（约 1 MiB 轮转保留 `.1`）并在内存保留最近 200 条供 `logs` 动作查询；仅记录时间、类型、站点、主机、状态码、耗时、结果、冷却秒数与 `slug`，不记录代理凭据、完整签名流 URL、请求头或正文。
