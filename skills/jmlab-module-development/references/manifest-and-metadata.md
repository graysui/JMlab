# 清单、管理设置与信息模块

适用于模块创建、配置表单、管理操作、信息导入、榜单及虚拟库模板。视频与宿主回调见[播放与宿主协作](playback-and-host.md)。

## 清单如何驱动宿主

清单描述连接及能力，服务实现具体业务。下面是可供改写的复合模块声明，**不是可以独立运行的模块**；不要将未实现的事件、榜单或操作保留在交付清单中。

```json
{
  "id": "example-library",
  "name": "示例媒体模块",
  "version": "0.1.0",
  "type": "composite",
  "supportedItemTypes": ["movie", "series", "season", "episode"],
  "transport": {"type": "http", "url": "http://127.0.0.1:9091"},
  "configSchema": {
    "apiKey": {"type": "password", "label": "服务密钥", "secret": true, "required": true},
    "language": {
      "type": "string", "label": "内容语言", "default": "zh-CN",
      "options": [{"value": "zh-CN", "label": "简体中文"}, {"value": "en", "label": "英文"}]
    }
  },
  "actions": [{
    "id": "check-connection", "name": "检查连接", "readOnly": true,
    "fields": {}, "columns": {"status": "连接状态"}
  }],
  "rankings": [{
    "id": "popular", "name": "热门电影",
    "periods": [{"value": "week", "label": "本周"}], "maxPages": 1
  }],
  "libraryTemplates": [{
    "id": "popular-movies", "name": "本周热门电影",
    "description": "本模块已入库的热门电影", "itemType": "movie", "scope": "metadata",
    "isAdult": false, "filter": {"minRating": 7},
    "sort": {"field": "rating", "direction": "desc"},
    "rankingScopes": [{"id": "popular-week", "name": "本周", "rankingType": "popular", "rankingPeriod": "week"}]
  }],
  "permissions": {"storage": true},
  "subscriptions": ["media.item.created"]
}
```

修改要点：

- `id` 匹配 `^[a-z0-9][a-z0-9_-]{2,62}$`，名称和版本非空。更新同一模块保持 ID；推荐语义化版本，但基线不执行完整 SemVer 校验。
- 模块类型是 `metadata/stream/composite`；媒体类型与返回内容相符。信息专用模块不声明视频能力，视频专用模块不声明榜单。
- `transport.url` 是宿主可访问的服务基址，不能含用户名、密码、查询或片段；宿主会在基址后追加 `/api/v1/...`。
- 外部 JSON 模式不执行 `entrypoint`，清单只连接独立服务；本地 ZIP 模式使用下面的 `runtime` 声明，由宿主管理程序。两者不能混用。
- `mediaAccess` 仅在视频需要额外媒体来源授权（HTTP、私网，或要把流限定在固定来源）时加入；连接令牌在宿主安装表单单独填写，不能嵌入清单。**不要想当然地省略它**：早期宿主在未声明时会拒绝一切流地址，且 `allowedOrigins` 不支持通配符，细节与版本核对方法见[播放与宿主协作](playback-and-host.md)的"媒体访问"一节。

## 制作可安装的 ZIP

先核对目标宿主的 `internal/module/packages.go`、`runtime.go` 和模块指南是否包含此能力；旧版仅导入 JSON 的宿主无法安装 ZIP。默认交付适用于服务器的 ZIP，用户要求独立部署或宿主不支持时使用外部 JSON 模式。

ZIP 根目录包含 `manifest.json`、可运行程序和必要资源，也允许只多包一层目录。以下片段与已有身份、配置和能力声明合并：

```json
{
  "transport": {"type": "http"},
  "runtime": {"os": "linux", "arch": "amd64", "executable": "bin/provider", "args": []}
}
```

发行包省略 `transport.url`、旧 `entrypoint` 和宿主生成的 `runtime.release`。程序适配 JMlab 所在机器/容器的平台；Windows 使用 `windows` 和对应 `.exe`，Alpine 需要 musl 兼容或静态程序。Go 可用 `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o bin/provider .` 构建；架构按用户目标选择，不额外构建未要求的平台。

宿主直接运行 `runtime.executable`，`args` 是独立参数数组，不经 Shell，不安装系统或语言依赖。Python/Node 源码需自带可运行解释器及依赖，或交付独立服务；不能把源码 ZIP 当成能直接安装的模块包。`args` 最多 32 项，每项 4096 字节。

