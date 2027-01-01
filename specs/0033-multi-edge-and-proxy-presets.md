# 0033 多边缘 Nginx 节点托管与反代预设（流式 / AI 网关 / 固定回源证书）

- 状态：已完成（2027-01-02）
- 负责人：Claude
- 涉及模块：controller / cmd/edge-agent / web / docs

## 背景

`stander-forward` 目前已具备 Cloudflare DNS 管理（spec 0024）、单边缘 Kubernetes ConfigMap Nginx 管理（spec 0025）和转发规则绑定域名（spec 0026），但在多地域与 AI 网关 / 远程浏览器等实际部署场景中存在三个限制：

1. **单边缘绑定**：控制面仅能通过 `STANDER_NGINX_CONFIGMAP` 管理集群内单一边缘，无法把独立 Linux VPS 边缘节点（宿主机运行 nginx + acme.sh）纳入同一控制台进行站点配置、规则域名绑定与独立证书签发。
2. **规则绑定反代模板过于精简**：`pkg/nginx/rule.go` 仅生成基础反代模板，缺少 LLM / 流式接口 / WebSocket 远程桌面常用的 `proxy_buffering off`、长超时（`1h`）、大请求体（`128m`），以及 AI 网关（如 Magpie）所需的 `access_log off`、`/v1` & `/v1beta` 剥离 `Cookie`、安全响应头与 Cookie 标记。
3. **自签名 HTTPS 回源不支持**：`pkg/nginx/policy.go` 与 `rule.go` 的 HTTPS 回源固定使用系统 CA 与 `$host` SNI，无法在保持 `proxy_ssl_verify on` 的前提下安全固定校验自签名回源证书（如边缘节点反代后端独立机 `:3443`）。

## 目标与非目标

- 目标：
  1. **反代预设**：规则绑定域名与 Nginx 新建站点均支持 3 种反代预设：`standard`（标准 Web，默认且与 spec 0026 逐字节一致）、`stream`（流式 / WebSocket / 长连接）、`ai-gateway`（AI 网关 / Magpie）。
  2. **多边缘统一托管**：控制面支持通过 `STANDER_NGINX_EDGES` / `STANDER_NGINX_EDGES_FILE` 配置多个边缘节点，同时 100% 兼容既有单边缘 4 个环境变量；支持 `k8s`（ConfigMap + sidecar `nginx-check`）与 `remote`（`edge-agent` HTTP/HTTPS 守护进程）两种驱动，以及 `wildcard`（泛证书）与 `acme`（按站点 HTTP-01 自动签发与续期）两种 TLS 模式。
  3. **独立 VPS 边缘守护进程 `cmd/edge-agent`**：轻量 Go 二进制，提供鉴权、乐观版本锁、隔离 `nginx -t` 预检、原子写盘与失败回滚、`acme.sh` / 自定义命令按站点签发证书及公共配置初始化（`--init-common`）。
  4. **受控固定回源证书（`originCerts`）**：允许运维在边缘配置中预登记受信任的回源证书白名单（名称 → 边缘机证书路径），HTTPS 回源可在启用 `proxy_ssl_verify on` 时按名称选择固定证书，不降低校验强度、不开放任意路径。
- 非目标：
  - 不修改 `From: Agent` / `From: Controller` 转发协议与 agent 常驻 WS（对已部署 agent >= v1.1.0 零影响）。
  - 不在控制台提供任意证书私钥上传或关闭 `proxy_ssl_verify`。
  - 不在本次变更中自动向线上集群或远端 VPS 发布/修改生产配置。

## 需求与验收标准

