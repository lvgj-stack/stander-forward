# 边缘入口（k8s-04）

所有公网流量（控制台、agent 注册 / 上报 / WebSocket、测试环境）从 **k8s-04**（香港，`103.80.19.254`）进入。
国内到这台机器的线路好，到 k8s-01 的线路差；但 k8s-04 ⇄ 后端（k8s-01/02/03）之间，**后端 → k8s-04 方向丢包明显**
（2026-12 晚高峰实测 UDP / TCP 丢包 7–15%，ping 不丢，ICMP 被优先放行，不能用 ping 判断这条线）。所以边缘这样设计：

- **HTTPS 在 k8s-04 终结**：TCP / TLS 握手只走「用户 ⇄ 香港」这段好线路；
- **回源全部长连接复用**（upstream keepalive）：不在丢包线路上反复建连（SYN 丢了要等 1 秒重传）；
- **`/assets/` 缓存在 k8s-04**：带 hash 的文件不会变，每个文件只回源一次，之后从香港直接返回（`X-Cache-Status: HIT`）。

```
用户 / agent ──► k8s-04 edge-nginx（hostNetwork：80 / 443 / 8123 / 8444）
                   ├─ sf.byte.gs /assets/          → 本机缓存（未命中时回源 stander-web）
                   ├─ sf.byte.gs /、/api/          → stander-web（k8s-01）→ stander-controller
                   ├─ sf.byte.gs /api/v1/{node,data,agent/ws}、:8123 → stander-gateway（白名单）→ stander-controller
                   ├─ sf-test.byte.gs、sf.byte.gs:8444 → 测试环境 stander-web（加「测试环境」标记）
                   ├─ grafana.byte.gs               → 监控看板 monitoring/kps-grafana（Grafana 自带登录，见 deploy/monitoring）
                   ├─ cliproxy.byte.gs              → AI 代理 cliproxy/cliproxy（Pod 在 k8s-01；清单在 csqaq-rent 仓库 deploy/k8s-cliproxy）
                   └─ :80                           → 308 跳转 HTTPS
                       回源经 WireGuard（wg0）+ flannel，走集群 Service
```

agent 注册时自己上报公网 IPv4（`pkg/stander.go`），控制面不依赖请求来源 IP，所以经边缘转发不影响节点 IP。
边缘用 `$remote_addr` 覆盖 `X-Forwarded-For`（不追加），客户端伪造的值不会传到控制面。

## 文件

| 文件 | 说明 |
| --- | --- |
| `nginx/edge.conf` | 主配置：upstream（keepalive）、缓存、各端口的 server |
| `nginx/proxy_headers.inc` | 每个回源 location 都 include：HTTP/1.1 长连接、WebSocket、客户端 IP 头 |
| `nginx/test_site.inc` | 测试环境站点（sf-test.byte.gs 与 sf.byte.gs:8444 共用） |
| `edge-nginx.yaml` | Deployment：固定 k8s-04、hostNetwork、容忍 `dedicated=edge:NoSchedule` |
| `sync-edge-cert.sh` | 在 k8s-01 上把 acme.sh 的证书同步成 Secret `edge/byte-gs-tls` |
| `wg-dup/` | 后端节点上把发往 k8s-04 的 WireGuard 包双发（nftables + systemd），见下文 |

## 部署

```bash
# 1. k8s-04 只跑边缘（DaemonSet 都容忍 NoSchedule，不受影响）
kubectl taint node k8s-04 dedicated=edge:NoSchedule

# 2. 证书（k8s-01，root）：首次同步，并挂到 acme.sh 续签后的 reloadcmd 上
install -m 0755 deploy/edge/sync-edge-cert.sh /usr/local/sbin/sync-edge-cert.sh
/usr/local/sbin/sync-edge-cert.sh
~/.acme.sh/acme.sh --install-cert -d byte.gs --ecc \
  --key-file /etc/nginx/ssl/byte.key --fullchain-file /etc/nginx/ssl/byte.pem \
  --reloadcmd "nginx -t && systemctl reload nginx; /usr/local/sbin/sync-edge-cert.sh"

# 3. 边缘 nginx
kubectl apply -k deploy/edge
kubectl -n edge rollout status deploy/edge-nginx
```

- **改配置**：改 `nginx/*` 后 `kubectl apply -k deploy/edge`。ConfigMap 名字固定，约 1 分钟同步到 Pod，容器里的监视循环
  `nginx -t` 通过后自动 reload（不重建 Pod，连接不断）；失败则继续跑旧配置并每 30 秒重试，看 `kubectl -n edge logs deploy/edge-nginx | grep edge:`。
- **证书续签**：acme.sh 续签 → reloadcmd 同步 Secret → 约 1 分钟后边缘自动 reload，无需操作。
- **上游域名**在启动 / reload 时解析一次（ClusterIP 固定）。k8s-04 到 CoreDNS 也走丢包线路，所以启动时会重试 `nginx -t` 最多 3 分钟，
  不会因为一次 DNS 超时就进入 CrashLoopBackOff。删掉某个上游的 Service（例如测试环境）前，先从 `edge.conf` 去掉对应 upstream。

## 后端 → k8s-04 双发（wg-dup）

