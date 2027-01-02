# 接入边缘 Nginx

「转发 → Nginx 配置」列出入口挂载的配置。也可从「域名管理」点击某行的 Nginx，按域名筛选。只有当前角色为 SUPER_ADMIN 的用户能查看和发布。未配置时不访问集群。

## 从转发规则绑定域名

1. 在「域名管理」接入 Cloudflare 托管的根域名。只有超级管理员可操作。控制面需要配置专用令牌 `STANDER_CLOUDFLARE_API_TOKEN`，权限限目标区域的读取和 DNS 编辑。
2. 在「转发规则」点「绑定域名」，或新建转发时点「创建并绑定域名」。规则立即生效，关闭后续弹窗会保留规则。选根域名，输入一级子域（如 `files`）。只给适合公开访问的服务绑定网页域名，生成的站点转发**所有路径**，没有额外身份验证。需要路径限制的服务应单独配置站点。
3. 选择接入方式。网页由边缘入口提供 HTTPS，自动使用泛证书，DNS 指向入口公网 IP。Nginx 保留 Host，连接规则所在节点的公网监听端口，再按原有隧道或直连配置到达目标。HTTP 回源是公网明文。HTTPS 回源需要目标证书受系统 CA 信任并覆盖绑定的域名。按目标服务协议选择，隧道的 TLS 设置不决定回源协议。
4. SSH、游戏等服务选择「仅 DNS」，A 或 AAAA 记录指向规则节点，访问时带原监听端口。这种方式不需要接入 Nginx，也不增加 TLS。
5. 先预览解析、转发路径和站点原文，再确认提交。预览不会写入。解析使用 Cloudflare 的仅 DNS 模式。遇到已有同名站点、不同地址、代理记录或多个地址会拒绝。唯一同址解析可复用。预检不保证目标服务可达，提交后等待入口同步和 DNS 传播再验证。

绑定状态与资源归属持久化在 `rule_domains` 表，控制面启动时自动建表。运行单副本控制面。中途失败时在规则的绑定列表重试或解绑，勿手动删除表行。解绑保留转发规则及复用的解析，只清理仍匹配的自建资源。生成的 `zz-stander-rule-*.conf` 文件在配置页只读，最近变更也不能将其载入草稿。暂停规则保留绑定。节点地址变化时核对并重新绑定。删除规则、节点、中转隧道、根域名或改监听端口前需先解绑。

## 手工站点操作

1. 搜索域名或文件名，点击域名直接定位到对应的 server_name。一个文件可能包含多个站点，修改同一文件里的 upstream 或限流区时留意其他引用。
2. 新建站点时选泛域名、填写一级子域和获准的上游。模板默认转发全部路径。若只开放某些路径，请先编辑草稿，例如给其他路径加上 `location / { return 404; }`。用「域名管理」单独处理 DNS。
3. 「校验」只检查草稿。「预览发布」展示与当前版本的差异。确认时重新读取资源、校验完整候选配置，按 resourceVersion 修改单个键。遇到其他人的改动，复制草稿、刷新再核对。切换页面不会自动保存。
4. 提交成功只说明集群接受了配置。等待挂载同步和入口热重载，再看入口日志并测试域名、允许和拒绝的路径。预检使用临时证书，无法验证真实证书、业务鉴权、网络可达性或 HTTP 响应。
5. 「最近变更」能把**整个入口最近一次平台变更**前的文件载入草稿，或预览撤销新增。恢复仍需确认发布。删除会移除整个文件里的所有站点。备份放在同一 ConfigMap 的 `stander.io/nginx-previous` 注解里，每次平台提交替换一次。集群外的修改不产生备份。长期留存请另做备份。

## 入口要求

