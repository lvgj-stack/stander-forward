# Kubernetes 部署

在集群里运行 stander 控制面（含控制台接口）和前端（命名空间 `stander-forward`），数据库使用集群内已有的
MySQL（`mysql.mysql.svc.cluster.local:3306`，专用账号 `stander_forward`，只有 `stander` 库权限）。

> **边缘入口**：公网流量由 k8s-04（香港，`103.80.19.254`）上的 edge-nginx 承接，2026-12-08 已把 `sf.byte.gs` 的 DNS 切过去
> （部署与回滚见 [`../edge`](../edge/README.md)）。下图和「宿主机 nginx」一节是 k8s-01 上的原入口：缓存未过期的客户端、
> 还没重连的 agent 和回滚时仍会用到，保持不动。

```
                    公网
  浏览器 ──► 宿主机 nginx (sf.byte.gs :80/:443) ──► 10.200.0.1:30080 ──► stander-web (nginx)
                                                                            │ /api（控制台接口）
                                                                            ▼
                                                                   stander-controller ──► MySQL
                                                                            ▲
  转发 agent ──► sf.byte.gs:8123 (hostPort) ──► stander-gateway (nginx) ────┘
     │                只放行 RegisterNode / ReportNetworkTraffic / ReportStats / agent/ws  ▲
     └─(v1.1.0+) https://sf.byte.gs/api/v1/{node,data,agent/ws} ──► 宿主机 nginx ─────┘
```

| 组件 | 镜像 | 暴露方式 |
| --- | --- | --- |
| stander-web | `ghcr.io/lvgj-stack/stander-forward/web` | k8s-01 hostPort **30080**，只绑定 WireGuard 内网地址 `10.200.0.1`，由宿主机 nginx 反代 |
| stander-controller | `ghcr.io/lvgj-stack/stander-forward` | 集群内 ClusterIP 8123（控制台接口 + `/api/v1`） |
| stander-gateway | `nginx:1.27-alpine` | k8s-01 hostPort **8123**（agent 注册与流量上报，沿用旧控制面端口，agent 无需改动） |

镜像由本仓库 `.github/workflows/` 下的 workflow 构建（amd64 + arm64），推送到 main 且对应目录有改动时触发。

## 为什么要有 stander-gateway

stander 控制面的 `/api/v1/*` 没有鉴权，直接信任请求头 `X-Role-Id`。如果把它直接暴露到公网，任何人都能
以超级管理员身份列出节点密钥、增删规则。agent 只需要调用 `RegisterNode`、`ReportNetworkTraffic`、`ReportStats`（spec 0011），所以网关只放行它们，并把查询参数强制改写成
固定值，防止用重复参数或编码参数绕过检查；另外放行 agent 常驻 WebSocket `GET /api/v1/agent/ws`（spec 0016，控制面按 `X-Key` 鉴权）；其他请求一律返回 403。控制面本身只在集群内可访问。

集群内部还有第二道防线：控制面要求所有 `/api/v1` 请求带 `X-Internal-Token`（值来自 Secret
`stander-secrets` 的 `INTERNAL_TOKEN`，只有运维脚本持有）。前端不走 `/api/v1`，而是走控制台接口（JWT 鉴权），
stander-web 的 nginx 也拒绝 `/api/api/*`，所以经控制台入口无法触达 `/api/v1`。只有 agent 用的 `RegisterNode`、
`ReportNetworkTraffic`、`ReportStats` 不需要它，这些接口靠节点密钥鉴权。新增 `From: Agent` 的接口时须同步放行网关。集群网络插件是 flannel，不执行 NetworkPolicy，
所以不能靠网络隔离挡住其他命名空间（例如测试环境）的 Pod。

## 部署步骤

```bash
cd deploy/k8s
cp secret.example.yaml secret.yaml     # 填入 MySQL 地址、账号密码、新的 JWT 密钥和内部令牌（secret.yaml 已被忽略）
kubectl apply -f namespace.yaml
kubectl apply -f secret.yaml
kubectl apply -k .
kubectl -n stander-forward get pods
```

