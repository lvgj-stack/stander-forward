# 0005 agent 控制端地址：默认值与 HTTPS 地址

- 状态：已完成
- 负责人：
- 涉及模块：controller（agent 客户端）/ web / deploy

## 背景

生成 agent 安装命令时，用户必须手填「控制端地址（host:port）」，前端默认值是空（`web/src/stores/app.ts:21`），
不填就生成带 `<控制端地址:端口>` 占位符的命令。生产上这个值永远是 `sf.byte.gs:8123`，完全可以推导出来。

另外 agent 只能走明文 HTTP：`controller/pkg/client/controller.go` 写死了
`http://%s/api/v1/%s?Action=%s`，`-a` 只能换 host:port。节点 key（`X-Key`）和流量上报都是明文过公网。
`https://sf.byte.gs` 有证书，但它目前只反代到 stander-web，而 stander-web 有意屏蔽 `/api/api/`（`/api/v1` 的入口），
agent 没法走 443。

## 目标与非目标

- 目标：
  - 安装命令默认带上可用的控制端地址，不用手填。
  - agent 的 `-a` 支持完整 base URL（如 `https://sf.byte.gs`），走 HTTPS 访问控制面。
  - `https://sf.byte.gs` 只对 agent 开放与 `:8123` 网关相同的两个接口。
- 非目标：
  - 不下线 `:8123` 明文网关。已部署的 v1.0.3 agent 继续用它，不需要改任何配置。
  - 不改 `/api/v1` 协议（action、字段、鉴权都不变）。
  - 不做 agent 自动升级。

## 需求与验收标准

| # | 验收标准（当 … 时，系统应 …） | 验证方式 |
| --- | --- | --- |
| R1 | 当 `-a` 是 `host:port`（不含 `://`）时，agent 请求的 URL 应与现在完全一致：`http://host:port/api/v1/{group}?Action=…` | 单测 `TestActionURL` |
| R2 | 当 `-a` 是 `http(s)://host[:port][/prefix]` 时，agent 应请求 `{base}/api/v1/{group}?Action=…`，末尾的 `/` 会被去掉 | 单测 `TestActionURL` |
| R3 | 当 `-a` 带 `://` 但 scheme 不是 http/https、缺少 host 或带查询串/片段时，agent 启动应直接报错退出，错误信息里带上非法值 | 单测 `TestNormalizeControllerAddr` |
| R4 | 控制面调用 agent（同一个 `client` 包，传 `ip:port`）的行为不变 | 单测 `TestActionURL` 的 host:port 用例 + 现有单测 |
| R5 | 当用户没填过控制端地址时，安装命令应使用默认值（阶段一：`{当前页面 hostname}:8123`；阶段二：页面为 https 时用当前 origin，即 `https://sf.byte.gs`，否则仍为 `{hostname}:8123`），输入框显示该默认值作为 placeholder | `make web-check`；页面：清空输入框 → 命令里出现默认地址 |
| R6 | 当用户填过控制端地址时，安装命令应使用用户填的值；清空后恢复默认 | 页面操作 |
| R7 | `https://sf.byte.gs/api/v1/node?Action=RegisterNode` 与 `/api/v1/data?Action=ReportNetworkTraffic` 应转发到 stander-gateway；其他 Action 返回 403，其他路径行为不变 | 待环境验证（curl，见验收记录） |
| R8 | 用新 agent 加 `-a https://sf.byte.gs` 启动时，应注册成功，60s 流量上报返回 200 | 待环境验证 |

## 接口变更

无。`spec.Actions` 不变，`/api/v1` 协议不变。

兼容性：
- 已部署的 v1.0.3 agent：不受影响，继续用 `sf.byte.gs:8123`，网关保留。
- 新 agent 传 `host:port` 时行为与 v1.0.3 完全一致（R1），所以新二进制可以直接替换旧二进制，不用改启动参数。
- 控制面 → agent 的调用也经过 `client.do`，传的都是 `ip:port`，走 R1 分支，不受影响。

## 数据变更

无。

## 设计

### agent 客户端（controller/pkg/client/controller.go）