| # | 验收标准（当 … 时，系统应 …） | 验证方式 |
| --- | --- | --- |
| R1 | 仅配置既有 4 个单边缘环境变量时，行为与 spec 0025/0026 完全兼容；配置 `STANDER_NGINX_EDGES` / `STANDER_NGINX_EDGES_FILE` 时可同时列出并管理多个 `k8s` / `remote` 边缘，且未设 `STANDER_INTERNAL_TOKEN` 时全部拒绝写入 | 单测 `TestEdgeRegistry`、`TestDisabled` |
| R2 | 规则绑定与手工站点支持 `standard` / `stream` / `ai-gateway` 三种预设；`standard`（及空值）输出与 spec 0026 逐字节一致，所有预设 × 协议 × TLS 模式组合均通过 `Policy.validate` 与真实 `nginx:1.27-alpine` `nginx -t` | 单测 `TestRuleSitePresets`、`TestSitePolicy`、Docker `nginx -t` 校验 |
| R3 | `wildcard` 边缘继续禁止 `listen 80` / `ssl_certificate` / `root`；`acme` 边缘仅允许指向该站点自身 `<certDir>/<host>.{pem,key}` 与固定 `<acmeWebroot>` 的 HTTP-01 + 308 跳转块；`originCerts` 仅接受边缘预先登记的名称/路径，拒绝任意路径或关闭 `proxy_ssl_verify` | 单测 `TestSitePolicyACME`、`TestSitePolicyOriginCert` |
| R4 | `cmd/edge-agent` 拒绝弱令牌/未鉴权/路径穿越/符号链接/陈旧版本；`/v1/check` 使用隔离临时目录和临时证书执行 `nginx -t` 不碰线上配置；`/v1/publish` 支持按需签发证书、真实 `nginx -t`、原子落盘与重载失败自动回滚 | 单测 `go test -race ./cmd/edge-agent/...` + Docker 真实 `nginx` 测试 |
| R5 | `BindRuleDomain` 在 `wildcard` 边缘保持「先站点后解析」，在 `acme` 边缘改为「先落盘 `pending` → 写 DNS 并持久化 `record_id` → 签发证书并发布站点 → `active`」；中途失败可幂等重试或解绑无残留；`Stale` 按绑定所属边缘 IP 判定，`UnbindRuleDomain` 精确路由到绑定所属边缘 | MySQL 集成测试 `go test -tags mysql -race ./pkg/service -run 'TestMySQLRuleDomains'` |
| R6 | 控制台 `/nginx` 支持切换边缘、按边缘展示证书模式与预设草稿；规则「绑定域名」弹窗支持选择覆盖该域名的边缘、反代预设与已登记回源证书，预览展示完整配置并可按边缘跳转查看站点；mock 与前端构建通过 | `pnpm typecheck`、`pnpm build`、`make check` 全绿 |

## 接口变更

保持既有 `domain` 组 action 名称、权限（`SUPER_ADMIN`）与前端响应形状兼容，仅新增可选请求字段与只读返回字段：

```go
// controller/pkg/api/spec/actions.go（仅更新 ListNginxConfigs Req 类型，兼容空请求 {}）
{Group: "domain", Name: "ListNginxConfigs", From: Web, Req: req.ListNginxConfigsReq{}, Resp: resp.ListNginxConfigsResp{}, ...}
```

请求 / 响应结构体（`controller/pkg/service/req/domain.go`、`resp/domain.go`）：

```go
type ListNginxConfigsReq struct {
    EdgeId string `json:"EdgeId"`
}

// nginx.Change / req.NginxConfigReq 增加可选 EdgeId
type Change struct {
    EdgeId  string `json:"EdgeId"`
    Version string `json:"Version,required"`
    Name    string `json:"Name,required"`
    Content string `json:"Content"`
    Delete  bool   `json:"Delete"`
}

// req.RuleDomainReq 增加可选 EdgeId、Preset、OriginCert
type RuleDomainReq struct {
    RuleId     int64  `json:"RuleId,required"`
    DomainId   int64  `json:"DomainId,required"`
    Host       string `json:"Host,required"`
    Mode       string `json:"Mode,required"`
    EdgeId     string `json:"EdgeId"`
    Preset     string `json:"Preset"`
    OriginCert string `json:"OriginCert"`
    Revision   string `json:"Revision"`
}
```

- `nginx.Snapshot` / `resp.ListNginxConfigsResp` 新增：`EdgeId`、`TLSMode`、`OriginCerts []string`、`Edges []nginx.EdgeSummary`。
- `resp.RuleDomainVO` 新增：`EdgeId`、`EdgeName`、`Preset`、`OriginCert`。
- `resp.ListRuleDomainsResp` 新增：`Edges []nginx.EdgeSummary`、`Presets []nginx.PresetInfo`。
- `resp.RuleDomainPlan` 新增：`EdgeName`、`TLSMode`。

兼容性：不影响任何已部署 agent（最低 v1.1.0）；旧版前端请求不传 `EdgeId` / `Preset` / `OriginCert` 时自动使用默认边缘、`standard` 预设和系统 CA。

## 数据变更

