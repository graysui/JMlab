# javdb-jav-streams 设计方案

状态：已实现。联调发现宿主对未设 `allowedOrigins` 的模块拒绝一切流地址，已按你的决定修复宿主（尚未提交），详见 [ACCEPTANCE.md](ACCEPTANCE.md) §3。本文按确认时的方案写成，与实现不一致处已就地标注，以验收报告为准。
适用宿主：当前工作区 JMlab（分支 `frontend-management-refactor`）。宿主行为以 `internal/module/`、`internal/playback/`、`internal/catalog/` 的实际代码为准。

## 1. 范围

| 项 | 决定 |
| --- | --- |
| 模块 ID | `javdb-jav-streams` |
| 类型 | `composite`，传输 `http`，本地 ZIP 运行 |
| 语言与平台 | Go，`linux/amd64`，交付 ZIP 与 SHA256 |
| 信息来源 | JavDB App API，仅有码榜单：日榜、周榜、月榜、Top250 |
| 视频来源 | Jable、MissAV。**SupJav 本版不做** |
| 媒体类型 | 一律 `movie`，`isAdult=true` |
| 存放 | `local-modules/javdb-jav-streams/`，已被 `.gitignore` 忽略，不进主仓库提交 |

不做：SupJav、欧美和 FC2 榜单、手填 `cf_clearance`、模块自带媒体代理、宿主直链放行、无水印封面。

## 2. 宿主契约约束（实现必须遵守）

以下均来自对宿主代码的核对，不是假设。

| 约束 | 位置 | 对设计的影响 |
| --- | --- | --- |
| 榜单任务整体限时 5 分钟，逐项串行调用详情，并触发视频发现 | `internal/catalog/module_rankings.go:220,274,303` | Top250 必须靠模块后台预取，否则任务超时失败 |
| 榜单任一项详情失败即整个任务失败，保留旧快照 | 同上 `:276` | 详情接口失败时用列表字段兜底，不抛错 |
| 榜单条目最多 250，`rank` 1~250 且不重复 | 同上 `:231,293-299` | Top250 按名次填 `rank` |
| 榜单入库对已有条目只更新、不删除；旧快照仅置非当前 | `:315`，`module_metadata.go:219` | 满足“只增不删”；已有字段每次被详情覆盖，除非宿主字段锁定 |
| 单次 discover 与每个候选的 resolve 各 2 秒 | `internal/playback/module_discovery.go:19-21` | 并行探测限时 1.8 秒 |
| 候选解析失败会使整轮发现报错 | `module_discovery.go:231-240` | discover 只返回已确认可解析的候选 |
| 每个媒体每模块最多 100 个候选 | `module_discovery.go:220` | 本模块最多返回 2 个 |
| 模块流固定经宿主中继，`DirectPlay=false` | `internal/playback/module_sources.go:83` | 客户端永远连宿主；不做直链 |
| Jellyfin 的 `RequiredHttpHeaders` 固定为空 | `internal/playback/jellyfin_media.go:59` | 上游头只能走 `resolve` 的 `requiredHeaders`，供宿主中继使用 |
| Jellyfin 备选源只收 `hls`、`http`；`redirect` 扣分且不进备选 | `internal/playback/service.go:1260,2040` | 候选协议一律 `hls` |
| 源名称取候选 `label`，空则回落清单名称 | `module_discovery.go:262-264` | 版本信息必须拼进 `label` |
| 流地址复用到 `expiresAt` 前 30 秒；模块未给有效期则用宿主默认 10 分钟 | `module_sources.go:122-130,152-154`，`service.go:42-43` | 模块必须显式返回 `expiresAt` |
| 到期后用保存的 `encryptedPayload` 重新 `resolve` | `module_sources.go:131-135` | payload 只能存站点页面地址，不能存流地址 |
| **宿主对未设 allowedOrigins 的模块拒绝一切流地址**（文档称"默认放行公开 HTTPS"，代码不符） | `internal/playback/module_network.go:96-97`、`internal/stream/validation.go:72-74` | 联调实测确认。MissAV 可用 `allowedOrigins: ["https://surrit.com"]` 授权；Jable 的流是 `*.mushroomtrack.com` 下每次不同的子域，`allowedOrigins` 不支持通配符，无法授权，需修宿主 |
| 宿主拉流不使用环境代理，也不带 Chrome TLS 指纹 | `docs/module-developer-guide.md:253` | 模块代理设置只作用于模块自己的页面请求 |
| 宿主拉图仅接受 HTTPS，不带 Referer；对 `jdbstatic.com`、`spfcas.com` 自动改写并经 `wsrv.nl` 重试 | `internal/image/service.go:324-340,823,859-886` | 封面优先使用 `c0.jdbstatic.com` 路径 |
| 动作 10 秒、结果 1 MiB；`readOnly` 动作不能返回 `configPatch` | `internal/module/actions.go:152,163,167` | 登录动作不标 `readOnly` |
| 候选一旦写入宿主不会因某轮发现为空而删除 | `docs/module-developer-guide.md:259` | 站点下架后源仍在，播放时才报不可用 |
| 所有榜单入库条目都进默认库 `library-default` | `module_metadata.go:261` | 模块无法改变；四个虚拟库用过滤区分 |
| 发现结果宿主缓存成功 30 秒、普通错误 3 秒 | `docs/module-developer-guide.md:260` | 模块自有缓存是第二层 |

