# HentaiPark 内置网址、站点实现方式与功能全景分析

本报告基于仓库内 [assets/sources/index.json](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/index.json)、全部 **101 个官方插件脚本**（`assets/sources/*.js`）、[assets/public-contract.json](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/public-contract.json) 及 Rust 核心源码统计生成。

---

## 一、框架级内置网址（非站点插件）

除站点插件外，Rust 核心与公共契约中内置了以下 3 类服务地址：

| 用途 | 内置地址 | 所在位置 |
| --- | --- | --- |
| 应用版本更新检查 | `https://api.github.com/repos/twobirdsfly/Hentai-Park/releases/latest` 与 `https://github.com/twobirdsfly/Hentai-Park/releases` | [updates.rs](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/native/park-ffi/src/source_service/updates.rs) |
| 官方插件与标签词包分发频道 | `https://raw.githubusercontent.com/drdon1234/Hentai-Park`（频道分支：`sources`、`reverse-search`、`metadata`、`tag-translations`） | [public-contract.json](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/public-contract.json) |
| 内置内容机器翻译 | `https://translate.googleapis.com/translate_a/single` | [translation.rs](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/native/park-ffi/src/source_service/translation.rs) |

> [!NOTE]
> 在离线包和录播场景下，Rust 核心内部还使用了虚拟占位域名 `https://offline.park.invalid/` 作为本地相对路径解析基址，不发起真实网络请求。

---

## 二、整体实现机制总览（7 大技术模式）

HentaiPark 的核心设计原则是**「站点业务规则全在 JS 插件里，通用网络/解密/媒体代理/存储全在 Rust 核心里」**。101 个站点全部运行在统一的 [park_runtime.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/runtime/park_runtime.js) + Rust 内置 **QuickJS (`rquickjs`)** 沙箱中，按实现方式可分为 7 类机制：

1. **网络抓取模式（3 档）**
   - **纯原生 HTTP（70 个站点，`native`/默认）**：直接经由 Rust `park-net` 发起 HTTPS 请求（带 DNS 公网/fake-ip 校验、SNI、按源分区 Cookie），通过 `JSON API` 或 `Park.html.parse` 解析 HTML，**完全不依赖 WebView**。
   - **自动回退浏览器（16 个站点，`auto`）**：默认走原生 HTTP；遇到 Cloudflare/风控或 403/503 挑战时，通过 `SourceBrowser` 回调宿主无界面 WebView 过盾并同步 Cookie。
   - **强浏览器模式（15 个站点，`browser`）**：站点强依赖浏览器指纹、年龄门或 JS 挑战，由宿主 WebView 代理页面请求（其中仅 `missav` 额外声明 `media.mode = 'browser'`）。
2. **共享运行时模板与动态域名解析**
   - 音声归档共享模板 `Park.createVoiceArchive`（`asmrgay`、`asmrmoon`）。
   - 吃瓜防失联动态发布页解析 `Park.createDomainResolver`（`feedheiliao`、`feedmrds`、`feed51cg`）；此外 `jm`、`wnacg`、`pica` 内置多线路探测与自动切换。
3. **媒体流与回环代理（50 个视频 + 6 个音声）**
   - 统一输出 MP4 直链或 HLS (`m3u8`) 线路清单，由 Rust `park-media` 在本机 `127.0.0.1` 启动一次性令牌回环服务，处理请求头/Cookie 注入、HLS AES 解密及长 TS 点播按窗转封装 fMP4，客户端系统播放器只播回环地址。
   - 2 个聚合站（`ixxx`、`tubesafari`）在无法提取直链时通过 `webVideo` 回退到受控网页播放。
4. **图片加密与切片还原**
   - **AES 加密图片（6 个站点，`imageDecrypt`）**：3 个吃瓜站 + 3 个 AI 短剧站（`huangdou`、`drama91`、`huangguo`），由 Rust `park-media` 透明解密。
   - **切片重排还原**：`jm`（禁漫天堂）根据章节/图片 ID 计算分块数，由框架按段拼回原图。
5. **特种协议与接口**
   - **GraphQL**：`x`（推特）、`catalog-fanza`（FANZA）。
   - **WebSocket 实时直播弹幕（4 个站点）**：`stripchat_asia`、`cam4`、`soop`、`xlovecam`。
   - **MTProto 协议**：`telegram` 通过打包的 GramJS（[telegram_entry.mjs](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/telegram_entry.mjs) → 609 KB [telegram.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/telegram.js)）同时支持公开网页预览与已授权会话访问。
6. **账号与认证体系**
   - **必须登录（3 个）**：`pica`（哔咔，表单+HMAC 签名登录）、`reddit`（红迪）、`cycg`（次元茶馆，登录+按需回复解锁网盘）。
   - **可选登录（10 个）**：`ehentai`（解锁里站 ExHentai）、`pixiv`、`x`、`telegram`、`missav`、`fansly`、`cool18`、`storiesonline`、`galgamex`、`catalog-fc2`。