```go
// NormalizeControllerAddr 校验并规范化 -a 的值：host:port 原样返回；
// 带 scheme 时必须是 http/https、有 host、无 query/fragment，并去掉末尾的 "/"。
func NormalizeControllerAddr(addr string) (string, error)

// actionURL 拼出某个 action 的完整地址。
func actionURL(addr, group, action string) string {
    base := addr
    if !strings.Contains(addr, "://") {
        base = "http://" + addr
    }
    return fmt.Sprintf("%s/api/v1/%s?Action=%s", strings.TrimRight(base, "/"), group, action)
}
```

`main.go` 在 agent 分支里调用 `NormalizeControllerAddr`，出错就 panic（与 `empty node key` 一致）。
HTTPS 使用系统根证书。极简镜像如果缺 `ca-certificates`，会报 x509 错误，此时可以继续用 `host:port`。
`-a` 的 flag 说明改为 `controller host:port 或 base URL（如 https://sf.byte.gs）`。

### 宿主机 nginx（sf.byte.gs 的 443 server 块，手工配置，写进 deploy/k8s/README.md）

```nginx
# agent 注册与流量上报（与 :8123 相同，由 stander-gateway 做 Action 白名单）
location = /api/v1/node { proxy_pass http://10.200.0.1:8123; }
location = /api/v1/data { proxy_pass http://10.200.0.1:8123; }
location / { proxy_pass http://10.200.0.1:30080; ... }   # 原有
```

- `proxy_pass` 不带 URI，会原样转发路径和查询串。白名单、Action 改写都由 gateway 处理，宿主机 nginx 不再重复一遍规则。
- 两个都是精确匹配，不影响控制台路由：前端只调用 `/api/auth|user|role|stander/...`，没有 `/api/v1/...`。
- 80 端口如果配置了跳转到 HTTPS，新 agent 只会用 `https://`，不受影响。
- 控制面不使用客户端 IP（已确认没有 ClientIP / X-Forwarded-For 的用法），多一层代理没有影响。

### 前端（web）

- `stores/app.ts`：新增 `defaultControllerAddr`（计算属性），以及 `effectiveControllerAddr = controllerAddr || defaultControllerAddr`。
  `controllerAddr` 仍然只保存用户手填的值，空字符串表示用默认值。这样不需要迁移 localStorage，
  阶段二切换默认值后，没手填过的用户会自动用上新默认值。
- 阶段一默认值：`${location.hostname}:8123`。安装脚本装的还是 v1.0.3，只支持 host:port。
- 阶段二（v1.1.0 发布、宿主机 nginx 配好之后）：页面为 `https:` 时默认值改为 `location.origin`。
  当时 `http://sf.byte.gs` 也能打开控制台（80 端口不跳转），而 agent 的转发只配在 443 上，所以 http 访问时仍用 `{hostname}:8123`。
  后来 80 端口已改为 308 跳转 HTTPS（2026-12-07），生产上不会再走到这个分支；这个分支保留给本地开发和其他 http 部署。
- `InstallGuide.vue` 和 `Profile.vue` 的 placeholder 显示默认值，命令使用 `effectiveControllerAddr`；说明文字改为「host:port 或 https 地址」。

### 安装脚本

不改。spec 0004 之后 `install.sh` 默认安装 GitHub latest release，推 `v*` tag 由 `release` workflow 发版。
v1.1.0 发布后，新装或升级的节点自动具备 URL 支持，参数原样写进 `ExecStart`。
在 latest 发布前（仍是 v1.0.3），或用 `--version v1.0.3` 时传 `https://` 地址，agent 会因无法注册而起不来：
新装时服务反复重启，升级时健康检查失败自动回滚。所以阶段二之前，前端默认值保持 `host:port`。

## 任务

阶段一（本次实现）：

- [x] T1 agent 客户端支持 base URL：`NormalizeControllerAddr` + `actionURL` + `main.go` 启动校验 + flag 说明（验证：`go test ./pkg/client/...`，覆盖 R1–R4）
- [x] T2 前端默认地址：`defaultControllerAddr` / `effectiveControllerAddr`，InstallGuide / Profile 的 placeholder 与文案（验证：`make web-check`，本地页面操作 R5/R6）
- [x] T3 deploy/k8s/README.md：宿主机 nginx 增加两个 location，更新架构图和「控制端地址」说明（验证：评审；R7 待环境验证）
- [x] T4 收尾：`make gen` + `make check` 全绿

阶段二（需要先发 release，推 tag 前需人工确认）：