- Kubernetes 集群内的控制面。设置 `JWT_SIGNING_KEY` 和 `STANDER_INTERNAL_TOKEN`，不要对公网开放管理用的 `/api/v1`。
- 一个独立的配置 ConfigMap，仅含 UTF-8 的 `.conf` 和 `.inc`。文件名使用字母、数字、点、下划线和短横线。所有超级管理员都能读到这些原文。**不得包含密码、令牌或私钥**。真实证书独立挂载到边缘。
- 入口与预检使用相同的官方 Nginx 镜像和默认主配置。入口在 `/etc/nginx/conf.d` 挂载整个 ConfigMap，禁止使用 subPath。由入口自行监测变化并在 `nginx -t` 成功后 reload。入口需能在失败时继续运行旧配置并重试。
- 核心文件在 http 上下文统一配置 `ssl_certificate /etc/nginx/tls/tls.crt` 和 `ssl_certificate_key /etc/nginx/tls/tls.key`，提供 `/etc/nginx/conf.d/proxy_headers.inc`。由入口负责证书续签、HTTP 跳转和默认站点。预检容器需要能解析全部上游域名。
- 仅开放 `zz-*.conf`，示例为 `zz-files.example.com.conf`。既有独立站点无需导入。部署仓库只管理共享键，避免 GitOps 全量替换或删除面板维护的站点。重新部署前先检查资源差异。

## 控制面部署

[rbac.yaml](rbac.yaml) 提供跨命名空间授权，[controller.patch.yaml](controller.patch.yaml) 是现有 Deployment 的 Kustomize 补丁。使用独立 overlay，替换示例名称、域名、上游和固定镜像版本。不要给跨命名空间 overlay 统一设置 namespace。测试环境应使用不同的资源和身份。

```yaml
# kustomization.yaml
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
  - ../base
  - rbac.yaml
patches:
  - path: controller.patch.yaml
images:
  - name: ghcr.io/lvgj-stack/stander-forward
    newTag: REPLACE_WITH_CONTROLLER_TAG
```

| 控制面环境变量 | 作用 |
| --- | --- |
| `STANDER_NGINX_CONFIGMAP` | 固定资源，格式为 `命名空间/名称`。留空关闭接入 |
| `STANDER_NGINX_DOMAINS` | 逗号分隔，填写泛证书对应的根域，如 `example.com`。每个站点必须是其中一个域名的一级子域 |
| `STANDER_NGINX_EDGE_IP` | 规则绑定网页域名使用的入口公网 IP。留空时只能绑定仅 DNS，手工站点不受影响 |
| `STANDER_NGINX_TARGETS` | 逗号分隔的静态主机或 IPv4 加端口，如 `files.apps.svc.cluster.local.:8080`。可用 `*.sites.svc.cluster.local.:3000` 开放可信命名空间的单层服务名。只添加适合由这些管理员公开的目标 |

只读接入时，Role 仅授予 `get`，只配置 `STANDER_NGINX_CONFIGMAP`，省去 init 容器、校验容器及其临时卷。启用编辑时额外需要 `patch`。RBAC 限定单个 ConfigMap，无法限制其中的单个文件。控制面负责限制可写键，控制面本身需按边缘管理员权限保护。无需访问 Secret、其他 ConfigMap 或 pods/exec。由规则生成的站点只能指向对应规则的监听地址，无需逐个加入手工编辑白名单。

校验容器通过 Pod 内的 `127.0.0.1:18123` 接收完整候选集，使用临时空卷和自签证书。请勿挂载真实证书、配置或集群凭据。校验容器不对外提供 Service。预检服务不可用、语法错误、域名冲突、版本过期或 ConfigMap 超限都会阻止提交。入口另行执行实际校验。

## 可编辑的指令范围

每个文件最多 64 KiB。支持静态 upstream、限流区、多个 HTTPS server、location、变量条件、return、请求大小、限流、常用代理和头部指令。每个 server 使用一条 `listen 443 ssl;`（或 `http2Mode: "listen"` 时的 `listen 443 ssl http2;`）和一条 `server_name`。代理目标限本文件的 upstream 或允许的主机与端口。HTTPS 模板默认启用 SNI 和系统 CA 验证；若边缘登记了 `originCerts`，允许将 `proxy_ssl_trusted_certificate` 指向已登记路径并配置 `proxy_ssl_verify_depth`（1–5）。

仅可 include 公共的 `proxy_headers.inc`、`proxy_headers_cf.inc`、`cloudflare.inc`、`admin_allow.inc`（以及边缘配置的 `proxyHeadersInc`）。站点不能指定任意文件、日志路径、证书、监听端口或动态代理目标。`tlsMode: "acme"` 边缘额外开放单个站点对应的 `listen 80`（仅限 ACME HTTP-01 验证目录与 `308 https://$host$request_uri` 跳转）以及指向 `<certDir>/<host>.{pem,key}` 的 TLS 证书指令。完整范围见 [policy.go](../../controller/pkg/nginx/policy.go)。