7. **功能扩展能力**
   - **订阅更新（44 个站点）**：支持关注创作者/标签/频道并后台轮询检查新内容。
   - **帖内短视频流（4 个社区站，`postShortVideos`）**：`reddit`、`x`、`myfans`、`telegram`。
   - **在线游戏隔离沙箱（2 个）**：`itchio`、`gamcore`（独立 WebView Profile + localStorage 存档导入导出）。

---

## 三、全部 101 个内置站点与服务清单

### 1. 本子 / 漫画（`doujin`，5 个）

| 站点 | 脚本 | 内置主网址 / 声明域名 | 网络与实现方式 | 核心功能与特殊机制 |
| --- | --- | --- | --- | --- |
| E-Hentai | [ehentai.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/ehentai.js) | `https://e-hentai.org` (`e-hentai.org`, `exhentai.org`) | 原生 HTTP；HTML 解析 + `gdata` JSON API | 列表/搜索/评分筛选/多选标签/评论/随机/订阅；可选网页登录切换里站 ExHentai；图片页按需解析并刷新 key |
| 禁漫天堂 | [jm.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/jm.js) | `https://18comic.vip`（含 7 个 CDN/线路域名） | 原生 HTTP；移动端 JSON API + 加密解密/签名 | 列表/搜索/分话连载/评论/随机/订阅；自动探测切换线路；图片切片还原（`segments`） |
| nhentai | [nhentai.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/nhentai.js) | `https://nhentai.net` (`nhentai.net`) | 原生 HTTP；官方 JSON API | 列表/标签语法搜索/搜索建议/语言过滤/随机/评论/订阅 |
| 绅士漫画 | [wnacg.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/wnacg.js) | `https://www.wnacg.com`（含 `wnacg.ru`、`wn001.cfd` 等 7 个域名） | 原生 HTTP；HTML 解析 + JSON | 列表/搜索/多话合集/评论/订阅；启动自动刷新可用线路 |
| 哔咔漫画 | [pica.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/pica.js) | `https://manhuabika.com` (`manhuabika.com`, `picacomic.com`) | 原生 HTTP；移动端 JSON API + HMAC 签名 | **必须登录**；分区浏览/搜索/多话连载/互动点赞/评论/随机/订阅；自动分流探测 |

### 2. 三次元美图（`gallery`，5 个）

| 站点 | 脚本 | 内置主网址 / 声明域名 | 网络与实现方式 | 核心功能与特殊机制 |
| --- | --- | --- | --- | --- |
| PixiBB | [pixibb.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/pixibb.js) | `https://hub.pixibb.com` (`pixibb.com`) | 原生 HTTP；HTML + JSON | Cosplay/写真图集；推荐/分类/搜索/随机/评论/整套阅读/订阅 |
| 秀人网 | [xiuren.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/xiuren.js) | `https://xiuren.biz` (`xiuren.biz`) | 原生 HTTP；HTML + JSON | 工作室写真图集；热门/模特搜索/随机/评论/整套阅读/订阅 |
| PornPics | [pornpics.com](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/pornpics.js) | `https://www.pornpics.com` (`pornpics.com`) | 原生 HTTP；HTML + JSON API | 评分榜/热门/分类目录/搜索建议/相关推荐/原图阅读/订阅 |
| CosplayTele | [cosplaytele.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/cosplaytele.js) | `https://cosplaytele.com` (`cosplaytele.com`) | 原生 HTTP；HTML + JSON | Cosplay 写真；热门/角色搜索/随机/评论/整套阅读/订阅 |
| NudeCosplay | [nudecosplay.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/nudecosplay.js) | `https://nudecosplay.biz` (`nudecosplay.biz`) | 原生 HTTP；HTML + JSON | 总/月/周热门/搜索/随机/评论/整套阅读/订阅 |

### 3. 二次元美图（`illustration`，3 个）

| 站点 | 脚本 | 内置主网址 / 声明域名 | 网络与实现方式 | 核心功能与特殊机制 |
| --- | --- | --- | --- | --- |
| Danbooru | [danbooru.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/danbooru.js) | `https://danbooru.donmai.us` (`donmai.us`) | 原生 HTTP；官方 REST JSON API | 保留安全/擦边/R18 分级、标签搜索与建议、评论、原图查看 |
| yande.re | [yandere.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/yandere.js) | `https://yande.re/` (`yande.re`) | 原生 HTTP；Moebooru JSON API | 评分排序、标签搜索与建议、评论、原图查看 |
| Gelbooru | [gelbooru.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/gelbooru.js) | `https://gelbooru.com/` (`gelbooru.com`) | 原生 HTTP；HTML + JSON API | 评分排序、标签搜索与建议、评论、原图查看 |