模块必须读取以下启动变量，以前台进程运行，并在 8 秒内监听指定地址：

| 变量 | 用途 |
| --- | --- |
| `JMLAB_MODULE_LISTEN_ADDR` | 绑定宿主分配的 `127.0.0.1:端口`，不自行固定端口。 |
| `JMLAB_MODULE_TOKEN` | 校验所有模块 HTTP 请求的 Bearer，每次新进程可能不同。 |
| `JMLAB_MODULE_DATA_DIR` | 保存跨版本需要保留的文件；包目录会在更新时替换，不能作为持久化位置。 |

业务配置仍按请求读取 `X-JMlab-Module-Config`，不能改成依赖运行时 `.env` 或固定账号。宿主只传入必要系统环境与上述变量，不传数据库地址、主密钥和管理员密码；标准输出/错误不转发到普通宿主日志。进程与宿主同账号运行，当前没有操作系统沙箱，权限声明也不限制原生程序自行访问文件。

ZIP 最大 64 MiB、解压后 256 MiB、2048 条目、清单 64 KiB；不放秘密、绝对/越界路径、反斜杠、链接、设备文件和大小写重复路径。交付实际 ZIP 和 SHA256，通过页面本地上传与公网网址导入测试。网址必须是 HTTP/HTTPS 公网 ZIP 直链，支持最多 5 次重定向，禁止 HTTPS 降级及内网/本机来源；无需为本地上传公开私有模块。

`POST /api/v1/admin/modules/packages/inspect` 接收首个 multipart `file` 或 `{url,sha256?}`，不运行代码；返回 `packageToken/manifest/sha256/expiresAt/revision`。预览绑定管理员、保留 15 分钟，最多 4 个待安装包。`POST /api/v1/admin/modules/packages/install` 提交 `{packageToken,moduleId,revision,enabled,config,clearSecrets?,mediaAccess?}` 完成安装或更新；已有模块必须使用读取时 revision，新安装留空。取消用 `DELETE /api/v1/admin/modules/packages/{packageToken}`。JSON 清单不能绕过 ZIP 接口启动程序。

更新保持 ID，新版本先启动并检查再切换；失败保留原版本。配置保存通常复用进程，停用停止程序，启用及宿主重启恢复，异常退出按 2～64 秒退避重试。卸载删除受管理程序和连接配置，保留 `.data/<id>`、媒体和观看记录。配置备份不含程序和 `.data` 文件，需另备；恢复缺程序时重新导入同 ID ZIP，沿用恢复中的配置。

**本地源码不随宿主热加载。** Air/Vite 重建宿主与前端，不会重新编译已安装模块程序。模块源码修改后，构建新的对应平台 ZIP，经 inspect/install 更新；不要覆盖正在运行的 exe。分平台 stage 生成发行清单，避免为本机联调改掉源清单的目标平台，打包脚本不要顺带清除其他平台交付物。更新前后核对旧配置、秘密字段标记、适用库、媒体授权及模块持久文件；不修改业务配置的更新应省略相应字段以保留旧值。

## 握手和按请求配置

`GET /api/v1/caps` 返回以下结构；本例假定对应接口全部实现：

```json
{
  "supportedTypes": ["movie", "series", "season", "episode"],
  "supportsSearch": true,
  "supportsRankings": true,
  "supportsStreams": true,
  "availableRankingTypes": ["popular"]
}
```

视频专用模块同样提供 caps，只开启自己的能力。清单类型与 caps 必须一致；不要声明一个类型，期望宿主自动转换为其他类型。详情专用信息模块设置 `supportsSearch: false`，仍可按明确的 `sourceId` 导入。

每个请求中：

1. 先验证 `Authorization: Bearer <模块连接令牌>`。`X-JMlab-Module-ID` 只是标识；不能用它代替认证。
2. 用标准 Base64 解码 `X-JMlab-Module-Config`，再解析 UTF-8 JSON。空值可能为 `null`，按无配置处理；按本模块 schema 校验类型和必填项。
3. 从验证后的配置创建请求上下文或复用对应的不可变客户端。上游 API Key 与模块连接令牌是两种凭据。
4. 预检 caps 不依赖宿主反向服务。凭据或上游不可用时返回合适错误，不能伪报连接成功。