## 3. 清单要点

```text
id:        javdb-jav-streams
type:      composite
transport: http（由 runtime 启停，不写 transport.url）
runtime:   os=linux arch=amd64 executable=<包内相对路径>
supportedItemTypes: [movie]
permissions: 不申请宿主存储；token 通过 configPatch 保存
mediaAccess: 不设（依赖宿主"未声明则只允许公开 HTTPS"的默认策略；宿主原代码与文档不符，已修复，见 ACCEPTANCE.md §3）
```

- caps 必须声明 `supportsStreams: true`、`supportsSearch`、`supportsRankings: true`，`availableRankingTypes` 列出榜单。
- 清单显式声明 `rankings`，使宿主可用榜单任务与定时设置：

| `id` | `periods` | `maxPages` |
| --- | --- | --- |
| `censored` | `daily`、`weekly`、`monthly` | 1 |
| `top250` | `all` | 10（每页 25 条） |

- 显式声明后，虚拟库模板的 `rankingScopes` 必须与之匹配。
- 本地 ZIP 的环境变量：`JMLAB_MODULE_LISTEN_ADDR`、`JMLAB_MODULE_TOKEN`（所有 RPC 校验 Bearer）、`JMLAB_MODULE_DATA_DIR`（卸载保留，不在配置备份内）。启动须在 8 秒内开始监听。

## 4. 配置与动作

### 4.1 配置字段（`configSchema`）

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `javdbHost` | string | 默认 `https://apidd.czssdgz.com`，可改 |
| `javdbUsername` | string | 登录用户名 |
| `javdbPassword` | password | 秘密字段，不回显，空输入表示保留旧值 |
| `sessionToken` | password | 秘密字段，仅由登录动作通过 `configPatch` 写入，用户不手填 |
| `streamTtlMinutes` | number | 流地址缓存时长，默认 120，最小 1 |
| `jableMirror`、`missavMirror` | string | 镜像域名覆盖，高级设置 |
| `upstreamProxy` | string | 可选 HTTP/SOCKS 代理，仅作用于模块自己的请求，高级设置 |
| `signClientId`、`signSalt`、`userAgent`、`appVersion` | string | 签名与请求头常量，默认取自 javdb-cli（MIT），高级设置，可覆盖 |

秘密字段不允许声明默认值。含凭证的连接要求 HTTPS 或回环地址，不为演示关闭校验。

### 4.2 动作（`actions`）

| `id` | `readOnly` | 行为 |
| --- | --- | --- |
| `login` | 否 | 以用户名密码登录 JavDB，成功后 `configPatch` 保存 `sessionToken`；失败返回可读原因 |
| `check` | 是 | 检查 JavDB 主机与签名、登录状态、Jable、MissAV、封面路径的连通性；被拦时显示原因 |

提示文案：榜单更新时间请在宿主的榜单设置里选择，模块不再自建。

## 5. 信息模块（JavDB）

### 5.1 请求

- 公共请求头：`jdsignature`（`{unix秒}.{clientID}.{md5(unix秒+salt)}`，有效期约 300 秒，每次请求现算）、`accept-language`、`connection`、`user-agent`；登录后加 `authorization: Bearer <token>`。
- 公共 query 参数 8 个：`app_channel`、`app_version`、`app_version_number`、`platform`、`system_version`、`device_model`、`device_name`、`device_uuid`。
- 响应业务失败时可能仍是 HTTP 200 且 `success:0`，以 `action` 字段为准。字段类型可能在数字与字符串、字符串与对象之间摇摆，解码要宽容。