### 4. 吃瓜图文（`feed`，3 个）

| 站点 | 脚本 | 内置主网址 / 声明域名 | 网络与实现方式 | 核心功能与特殊机制 |
| --- | --- | --- | --- | --- |
| 黑料网 | [feedheiliao.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/feedheiliao.js) | `https://155.fun` (`heiliao.com`) | 原生 HTTP + `Park.createDomainResolver` + **`imageDecrypt`** | 自动发布页找最新域名；图文混排正文 + 加密图片解密 + 内嵌 HLS/MP4 视频 |
| 每日大赛 | [feedmrds.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/feedmrds.js) | `https://mrdsk.com` (`mrds66.com`) | 原生 HTTP + `Park.createDomainResolver` + **`imageDecrypt`** | 同上（分类/标签/搜索/图文+视频离线包） |
| 51吃瓜网 | [feed51cg.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/feed51cg.js) | `https://51cg1.com` (`51cg1.com`) | 原生 HTTP + `Park.createDomainResolver` + **`imageDecrypt`** | 同上（分类/标签/搜索/图文+视频离线包） |

### 5. 里番（`anime`，5 个）

| 站点 | 脚本 | 内置主网址 / 声明域名 | 网络与实现方式 | 核心功能与特殊机制 |
| --- | --- | --- | --- | --- |
| Hanime1 | [hanime1.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/hanime1.js) | `https://hanime1.me` (`hanime1.me`) | **浏览器过盾 (`browser`)** + 原生媒体；HTML + MP4 | 里番/泡面番/3D 动画；多清晰度 MP4、评论、订阅 |
| Hanime.tv | [hanime.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/hanime.js) | `https://hanime.tv` (`hanime.tv`, `hanime-cdn.com`, `guest.freeanimehentai.net`) | 原生 HTTP + 请求签名/解码；JSON + HTML + HLS | 排行/搜索/多清晰度 HLS 播放、评论、订阅 |
| Rule34Video | [rule34video.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/rule34video.js) | `https://rule34video.com` (`rule34video.com`) | 原生 HTTP；HTML + JSON + MP4 | 评分榜/动态筛选/搜索/多清晰度 MP4、评论、订阅 |
| Iwara | [iwara.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/iwara.js) | `https://www.iwara.tv/` (`iwara.tv`) | **浏览器 (`browser`)** + 原生媒体；JSON API + 签名 + MP4 | 3D/MMD 创作视频；分级筛选、搜索、评论、多清晰度 MP4 |
| HentaiHaven | [hentaihaven.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/hentaihaven.js) | `https://hentaihaven.xxx/` (`hentaihaven.xxx`) | **浏览器 (`browser`)** + 原生媒体；HTML + JSON + HLS | 里番目录、搜索、HLS 播放 |

### 6. JAV（`jav`，4 个）

| 站点 | 脚本 | 内置主网址 / 声明域名 | 网络与实现方式 | 核心功能与特殊机制 |
| --- | --- | --- | --- | --- |
| MissAV | [missav.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/missav.js) | `https://missav.ai` (`missav.ai`) | **浏览器 (`browser`) + 浏览器媒体 (`media:browser`)**；HTML + Packer 解包 + HMAC + HLS | 多清晰度 HLS、相关推荐（Recombee）、可选网页登录与收藏互动、订阅 |
| JableTV | [jable.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/jable.js) | `https://jable.tv` (`jable.tv`) | **浏览器 (`browser`)** + 原生媒体；HTML + HLS | 分类目录、热门、搜索、HLS 播放、订阅 |
| 123AV | [av123.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/av123.js) | `https://123av.com` (`123av.com`, `sadie-shop.site`) | **浏览器 (`browser`)** + 原生媒体；HTML + JSON + HLS | 推荐/热门/搜索/多线路与相关推荐、HLS 播放、订阅 |
| SupJav | [supjav.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/supjav.js) | `https://supjav.com` (`supjav.com`, `lk1.supremejav.com`) | **浏览器 (`browser`)** + 原生媒体；HTML + 多外链播放器（VOE 等）解包 + HLS | 热门、分类、搜索、多线路自动解析、订阅 |

### 7. 综合成人视频（`adult`，10 个）

