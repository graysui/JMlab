# jav-sites / jav-missav 实施计划

依据 [DESIGN.md](DESIGN.md)。按阶段推进，每个阶段完成并验证后再进入下一阶段；涉及真实网络、真实客户端与竞态检测的限制均如实记录，不将模拟结果报为真实验收。

---

## 阶段 0：目录骨架与单样本只读探测

**目的：** 在编写站点解析逻辑前，先实测确认 MissAV 现网页面结构、7 个分类路径、最高清晰度清单形态、宿主中继拉流及封面直连情况。

| 步骤 | 内容 | 完成条件 |
| --- | --- | --- |
| 0.1 | 初始化 `local-modules/jav-sites/` Go 模块骨架（`go.mod`、`pkg/` 占位、`modules/missav/`、`scripts/smoke-missav/`） | `go build ./...`（使用 `.build-temp/devtoolchain/go/bin/go.exe`）通过 |
| 0.2 | 编写只读单样本探测工具 `scripts/smoke-missav`：支持 `-proxy`，依次检测：<br>1) 7 个分类路径（`today-hot`、`weekly-hot`、`new`、`release`、`chinese-subtitle`、`uncensored-leak`、`uncensored`）HTTP 状态与卡片数；<br>2) 任取 1 部详情页，输出元数据字段提取结果；<br>3) 解包提取 `.m3u8` 与 `playlist.m3u8` 内 `#EXT-X-STREAM-INF` 清晰度列表，验证最高清晰度选中结果；<br>4) 模拟宿主中继（标准 `net/http` 无 `utls`，仅带 `Chrome UA + Referer + Origin`）验证最高清晰度 `.m3u8` 与首个分片是否 200；<br>5) 模拟宿主封面下载（无 `Referer`、无 `utls`）验证封面 URL 是否 200 且为图片 | 工具可运行，且对每个站点仅发少量单样本只读请求、间隔 `>= 1.5s` |
| 0.3 | 执行阶段 0 探测并记录实测结论；如直连受阻需本地代理或发现分类路径/DOM 变化，先同步更新 [DESIGN.md](DESIGN.md) | 形成确切的 DOM/路由/清晰度/封面可达性结论 |

---

## 阶段 1：共享 Go 底座建设（`pkg/`）