### 5.2 榜单

| 榜单 | 接口 | 备注 |
| --- | --- | --- |
| `censored` 日、周、月 | `GET /api/v1/rankings?type=0&period=daily\|weekly\|monthly` | 一次约 60 条，无分页；**该路径缺少线上实测，实现第一步先验证** |
| `top250` | `GET /api/v1/movies/top?type=all&type_value=all&page=N&limit=25` | 需要登录；未登录返回 `JWTVerificationError` |

- 条目：`sourceId` 为 JavDB 内部 ID，`providerIds.code` 为番号，`itemType=movie`。
- 榜单响应的 `rankingType`、`period` 须与请求一致，`observedAt` 用 RFC3339。
- Top250 失败（登录失效）：返回错误，宿主保留旧快照；`check` 动作与模块页提示“登录已失效，请重新登录”。**不自动重登**，避免与手机 App 互相踢线。日、周、月榜不受影响。

### 5.3 详情

- 接口 `GET /api/v4/movies/{id}`。
- 映射：标题、原标题、简介、发行日期、时长；评分与评分人数；演员 → actor，片商 → studio，标签 → tag；`isAdult=true`。
- 详情失败时用榜单列表字段兜底，保证榜单任务不整体失败。
- 已入库条目的字段每次会被覆盖，手改字段依靠宿主的字段锁定保护。

### 5.4 封面

按 `Priority` 从高到低写入 `images`：

1. 把 App 返回的加密地址改写为 `https://c0.jdbstatic.com/covers/<ID前两位小写>/<ID>.jpg`（宿主对该域名有 `wsrv.nl` 重试）。
2. 用 `/startup` 的 `web_image_prefix` 拼出同一张图的备选。
3. 仅当 MissAV 命中该番号：`https://fourhoi.com/<番号小写>/cover-n.jpg`。该源需 `Referer: https://missav.ai/`，宿主拉图不带 Referer，只作最后兜底。

全部失败时不返回封面，不返回加密地址。接受 `jdbstatic` 封面可能带水印；要无水印版本需改宿主，不在本模块范围。

## 6. 视频模块（Jable、MissAV）

### 6.1 番号与匹配

- 归一：大写加连字符，`abc123` → `ABC-123`。比较前去掉 `-C`、`-UC`、`-U`、`-UNCENSORED-LEAK` 等后缀。
- 从候选标题或 slug 提取番号，与榜单番号精确比对，不做标题模糊匹配。

### 6.2 站点取流（以 UAV-Downloader 源码为参考，真实站点有效性未验证）

| 项 | Jable | MissAV |
| --- | --- | --- |
| 搜索 | `/search/?q={番号}` | `/search/{番号}` |
| 页面 slug | 含番号 | 含番号，可带 `-chinese-subtitle` 等后缀 |
| 取流 | 视频页 HTML 中首个 `.m3u8` | 视频页内 `eval(function(p,a,c,k,e,d)...)` 打包脚本，纯字符串解包后正则取 `.m3u8`，不执行 JS |
| 中字证据 | 视频页里指向 `/categories/chinese-subtitle/` 的链接（实测：有中字页含，无中字对照页不含；分类页本身忽略 `?q=` 检索，不能按番号检索） | slug 后缀 `-chinese-subtitle(s)`（实测可从中字分类页取到真实的该后缀页面） |
| 请求头 | 仅 UA | UA、`Referer`、`Origin`（镜像域名）；CDN 为 `surrit.com` |

- 参考项目靠 `curl_cffi` 的 Chrome TLS 指纹绕 Cloudflare。Go 里用 `utls` 复现，**库与效果尚未验证**。
- 标题里的“中文字幕”字样不当作字幕证据；字幕是站点烧录的硬字幕，没有独立字幕轨，因此不返回 `subtitles`。
- 每站只留一个源：有中字版取中字版，否则取无字幕版；同等条件取可解析的最高清晰度。
- `label`：`Jable`、`MissAV`；命中中字版为 `Jable（中字）`、`MissAV（中字）`。
- `protocol` 一律 `hls`。MissAV 的 `Referer` 与 `Origin` 放进 `resolve` 返回的 `requiredHeaders`；不返回 `requiresProxy`，`DirectPlay` 由宿主强制为 false。