| 站点 | 脚本 | 内置主网址 / 声明域名 | 网络与实现方式 | 核心功能与特殊机制 |
| --- | --- | --- | --- | --- |
| Pornhub | [pornhub.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/pornhub.js) | `https://www.pornhub.com` (`pornhub.com`) | `auto` + 原生媒体；HTML + 播放器 JSON | 推荐/搜索/多清晰度/评论/订阅/创作者完整视频列表 |
| XVideos | [xvideos.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/xvideos.js) | `https://www.xvideos.com` (`xvideos.com`) | 原生 HTTP；HTML + JSON | 排行/标签索引/搜索/相关推荐/楼中楼评论/订阅 |
| xHamster | [xhamster.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/xhamster.js) | `https://xhamster.com` (`xhamster.com`) | `auto` + 原生媒体；HTML + JSON + 十六进制解码 + HLS | 推荐/搜索/多清晰度 HLS/订阅 |
| 91视频 | [porn91.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/porn91.js) | `https://91porn.com` (`91porn.com`) | 原生 HTTP；HTML + JSON + MP4 | 推荐/筛选/搜索/评论/原画播放/订阅 |
| SpankBang | [spankbang.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/spankbang.js) | `https://spankbang.com` (`spankbang.com`) | **浏览器 (`browser`)** + 原生媒体；HTML + MP4 | 分类/推荐/搜索/多清晰度 MP4/评论/订阅 |
| Eporner | [eporner.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/eporner.js) | `https://www.eporner.com/` (`eporner.com`) | 原生 HTTP；JSON API + HTML + MP4 | 分类/搜索与建议/多清晰度 MP4/评论 |
| Thumbzilla | [thumbzilla.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/thumbzilla.js) | `https://www.thumbzilla.com` (`thumbzilla.com`) | `auto` + 原生媒体；HTML + JSON + MP4 | 热门/筛选/搜索/多清晰度 MP4/订阅 |
| iXXX | [ixxx.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/ixxx.js) | `https://www.ixxx.com` (`ixxx.com`) | **浏览器 (`browser`)** + 原生媒体；多上游站点直链解码 + **`webVideo`** | 视频聚合搜索；支持解析常见上游原画，其余走受控网页播放；订阅 |
| TubeSafari | [tubesafari.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/tubesafari.js) | `https://tubesafari.com`（含 `xhcdn.com`、`phncdn.com` 等 6 域） | 原生 HTTP；多上游站点直链解码 + **`webVideo`** | 同上（聚合搜索 + 优先原生播放 + 网页兜底 + 订阅） |
| 肉视频 | [rouvideo.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/rouvideo.js) | `https://rou.video` (`rou.video`) | 原生 HTTP；HTML + JSON-LD + HLS | 分类/搜索/原生 HLS 播放 |

### 8. 短视频（`shortvideo`，8 个）

| 站点 | 脚本 | 内置主网址 / 声明域名 | 网络与实现方式 | 核心功能与特殊机制 |
| --- | --- | --- | --- | --- |
| Tik.porn | [tikporn.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/tikporn.js) | `https://tik.porn/` (`tik.porn`) | **浏览器 (`browser`)** + 原生媒体；HTML + JSON + HLS | 竖屏游标连续流、搜索、评论、订阅 |
| Fyptt | [fyptt.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/fyptt.js) | `https://fyptt.to/` (`fyptt.to`) | 原生 HTTP；HTML + HLS | 竖屏连续流、筛选、搜索、订阅 |
| SOOP 短视频 | [soop_shortvideo.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/soop_shortvideo.js) | `https://vod.sooplive.co.kr/` (`sooplive.co.kr`, `sooplive.com`) | `auto` + 原生媒体；JSON API + HLS | 韩国舞蹈/比基尼短视频、标签筛选、搜索、评论 |
| Pornhub Shorties | [shorties.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/shorties.js) | `https://www.pornhub.com/shorties` (`pornhub.com`) | `auto` + 原生媒体；HTML + JSON + HLS | 竖屏游标推荐流、评论 |
| SWAG 短视频 | [swag_shortvideo.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/swag_shortvideo.js) | `https://swag.live/` (`swag.live`) | 原生 HTTP；JSON API + 签名 + HLS | 免费亚洲短视频筛选、原生 HLS 播放 |
| PopkonTV 短视频 | [popkontv_shortvideo.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/popkontv_shortvideo.js) | `https://www.popkontv.com/` (`popkontv.com`) | 原生 HTTP；JSON API + MP4 | 韩国主播短视频、分页、评论、MP4 播放 |
| RedGifs | [redgifs.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/redgifs.js) | `https://www.redgifs.com/` (`redgifs.com`) | 原生 HTTP；临时 Token Auth + JSON API + MP4 | 热门、标签目录、搜索、MP4 播放 |
| Fansly | [fansly.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/fansly.js) | `https://fansly.com/explore/foryou` (`fansly.com`) | 原生 HTTP；客户端校验头 + JSON API + MP4 | 匿名看公开短视频；可选网页登录解锁敏感内容；搜索与标签建议、评论 |

### 9. AI 短剧（`aiDrama`，4 个）

