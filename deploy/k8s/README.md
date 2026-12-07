# Kubernetes 部署

在集群里运行 stander 控制面、naive-admin-go 和前端（命名空间 `stander-forward`），数据库使用集群内已有的
MySQL（`mysql.mysql.svc.cluster.local:3306`，专用账号 `stander_forward`，只有 `stander` 库权限）。

```
                    公网
  浏览器 ──► 宿主机 nginx (sf.byte.gs :80/:443) ──► 10.200.0.1:30080 ──► stander-web (nginx)
                                                                            │ /api
                                                                            ▼
                                                     naive-admin-go ──► stander-controller ──► MySQL
                                                                            ▲
  转发 agent ──► sf.byte.gs:8123 (hostPort) ──► stander-gateway (nginx) ────┘
                                 只放行 RegisterNode / ReportNetworkTraffic
```

| 组件 | 镜像 | 暴露方式 |
| --- | --- | --- |
| stander-web | `ghcr.io/lvgj-stack/stander-forward/web` | k8s-01 hostPort **30080**，只绑定 WireGuard 内网地址 `10.200.0.1`，由宿主机 nginx 反代 |
| naive-admin-go | `ghcr.io/lvgj-stack/stander-forward/admin` | 集群内 ClusterIP 8085 |
| stander-controller | `ghcr.io/lvgj-stack/stander-forward` | 集群内 ClusterIP 8123 |
| stander-gateway | `nginx:1.27-alpine` | k8s-01 hostPort **8123**（agent 注册与流量上报，沿用旧控制面端口，agent 无需改动） |

镜像由本仓库 `.github/workflows/` 下的三个 workflow 构建（amd64 + arm64），推送到 main 且对应目录有改动时触发。

## 为什么要有 stander-gateway

stander 控制面的 `/api/v1/*` 没有鉴权，直接信任请求头 `X-Role-Id`。如果把它直接暴露到公网，任何人都能
以超级管理员身份列出节点密钥、增删规则。agent 只需要调用两个接口，所以网关只放行它们，并把查询参数强制改写成
固定值，防止用重复参数或编码参数绕过检查；其他请求一律返回 403。控制面本身只在集群内可访问。

集群内部还有第二道防线：控制面要求所有 `/api/v1` 请求带 `X-Internal-Token`（值来自 Secret
`stander-secrets` 的 `INTERNAL_TOKEN`，只有 naive-admin-go 持有）。只有 agent 用的 `RegisterNode` 和
`ReportNetworkTraffic` 不需要它，这两个接口靠节点密钥鉴权。集群网络插件是 flannel，不执行 NetworkPolicy，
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

宿主机 nginx（`sf.byte.gs` 的 80/443 server 块）：

```nginx
location / {
    proxy_pass http://10.200.0.1:30080;
    proxy_set_header Host $host;
    proxy_set_header X-Real-IP $remote_addr;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
}
```

完成后：

- 控制台：`https://sf.byte.gs`
- agent 安装命令里的「控制端地址」：`sf.byte.gs:8123`

## 注意事项

- **固定节点**：stander-web 和 stander-gateway 用 hostPort，通过 `nodeSelector` 固定在 k8s-01（持有公网 IP），
  并使用 `Recreate` 策略避免滚动更新时端口冲突。
- **单副本**：stander-controller 内置流量周期重置的定时任务，只能运行 1 个副本。
- **时区**：旧控制面运行在 UTC，数据库连接使用 `loc=Local`，所以控制面 Pod 设置 `TZ=UTC` 保持时间一致。
- **控制面调用 agent**：控制面会主动连接各 agent 的管理端口（默认 18123）下发规则，集群需要能访问外网。
- **更新镜像**：生产在 `kustomization.yaml` 里固定 `sha-xxxxxxx` 标签。新代码推送后先自动部署到测试环境
  （见 [`../k8s-test`](../k8s-test)），验证通过后修改标签并 `kubectl apply -k deploy/k8s` 发布。
- **apiserver 6443**：k8s-01 的 eth0 上只允许白名单 IP 访问 6443（`/usr/local/sbin/k8s-api-allowlist.sh`，
  systemd 服务 `k8s-api-allowlist`）。新增来源 IP：编辑脚本里的 `ALLOW4`，然后 `systemctl restart k8s-api-allowlist`；
  临时也可以用 `ssh -L 6443:10.200.0.1:6443 root@142.91.101.212` 走隧道。

## 数据库备份

见 [`../mysql`](../mysql)：每天在 k8s-02 上逐库导出，保留 14 天。

## 回滚到旧控制面

旧的二进制和配置在 k8s-01 的 `/root/stander`：先 `kubectl -n stander-forward scale deploy/stander-gateway --replicas=0`
释放 8123 端口，再启动旧的 `stander-ctr`；宿主机 nginx 的旧配置备份在 `/root/nginx-backup-*`。