### 6.3 discover 与 resolve

- `discover`：两站并行搜索并提取流地址，整体限时 **1.8 秒**。只返回已确认可解析的候选；超时、被拦、未命中的站点不出现，也不报错。结果写入模块内存缓存。
- `resolve`：直接取缓存；缓存缺失时用 `encryptedPayload` 里的站点页面地址重新取流。
- `encryptedPayload` 只存站点页面地址与番号，不存流地址。
- `probe`：有界、可取消，不读取完整视频。

### 6.4 缓存

| 缓存 | 时长 | 说明 |
| --- | --- | --- |
| 命中（该站有资源） | 约 10 分钟 | 番号 + 站点为键 |
| 未命中 | 约 2 分钟 | 避免反复请求被限流 |
| 流地址有效期 `expiresAt` | 默认 120 分钟，可配（最小 1） | 能从流地址参数（如 `t=`、`expires=`）解析出真实过期时间时，取较早者 |

同一番号的并发请求合并为一次上游请求。`expiresAt` 内宿主不会再调用 `resolve`，所以上游若在更短时间内失效，播放会失败直到宿主重新解析；这是宿主机制，模块无法强制每次播放重取。

### 6.5 Top250 预热

榜单接口返回第一页后，模块在后台以 4 并发预取详情与两站发现结果。宿主随后串行调用时基本命中缓存，使 250 项在 5 分钟内完成。预热失败不影响榜单返回。

## 7. 虚拟库

四个虚拟库模板：**日榜、周榜、月榜、Top250**，均按榜单范围筛选，并带 `filter.hasPlayableSource=true`，只有出现可播放源的条目才进库。榜单每导入一项宿主就触发视频发现（`catalog/module_rankings.go:303`，`cmd/jmlab/main.go:73`），导入后自动生效。

宿主行为，模块无法改变：

- 所有导入条目仍进入默认库 `library-default`，没有资源的条目也在其中。
- 已发现的源不会被删除。站点下架后条目保留，播放时提示源不可用。
- 视频模块的 `libraryScope` 是宿主管理设置，决定哪些媒体可由本模块提供视频，不增加用户权限。

## 8. 安全与数据

- 不把凭据、签名常量、真实账号写入仓库；`sessionToken` 与密码仅保存在宿主加密配置中。
- 不回显秘密字段；空输入保留，清除要显式操作。
- 上游错误按不可信文本处理，响应体有大小上限，请求可取消且有界。
- 配置按请求解码 `X-JMlab-Module-Config`，不把某次请求的配置写入全局变量，避免污染其他宿主或旧请求。
- 备份边界：`JMLAB_MODULE_DATA_DIR` 不在宿主配置备份内；模块不在其中保存凭据。

## 9. 已知风险（需联网实测）

1. JavDB 签名常量可能已被轮换（2026-10 有公开报告）；`apidd.czssdgz.com` 没有资料确认能用于这套接口。
2. `/api/v1/rankings` 缺少线上实测，另一项目实测 `/v1/rankings/movies` 返回 404。
3. Top250 导入受宿主 5 分钟上限约束，依赖预热生效。
4. 宿主拉流不走代理、无 Chrome 指纹；CDN 是否校验指纹未知。已确认服务器可直连两个站。
5. MissAV 封面防盗链对不带 Referer 的宿主拉图是否一定 403 未验证。
6. 上游 Cloudflare 策略与站点结构随时可能变化，UAV-Downloader 的规则未在真实站点复核。
7. Jellyfin 第三方客户端的实际播放（格式、拖动、解码）未验证。
8. JavDB `score` 的量程在公开资料中无法确认（推测 5 分制）。实现只接受 0–5 的值并换算为 10 分制，其余丢弃；需联网实测。

## 10. 验证策略

- 单元与集成测试使用假 JavDB 服务和假站点：签名、登录、榜单、番号归一与匹配、两站解析、缓存与并发合并、1.8 秒超时、配置隔离。
- 真实站点只提供联网冒烟脚本，由用户在自己的网络里运行：主机、签名、榜单、登录、两站取流、封面路径、CDN 连通性。**没有跑过的内容不报告为已验证。**
- 宿主侧验证：ZIP 上传与网址导入、安装、启停、更新回退、重启恢复、热切换后旧票据失效。