| 站点 | 脚本 | 内置主网址 / 声明域名 | 网络与实现方式 | 核心功能与特殊机制 |
| --- | --- | --- | --- | --- |
| 黄豆短剧 | [huangdou.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/huangdou.js) | `https://aihuangdou.com` (`aihuangdou.com`) | 原生 HTTP + **`imageDecrypt`**；HTML + JSON + HLS | 分类/排行/搜索/多集播放/订阅 |
| 91短剧 | [drama91.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/drama91.js) | `https://91crdjai.com` (`91crdjai.com`) | 原生 HTTP + **`imageDecrypt`**；HTML + JSON + HLS | 推荐/分类/搜索/多集播放/订阅 |
| 黄果短剧 | [huangguo.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/huangguo.js) | `https://huangguoai.com` (`huangguoai.com`) | 原生 HTTP + **`imageDecrypt`**；HTML + JSON + HLS | 分类/排行/搜索/多集播放/评论/订阅 |
| 肉视频短剧 | [rouvideo-drama.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/rouvideo-drama.js) | `https://rou.video/series` (`rou.video`) | 原生 HTTP；HTML + HLS | 推荐/搜索/分集播放 |

### 10. 音声 / ASMR（`asmr`，7 个）

| 站点 | 脚本 | 内置主网址 / 声明域名 | 网络与实现方式 | 核心功能与特殊机制 |
| --- | --- | --- | --- | --- |
| Hentai ASMR | [hentaiasmr.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/hentaiasmr.js) | `https://hentaiasmr.moe` (`hentaiasmr.moe`) | `auto` + 原生媒体；HTML + JSON + 签名 + HLS | 目录式音声（`voiceDirectory`/`voiceResource`）、多轨字幕、离线下载 |
| ASMRHoney | [asmrhoney.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/asmrhoney.js) | `https://asmrhoney.com` (`asmrhoney.com`) | `auto` + 原生媒体；HTML + JSON + 签名 + HLS/MP4 | 多语种音视频、嵌套合集与图片附件、字幕、创作者/标签筛选 |
| Literotica Audio | [literotica_audio.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/literotica_audio.js) | `https://www.literotica.com/c/audio-sex-stories` (`literotica.com`) | `auto` + 原生媒体；HTML + JSON + HLS | 英语原创音声与有声故事、排行与搜索 |
| JASMR | [jasmr.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/jasmr.js) | `https://www.jasmr.net` (`jasmr.net`) | 原生 HTTP；JSON API + HLS | 日语同人音声与视频（浏览/搜索/播放） |
| ASMR Gay | [asmrgay.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/asmrgay.js) | `https://www.asmrgay.com` (`asmrgay.com`) | 原生 HTTP；共享模板 `Park.createVoiceArchive` | 多层目录音声归档、搜索、拼接播放与整包下载 |
| ASMR Moon | [asmrmoon.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/asmrmoon.js) | `https://asmrmoon.com` (`asmrmoon.com`) | 原生 HTTP；共享模板 `Park.createVoiceArchive` | 中文/日韩/英语多层目录音声归档、搜索、下载 |
| EroASMR | [eroasmr.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/eroasmr.js) | `https://eroasmr.com` (`eroasmr.com`) | 原生 HTTP；HTML + MP4（`type: 'video'`） | 真人 ASMR 视频、筛选与搜索 |

### 11. 录播（`recording`，4 个）

| 站点 | 脚本 | 内置主网址 / 声明域名 | 网络与实现方式 | 核心功能与特殊机制 |
| --- | --- | --- | --- | --- |
| KoreanBJ.club 录播 | [koreanbj_recording.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/koreanbj_recording.js) | `https://ww1.koreanbj.club/` (`koreanbj.club`) | `auto` + 原生媒体；HTML + JSON + HLS/MP4 | 热门/分页/搜索/评论/原生播放 |
| SOOP 录播 | [soop_recording.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/soop_recording.js) | `https://vod.sooplive.co.kr/` (`sooplive.co.kr`, `sooplive.com`) | `auto` + 原生媒体；JSON API + HLS | 多分段录播元数据、标签筛选、搜索、评论 |
| PopkonTV 录播 | [popkontv_recording.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/popkontv_recording.js) | `https://www.popkontv.com/vod` (`popkontv.com`) | 原生 HTTP；JSON API + MP4 | 推荐/分页/评论/MP4 播放 |
| CamwhoresBay 亚洲录播 | [camwhoresbay_recording.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/camwhoresbay_recording.js) | `https://www.camwhoresbay.com/` (`camwhoresbay.com`) | 原生 HTTP；HTML + MP4 | 韩/日/中主播录播、搜索、MP4 播放 |

### 12. 直播（`live`，5 个）