- [x] T5 推 tag `v1.1.0`，由 `release` workflow 发布 amd64 / arm64 二进制（验证：release 资产齐全，`stander --version` 输出 v1.1.0）
- [x] T6 前端默认值：https 页面用 `location.origin`，否则 `{hostname}:8123`（验证：`make web-check`；测试节点用默认安装命令装 v1.1.0，R8）

## 验收记录

阶段一（2026-12-07，本地）：

- R1 / R2 / R4：`TestActionURL` 通过，覆盖 host:port（含 IPv6）与 base URL（含末尾 `/`、路径前缀）。
  另外用真实二进制对假控制面做了端到端验证：`-a 127.0.0.1:39123` 请求 `/api/v1/node?Action=RegisterNode`，
  `-a http://127.0.0.1:39123/prefix/` 请求 `/prefix/api/v1/node?Action=RegisterNode`，两次都带了 `X-Key`。
- R3：`TestNormalizeControllerAddr` 通过；真实二进制 `-a ftp://x` 启动时 panic：`invalid controller addr "ftp://x": scheme must be http or https`。
- R5 / R6：`make web-check` 通过。页面操作待测试环境验证：清空输入框后，安装命令应带 `sf.byte.gs:8123`。
- R7：待环境验证。在宿主机 nginx 加上 deploy/k8s/README.md 里的两个 location 后，按 README 的 curl 命令检查。
- R8：待环境验证（阶段二，需要 v1.1.0）。

阶段二（2026-12-07）：

- T5：推送 tag `v1.1.0`（`16491d0`），`release` workflow 全部步骤成功，release 为 latest，资产有
  `stander-linux-amd64`、`stander-linux-arm64`、`sha256sums.txt`、`install.sh`。下载后 `sha256sum -c` 通过，
  两个文件都是静态链接的 ELF；在 Debian 容器（amd64 / arm64）里执行 `--version`，均输出 `v1.1.0`。
- R7：宿主机 nginx 配好后用 curl 探测 `https://sf.byte.gs/api/v1/…`：
  - `node?Action=RegisterNode` → 500 `record not found`（已转到控制面，因缺少节点 key 被拒）；
  - `data?Action=ReportNetworkTraffic` → 500（已转到控制面，请求体校验失败）；
  - `node?Action=ListNodes` → 403（gateway 拦截）；
  - `node?Action=RegisterNode&Action=ListNodes` → 按 RegisterNode 处理（gateway 强制改写，绕过不成）；
  - `/api/v1/user?Action=ListUsers` → 404（不匹配新 location，没有暴露其他接口）；
  - 控制台 `https://sf.byte.gs/` → 200。
  - 80 端口的 `http://sf.byte.gs/api/v1/node` 是 404（转发只配在 443 上），所以 http 页面不用 origin 作默认值（见 T6）。
  - 之后 80 端口改为整体 308 跳转 HTTPS：`GET /`、`POST /api/v1/node?Action=RegisterNode` 都 308 到同路径的 https，
    `curl -L` 跟随跳转后 POST 仍到达控制面；https 控制台、验证码、测试环境 `:8444`、`file.byte.gs`、`:8123` 网关都不受影响；
    生产 v1.0.3 节点流量上报照常返回 200。
- R5 / R6：`make web-check` 通过；页面待部署后验证：https 访问时，清空地址后安装命令应带 `https://sf.byte.gs`。
- R8（部分验证）：
  - 用 v1.1.0 release 的 amd64 二进制，在 Debian 容器里以 `-a https://sf.byte.gs -k <不存在的 key>` 启动：
    日志 `stander agent v1.1.0`，TLS 握手成功，请求经 443 → gateway → 控制面，返回 `record not found`。
    密钥不存在，所以没有写入任何数据。
  - 测试环境的 `test-agent-in/out`（`sha-16491d0`，含本 spec 的客户端改动）用 `host:port` 注册正常。
  - 系统缺 CA 证书（bookworm-slim 默认没有 `ca-certificates`）时会报 `x509: certificate signed by unknown authority` 退出。
    安装命令本身要用 curl 通过 HTTPS 下载脚本，一般已有 CA；否则装 `ca-certificates`，或改用 `sf.byte.gs:8123`。
  - **待环境验证**：用真实节点密钥通过 https 注册成功，60s 流量上报返回 200。用真实密钥注册会改写生产节点的 IP，
    所以本次没做；第一台用新命令安装的节点上线后，检查 `journalctl -u stander-agent` 和控制台流量。
- `make gen && make check`：全绿。