宿主机 nginx（k8s-01）。80 端口整体跳转 HTTPS（`/etc/nginx/sites-available/my-site`）。证书由 acme.sh 用 Cloudflare DNS 验证签发
（`*.byte.gs`），续期不依赖 80 端口：

```nginx
server {
    listen 80;
    server_name sf.byte.gs;
    return 308 https://$host$request_uri;   # 308 保留请求方法
}
```

443 server 块（`/etc/nginx/conf.d/ssl.conf`）：

```nginx
# agent 注册与流量上报（v1.1.0+ agent 用 -a https://sf.byte.gs 时走这里）。
# 只做转发：Action 白名单与参数改写由 stander-gateway 负责，与 :8123 入口同一套规则。
location = /api/v1/node { proxy_pass http://10.200.0.1:8123; }
location = /api/v1/data { proxy_pass http://10.200.0.1:8123; }
# agent 常驻 WebSocket（spec 0016）：同样只做转发，X-Key 鉴权在控制面；控制面每 25 秒 ping
location = /api/v1/agent/ws {
    proxy_pass http://10.200.0.1:8123;
    proxy_http_version 1.1;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection "upgrade";
    proxy_read_timeout 120s;
    proxy_send_timeout 120s;
}

# 控制台 SSE（/api/stream/）不需要单独配置：stander-web 回 X-Accel-Buffering: no，这里自动不缓冲；
# 控制面每 15 秒至少写一次，60 秒读超时足够
location / {
    proxy_pass http://10.200.0.1:30080;
    proxy_set_header Host $host;
    proxy_set_header X-Real-IP $remote_addr;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_read_timeout 60s;
}
```

完成后：

- 控制台：`https://sf.byte.gs`
- agent 安装命令里的「控制端地址」：`https://sf.byte.gs`（https 访问控制台时的默认值，需要 agent v1.1.0+，
  安装脚本默认装 latest）；`sf.byte.gs:8123` 所有版本都可用（用 `host:port` 地址安装的节点继续用它，见 spec 0005）
- 验证 443 入口：
  ```bash
  curl -s -o /dev/null -w '%{http_code}\n' -X POST 'https://sf.byte.gs/api/v1/node?Action=RegisterNode' -d '{}'   # 非 403（到达控制面，因缺少节点 key 被拒）
  curl -s -o /dev/null -w '%{http_code}\n' -X POST 'https://sf.byte.gs/api/v1/node?Action=ListNodes' -d '{}'      # 403（gateway 白名单拦截）
  curl -s -H 'Connection: Upgrade' -H 'Upgrade: websocket' -H 'Sec-WebSocket-Version: 13' -H 'Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==' \
    https://sf.byte.gs/api/v1/agent/ws                                                                          # {"Error":"request forbidden"}（到达控制面，缺少节点 key）
  ```

## 注意事项

- **固定节点**：stander-web 和 stander-gateway 用 hostPort，通过 `nodeSelector` 固定在 k8s-01（持有公网 IP），
  并使用 `Recreate` 策略避免滚动更新时端口冲突。
- **单副本**：stander-controller 内置流量周期重置的定时任务，登录验证码也存在进程内存里，只能运行 1 个副本。
- **时区**：旧控制面运行在 UTC，数据库连接使用 `loc=Local`，所以控制面 Pod 设置 `TZ=UTC` 保持时间一致。
- **控制面调用 agent**：控制面会主动连接各 agent 的管理端口（默认 18123）下发规则，集群需要能访问外网。
- **更新镜像**：生产在 `kustomization.yaml` 里固定 `sha-xxxxxxx` 标签。新代码推送后先自动部署到测试环境
  （见 [`../k8s-test`](../k8s-test)），验证通过后修改标签并 `kubectl apply -k deploy/k8s` 发布。
  网关配置（`stander-gateway.yaml` 的 ConfigMap）变更后 nginx 不会自动重载：等约 1 分钟 ConfigMap 同步到 Pod，再
  `kubectl -n stander-forward exec deploy/stander-gateway -- sh -c 'nginx -t && nginx -s reload'`（不重建 Pod，agent 连接不中断）。