| 站点 | 脚本 | 内置主网址 / 声明域名 | 网络与实现方式 | 核心功能与特殊机制 |
| --- | --- | --- | --- | --- |
| Stripchat 亚洲直播 | [stripchat_asia.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/stripchat_asia.js) | `https://zh.stripchat.com/` (`stripchat.com`) | `auto` + 原生媒体；JSON API + HLS + **WebSocket** | 亚洲公开直播间、多线路 HLS、实时弹幕/聊天 (`liveChat`)、录制 |
| CAM4 | [cam4.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/cam4.js) | `https://www.cam4.com/` (`cam4.com`) | `auto` + 原生媒体；HTML + JSON + HLS + **WebSocket** | 筛选、公开直播间、HLS 播放、实时聊天 |
| SOOP | [soop.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/soop.js) | `https://www.sooplive.co.kr/` (`sooplive.co.kr`, `sooplive.com`) | `auto` + 原生媒体；JSON API + 二进制协议包 + HLS + **WebSocket** | 韩国直播间、标签筛选、搜索、自定义聊天包解析 (`chatPacket`) |
| XloveCam | [xlovecam.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/xlovecam.js) | `https://www.xlovecam.com/en/` (`xlovecam.com`) | 原生 HTTP；JSON API + HLS + **WebSocket** | 筛选、公开直播间、HLS 播放、实时聊天 |
| SinParty | [sinparty.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/sinparty.js) | `https://sinparty.com/` (`sinparty.com`) | 原生 HTTP；JSON API + HLS | 自营公开直播间、HLS 播放（无聊天流） |

### 13. 创作社区（`other`，6 个）

| 站点 | 脚本 | 内置主网址 / 声明域名 | 网络与实现方式 | 核心功能与特殊机制 |
| --- | --- | --- | --- | --- |
| Pixiv | [pixiv.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/pixiv.js) | `https://www.pixiv.net` (`pixiv.net`) | 原生 HTTP；AJAX JSON API + HTML | 可选网页登录（推荐需登录、排行可匿名）、搜索建议、相关作品、点赞收藏互动、评论、多页原图、订阅 |
| 红迪 | [reddit.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/reddit.js) | `https://www.reddit.com`（含 `old.reddit.com`, `oauth.reddit.com`） | 浏览器登录 + 原生媒体；JSON API + HTML + HLS/MP4 | **必须登录**；推荐/r/社区/已加入社区、评论、订阅、**帖内短视频流** |
| 推特（X） | [x.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/x.js) | `https://x.com`（含 `twitter.com`, `twimg.com`, `api.fxtwitter.com`） | 原生 HTTP；**GraphQL API** + FxTwitter 兜底 | 可选网页登录（登录后看推荐与关注流）、互动点赞、评论、订阅、**帖内短视频流** |
| myfans.jp | [myfans.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/myfans.js) | `https://myfans.jp` (`myfans.jp`, `api.myfans.jp`, `mfcdn.jp`) | 原生 HTTP；JSON API + HLS | 创作者订阅、分类筛选、搜索、公开图文/视频与预览、评论、**帖内短视频流** |
| pixivFANBOX | [fanbox.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/fanbox.js) | `https://www.fanbox.cc` (`fanbox.cc`, `pixiv.pximg.net`) | 原生 HTTP；JSON API | 创作者订阅、公开目录与封面预览、评论 |
| 电报 | [telegram.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/telegram.js) | `https://t.me` (`t.me`, `telegram.me`, `web.telegram.org`, `telesco.pe`) | HTML 公开预览 + **MTProto (GramJS)** | 可选授权登录、频道订阅、图文/视频附件、评论、**帖内短视频流** |

### 14. 小说（`novel`，7 个）

| 站点 | 脚本 | 内置主网址 / 声明域名 | 网络与实现方式 | 核心功能与特殊机制 |
| --- | --- | --- | --- | --- |
| 禁忌书屋 | [cool18.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/cool18.js) | `https://www.cool18.com/bbs4/index.php` (`www.cool18.com`) | 原生 HTTP；HTML + JSON | 精华/热帖/搜索/评论/正文阅读/订阅；可选网页登录 |
| 色文网 | [book18.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/book18.js) | `https://www.book18.org` (`www.book18.org`) | 原生 HTTP；HTML 解析 | 推荐/搜索/长短篇目录与正文阅读/订阅 |
| CA情色小说 | [canovel.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/canovel.js) | `https://canovel.com` (`canovel.com`) | 原生 HTTP；HTML 解析 | 短篇与分篇小说、搜索、正文阅读、订阅 |
| 69成人小说网 | [story69.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/story69.js) | `https://69story.com` (`69story.com`) | 原生 HTTP；HTML 解析 | 最新与分类短篇小说阅读（无搜索） |
| Literotica | [literotica.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/literotica.js) | `https://www.literotica.com/stories` (`www.literotica.com`, `search.literotica.com`) | 原生 HTTP；HTML + JSON API | 英文小说/系列故事、排行/搜索/评论/相关推荐/完整分页正文/订阅 |
| Lush Stories | [lushstories.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/lushstories.js) | `https://www.lushstories.com` (`www.lushstories.com`) | 原生 HTTP；HTML 解析 | 英文小说推荐/搜索/正文阅读/订阅 |
| StoriesOnline | [storiesonline.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/storiesonline.js) | `https://storiesonline.net` (`storiesonline.net`) | 原生 HTTP；HTML 解析 | 英文长短篇连载、搜索、章节目录/订阅；可选网页登录解锁受限正文 |