## 多边缘节点与反代预设（spec 0033）

### 1. 反代预设

规则绑定域名与「新建 HTTPS 站点」均支持三种反代预设：

| 预设 | 标识 | 行为 |
| --- | --- | --- |
| 标准 Web | `standard`（默认） | 通用反代模板，与 spec 0026 一致 |
| 流式 / 长连接 | `stream` | 追加 `client_max_body_size 128m`、`proxy_buffering off`、`proxy_request_buffering off`、`proxy_read_timeout 1h`、`proxy_send_timeout 1h` |
| AI 网关（Magpie） | `ai-gateway` | 在 `stream` 基础上增加 `access_log off`、`error_log /dev/null crit`、HSTS / `Referrer-Policy`、`/v1` 与 `/v1beta` 剥离 `Cookie`、`/` 强制安全 Cookie 标记 |

### 2. 多边缘配置（`STANDER_NGINX_EDGES` / `STANDER_NGINX_EDGES_FILE`）

控制面支持通过 `STANDER_NGINX_EDGES`（JSON 数组）或 `STANDER_NGINX_EDGES_FILE`（JSON 文件路径）同时托管多个边缘节点；两者均未设置时自动兼容原单边缘 4 个环境变量（`STANDER_NGINX_CONFIGMAP` 等）。

```json
[
  {
    "id": "edge-a",
    "name": "集群边缘 A",
    "ip": "192.0.2.10",
    "driver": "k8s",
    "default": true,
    "configMap": "edge/edge-nginx",
    "tlsMode": "wildcard",
    "http2Mode": "directive",
    "domains": ["example.com", "example.org"],
    "targets": ["app.apps.svc.cluster.local:3000"]
  },
  {
    "id": "edge-eu",
    "name": "欧洲独立边缘",
    "ip": "198.51.100.23",
    "driver": "remote",
    "endpoint": "https://198.51.100.23:18443",
    "tokenEnv": "STANDER_EDGE_EU_TOKEN",
    "caFile": "/etc/stander/edge-eu-ca.crt",
    "tlsMode": "acme",
    "certDir": "/etc/nginx/ssl",
    "acmeWebroot": "/var/www/acme-challenge",
    "http2Mode": "listen",
    "domains": ["example.com"],
    "targets": ["203.0.113.91:3443"],
    "originCerts": {
      "backend-selfsigned": {
        "path": "/etc/nginx/ssl/backend-origin.crt",
        "name": "203.0.113.91"
      }
    }
  }
]
```

- 认证令牌**必须**通过 `tokenEnv` 引用环境变量名，不要在 JSON 中直接写明文令牌。
- `originCerts` 只登记运维预先放置到该边缘机上的**公钥证书**（如自签名源站证书），不降低 `proxy_ssl_verify on` 校验强度。
- `tlsMode: "acme"` 边缘在执行规则绑定时会自动采用「先写 Cloudflare A/AAAA 记录并持久化 `record_id` → 再调用 `edge-agent` 按需用 `acme.sh` 签发 EC-256 证书并重载 Nginx」的顺序；若因 DNS 传播延迟导致签发失败，可在绑定列表直接点击「重试」。

### 3. 独立 VPS 部署 `stander-edge-agent`

1. 编译或下载 `cmd/edge-agent` 到独立边缘机 `/usr/local/bin/stander-edge-agent`。
2. 初始化共享配置片段（已存在时不覆盖）：
   ```bash
   /usr/local/bin/stander-edge-agent --init-common \
     --conf-dir /etc/nginx/conf.d --cert-dir /etc/nginx/ssl --acme-webroot /var/www/acme-challenge
   ```
3. 生成 ≥ 32 字符随机令牌存入 `/etc/stander-edge/token`（`0600`），并为控制面访问端口（如 `:18443`）签发服务端 TLS 证书（建议配合防火墙仅放行控制面 IP）。
4. 参考 [edge-agent.service](edge-agent.service) 启动 systemd 服务，并在控制面通过 `STANDER_NGINX_EDGES` 登记该节点即可在控制台统一管理。