- **apiserver 6443**：k8s-01 的 eth0 上只允许白名单 IP 访问 6443（`/usr/local/sbin/k8s-api-allowlist.sh`，
  systemd 服务 `k8s-api-allowlist`）。新增来源 IP：编辑脚本里的 `ALLOW4`，然后 `systemctl restart k8s-api-allowlist`；
  临时也可以用 `ssh -L 6443:10.200.0.1:6443 root@142.91.101.212` 走隧道。
- **控制面高可用（宿主机配置，不在本仓库清单里）**：k8s-01/02/03 是 kubeadm 堆叠 etcd 控制面，每台节点（含 k8s-04）
  都有本机 haproxy `127.0.0.1:8443`（`/etc/haproxy/haproxy.cfg`），`/etc/hosts` 把 `k8s-api.internal` 指向 127.0.0.1。
  每台 apiserver 只连本机 etcd（`--etcd-servers=https://127.0.0.1:2379`）。2026-12-08 起有以下几项：
  - haproxy 用 HTTPS `GET /readyz` 做健康检查（3 秒一次，连续 3 次失败摘除，并断开已有连接），之前只探 TCP；
  - 三台控制面的 kubelet 改连 `https://k8s-api.internal:8443`（`/etc/kubernetes/kubelet.conf`），之前连的是本机 apiserver；
  - etcd 指标额外监听 WireGuard 地址（`--listen-metrics-urls=http://127.0.0.1:2381,http://10.200.0.X:2381`），供 Prometheus 抓取。
  
  原因：某台控制面到其它控制面的 WireGuard 链路单向不通时，它的 etcd 会失去 leader（PreVote 下不会重新选举）。本机
  apiserver 随后 `/livez` 失败，被 kubelet SIGKILL（k8s-01 的 39 次重启主要就是这样来的）。以前 kubelet 连的就是这台
  apiserver，所以节点也跟着 NotReady，超过 5 分钟还会驱逐 Pod。现在节点会保持 Ready，haproxy 也会把这台 apiserver 摘掉。
  链路故障由监控的 `etcdNoLeader` / `EtcdPeerLinkFailing` 告警。改之前的文件备份在各节点的
  `/root/manifest-backup-20261208/`。**`kubeadm upgrade`、`kubeadm join --control-plane` 后要检查这三处是否被覆盖**：
  新控制面节点要照做一遍，并把它的 IP 加进 `deploy/monitoring/values/kube-prometheus-stack.yaml` 的 `kubeEtcd.endpoints`。
  改 etcd 静态 Pod 时一次只改一台，等 `etcdctl endpoint health --cluster` 全绿再改下一台。如果改的是 leader，先用
  `etcdctl move-leader` 把 leader 迁走。

## 升级到内置 gost（一次性）

背景与设计见 [`specs/0002-embedded-gost.md`](../../specs/0002-embedded-gost.md)。原则：**先让控制面下发旧节点正在用的证书，
再逐台升级 agent，最后（可选）统一切到自动生成的证书**，任何时刻新旧节点之间的隧道都能互通。

### 阶段 0：准备

1. 发布版本：代码合并到 main，CI 产出 `sha-xxxxxxx` 镜像并在测试环境验证；然后推 tag 发 agent release
   （见下方「发布 agent」），发布后 `install.sh` 默认安装它。
2. 盘点节点：哪些在跑独立 gost / 带 `--enable-gost`：
   `systemctl is-active gost; grep -o -- '--enable-gost' /etc/systemd/system/stander-agent.service`
3. 从任意一台 gost 节点取出 `/etc/gost/certFile.pem`、`key.pem`，检查有效期：
   `openssl x509 -in /etc/gost/certFile.pem -noout -subject -enddate -ext subjectAltName`。
   **已过期**说明现有 TLS 隧道本就不通，跳过阶段 1 的证书配置，直接用自动生成的证书、所有节点一起升级。