### 15. 酒馆角色卡与世界书（`tavern`，3 个）

| 站点 | 脚本 | 内置主网址 / 声明域名 | 网络与实现方式 | 核心功能与特殊机制 |
| --- | --- | --- | --- | --- |
| Chub AI | [chub.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/chub.js) | `https://chub.ai` (`chub.ai`, `charhub.io`) | 原生 HTTP；JSON API | 角色卡与世界书浏览/搜索/详情/原文件下载 (`tavernAsset`) |
| Character Tavern | [character_tavern.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/character_tavern.js) | `https://character-tavern.com` (`character-tavern.com`) | 原生 HTTP；HTML 解析 | 角色卡排序/包含排除标签/Token 长度/世界书筛选与下载 |
| RisuRealm | [risu_realm.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/risu_realm.js) | `https://realm.risuai.net` (`risuai.net`) | `auto`；HTML + 公开访客下载 API | 匿名角色卡与世界书浏览/搜索/下载 |

### 16. 在线游戏（`onlineGame`，2 个）

| 站点 | 脚本 | 内置主网址 / 声明域名 | 网络与实现方式 | 核心功能与特殊机制 |
| --- | --- | --- | --- | --- |
| itch.io | [itchio.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/itchio.js) | `https://itch.io` (`itch.io`) | `auto`；HTML 解析 + `onlineGame` | 独立网页游戏、语言/标签/作者/类型筛选、独立 WebView 沙箱游玩与存档导入导出 |
| Gamcore | [gamcore.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/gamcore.js) | `https://gamcore.com` (`gamcore.com`) | `auto`；HTML 解析 + `onlineGame` | 在线 HTML/Flash 游戏、分类与搜索、沙箱运行 |

### 17. 游戏资源（`game`，3 个）

| 站点 | 脚本 | 内置主网址 / 声明域名 | 网络与实现方式 | 核心功能与特殊机制 |
| --- | --- | --- | --- | --- |
| 鲲 Galgame | [kungal.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/kungal.js) | `https://www.kungal.com` (`kungal.com`, `image.kungal.iloveren.link`) | 原生 HTTP；JSON API | 游戏排行、平台/语言筛选搜索、评论、提取网盘/分享资源 (`gameResources`)、订阅 |
| GalgameX | [galgamex.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/galgamex.js) | `https://www.galgamex.net` (`galgamex.net`) | 原生 HTTP；Next.js Server Actions + JSON API + 签名 | 可选网页登录、版本资源、直链本机下载与网盘渠道、评论、互动、订阅 |
| 次元茶馆 | [cycg.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/cycg.js) | `https://www.cycg.xyz` (`cycg.xyz`) | **浏览器 (`browser`)**；HTML + 签名 | **必须登录**；社区帖子浏览/搜索/评论，支持按需自动回帖解锁网盘链接 |

### 18. 图片反搜（`reverseSearch`，8 个）

| 服务 | 脚本 | 内置主网址 / 声明域名 | 实现方式 | 核心功能 |
| --- | --- | --- | --- | --- |
| 谷歌智能镜头 | [google_lens.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/google_lens.js) | `https://lens.google.com/` (`google.com`) | **声明式浏览器上传** + `reverseSearchResult` + 延迟分页 (`reverseSearchMore`) | 通用反搜；应用内隔离 WebView 上传 PNG 并提取完全匹配结果 |
| Yandex | [yandex.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/yandex.js) | `https://yandex.com/images/` (`yandex.com`) | 原生 HTTP；上传 + HTML/JSON 解析 | 通用反搜；网页出处与相似图 |
| 百度 | [baidu.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/baidu.js) | `https://graph.baidu.com/` (`baidu.com`) | 原生 HTTP；上传 + HTML/JSON 解析 | 通用反搜；百度识图索引 |
| trace.moe | [trace_moe.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/trace_moe.js) | `https://trace.moe/` (`trace.moe`) | 原生 HTTP；JSON API | 动画截图定位番剧、集数与精确时间戳 |
| AnimeTrace | [anime_trace.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/anime_trace.js) | `https://www.animetrace.com/` (`animetrace.com`) | 原生 HTTP；JSON API | 识别动画与 Galgame 角色及作品 |
| IQDB | [iqdb.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/iqdb.js) | `https://iqdb.org/` (`iqdb.org`) | 原生 HTTP；HTML 表单上传与解析 | 二次元插画出处反搜 |
| E-Hentai 反搜 | [ehentai_reverse.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/ehentai_reverse.js) | `https://e-hentai.org/` (`e-hentai.org`) | 原生 HTTP；HTML 表单上传与解析 | 本子/画廊图片反搜，返回匹配画廊与标签 |
| AVScan | [avscan.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/avscan.js) | `https://avscan.cc/` (`avscan.cc`) | 原生 HTTP；JSON API | JAV 截图查番号与候选关联图 |