提炼自 [javdb-jav-streams](file:///c:/Users/gray/Desktop/vibecoding/JMlab/local-modules/javdb-jav-streams)，供后续 `jav-missav`、`jav-jable`、`jav-123av`、`jav-supjav` 复用：

| 步骤 | 内容 | 完成条件 |
| --- | --- | --- |
| 1.1 | `pkg/httpx`：`utls` Chrome TLS（ALPN `http/1.1`）、HTTP/HTTPS/SOCKS5 代理、响应上限（4 MiB）、Cloudflare/限流判定、站点级串行节流与指数退避冷却 | 单元测试覆盖代理校验、403/429/503 冷却、`Retry-After` 与上下文取消 |
| 1.2 | `pkg/mirrors`：有序镜像列表、成功镜像粘性、单镜像冷却与回退 | 单元测试覆盖镜像故障回退、全部受阻报告与成功记忆 |
| 1.3 | `pkg/cache`、`pkg/unpack`、`pkg/code`：TTL 缓存、Packer 字典解包、番号提取与版本标签识别 | 黄金样例单元测试通过（无 JS 执行） |
| 1.4 | `pkg/jmlab`：通用模块 HTTP 服务器（`JMLAB_MODULE_LISTEN_ADDR`/`TOKEN`/`DATA_DIR`）、Bearer 校验、`X-JMlab-Module-Config` 不可变解码、424 业务错误封装、有界后台 `pending` 队列、脱敏轮转 JSONL 日志及动作调度 | 单元测试覆盖配置并发隔离、队列去重与上限、`pending` 唤醒、日志轮转与敏感字段不落盘 |

---

## 阶段 2：`jav-missav` 业务实现

| 步骤 | 内容 | 完成条件 |
| --- | --- | --- |
| 2.1 | `internal/missav`：列表解析（卡片 slug/标题/封面/时长/分页与顺延 `rank`）、搜索、详情解析（演员/标签/系列/导演/简介/时长/日期/番号）、最高清晰度 `.m3u8` 选择逻辑（多子链接或主清单 `#EXT-X-STREAM-INF` 解析） | 离线 HTML + m3u8 夹具表驱动测试全部通过（含中字/无码/无番号/无效页面/Packer 多形态） |
| 2.2 | `internal/service`：对接 `caps/search/detail/rankings/discover/resolve/probe/actions`：<br>- `rankings` 与后台有限详情预取，详情失败回退摘要；<br>- `detail` 同步预缓存流解析；<br>- `discover` 仅处理带 `missav` 身份的本模块条目、非本模块返回空列表、单候选最高清晰度、`pending` 慢补齐；<br>- `resolve` 返回 `requiredHeaders` 与 `expiresAt`；<br>- 只读 `check` 与 `logs` 动作 | 假站点集成测试覆盖 7 个榜单、详情兜底、跨模块条目直接跳过、最高清晰度择优、`expiresAt` 计算与 `check`/`logs` 动作 |
| 2.3 | `manifest.json` 与 `modules/missav/README.md`：配置 3 个字段、`settingsUI.hideMediaAccess`、7 个 `rankings`（`maxPages: 2`）、7 个独立 `libraryTemplates` | 通过 JMlab 宿主 `manifest.Validate()` 校验（可在宿主测试或 `packages/inspect` 验证） |

---

## 阶段 3：双平台打包与本地验收

| 步骤 | 内容 | 完成条件 |
| --- | --- | --- |
| 3.1 | 编写 `scripts/zipdir/main.go`、`scripts/build-windows.ps1`、`scripts/build.sh`；分别产出 `windows/amd64` 与 `linux/amd64` ZIP 及 `.sha256`（注意分平台 stage 生成，不相互清理其他平台产物） | 两个 ZIP 均 `<= 64 MiB`，源清单与打包结构合法，SHA256 可核对 |
| 3.2 | 模块全部测试与静态检查：`go test -count=3 ./...`、`go vet ./...`（标明本机无 C 编译器，未跑 `-race`） | 全部测试通过、无静态检查告警 |
| 3.3 | 启动隔离临时 JMlab 实例（独立临时数据库与数据目录，不动用户部署数据）：<br>- 上传并安装 Windows ZIP，验证 `check`、`logs` 与配置热更新保留旧配置/适用库；<br>- 运行至少 1 个榜单同步入库，使用预设模板创建媒体库验证成员同步；<br>- 验证对本模块影片的播放中继（`PlaybackInfo` / HLS 清单重写）与非本模块影片不触发搜索 | 临时宿主中全链路交互、控制台、API 返回无报错 |
| 3.4 | 编写 `local-modules/jav-sites/docs/ACCEPTANCE.md`，如实分栏记录已实现、自动化验证、真实探测结果、临时宿主验证与未验证项（Linux 包原生运行、真实播放器拖动解码等）；执行主仓 `python scripts/check-public.py` 确认公开范围不受影响 | 验收报告完整，`check-public.py` 通过 |

---

## 阶段 4：后续 3 站扩展路线（本轮暂不实施，仅作规划）

完成 `jav-missav` 验收后，基于同一 `pkg/` 底座依次实现：
1. `jav-jable`（`jable.tv` / `fs1.app`，复用 `javdb-jav-streams` 的 Jable 解析并补齐分类榜单与模板）；
2. `jav-123av`（`123av.com` + `sadie-shop.site/stream`）；
3. `jav-supjav`（`supjav.com` + `lk1.supremejav.com` 多线路解包与多 CD 候选处理）。