长连接复用解决不了丢包本身：回源响应在后端 → k8s-04 方向丢了，要等 TCP 超时重传（≥ 200ms）。实测这个方向的丢包
基本是**独立随机**的（2026-12-08 晚高峰，k8s-01 → k8s-04，1400B × 6000 包）：

| 方式 | 有效丢包 |
| --- | --- |
| 单发 | 25.4% / 23.8%（前后两轮） |
| 每个包紧挨着发两份 | 5.6% |
| 两份间隔 10ms | 5.5%（与紧挨着发无差别） |

所以在后端节点上用 nftables 的 `dup` 把发往 `103.80.19.254:51820` 的 WireGuard 包多发一份，对端 WireGuard 的防重放窗口会丢弃
重复副本（ping 不会出现 `DUP!`）。k8s-01 上启用后：经 wg ping 丢包 27.5% → 3.5%；边缘回源 API 的上游响应头耗时
（日志里的 `uht`）平均 0.238s → 0.058s，最慢 1.93s → 0.157s，超过 0.3s 的从 5/30 降到 0/30。

```bash
# 在后端节点上（root；stander-web / stander-gateway 在 k8s-01，所以 k8s-01 必须有；k8s-02/03 建议也加，
# CoreDNS、apiserver 发往 k8s-04 的回包同样受益）
install -m 0644 deploy/edge/wg-dup/wg-dup.nft /etc/wg-dup.nft
install -m 0644 deploy/edge/wg-dup/wg-dup.service /etc/systemd/system/wg-dup.service
systemctl daemon-reload && systemctl enable --now wg-dup
nft list table ip wg_dup          # counter 在增长
# 撤销：systemctl disable --now wg-dup
```

- 只复制本机 `51820 → 103.80.19.254:51820` 的 UDP，独立的 `ip wg_dup` 表，不碰 kube-proxy / flannel 的规则；代价是这个方向的
  WireGuard 流量翻倍（只有回源响应、控制面消息，量很小）。
- **不要**用 `nftables.service` 持久化：`/etc/nftables.conf` 以 `flush ruleset` 开头，会清掉 kube-proxy（iptables-nft）的规则。
- 想再降可以发三份（规则里再加一条相同的 `dup`），按独立丢包估算有效丢包约 1.4%，流量 3 倍。
- k8s-04 的公网 IP 变了要同步改 `wg-dup.nft`。

## 切换前验证（不改 DNS）

```bash
F='connect=%{time_connect} tls=%{time_appconnect} ttfb=%{time_starttransfer} total=%{time_total} %{http_version}\n'
curl -o /dev/null -s -w "$F" --connect-to sf.byte.gs:443:103.80.19.254:443 https://sf.byte.gs/assets/naive-Btd2N0gq.js
curl -s -o /dev/null -w '%{http_code}\n' --connect-to sf.byte.gs:443:103.80.19.254:443 -X POST 'https://sf.byte.gs/api/v1/node?Action=RegisterNode' -d '{}'   # 500（到达控制面）
curl -s -o /dev/null -w '%{http_code}\n' --connect-to sf.byte.gs:443:103.80.19.254:443 -X POST 'https://sf.byte.gs/api/v1/node?Action=ListNodes' -d '{}'      # 403（网关拦截）
curl -s -o /dev/null -w '%{http_code}\n' --connect-to sf.byte.gs:8123:103.80.19.254:8123 -X POST 'http://sf.byte.gs:8123/api/v1/node?Action=ListNodes' -d '{}' # 403
```

## 切换 DNS 与回滚

**已于 2026-12-08 13:54 UTC 切换**：`sf.byte.gs` 从 `142.91.101.212` 改为 `103.80.19.254`，并新建 `sf-test.byte.gs` → `103.80.19.254`
（都是仅 DNS、TTL 300）。14:11 UTC 把 `cliproxy.byte.gs` 也切到 `103.80.19.254`（回滚同样改回 `142.91.101.212`，
k8s-01 上的 `/etc/nginx/conf.d/cliproxy.conf` 保留）。`file.byte.gs` 仍指向 k8s-01。

1. 提前把 `sf.byte.gs`（以及要启用的 `sf-test.byte.gs`）的 DNS TTL 调低到 60–300 秒，等旧 TTL 过期。
2. A 记录改为 `103.80.19.254`。agent 用的也是 `sf.byte.gs`（443 或 8123），会一起切过来。
3. **k8s-01 上的宿主机 nginx 和 stander-web / stander-gateway 的 hostPort 保持不动**：DNS 缓存未过期的客户端和 agent 照常可用。
4. 回滚：A 记录改回 `142.91.101.212`。

## 注意

- `file.byte.gs`（k8s-01 本机文件列表）和 k8s-01 的 `:8787` 不经边缘，DNS 仍指向 k8s-01；大文件走「后端 → k8s-04」方向反而更慢。
- `grafana.byte.gs` 一开始（2026-12-08）就指向 k8s-04（A 记录 `103.80.19.254`，仅 DNS、TTL 300），不经 k8s-01，也不需要切换。
  Grafana 的 Pod 在 k8s-02（PVC 绑定），k8s-02 已启用 wg-dup。
- k8s-04 的防火墙 / 安全组：公网只需放行 TCP 22、80、443、8123、8444 与 UDP 51820（WireGuard）；
  集群内部（kubelet 10250、node-exporter 9100 等）经 `wg0` 的 10.200.0.4 访问，不需要对公网开放。