### 19. 排行榜与作品资料 / 磁链（`metadataOnly`，9 个）

| 服务 | 脚本 | 内置主网址 / 声明域名 | 网络与实现方式 | 核心功能 |
| --- | --- | --- | --- | --- |
| DLsite | [catalog-dlsite.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/catalog-dlsite.js) | `https://www.dlsite.com/` (`dlsite.com`, `dlsite.jp`) | 原生 HTTP；HTML + JSON | 同人榜单、浏览、搜索、评论与作品资料 |
| 虎之穴 | [catalog-toranoana.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/catalog-toranoana.js) | `https://ec.toranoana.jp/` (`toranoana.jp`) | 原生 HTTP；HTML 解析 | 同人榜单、浏览、搜索与作品资料 |
| FANZA | [catalog-fanza.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/catalog-fanza.js) | `https://video.dmm.co.jp/` (`dmm.co.jp`) | 原生 HTTP；**GraphQL** + JSON | JAV 市场榜单、动态筛选、搜索、评论与作品资料 |
| MGStage | [catalog-mgs.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/catalog-mgs.js) | `https://www.mgstage.com/` (`mgstage.com`) | **浏览器 (`browser`)**；HTML + JSON | JAV 市场榜单、浏览、搜索与作品资料 |
| FC2 | [catalog-fc2.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/catalog-fc2.js) | `https://adult.contents.fc2.com/` (`fc2.com`) | **浏览器 (`browser`)**；HTML 解析 | 可选网页登录；FC2 榜单、匿名搜索、评论与作品资料 |
| 无码厂商 | [catalog-studios.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/catalog-studios.js) | `https://www.1pondo.tv/`（`1pondo.tv`, `10musume.com`, `pacopacomama.com`, `caribbeancom.com`） | 原生 HTTP；公开 JSON 目录分片 + HTML（Caribbeancom 使用 EUC-JP） | 4 家无码厂商合集榜单、完整目录分片搜索、精确番号查询、评论与资料 |
| JavMenu | [catalog-javmenu.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/catalog-javmenu.js) | `https://javmenu.com/` (`javmenu.com`) | 原生 HTTP；HTML 解析 | JAV 站点榜单、浏览、搜索与资料 |
| JavBus | [metadata-javbus.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/metadata-javbus.js) | `https://www.javbus.com/` (`javbus.com`) | **浏览器 (`browser`)**；HTML 解析 + 地区年龄验证 | 作品资料、预览图、**磁链解析 (`metadataMagnets`)** |
| JavDB | [metadata-javdb.js](file:///c:/Users/gray/Desktop/vibecoding/hentai-park/assets/sources/metadata-javdb.js) | `https://javdb.com/` (`javdb.com`) | **浏览器 (`browser`)**；HTML 解析 | 作品资料、评分、预览图、**磁链解析 (`metadataMagnets`)** |

---

## 四、对鸿蒙 NEXT 端实现的直接启示

从上面的统计可以直接量化鸿蒙端各项底层能力对应的站点解锁比例：

| 鸿蒙端待实现能力 | 对应解锁站点数量 | 优先级建议 |
| --- | --- | --- |
| 1. Rust 核心（`park-net` + `park-runtime` + `park-storage` + `park-media`）跑通 | **直接打通 70 / 101 个站点**的纯原生请求、全部图片解密/还原与书库存储 | **P0（阶段 0）** |
| 2. 原生图片/漫画/小说/图文阅读器 UI | 覆盖 27 漫画/图集 + 7 小说 + 3 吃瓜图文（37 站） | **P0（阶段 1）** |
| 3. `AVPlayer` 接 `park-media` 回环代理 | 覆盖 50 视频 + 6 音声（共 **56 站**的 MP4/HLS 播放） | **P1（阶段 2）** |
| 4. `ArkWeb` 隔离浏览器桥接（`SourceBrowser` + 网页登录） | 解锁 **15 个 `browser` 强依赖站 + 16 个 `auto` 站过盾 + 10+ 网页登录 + 2 在线游戏 + 2 `webVideo` + Google Lens 反搜** | **P1（阶段 2）** |
| 5. `AVSession` 后台播控 + 直播 WebSocket 弹幕 + 酒馆 AI / 反搜 / 订阅通知 | 补齐 4 直播弹幕、6 音声后台播放、44 站后台订阅、3 酒馆、8 反搜 | **P2（阶段 3）** |