`rule_domains` 表新增 3 列（均 `NOT NULL DEFAULT ''`），同步更新 `controller/scripts/db_init.sql` 与 `controller/pkg/model/domains.go`（`EnsureRuleDomains` 幂等建表并为已有老表补列），执行 `make dal` 重新生成 `entity/rule_domains.gen.go` 与 `dal/rule_domains.gen.go`：

```sql
edge_id     VARCHAR(32) NOT NULL DEFAULT '',
preset      VARCHAR(24) NOT NULL DEFAULT '',
origin_cert VARCHAR(64) NOT NULL DEFAULT '',
```

老库已有绑定行的 3 列默认为空字符串，运行时自动映射为「默认边缘 / `standard` 预设 / 系统 CA」，不会触发旧绑定漂移或解绑失败。

## 设计

### 1. 多边缘注册表与驱动（`controller/pkg/nginx/`）

- `EdgeConfig` 支持通过 `STANDER_NGINX_EDGES`（JSON 数组）或 `STANDER_NGINX_EDGES_FILE`（JSON 文件路径）配置；两者为空时回退至原有 4 个环境变量并合成 `id="default"` 的单个 `k8s` 边缘。
- 每个边缘绑定独立的 `Policy`（含 `Domains`、`Targets`、`TLSMode`、`CertDir`、`AcmeWebroot`、`HTTP2Mode`、`ProxyHeadersInc`、`OriginCerts`）与存储驱动 `store`：
  - `k8sStore`：沿用原 Kubernetes ConfigMap `GET` / `PATCH`（乐观 `resourceVersion`）+ sidecar `nginx-check`。
  - `remoteStore`：通过 HTTPS/HTTP 调用远端 `edge-agent`（`GET /v1/snapshot`、`POST /v1/check`、`POST /v1/publish`），从 `tokenEnv` 指向的环境变量读取 Bearer 令牌（严禁明文令牌进入边缘 JSON 配置），支持 `caFile` 固定校验服务端证书。
- 对外 API 仅返回 `EdgeSummary`（不含 `endpoint`、`tokenEnv`、`caFile`、真实证书路径等运维敏感细节）。

### 2. 独立边缘守护进程（`controller/cmd/edge-agent/`）

- 与 `cmd/nginx-check` 保持一致的独立二进制思路，部署在非 k8s 边缘 VPS 上，通过 systemd 托管。
- 强约束：强制要求 ≥ 32 字符令牌（`--token-file` / `STANDER_EDGE_TOKEN`），非回环监听无 TLS 时需显式开启 `--allow-insecure-http`；仅读写 `zz-*.conf`，拒绝符号链接与路径穿越；串行互斥锁。
- 预检 `/v1/check`：在独立临时目录构造完整候选配置，对尚未签发的 `<certDir>/<host>.{pem,key}` 路径在临时副本中替换为临时自签证书后执行 `nginx -t -c <scratch>/nginx.conf -q`，不改动线上目录与进程。
- 发布 `/v1/publish`：若指定 `ensureCerts` 且证书不存在或剩余不足 7 天，先确保 `:80` ACME 挑战路径可用、调用 `acme.sh`（或 `--acme-cmd`）签发 EC-256 证书并校验 x509 SAN；随后用真实证书执行 `nginx -t`、写 `previous.json` 备份、原子 `Rename` 落盘并执行重载命令，若重载失败自动还原旧文件。
- 提供 `--init-common` 一键初始化宿主机 `00-stander-map.conf`、`proxy_headers.inc` 与 `/var/www/acme-challenge`。

### 3. 反代预设与规则绑定编排（`controller/pkg/nginx/rule.go`、`controller/pkg/service/rule_domain.go`）

- 预设：
  - `standard`：保持与 spec 0026 完全一致的输出。
  - `stream`：增加 `client_max_body_size 128m`、`proxy_buffering off`、`proxy_request_buffering off`、`proxy_read_timeout 1h`、`proxy_send_timeout 1h`。
  - `ai-gateway`：在 `stream` 基础上增加 `access_log off`、`error_log /dev/null crit`、`Referrer-Policy`、`Strict-Transport-Security`，将 `/v1(beta)?` 独立 location 剥离 `Cookie`，`/` 强制 `proxy_cookie_flags ~ secure httponly samesite=lax`。
