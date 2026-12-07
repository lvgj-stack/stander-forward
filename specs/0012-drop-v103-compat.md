# 0012 删除 v1.0.3 兼容逻辑

- 状态：已完成
- 负责人：lvgj-stack
- 涉及模块：controller（控制面 + agent）/ controller/scripts / web / docs

## 背景

v1.0.3 是最早的 release，也是 spec 0001 起一直需要兼容的「线上 agent」。现在线上节点已全部升级到 v1.1.0 及以上，
为 v1.0.3（以及同时期、还不会下发隧道证书的旧控制面）保留的兼容逻辑可以删除。新的兼容基线：**已部署 agent 最低 v1.1.0**。

v1.1.0 起每个 agent 都会：注册时带 `WantRelayTLS=true`；支持 `--version`；release 都有 `stander-linux-{amd64,arm64}` 与 `sha256sums.txt`。

## 目标与非目标

- 目标：删除只为 v1.0.3 agent / v1.0.3 时期控制面存在的代码、测试与文档说明，把文档中的兼容基线改为 v1.1.0。
- 非目标（v1.1.0 ～ v1.3.0 仍需要，保留）：
  - `ReportNetworkTraffic` 与控制面「只有合计流量」的入库路径：spec 0011 之前的 agent（含 v1.3.0）仍用它上报；
  - agent 在控制面 / 网关不支持 `ReportStats` 时退回 `ReportNetworkTraffic`：与 v1.0.3 无关，属于 spec 0011 的新旧控制面兼容，是否删除另议；
  - 中转服务端的明文 `"<addr>\n"` 协议：v1.1.x 的原生入口仍用它连中转；
  - 前端「旧版 agent 无运行指标 / 未拆分流量」展示：指 spec 0011 之前的 agent；
  - 控制面 `RelayTLS.CertFile` 配置与 `sf.byte.gs` 默认 ServerName：生产控制面仍按此配置下发证书（切换到自动证书属于运维操作，见 deploy/k8s/README.md 阶段 3）；
  - 未配置内部令牌时放行、GB 取整的旧字段、naive-admin-go JWT、`install.sh <地址> <密钥>` 位置参数：与 v1.0.3 agent 无关。

## 需求与验收标准

| # | 验收标准（当 … 时，系统应 …） | 验证方式 |
| --- | --- | --- |
| R1 | 当 agent 调用 `RegisterNode` 且控制面有隧道证书时，控制面应总是返回 `RelayTLS`，不再看请求里的 `WantRelayTLS` | 单测 `TestRelayTLSFor` |
| R2 | 当控制面删除规则 / 中转链，agent 返回 `object not found`（v1.0.3 经 gost API 的报错）时，不再视为「agent 上已不存在」 | 单测 `TestAgentAlreadyRemoved` |
| R3 | 当控制面没有下发隧道证书时，agent 不再退回本地 `/etc/gost` 证书文件，只打告警；原生 TLS 规则 / 中转链返回 `relay tls is not configured`，TCP 不受影响 | 代码审查 + `go test ./pkg/...` |
| R4 | 当 systemd unit 里仍带 `--gost-cert-file` / `--gost-key-file` / `--gost-ca-file` 时，agent 应照常启动（参数已废弃、被忽略，打印废弃提示，不在 `--help` 中显示） | 手工：`stander --gost-cert-file x --version` 正常输出版本 |
| R5 | 当目标 release 没有 `stander-linux-<arch>` 时，安装脚本应直接失败，不再回退旧资产名 `stander` | `make script-check`（`test_download_fail` 等） |
| R6 | 当目标 release 没有 `sha256sums.txt` 时，安装脚本应失败且不改动节点，不再跳过校验 | `make script-check`（新增 `test_missing_checksums`） |
| R7 | 文档与 agent 指引中的兼容基线改为 v1.1.0（CLAUDE.md、spec 模板、skill、`actions.go` 注释、docs） | 代码审查 |

## 接口变更

`spec.Actions` 条目不变，只改 `RegisterNode` 的 Doc：`RelayTLS` 总是返回；`WantRelayTLS` 保留在请求结构体里，
控制面不再判断，新 agent 继续发送（兼容尚未升级的控制面）。

兼容性：v1.1.0+ agent 本来就带 `WantRelayTLS=true`，行为不变；v1.0.3 agent 不再被支持（它会把注册响应连同私钥打进日志）。

## 数据变更

无。

## 设计

- 控制面：`relayTLSFor` 去掉 `WantRelayTLS` 判断；`agentGoneRe` 去掉 `object not found`。
- agent：`applyRelayTLS` 去掉本地文件分支，`forward.LoadRelayTLSFiles`、`config.Agent.Gost*File`、`gost.DefaultCertFile/DefaultKeyFile` 删除；
  内置 gost 的默认证书路径置空（控制面没下发时 relay+tls 不可用，与原生一致）。三个 `--gost-*-file` 参数保留为废弃参数（`MarkDeprecated`），
  避免已有 unit / 控制台自定义参数带着它们时 agent 起不来。
- 安装脚本：去掉旧资产名回退；`sha256sums.txt` 必须存在；`version_of` 的提示去掉 v1.0.3 字样。
- 文档中「从旧版本（agent + 独立 gost 进程）升级」与 deploy/k8s/README.md「升级到内置 gost」保留：阶段 3（切换到自动证书 + mTLS）仍可能要做。

## 任务

- [x] T1 控制面：`relayTLSFor` 总是下发、`agentAlreadyRemoved` 去掉 v1.0.3 报错，更新单测与 `RegisterNode` Doc（验证：`go test ./pkg/service/...`）
- [x] T2 agent：去掉本地证书回退，`--gost-*-file` 改为废弃参数（验证：`go test ./pkg/...`、`go vet`）
- [x] T3 安装脚本：去掉旧资产名回退、强制 sha256 校验，更新场景测试（验证：`make script-check`）
- [x] T4 文档 / 注释：兼容基线改为 v1.1.0
- [x] 收尾：`make gen` + `make check` 全绿，更新本文状态与 specs/README.md 索引

## 验收记录

`make check` 全绿（生成物最新 + vet + 单测 + 构建 + 前端 typecheck + 安装脚本 112 项断言）。

| # | 结果 |
| --- | --- |
| R1 | 通过：`TestRelayTLSFor`（无证书返回 nil，有证书总是返回，不看请求） |
| R2 | 通过：`TestAgentAlreadyRemoved` 中 `object not found` 改为 false |
| R3 | 通过（代码审查）：`applyRelayTLS` 只处理下发证书，未下发时告警；`LoadRelayTLSFiles` 已删除；内置 gost 默认证书路径置空。真实节点上「控制面不下发证书」的表现待环境验证 |
| R4 | 通过：本地构建后 `stander --gost-cert-file /x --gost-ca-file= --version` 打印废弃提示并输出版本；`--help` 不再列出这三个参数 |
| R5 | 通过：`test_legacy_asset_unsupported`、`test_download_fail` |
| R6 | 通过：`test_missing_checksums`（升级到无校验文件的版本失败，节点保持原版本且服务正常）；`test_not_elf` 补上校验文件 |
| R7 | 通过：CLAUDE.md、controller/CLAUDE.md、spec 模板、specs/README.md、skill `spec`、`actions.go`、docs/agent.md、deploy/k8s/README.md 已改为 v1.1.0 基线 |

待环境验证：测试环境用新 agent 注册，确认日志出现 `relay tls from controller`，TLS 规则 / 中转链正常转发。