Base64 不加密。含连接令牌或秘密配置时，宿主只接受 HTTPS 或本机回环地址。普通 JSON 成功响应使用 2xx 与 `application/json`；除事件可用 204 外，需要响应体的接口不要返回空体。错误使用恰当的非 2xx，不返回 `200 {"error":...}` 让宿主误判成功。

## 动态管理页面

`configSchema` 支持 `string/password/number/boolean/json`；`secret: true` 和 `password` 标记秘密。秘密字段不放默认值，文字字段可使用 `options:[{value,label}]`，最多 128 选项。配置应有用户能理解的标签和说明，不让用户输入不透明内部 ID。

目标宿主支持时使用以下展示能力；旧宿主可能忽略字段，必须验证实际页面：

| 声明 | 语义和边界 |
| --- | --- |
| `configSchema.<key>.order` | 整数升序，缺省为 0；不要依赖 JSON 对象键顺序安排表单 |
| `configSchema.<key>.hidden: true` | 不显示输入，保留 schema、旧值和 configPatch；不等于 secret，也不允许无来源地填入隐藏必填值 |
| 普通字符串 `default` | 新值缺失或旧值为空字符串时显示默认内容；秘密字段不回显、不设默认值，不能只用 placeholder 假装已配置 |
| `actions[].afterField` | 无额外 fields 的操作放在指定可见配置字段后；点击先保存，再使用保存响应的新 revision 调用 |
| `settingsUI.hideMediaAccess: true` | 只隐藏媒体授权编辑器，保存不提交清空授权；后端网络校验保持生效 |

按用户任务排列关联字段：同级站点地址连续显示、账号在密码前、登录靠近凭据，除非用户另有明确顺序。仅模块日常无需维护的内部参数适合隐藏，连接诊断和失败恢复仍应可用。不要在宿主按特定模块 ID 或字段名定制布局。

宿主在模块页面渲染 `actions`：

| 功能 | 声明及实现方式 |
| --- | --- |
| 检查连接、列出账号等只读操作 | `readOnly: true`，返回消息、状态或列表 |
| 添加、修改、删除外部记录 | `fields` 声明输入，`columns` 声明展示列；破坏性操作加 `confirmation` |
| 登录后保存上游会话 | 返回 `configPatch`，只包含已在 `configSchema` 声明的字段 |

模块接收 `POST /api/v1/actions/{actionID}`，请求是 `{"input":{}}`；宿主 API 的 `{revision,input}` 不会原样传入。响应示例：

```json
{"message":"连接正常","values":{"status":"正常"},"items":[]}
```

`configPatch` 由宿主验证、加密保存并替换模块注册版本，不送到浏览器；只读操作不能返回配置更新。普通消息、嵌套 values/items 仍由模块负责脱敏，不能依赖宿主过滤任意层级秘密。操作最多 32 项，每项输入与展示列各最多 32 项；操作 ID 使用模块 ID 的格式。

### 带账号的上游：登录动作的设计检查

上游需要账号密码时，按下面几条设计，这些都是实际踩过或宿主代码里确认的：