4. 确认生产库账号有 CREATE 权限（阶段 3 自动建 `system_settings` 表）；没有就按 `controller/scripts/db_init.sql` 末尾的 DDL 手工建表。

### 阶段 1：控制面下发旧证书

```bash
kubectl -n stander-forward create secret generic stander-relay-tls --from-file=certFile.pem --from-file=key.pem
# 在 stander-secrets 的 stander.yaml 末尾追加（不要配 CAFile）：
#   RelayTLS:
#     CertFile: /etc/stander-relay/certFile.pem
#     KeyFile: /etc/stander-relay/key.pem
#     ServerName: sf.byte.gs
# kustomization.yaml 改成验证过的 sha 标签后：
kubectl apply -k deploy/k8s
kubectl -n stander-forward logs deploy/stander-controller | grep relaytls
#   期望：using certificate from /etc/stander-relay/certFile.pem, serverName: sf.byte.gs, mTLS: false
```

旧 agent 忽略注册响应里新增的 `RelayTLS` 字段，不受影响。

### 阶段 2：逐台升级 agent

在节点上以 root 执行（脚本会备份旧二进制 / unit；unit 带 `--enable-gost` 时自动 `disable --now gost`，
文件保留；新版本 15 秒内起不来会自动回滚并重新启用 gost）：

```bash
bash <(curl -fsSL https://raw.githubusercontent.com/lvgj-stack/stander-forward/main/controller/scripts/install.sh) upgrade
# 原来用独立 gost 但 ExecStart 没带 --enable-gost 的节点：改用覆盖安装重写启动参数
#   bash <(curl -fsSL …/install.sh) <控制端地址> <节点密钥> --enable-gost
journalctl -u stander-agent -n 50 | grep -E "stander agent|register node|relay tls|panic"
#   期望：stander agent vX.Y.Z、relay tls provided: true … serverName sf.byte.gs, mTLS false，无 panic
```

用该节点上的规则实际访问一次；全部通过后删除 `/etc/systemd/system/gost.service`、`/usr/local/bin/gost`。
回滚：`bash <(curl -fsSL …/install.sh) rollback`（恢复旧二进制、unit，并重新启用 gost）。升级顺序无要求。

### 阶段 3（可选，全部升级后）：切换到自动生成的证书 + mTLS

1. 删掉 `stander.yaml` 里的 `RelayTLS` 段，重启控制面，日志应为 `using auto-generated certificate, serverName: stander-relay`。
2. **尽快重启所有 agent**（agent 只在启动时获取证书，重启窗口内新旧证书的节点之间 TLS 隧道不通，建议低峰期并行重启）。
3. 验证后 `kubectl -n stander-forward delete secret stander-relay-tls`。

## 发布 agent

```bash
git tag v1.1.0 && git push origin v1.1.0
```

`.github/workflows/release.yml` 会跑测试、构建 `stander-linux-amd64` / `stander-linux-arm64`、生成 `sha256sums.txt`，
连同 `install.sh` 发布到该 tag 的 release，并成为 latest。之后：

- 新节点：控制台「安装指引」里的一键安装命令默认装 latest；
- 已有节点：`bash <(curl -fsSL …/install.sh) upgrade`（或重复执行安装命令）；指定版本加 `--version v1.1.0`；
- 节点访问 GitHub 慢：`--base-url <镜像>/https://github.com/lvgj-stack/stander-forward/releases`。

脚本用法与行为见 `controller/scripts/install.sh` 文件头和 [spec 0004](../../specs/0004-agent-install-upgrade.md)。

## 数据库备份

见 [`../mysql`](../mysql)：每天在 k8s-02 上逐库导出，保留 14 天。

## 回滚到旧控制面

旧的二进制和配置在 k8s-01 的 `/root/stander`：先 `kubectl -n stander-forward scale deploy/stander-gateway --replicas=0`
释放 8123 端口，再启动旧的 `stander-ctr`；宿主机 nginx 的旧配置备份在 `/root/nginx-backup-*`。
