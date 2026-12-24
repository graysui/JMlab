# jav-missav（MissAV 复合模块）

JMlab 本地 ZIP 复合模块：提供 MissAV 7 个固定分类榜单、站内搜索、作品详情与最高清晰度 HLS 播放源，供 Web 与 Jellyfin 兼容客户端使用。

## 能力与范围

- **模块 ID**：`jav-missav`，类型：`composite`，媒体类型：`movie`（`isAdult: true`）。
- **7 个分类榜单与对应预设媒体库模板**（每榜 `maxPages: 2`）：
  - 今日热门（`today-hot`）
  - 本周热门（`weekly-hot`）
  - 最近更新（`new`）
  - 最新上市（`release`）
  - 中文字幕（`chinese-subtitle`）
  - 无码流出（`uncensored-leak`）
  - 无码（`uncensored`）
- **仅解析本模块作品**：视频发现仅通过本模块写入的 `providerIds.missav` 定位页面，不对其他模块导入的作品发起跨站搜索；建议在宿主「适用媒体库」中选择本模块创建的媒体库。
- **仅保留最高清晰度源**：优先从页面解包出最高分辨率 `.m3u8`；若仅给出自适应主清单 `playlist.m3u8`，则自动解析 `#EXT-X-STREAM-INF` 选择最高分辨率子流。
- **不含网页登录与收藏**：无需账号凭据，专注公开目录、榜单与播放。

## 安装、配置与更新

1. 在 JMlab **模块管理 → 添加模块** 上传与服务器平台匹配的 ZIP：
   - Windows：`dist/jav-missav-0.1.0-windows-amd64.zip`
   - Linux：`dist/jav-missav-0.1.0-linux-amd64.zip`
2. 在模块 **功能设置** 配置：
   - **MissAV 镜像域名**：默认 `missav.ai,missav.ws,missav123.com,missav.live`，按顺序回退并记住最近成功镜像。
   - **上游代理（可选）**：支持 `http`/`https`/`socks5`，仅用于模块页面和清单请求；宿主拉取视频流和下载封面不走该代理。
   - **流地址缓存时长（分钟）**：默认 `120`，最小 `1`。
3. 点击下方 **检查连接** 确认镜像与单样本解析正常；可在 **榜单与自动更新** 手动同步或设置定时同步（间隔 1～720 小时或每日固定时间）。
4. 在 **设置 → 媒体库配置 → 新建媒体库** 中选择 `MissAV` 与对应的预设模板创建媒体库。
5. **更新与备份边界**：
   - 更新保持 `jav-missav` ID，直接通过模块页面上传新 ZIP 完成热切换，保留现有配置、适用媒体库和 `.data/jav-missav` 日志目录；不要覆盖运行中的可执行文件。
   - 宿主配置备份不包含模块程序和 `.data` 日志文件；恢复后如缺程序需重新上传同 ID ZIP。
   - 榜单再次同步会刷新未锁定字段；如需保留手动编辑字段，请在宿主作品详情中锁定对应字段。

## 节流、冷却与脱敏日志

- 站点级串行节流：相邻上游 HTTP 请求至少间隔 1.5 秒。
- 镜像遇 `403`/Cloudflare 挑战冷却当前镜像并顺序回退；遇 `429`/`503` 遵守 `Retry-After` 并按 1/2/4/8/16 分钟指数退避冷却全站。
- 榜单触发受阻时返回 `424` 中文提示（不触发宿主 5xx 熔断）并保留旧榜单快照。
- 点击 **查看模块日志** 可查最近 200 条脱敏记录；设置 `JMLAB_MODULE_DATA_DIR` 时轮转写入 `requests.jsonl`（约 1 MiB 轮转至 `.1`）。

## 构建与打包

在 `local-modules/jav-sites/` 目录执行：

- 双平台 ZIP：`pwsh -File scripts/build.ps1 -Module missav -Target all`
- 仅 Windows ZIP：`pwsh -File scripts/build.ps1 -Module missav -Target windows`
- 仅 Linux ZIP：`pwsh -File scripts/build.ps1 -Module missav -Target linux` 或 `bash scripts/build.sh missav`