- **用户名放普通字段，密码和会话凭据放秘密字段。** 登录动作读取请求配置里已保存的用户名密码，成功后用 `configPatch` 写回会话凭据字段（该字段也要在 `configSchema` 声明为秘密）。因此登录动作**不能**标 `readOnly`，"检查连接"可以。动作的 `input` 字段只能是动作自己声明的字段，不能顺手夹带配置。
- **登录必须使用刚保存的配置。** 支持 afterField 时把登录放在凭据旁，宿主先保存当前输入，再用返回的新 revision 执行；旧宿主则明确指引先保存再登录。动作本身不读取浏览器未保存的内容，失败不丢弃可恢复输入；保存成功后秘密输入可清空，原秘密仍由宿主保留。
- **先弄清上游是否单会话。** 如果新登录会让其他设备掉线（常见于只允许一个会话的账号，用户手机上的 App 会被挤下线），**不要自动重新登录**，否则模块和用户手机会反复互相挤掉。凭据失效时让需要登录的部分失败并提示"请重新登录"，由用户手动触发；不需要登录的部分不受影响。在登录动作的说明和成功消息里写明这个副作用。
- **禁止在检查动作或配置说明中写死“某接口免登录”的假设。** 上游站点的鉴权策略可能随时收紧（例如原本公开的列表/榜单突然要求登录）。只读 `check` 动作在未保存会话凭据时，应对代表性的核心业务入口（例如启动握手与一个轻量列表/榜单入口）做实际探测，根据真实响应报告“免登录 / 需要登录 / 已失效”，不要把某次调研时的上游策略写死为静态提示。
- **失败与诊断文案要面向任务中心与运行日志设计。** 宿主“任务中心”和“运行日志”会直接展示模块返回的错误信息与操作结果：请返回简洁、可恢复的中文说明（例如指引用户去模块「功能设置」填写账号并执行某操作），严禁拼接英文异常栈、原始上游 HTML 或凭据；具体状态码分类（业务端推荐 `424`、动作端返回 `200` `ActionResult` 的差异）见[错误状态码、熔断与用户提示](playback-and-host.md#错误状态码熔断与用户提示)。
- **登录和检查连接使用本次请求的配置**，可复用同配置的不可变客户端，不能复用其他账号或旧会话。指纹包含所有影响客户端和结果的配置；仅登录使用、每次从请求读取的用户名密码可不进入业务缓存指纹，不能把此例外推广到访问令牌或实际参与查找的账号身份。

宿主管理员操作接口为 `POST /api/v1/admin/modules/{moduleID}/actions/{actionID}`，需要当前 `revision`；Cookie 会话还需要 CSRF。不要绕过宿主在浏览器中直连模块服务。

## 信息接口与稳定标识

| 模块路径 | 请求 | 成功响应 |
| --- | --- | --- |
| `POST /api/v1/search` | `{query,itemType,page,pageSize}` | `{items:[MediaSummary],total}` |
| `POST /api/v1/detail` | `{sourceId,providerIds}` | `MediaDetail` 对象本身，不套 `item` |
| `POST /api/v1/rankings` | `{rankingType,period,page}` | `{rankingType,period,observedAt,items}` |

摘要使用 `sourceId/title/itemType`，按需附加 `originalTitle/releaseDate/posterUrl/sourceUrl/providerIds/rank`。空搜索结果返回 `items: []` 和 `total: 0`，分页 `total` 是总结果数。遵循上游排序，避免同一页重复条目。

详情示例：

```json
{
  "sourceId": "movie:550", "itemType": "movie", "title": "示例电影",
  "overview": "作品简介", "productionYear": 2024, "runtimeSeconds": 7200,
  "rating": 8.1, "ratingCount": 200, "isAdult": false,
  "providerIds": {"catalog": "550"},
  "entities": [{"name":"示例导演","role":"director","sourceId":"person:100"}],
  "images": [{"type":"poster","url":"https://images.example.test/poster.jpg","priority":1}],
  "extraAttributes": {"originalLanguage":"zh"}
}
```

时间以秒计，`releaseDate` 用日期字符串；不要将上游分钟直接填进 `runtimeSeconds`。人物、机构、标签等放 `entities`，角色为 `actor/director/writer/studio/genre/tag`。外部身份放 `sourceId/providerIds`，扩展属性放 `extraAttributes`，不复用片名作为唯一键。

电影与剧集可能有相同上游数字 ID，采用 `movie:550`、`series:550` 等稳定命名空间。季与单集也有独立 ID。宿主导入季/单集时另传已存在的 `parentId/indexNumber`，不能往未定义的详情字段中塞入层级并期待自动创建整部剧。

用户通过宿主 `GET /api/v1/metadata/{moduleID}/search` 搜索，再向 `POST /api/v1/metadata/{moduleID}/import` 提交 `sourceId` 和可选 `providerIds`。宿主重新读详情后幂等入库；模块不直接写业务表。后续刷新仍使用原模块，不能静默换来源改变作品身份。

## 榜单和模板相互配合

榜单声明描述可选类型、周期与页数；`caps.availableRankingTypes` 和实际接口与之对应。`observedAt` 用 RFC3339 时间，items 使用媒体摘要。类型与周期各匹配 `^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`，不是随意自然语言。

- 最多 32 类榜单，每类最多 128 周期；`maxPages` 推荐显式填 1～10。
- 宿主负责榜单任务、详情导入及快照；失败、取消或版本更换不能破坏旧快照。自动更新默认关闭，由管理员在模块页面配置，模块不要另做一套更新时间设置，只在说明里指引用户去宿主的榜单设置（支持启用开关、间隔 1～720 小时或每日固定时间、要刷新的目标榜单）。

### 大榜单的宿主约束（影响模块怎么写）

以下均来自 `internal/catalog/module_rankings.go`，榜单越大越要在设计阶段核对：

| 约束 | 后果 |
| --- | --- |
| 整个榜单任务限时 **5 分钟** | 超时即失败，旧快照保留，下次仍超时就永远导不进来 |
| 宿主按 `page` 从 1 读到 `maxPages`，某页为空即停；条目去重后**最多 250 条** | `maxPages` 要与上游真实页数一致；不分页的榜单只在第 1 页返回条目，其余页返回空 |
| 随后对**每个条目串行调用一次 `detail`**，并立即触发一次视频发现 | 250 项各要几秒，总耗时轻易超过 5 分钟 |
| **任一条目 `detail` 失败，整个任务失败**，保留旧快照 | 单项详情抖动不能抛错 |
| `detail.SourceID` 必须等于条目 `sourceId`，类型必须在模块支持范围内，否则整个任务失败 | 详情失败兜底时也必须返回同一个 `sourceId` |
| `rank` 为 0 时按位置补，范围 1～250 且不能重复；响应的 `rankingType`、`period` 非空时必须与请求一致 | 多页榜单要按页偏移算 `rank`，不要每页都从 1 开始 |
| 某页返回有效条目为 0 视为没有内容，任务失败并保留旧快照 | 上游临时返回空时不要当作"榜单清空" |

据此的做法：

- **榜单接口返回后，可在后台有限预取详情**，并合并同一 ID 请求，使宿主后续调用命中缓存；并发数和请求间隔依上游限额决定，预取失败不影响榜单返回。视频查找走独立有界队列，不拖住元数据详情或为每项重建客户端、冷却状态。
- **`detail` 失败时用榜单列表里已有的字段兜底**，保留 `sourceId`、标题等，让任务继续；确实既无详情又无列表信息时才返回错误。
- 榜单每个条目触发的视频发现正好可以用来预热模块自己的缓存。
- 需要登录才能看的榜单：登录失效或未登录时返回 `424 Failed Dependency` 与可读中文说明（切勿返回 `401/403` 或 `5xx`，避免反复重试或熔断停止整个模块），让该榜单立即失败并保留旧快照，不影响其他免登录能力。详情见[错误状态码、熔断与用户提示](playback-and-host.md#错误状态码熔断与用户提示)。
- 宿主对已入库条目只更新、不删除；已存在条目的元数据字段每次刷新会被新详情覆盖，除非用户在宿主里锁定了该字段，模块无法改变这一点，要在交付说明里告知用户。
- 虚拟库模板筛选**已入库**内容，不自动下载或创建作品。`itemType` 当前只支持 `movie/mixed`；即使支持剧集，也不能填写 `series` 作为模板类型。
- `scope` 为 `metadata/stream`，需与模块类型匹配；复合模块可分别声明。只有 metadata 范围能有 `rankingScopes`。
- `filter` 支持 `minRating`（0～10）、`years`（1900～2100）、`hasPlayableSource`、`isFavorite`；不要自行加其他模块 ID，宿主注入当前模块身份。
- 排序用 `title/code/year/rating/releaseDate/updatedAt/createdAt` 及 `asc/desc`。每模块最多 32 模板，每模板最多 128 榜单范围；显式榜单存在时，模板的类型与周期必须已声明。
- 新建库流程是模块 → 模板 → 范围。模板读取带 `revision`，创建库回传 `{moduleId,templateId,revision}`；冲突时重新读取。模板更新不会追溯修改已建媒体库。

## 契约核对位置

以目标版本为准。基线可查：[清单校验](https://github.com/graysui/JMlab/blob/2d564c9eca1047614ad70c0c84a3503749a41d8c/internal/module/manifest.go)、[HTTP 请求与响应](https://github.com/graysui/JMlab/blob/2d564c9eca1047614ad70c0c84a3503749a41d8c/internal/module/transport_http.go)、[模板约束](https://github.com/graysui/JMlab/blob/2d564c9eca1047614ad70c0c84a3503749a41d8c/internal/module/library_templates.go)、[完整开发指南](https://github.com/graysui/JMlab/blob/2d564c9eca1047614ad70c0c84a3503749a41d8c/docs/module-developer-guide.md)。
