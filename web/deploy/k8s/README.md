# Kubernetes 部署

在集群里运行 stander 控制面、naive-admin-go 和前端，数据库使用集群外已有的 MySQL。

```
              公网
   浏览器 ──► NodePort 30080 ──► stander-web (nginx) ──/api──► naive-admin-go ──► stander-controller ──► MySQL（集群外）
 转发 agent ─► NodePort 30123 ──► stander-gateway (nginx) ─────────────────────────┘
                                   只放行 RegisterNode / ReportNetworkTraffic
```

| 组件 | 镜像 | 暴露方式 |
| --- | --- | --- |
| stander-web | `ghcr.io/lvgj-stack/stander-web` | NodePort **30080**（浏览器访问） |
| naive-admin-go | `ghcr.io/lvgj-stack/naive-admin-go` | 集群内 ClusterIP 8085 |
| stander-controller | `ghcr.io/lvgj-stack/stander-forward` | 集群内 ClusterIP 8123 |
| stander-gateway | `nginx:1.27-alpine` | NodePort **30123**（agent 注册与流量上报） |

镜像由各仓库的 GitHub Actions 在推送到默认分支时构建（amd64 + arm64）。

## 为什么要有 stander-gateway

stander 控制面的 `/api/v1/*` 没有鉴权，直接信任请求头 `X-Role-Id`。如果把它直接暴露到公网，任何人都能
以超级管理员身份列出节点密钥、增删规则。agent 只需要调用两个接口，所以网关只放行它们，并把查询参数强制改写成
固定值，防止用重复参数或编码参数绕过检查；其他请求一律返回 403。控制面本身只在集群内可访问。

## 部署步骤

```bash
cd deploy/k8s
cp secret.example.yaml secret.yaml     # 填入 MySQL 地址、账号密码和新的 JWT 密钥
kubectl apply -f namespace.yaml
kubectl apply -f secret.yaml
kubectl apply -k .
kubectl -n stander get pods
```

完成后：

- 控制台：`http://<节点IP>:30080`
- agent 安装命令里的「控制端地址」：`<节点IP>:30123`（在控制台「个人设置」里填写）

## 注意事项

- **数据库**：集群节点必须能访问到 MySQL。如果 MySQL 只监听内网，需要先打通网络或改用集群内的数据库。
- **单副本**：stander-controller 内置流量周期重置的定时任务，naive-admin-go 的验证码保存在进程内存中，
  两者都只能运行 1 个副本。
- **控制面调用 agent**：控制面会主动连接各 agent 的管理端口（默认 18123）下发规则，集群需要能访问外网。
- **更新镜像**：清单使用 `latest` 并设置了 `imagePullPolicy: Always`，推送代码后执行
  `kubectl -n stander rollout restart deploy` 即可；也可以在 `kustomization.yaml` 里固定 `sha-xxxxxxx` 标签。
