# demo-catalog 学习模块（Internet Archive 真实数据源）

以 [Internet Archive](https://archive.org) 公开 API 为真实数据源，
演示 JMlab 复合模块的完整协议。上一版用虚构数据+测试流，客户端
无法播放且无封面——真实问题只有真实地址才能遇见，所以改成真实源。

## 数据源

| 用途 | 接口 |
| --- | --- |
| 榜单/搜索 | `https://archive.org/advancedsearch.php`（output=json，按 downloads 降序） |
| 详情/文件 | `https://archive.org/metadata/{identifier}` |
| 海报 | `https://archive.org/services/img/{identifier}` |
| 播放 | `https://archive.org/download/{identifier}/{file}`，302 到 ia*.us.archive.org，支持 Range |

三个榜单：热门电影（feature_films）、经典老片（1949 年前）、
动画（animationandcartoons）。搜索结果按关键词过滤成人/垃圾条目。

## 与 TV 客户端分层的对应关系

| TV 客户端概念 | JMlab 模块协议 | 本模块实现 |
| --- | --- | --- |
| 分类小首页 / 榜单 | Rankings | advancedsearch 三个分类查询 |
| 目录浏览 / 筛选 | Rankings + 媒体库模板 | libraryTemplates 三个分类库 |
| 搜索 | Search | advancedsearch 标题搜索 |
| 详情页 | Detail | metadata 接口 |
| 选集 | Discover | 同一条目的多个视频文件即多个候选 |
| 播放器取流 | Resolve | 返回下载直链，默认直连 |
| 播放源健康检查 | Probe | Range 请求验证 206/200 |
| 设置里的诊断 | Action check/logs | 只读动作 |

续播、收藏、历史由宿主管理，模块不需要实现。

## 真实数据源遇到的真实问题

- **302 重定向**：下载地址会跳到 ia*.us.archive.org，客户端必须
  跟随重定向；直连模式下这由播放器完成，宿主中继模式则由宿主完成。
- **文件名转义**：文件名常含空格、括号，必须逐段 URL 转义，
  否则请求 404。
- **海报域名声明**：安装时 mediaAccess.allowedOrigins 必须包含
  `https://archive.org`，否则宿主拒绝抓取海报，客户端无封面。
- **垃圾条目过滤**：热门榜混有成人条目，按 identifier/标题关键词过滤。
- **旧 source 失效**：模块重装/升级后，旧条目已解析的播放源可能
  失效（PLAYBACK_SOURCE_UNAVAILABLE），需要重新同步榜单或刷新解析。
- **上游慢/5xx**：带超时与 TTL 缓存，错误转中文 BusinessError
  透传，宿主不计入模块熔断。

## 构建

```bash
bash scripts/build.sh demo
```