- `acme` 边缘的规则绑定提交顺序：
  1. 写入 `pending` 行（含 `owner`、`edge_id`、`preset`、`origin_cert`）。
  2. 先创建 Cloudflare A/AAAA 记录并立即将 `record_id` 落库。
  3. 再调用边缘 `ApplyRule(..., publish=true)` 触发证书签发、站点发布与重载。
  4. 标记 `active`。若步骤 3 因 DNS 传播延迟失败，重试时复用已落库的自有 `record_id`（不重复建记录）并直接续做步骤 3；解绑时同步清理自有 DNS 记录。

## 任务

- [x] T1 `pkg/nginx` 扩展：多边缘注册表、`k8s`/`remote` 驱动、反代预设、`acme` 策略与 `originCerts`（验证：`go test -race ./pkg/nginx/...` + Docker 真实 `nginx -t`）
- [x] T2 独立边缘守护进程 `cmd/edge-agent` 实现与单测（验证：`go test -race ./cmd/edge-agent/...` + Docker 真实 `nginx` 联调 + Linux amd64/arm64 交叉编译）
- [x] T3 数据层、API spec 与 `service` 规则绑定/Nginx 路由升级（验证：`make dal`、`make gen`、MySQL 8.0 集成测试 `TestMySQLRuleDomains`）
- [x] T4 前端 `/nginx`、`NginxSiteForm`、`RuleDomains` 与 mock 升级（验证：`pnpm typecheck`、`pnpm build`）
- [x] T5 接入文档 `docs/nginx/README.md` 与 `edge-agent.service` 示例；收尾 `make check` 全绿，更新本文验收记录与 `specs/README.md`

## 验收记录

2027-01-02，在独立 worktree（基于 `origin/main` `0830552`）完成全部实现与自动化/容器/MySQL 验收：

| # | 验收结果 |
| --- | --- |
| R1 | `TestEdgeRegistryValidation`、`TestDisabled`、`TestConfigLifecycle` 通过：单边缘 4 个环境变量自动回退兼容；`STANDER_NGINX_EDGES` / `STANDER_NGINX_EDGES_FILE` 正常加载 `k8s` + `remote` 多边缘并按域名路由；未设 `STANDER_INTERNAL_TOKEN` 拒绝接入。 |
| R2 | `TestRuleSitePresetsAndOptions` 验证 `standard` 输出与 spec 0026 逐字节一致，且 `standard`/`stream`/`ai-gateway` × `http`/`https` × `wildcard`/`acme` × `http2Mode` × `originCert` 全部通过 `Policy.validate`；在真实 `nginx:1.27-alpine` 容器内验证 7 份组合配置全部 `nginx -t` 通过。 |
| R3 | `TestSitePolicyACMEAndOriginCertSecurity` 验证 `wildcard` 继续拦截 `listen 80`/`ssl_certificate`/`root`，`acme` 仅允许该站点自身证书路径与固定 webroot 的 HTTP-01 + 308 跳转，未登记 `originCerts` 与弱 `ssl_protocols`/越界 `proxy_ssl_verify_depth` 全部被拒。 |
| R4 | `TestEdgeAgentLifecycleAndRollback`（`-race`）与真实 `nginx:1.27-alpine` 端到端联调通过：拒绝弱令牌/未鉴权/路径穿越/陈旧版本、忽略符号链接；`/v1/check` 使用临时自签证书通过未签发域名的 `nginx -t`（HTTP 204）；`/v1/publish` 完成真实 `nginx -t`、原子写盘、热重载（HTTP 200），实测 `/.well-known/acme-challenge/` 返回 200、`/` 返回 `308 https://...`，重载失败时自动回滚原文件；Linux `amd64`/`arm64` 交叉编译通过。 |
| R5 | MySQL 8.0 容器中 `TestMySQLRuleDomains` 与 `TestMySQLRuleDomainsLegacyMigration`（`-tags mysql -race`）全绿：验证 `wildcard` 先站点后解析、`acme` 先落库 `pending` → 写 DNS 并持久化 `record_id` → 站点发布失败后幂等重试不重复建记录 → 解绑彻底清理，以及老表无损幂等补齐 3 列。 |
| R6 | `make gen` 生成最新 `docs/api.md` 与 `web/src/api/actions.gen.ts`；`pnpm typecheck` 与 `pnpm build` 通过；根目录 `make check`（`gen-check` + `vet` + `test` + `build` + `web-check` + `script-check`）全绿。 |
