# jav-jable（Jable 复合模块）

JMlab 本地 ZIP 复合模块：提供 Jable 5 个固定分类榜单、站内搜索、作品详情与直连 HLS 播放源，供 Web 与 Jellyfin 兼容客户端使用。

## 能力与范围

- **模块 ID**：`jav-jable`，类型：`composite`，媒体类型：`movie`（`isAdult: true`）。
- **5 个分类榜单与对应预设媒体库模板**（每榜 `maxPages: 2`，路径经实测）：
  - 热门（`hot`，`/hot/`）
  - 最近更新（`latest-updates`，`/latest-updates/`）
  - 最新上市（`new-release`，`/new-release/`）
  - 中文字幕（`chinese-subtitle`，`/categories/chinese-subtitle/`）
  - 无码（`uncensored`，`/categories/uncensored/`）
- **默认直连播放**：解析返回 `directPlay: true`、`requiresProxy: false`，流地址与 `requiredHeaders`（UA、Referer、Origin）下发客户端，视频流量不经宿主。Jable 流 CDN 实测不绑 IP、不强制 Referer；网页端因浏览器无法设置 Referer 仍可能受限，第三方播放器为主要目标。
- **仅解析本模块作品**：视频发现仅通过本模块写入的 `providerIds.jable` 定位页面，不对其他模块导入的作品发起跨站搜索；建议在宿主「适用媒体库」中选择本模块创建的媒体库。
- **页面访问需浏览器指纹**：Jable 页面有 Cloudflare 防护，模块使用 utls Chrome 指纹请求；会员专享卡片在列表解析时跳过。
- **不含网页登录与收藏**：无需账号凭据，专注公开目录、榜单与播放。

## 安装、配置与更新

1. 在 JMlab **模块管理 → 添加模块** 上传与服务器平台匹配的 ZIP：
   - Linux：`dist/jav-jable-0.1.0-linux-amd64.zip`
2. 在模块 **功能设置** 配置：
   - **Jable 镜像域名**：默认 `jable.tv,fs1.app`，按顺序回退并记住最近成功镜像。
   - **上游代理（可选）**：支持 `http`/`https`/`socks5`，仅用于模块页面请求；客户端直连视频流不走该代理。
   - **流地址缓存时长（分钟）**：默认 `120`，最小 `1`。
3. 点击下方 **检查连接** 确认镜像与单样本解析正常；可在 **榜单与自动更新** 手动同步或设置定时同步。
4. 在 **设置 → 媒体库配置 → 新建媒体库** 中选择 `Jable` 与对应的预设模板创建媒体库。
5. **更新与备份边界**：更新保持 `jav-jable` ID，直接通过模块页面上传新 ZIP 完成热切换，保留现有配置与适用媒体库；不要覆盖运行中的可执行文件。

## 节流、冷却与脱敏日志

- 站点级串行节流与镜像冷却沿用 jav-sites 通用治理（`pkg/httpx` Governor、`pkg/mirrors`）。
- 点击 **查看模块日志** 可查最近 200 条脱敏记录。

## 构建与打包

在 `local-modules/jav-sites/` 目录执行：

- 仅 Linux ZIP：`bash scripts/build.sh jable`
