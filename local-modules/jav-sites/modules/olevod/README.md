# olevod 欧乐影院模块

以 [olevod-tv-app](https://github.com/abdvl/olevod-tv-app) 的接口实现为参考，
把欧乐影院（olevod.com）的目录、搜索、详情与公开播放源接入 JMlab 复合模块协议。

## 数据源与实现对应

| 用途 | 接口 / 实现 |
| --- | --- |
| GET 签名 | `_vv=SignatureAt(unix 秒)`，与参考项目 `RequestSignature` 一致（含测试向量） |
| 全局配置 | `GET /v1/pub/index/data` 读取 `image_base`，失败回退 `https://static.olelive.com` |
| 分类元数据 | `GET /v1/pub/vod/list/type` |
| 榜单 / 列表 | `GET /v1/pub/vod/list/true/{membership}/{initial}/{area}/{category}/{type}/{year}/{sort}/{page}/{pageSize}` |
| 搜索 | `GET /v1/pub/index/search/{query}/vod/0/{page}/{size}` |
| 详情 / 选集 | `GET /v1/pub/vod/detail/{id}/true`，`urls[]` 即各集/各播放源 |
| 播放 | 使用详情 `urls[].url`；`http://` 规范为 `https://`，直连 HLS/MP4 |
| 直连请求头 | `User-Agent: Mozilla/5.0 OlevodTV/0.1` 与 `Referer: https://www.olevod.com/`，与参考播放器一致 |
| 检查连接 | 实际探测目录接口、电影热播列表、单样本详情与首个公开播放地址 |

8 个分类榜单对应参考客户端使用的点播分类：电影（热播、最新、高分）、连续剧、综艺、动漫、VIP 蓝光、短剧。
模块同时提供 8 个虚拟库模板，均只包含 `metadata` 范围，并按榜单范围同步。

## 协议细节

- **搜索词转义**：搜索词作为单个路径段逐段 URL 转义，含 `/`、`?`、空格的标题不会破坏路径。
- **业务 code**：响应包裹 `{code,data,msg}`，`code != 0` 转为不暴露上游 `msg` 的业务错误（424 等非认证 4xx），
  避免触发宿主熔断；`code 12/13/14/16` 提示需要登录或登录失效。
- **选集候选**：`Discover` 把详情 `urls[]` 的非空地址列成候选（最多 100 个），
  `encryptedPayload` 只保存 `{site,id,index,title}` 稳定引用；`Resolve` 重新读取详情取得当前有效地址，
  不把会过期的流地址写入候选。
- **VIP 片源**：未登录时详情可能返回空 `urls[].url`。当前模块不实现账号登录/验证码，
  对全空且标记 VIP 的影片返回明确中文业务错误，不伪造播放源。
- **缓存**：详情缓存 5 分钟（缓存内合并并发请求），榜单/搜索结果摘要缓存 30 分钟用于详情失败兜底；
  流地址有效期由 `streamTtlMinutes` 控制（默认 120 分钟），若 URL 带 `expires/expire/expires_at` 取较早值。
- **列表摘要兜底**：`Detail` 上游失败且存在列表/搜索摘要时，返回同 `sourceId` 的兜底详情，保证榜单导入不因单条抖动整体失败。
- **媒体访问**：流地址来自上游公开 HTTPS CDN（域名不固定），清单不声明 `mediaAccess`，
  依赖宿主已包含 `ValidatePublicHTTPSURL` 修复（提交 `28a24f9`）；旧宿主可能拒绝全部流地址。
- **Web 播放**：直连时客户端需携带上面两个请求头；网页端无法自定义 Referer，若 CDN 校验 Referer 可能导致网页播放失败，Jellyfin 通过 `RequiredHttpHeaders` 传递。

## 配置与动作

- `upstreamProxy`：仅用于模块访问欧乐接口的可选代理（http/https/socks5）；客户端直连视频流不使用该代理。
- `streamTtlMinutes`：流地址缓存时长，1～1440 分钟，默认 120。
- 动作 `check`（只读）：返回目录接口、热播列表、样本详情与首条公开流探测结果。
- 动作 `logs`（只读）：最近 200 条脱敏请求记录（由共享 `httpx` 治理器与日志组件记录）。

## 限制

- 仅支持 `movie` 类型；连续剧/综艺/动漫的每一集作为同一影片条目的候选，由宿主选源界面选择。
- 仅支持公开片源；VIP 内容、账号登录、收藏、云端历史与站点侧同步由参考 TV 客户端处理，本模块不实现。
- 未验证真实浏览器/Jellyfin 客户端播放、CDN 对不同出口 IP 的拦截以及 VIP 高码率源。
- 上游接口来自网站内部接口，随网站升级可能变化；检查动作与日志可用于排查。

## 构建与验证

```bash
cd local-modules/jav-sites
go test ./modules/olevod/...
bash scripts/build.sh olevod
```

`scripts/build.sh` 生成 `dist/olevod-<version>-linux-amd64.zip` 及 `.sha256`。
