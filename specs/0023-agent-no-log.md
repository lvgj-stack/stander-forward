# 0023 安装时可关闭 agent 日志

- 状态：已完成
- 涉及模块：controller/scripts、web、docs

## 背景

小磁盘节点上，转发连接反复失败可能产生大量告警。agent 的标准库、Hertz 和内置 gost 都向标准错误输出日志，
安装脚本生成的 systemd 服务默认由系统收集输出。调高单个日志级别无法覆盖所有来源。

## 目标与非目标

- 允许用户在安装脚本和控制台安装引导中选择丢弃 agent 进程输出，默认保持现状。
- 保留 systemd 自身的服务事件、安装脚本输出和健康检查。其他服务、全局日志配置和历史日志保持原样。

## 需求与验收标准

| # | 验收标准 | 验证方式 |
| --- | --- | --- |
| R1 | 当两种安装命令显式传入 `--no-log` 时，生成的 unit 应丢弃标准输出和标准错误，启动参数保留原有 agent 选项并排除该开关。默认 unit 不变。 | `make script-check` |
| R2 | 当重复安装、升级或回滚时，应沿用现有 unit 比较、保留和恢复逻辑。取消开关后覆盖安装应恢复默认日志行为。 | `make script-check` |
| R3 | 当用户在「接入节点」弹窗勾选「关闭日志」时，仅一键安装命令应追加 `--no-log`，提示错误日志也会丢弃。选项默认不勾选，沿用浏览器本地保存逻辑。 | `make web-check`、Node 断言、弹窗检查 |
| R4 | 当用户需要排查磁盘占用或切换已安装节点的日志时，应能按文档检查、关闭、验证和恢复，了解重启与旧日志的影响。 | 文档审阅、Linux 节点手工验证 |

## 接口变更

无。仅安装脚本新增安装选项 `--no-log`，兼容现有 agent 二进制，控制面 API、WebSocket 和转发协议不变。
自定义脚本地址需先更新脚本。

## 数据变更

无数据库变更。控制台在已有 `stander_install_opts` 中保存 `noLog`，旧设置缺少该字段时按 `false` 处理。

## 设计

- 在 `install.sh <地址> <密钥>` 和 `install.sh install -a … -k …` 中将 `--no-log` 作为独立安装选项解析。
  在生成的 `[Service]` 中按需写入 `StandardOutput=null` 和 `StandardError=null`。与原生转发和内置 gost 均兼容。
- `upgrade` 继续只换二进制。切换时按原参数覆盖安装，备份和回滚包含完整 unit。用户手工配置的 systemd 覆盖文件仍然有效。
- 安装弹窗复用 `InstallOptions` 和 `buildInstallArgs`，说明关闭范围和恢复方式。
  避免取消勾选后仍被手填参数关闭日志，忽略「其他 agent 参数」中的 `--no-log` 并提示用户，保留其余参数。

## 任务

- [x] T1 安装脚本与回归场景，运行 `make script-check`。
- [x] T2 控制台选项和命令生成，运行 `make web-check` 并验证命令。
- [x] T3 补充 `docs/agent.md` 的操作与排查说明，核对命令。
- [x] 收尾：`make gen` + `make check` 全绿，更新本文状态与 specs/README.md 索引。

## 验收记录

- `make gen && make check` 通过，含容器内的 ShellCheck 0.12.0。生成物无变化。
- R1、R2：`make script-check` 的 134 项断言全部通过。覆盖两种安装写法、误传给 agent、重复安装、升级保留、恢复输出、手动回滚和升级失败自动回滚。对比改动前后的默认 unit，内容逐字节一致。
- R3：`make web-check` 和 Node 断言通过。使用 mock 后端和 Chromium 检查了桌面与移动端弹窗，勾选、刷新保留、取消、与内置 gost 和网络调优组合、过滤手填的重复开关均符合预期。
- R4：在 Linux 容器内使用 systemd 252 的 `systemd-analyze verify` 验证生成的 unit 和文档中的覆盖配置。两种关闭方式均解析为两个 `null`，撤销后均恢复初始设置。
- 待真实节点验证：在测试节点记录原配置，按 `docs/agent.md` 关闭后重启，核对 `systemctl show stander-agent -p ActiveState -p StandardOutput -p StandardError`，确认服务为 active、两项输出为 null。检查转发和流量上报，确认 journal 中无新增 agent 进程日志。按对应步骤恢复后再次核对。
