# 0006 README 改为落地页：中英双语、截图、MIT 许可证

- 状态：已完成
- 负责人：lvgj-stack
- 涉及模块：docs / web（仅截图素材）/ 仓库根

## 背景

根 `README.md` 目前是一本开发手册：gost 证书、agent 参数表、接口派生机制、构建发布、仓库历史都堆在首页，
第一次来的人看不出「这是什么、长什么样、怎么开始」。另外：

- 「接入转发节点」一节仍写「脚本下载 release **v1.0.3**」，spec 0004 之后脚本默认装 latest，已过时；
- 只有中文；没有截图；仓库没有 LICENSE。

## 目标与非目标

- 目标：README 改成落地页结构（参考 [nwverse/persona](https://github.com/nwverse/persona)）：居中头部（横幅、定位、语言切换、徽章、导航）→
  控制台截图 → 特性 → 工作原理 → 快速开始 → 文档索引 → Star History → License；首页的细节挪到 `docs/`。
- 目标：英文 `README.md` + 中文 `README.zh-CN.md`，互相链接，结构一致。
- 目标：加 MIT `LICENSE`。
- 非目标：`docs/` 下的专题文档、各模块 `CLAUDE.md`、控制台界面不做英文版（英文 README 链接处标注 *(Chinese)*）；不录视频；不改代码行为。

## 需求与验收标准

| # | 验收标准（当 … 时，系统应 …） | 验证方式 |
| --- | --- | --- |
| R1 | 打开仓库首页时，应看到居中横幅（浅色 / 深色各一版，随 GitHub 主题切换）、一句话定位、`English · 简体中文` 切换、徽章和页内导航 | GitHub 页面预览；本地 markdown 渲染 |
| R2 | README 应展示由 mock 数据生成的控制台截图（浅色 / 深色），并注明是演示数据 | 截图文件存在于 `docs/assets/readme/`；页面预览 |
| R3 | 原 README 中的细节（agent 安装 / 升级 / 参数 / gost 与隧道证书、开发方式、构建发布、仓库历史）应完整迁移到 `docs/` 下的文档，首页只保留摘要和链接 | 对照旧 README 逐节核对 |
| R4 | 文档中关于安装脚本版本的描述应与 spec 0004 一致（默认 latest，可 `--version` 指定；`upgrade` / `rollback` / `uninstall`） | 对照 `controller/scripts/install.sh` 用法 |
| R5 | `README.md` 与 `README.zh-CN.md` 中所有相对链接应指向存在的文件 / 锚点 | 链接检查脚本 |
| R6 | 仓库根应有 MIT `LICENSE`，README 的 License 节与徽章指向它 | 文件存在；`gh repo view` 识别许可证（推送后） |
| R7 | `make check` 应全绿 | `make check` |

## 接口变更

无。

兼容性：不涉及 agent 协议与前端调用。

## 数据变更

无。

## 设计

### 文件

| 文件 | 内容 |
| --- | --- |
| `README.md` / `README.zh-CN.md` | 落地页（英 / 中） |
| `LICENSE` | MIT，`Copyright (c) 2024-present lvgj-stack` |
| `docs/README.md` | 文档索引 |
| `docs/agent.md` | 接入节点：安装 / 升级 / 回滚 / 卸载、agent 参数、内置 gost、隧道证书、从独立 gost 升级 |
| `docs/development.md` | 本地开发、接口只声明一次、spec 驱动、常用命令 |
| `docs/deploy.md` | 镜像构建、发布流程（main → 测试环境 → 生产；`v*` tag → agent release）、仓库历史 |
| `docs/assets/readme/` | `banner-{light,dark}.svg`；截图 `{dashboard,rules,nodes,install}-{light,dark}.webp` |

### 截图

`pnpm mock` + `pnpm dev`，Playwright 以 1440×900、2x 分辨率登录 admin / 123456，分别截首页（概览）、规则、节点页，
浅色 / 深色各一套（通过 localStorage `stander_dark` 切换），另截节点「安装」弹窗用于 `docs/agent.md`。图片用 `cwebp -q 86` 转 WebP
（单张 100–140 KB），放 `docs/assets/readme/`。

实现调整：原计划的截图脚本 `web/scripts/readme-shots.mjs` 不做——Playwright 不是 web 的依赖，为一个脚本引入不划算；
重截步骤写在验收记录里。隧道组页面数据太少，不放进 README。

### 徽章

用 shields.io：CI（`check` workflow）、最新 release、Go 版本、License；技术栈（Go / Hertz、Vue 3 / Naive UI、gost v3、Kubernetes）用静态徽章。

## 任务

- [x] T1 `LICENSE`（验证：文件内容）
- [x] T2 拆出 `docs/agent.md` / `docs/development.md` / `docs/deploy.md` / `docs/README.md`，修正安装脚本版本描述（验证：对照旧 README）
- [x] T3 mock 截图（浅 / 深）（验证：图片可读）
- [x] T4 横幅 SVG（浅 / 深）（验证：浏览器渲染）
- [x] T5 重写 `README.md`（英）与 `README.zh-CN.md`（中）（验证：链接检查脚本、本地渲染预览）
- [x] 收尾：`make check` 全绿，更新本文状态与 specs/README.md 索引

## 验收记录

- R1：横幅浅色 / 深色版在浏览器渲染核对过（文字不与右侧示意图重叠，隧道渐变线可见）；头部含 `English · 简体中文` 切换、7 个徽章、页内导航。
  GitHub 上的 `<picture>` 主题切换待推送后在仓库页面确认。
- R2：概览（主视觉）、规则、节点三页截图（浅 / 深）放在 README，下方注明演示数据；英文版注明控制台界面目前是中文。
- R3：旧 README 各节去向——核心概念 → README「工作原理」表；仓库结构、本地开发、接口只声明一次、spec 驱动、常用命令 → `docs/development.md`；
  接入转发节点、内置 gost、隧道证书、参数表、从独立 gost 升级 → `docs/agent.md`；构建与发布、历史 → `docs/deploy.md`。
- R4：`docs/agent.md` 改为「默认装最新 release」，列出 `upgrade` / `rollback` / `uninstall` 与通用选项，与 `install.sh` 文件头一致；删掉了过时的「v1.0.3」描述；补充 spec 0005 引入的 `-a` base URL 写法与安装命令默认地址。安装弹窗截图按 spec 0005 之后的界面截取。
- R5：自写链接检查（相对路径存在 + Markdown 锚点按 GitHub 规则生成）对 README.md、README.zh-CN.md、docs/*.md、本 spec 检查，0 处失效。
- R6：`LICENSE` 为 MIT（`Copyright (c) 2024-present lvgj-stack`）；GitHub 识别许可证待推送后确认。
- R7：`make check` 全绿。

重截截图：`node <端口改为非 8123 的 mock/server.mjs 副本>` + `VITE_PROXY_TARGET=http://localhost:<端口> pnpm dev`，
用 Playwright 以 1440×900、deviceScaleFactor 2 登录 admin / 123456，设置 localStorage `stander_dark` 后截图，再 `cwebp -q 86 -m 6`。
安装弹窗截图前在控制端地址填 `https://console.example.com`，并让输入框失焦。改过 `web/public/logo.svg` 要先重启 `pnpm dev`：
模板里的 `/logo.svg` 会被 Vite 内联成 data URI 并缓存，不重启会截到旧 logo。
