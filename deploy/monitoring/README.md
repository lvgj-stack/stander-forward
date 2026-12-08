# 集群监控

集群级的监控与告警（P0）：资源指标、Prometheus + Grafana + Alertmanager、飞书告警、集群外心跳。

```
                      ┌──────────────── 命名空间 monitoring（都不在 k8s-01 上）────────────────┐
node-exporter ×N ───► │ Prometheus ──告警──► Alertmanager ──webhook──► alert-feishu ──┬──► 飞书群机器人
(DaemonSet, :9796)    │     ▲                                                         └──► healthchecks.io（Watchdog 心跳）
kubelet / apiserver ─►│     │ 查询                                                                   │ 心跳中断
kube-state-metrics ──►│  Grafana（https://grafana.byte.gs，经 k8s-04 边缘入口）                       ▼
coredns ────────────► └──────────────────────────────────────────────────────────────────  邮件 / 其它通知
```

| 组件 | 安装方式 | 位置 | 作用 |
| --- | --- | --- | --- |
| local-path-provisioner v0.0.38 | `local-path/`（上游清单 + patch） | `local-path-storage` | StorageClass `local-path`，只在 k8s-02 / k8s-03 的 `/opt/local-path-provisioner` 建卷 |
| metrics-server（chart 3.14.0） | `values/metrics-server.yaml` | `kube-system` | `kubectl top`、HPA |
| kube-prometheus-stack（chart 94.5.0，release `kps`） | `values/kube-prometheus-stack.yaml` | `monitoring` | Prometheus（保留 15 天 / 8GB，PVC 10Gi）、Alertmanager、Grafana、node-exporter、kube-state-metrics、etcd 抓取、自带看板和告警规则 |
| alert-feishu | `alert-feishu.yaml` + `alert-feishu.py` | `monitoring` | Alertmanager webhook → 飞书卡片；Watchdog → healthchecks.io |
| mysqld_exporter v0.21.0 | `mysql/mysqld-exporter.yaml` | `monitoring` | 采集 `mysql/mysql` 的状态、连接、InnoDB、线程；Grafana 看板「MySQL」（`mysql/mysql-overview.json`） |
| blackbox_exporter v0.29.1 | `blackbox/` | `monitoring` | 从 k8s-01 以外的节点经公网拨测 sf.byte.gs：控制台、agent 入口、管理接口必须被网关拦截、证书到期 |
| 自定义告警规则 | `rules.yaml` | `monitoring` | 生产单副本服务不可用、公网入口 / 管理接口暴露 / 证书、MySQL 宕机 / 连接数 / 慢查询、备份超时、关键命名空间容器重启 |
| 自定义看板 | `dashboards/`（`gen.py` 生成） | `monitoring` | 总览（首页）、节点详情、公网拨测，见下文「Grafana 看板」 |

资源：除 node-exporter 外都用 nodeAffinity 避开 k8s-01（内存只有 6G，还承载 MySQL 和公网入口）。
合计 requests 约 0.2 核 / 0.8G，limits 约 3G 内存。

## 安装 / 升级

```bash
brew install helm                      # 本机需要 kubectl、helm、openssl
cp deploy/monitoring/secret.example.yaml deploy/monitoring/secret.yaml   # 可选：填飞书 webhook 和 healthchecks 地址
deploy/monitoring/install.sh           # 幂等，改了 values / 规则后重新执行即可
```

升级 chart：改 `install.sh` 里的版本号，先 `helm diff`（或 `helm template` 对比）确认改动再执行。

## 访问

**Grafana：<https://grafana.byte.gs>**，用户名 `admin`，密码：

```bash
kubectl -n monitoring get secret grafana-admin -o jsonpath='{.data.admin-password}' | base64 -d; echo
```

- 链路：DNS（Cloudflare，仅 DNS 不代理）→ k8s-04 edge-nginx（443，`*.byte.gs` 证书，配置在 `deploy/edge/nginx/edge.conf`）
  → ClusterIP `kps-grafana`。values 里 `grafana.ini` 的 `server.root_url` 设成了这个地址。
- **只靠 Grafana 自带登录**：admin 是随机 32 位密码，同一用户 5 分钟内最多试 5 次，注册和匿名访问都关着，cookie 带 `Secure`。
  公网可达，所以**不要新建弱密码用户**，也不要打开匿名访问或公开看板（Public dashboards）。
- 公网入口不通时照样可以 `kubectl -n monitoring port-forward svc/kps-grafana 3000:80` 访问 <http://localhost:3000>。

Prometheus 和 Alertmanager 没有认证，只用 port-forward 访问，不要暴露到公网：

```bash
kubectl -n monitoring port-forward svc/kps-prometheus 9090:9090         # http://localhost:9090/targets
kubectl -n monitoring port-forward svc/kps-alertmanager 9093:9093       # 当前告警、静默（日常用 Grafana 告警页即可，见「告警通知」）
kubectl top nodes; kubectl top pods -A
```

## Grafana 看板

登录后首页就是「总览」。看板分两个文件夹：

| 文件夹 | 看板 | 来源 |
| --- | --- | --- |
| **常用** | 总览、节点详情、公网拨测 | 本仓库 `dashboards/*.json`（`dashboards/gen.py` 生成） |
| | MySQL | mysqld_exporter 上游原样 JSON（`mysql/mysql-overview.json`，见下文「MySQL」） |
| **内置** | Kubernetes / Compute Resources / …、Node Exporter / …、etcd、CoreDNS、Prometheus、Alertmanager 等 | kube-prometheus-stack chart 自带 |

- **总览**（`/d/sf-overview`）：第一屏回答「现在有没有问题」——正在告警数、节点、生产服务、MySQL、etcd、公网入口 / 管理接口拦截、
  7 天可用率、证书、上次备份、24 小时容器重启和当前告警列表；往下是节点一览（点节点名进「节点详情」）、各节点 CPU / 内存 / 负载、
  公网网卡流量，以及按命名空间看 Pod（顶部「命名空间」变量，默认 `stander-forward`）。
- **节点详情**（`/d/sf-node`）：单节点的 CPU（按模式，含 steal / softirq）、负载、PSI、内存、网卡流量 / 包速率、TCP 连接、
  conntrack、丢包 / 重传、磁盘、文件描述符、时钟偏移。转发节点重点看网卡、softirq、conntrack 和重传。
- **公网拨测**（`/d/sf-probes`）：各拨测当前状态、1 小时 / 1 天 / 7 天可用率、拨测时间线、总耗时、HTTP 各阶段耗时、状态码、证书剩余天数。
- 内置看板里常用的：`Kubernetes / Compute Resources / Namespace (Pods)`、`… / Cluster`、`Kubernetes / Persistent Volumes`、`etcd`。

口径和注意事项：

- **CPU 使用率 = 忙碌时间（user / system / softirq 等，不含 idle / iowait / steal）÷ 核数**。不用「1 − 空闲」：k8s-01 这台 VPS
  的 steal 统计偏高，各模式加起来超过核数，「1 − idle − iowait − steal」会算出负数。它的 steal 读数（约 13%）也只看趋势。
- **公网流量**按物理网卡（`eth*` / `ens*`）统计；`wg0` 是节点间 WireGuard 内网，只在「节点详情」里显示。
- 节点名来自 `node_uname_info`（node-exporter 的 `instance` 是 `10.200.0.X:9796`），查询里用 `group_left (nodename)` 关联。

**修改看板**：看板由 sidecar 按 ConfigMap 加载（`provider.allowUiUpdates: false`），在 Grafana 里改了保存不了，只能「另存为」副本试验。
正式修改改 `dashboards/gen.py`，然后：

```bash
python3 deploy/monitoring/dashboards/gen.py     # 重新生成 overview.json / node.json / probes.json，不要手改 JSON
kubectl apply -k deploy/monitoring              # sidecar 几秒内热加载，不用重启 Grafana
```

新增看板：在 `kustomization.yaml` 的 `configMapGenerator` 里照现有条目加一项（`grafana_dashboard: "1"` 标签 + `grafana_folder` 注解）。

**首页**：`install.sh` 最后一步把组织偏好的 `homeDashboardUID` 设成 `sf-overview`（存在 Grafana 的 PVC 里，重装后重跑脚本即可）。
没有用 `grafana.ini` 的 `dashboards.default_home_dashboard_path`：Grafana 启动时 sidecar 还没把看板文件写出来，Grafana 监听目录失败，
之后看板更新了首页也不会跟着变。

## 告警通知

告警级别：`critical` / `warning` 推送到飞书；`info`（如 CPUThrottlingHigh）和测试环境 `stander-forward-test` 的告警
只在 Alertmanager / Grafana 里看，不推送。同一告警按 `alertname + namespace` 合并，未恢复时每 4 小时重复一次，恢复时再发一条绿色卡片。
`rules.yaml` 里更快的规则触发时，自带的 15 分钟版本（`KubeDeploymentReplicasMismatch` / `KubeStatefulSetReplicasMismatch` /
`KubeNodeNotReady` / `KubeNodeUnreachable`）对同一工作负载 / 节点不再重复推送（values 的 `inhibit_rules`）。

**查看和静默**：不用 port-forward，在 Grafana 里操作，右上角的 Alertmanager 要选 **Alertmanager**（集群里的那个，不是 Grafana 自带的）：

- 当前告警：Alerting → Active notifications（<https://grafana.byte.gs/alerting/groups?alertmanager=Alertmanager>）；
  总览看板「正在告警」「当前告警」右上角也有链接。
- 静默：Alerting → Silences。飞书卡片上的「静默」按钮直接打开新建页，已按 `alertname + namespace` 预填，默认 2 小时。
- 飞书卡片底部按钮：查看告警 / 静默（仅告警中）/ 总览；自带规则附「处理手册」链接（英文 runbook）。按钮地址来自
  `alert-feishu.yaml` 的 `GRAFANA_URL`。

### 飞书群机器人

1. 飞书群 → 设置 → 群机器人 → 添加机器人 → 自定义机器人，复制 webhook 地址。
   安全设置推荐「签名校验」，把密钥填到 `FEISHU_SECRET`（选「自定义关键词」的话关键词填 `告警`、`已恢复`、`严重`）。
2. 填 `secret.yaml` 后：
   ```bash
   kubectl apply -f deploy/monitoring/secret.yaml
   kubectl -n monitoring rollout restart deploy/alert-feishu
   kubectl -n monitoring logs deploy/alert-feishu      # 期望：feishu=on sign=on heartbeat=on
   ```
3. 发一条测试告警（2 分钟后自动消失）：
   ```bash
   kubectl -n monitoring exec sts/alertmanager-kps-alertmanager -c alertmanager -- \
     amtool alert add TestAlert severity=warning namespace=monitoring \
     --annotation=summary='测试告警，可以忽略' --end="$(date -u -v+2M +%Y-%m-%dT%H:%M:%SZ)" \
     --alertmanager.url=http://localhost:9093
   ```

### 集群外检测（集群整个挂掉时）

集群内的告警链路挂了就发不出告警，所以用集群外的 **healthchecks.io（心跳，免费）** 兜底：
注册 → 新建 Check，Period 5 分钟、Grace 5 分钟，复制 ping 地址填到 `HEARTBEAT_URL`。
Alertmanager 每分钟经 alert-feishu 转发一次 Watchdog；Prometheus、Alertmanager、alert-feishu、集群网络任何一环断了，
healthchecks.io 都会在 10 分钟内通过邮件（或它支持的其它渠道）通知。

### 公网拨测（blackbox-exporter）

不用 UptimeRobot 等付费服务，在集群里跑 blackbox-exporter，用 nodeAffinity 避开 k8s-01。k8s-02 / k8s-03 / k8s-04
是不同的 VPS，探测请求从它们经公网打到 k8s-01 的公网 IP，每分钟一次（目标见 `blackbox/probes.yaml`）：

| probe | 目标 | 成功条件 |
| --- | --- | --- |
| `sf-console` | `https://sf.byte.gs/` | 2xx，有效 HTTPS 证书 |
| `sf-agent-entry` | `http://sf.byte.gs:8123/healthz` | 返回体为 `ok` |
| `sf-admin-api-blocked` | 两个入口的 `POST /api/v1/node?Action=ListNodes` | 403 **且是网关的 nginx 错误页**（控制面自己的令牌校验也回 403，但内容是 JSON，说明请求已经穿过了网关） |

局限：探测点离 k8s-01 很近（往返几十毫秒），只有某些地区 / 运营商访问不通的情况发现不了；整个集群挂掉时由 healthchecks.io 兜底。
手工探测：`kubectl -n monitoring port-forward svc/blackbox-exporter 9115` 后访问
`http://localhost:9115/probe?module=https_2xx&target=https://sf.byte.gs/&debug=true`。

## 自定义告警规则（`rules.yaml`）

| 告警 | 条件 | 级别 |
| --- | --- | --- |
| StanderWorkloadUnavailable | `stander-forward` 里任一 Deployment 或公网总入口 `edge/edge-nginx` 持续 3 分钟没有可用副本 | critical |
| NodeNotReady | 节点持续 3 分钟不是 Ready（自带的 KubeNodeNotReady 要 15 分钟且只是 warning） | critical |
| WorkloadUnavailable | 其余 Deployment / StatefulSet（监控、cliproxy、metrics-server 等，不含测试环境）持续 5 分钟一个可用副本都没有 | warning |
| PublicEndpointDown | 控制台或 agent 入口经公网拨测持续 3 分钟失败 | critical |
| AdminApiExposed | 管理接口从公网请求得到了响应，但不是网关的 403（白名单失效） | critical |
| TLSCertificateExpiringSoon | sf.byte.gs 证书剩余不到 14 天（acme.sh 续期失败） | warning |
| MySQLUnavailable | `mysql/mysql` 持续 3 分钟没有 Ready 副本 | critical |
| MySQLDown | exporter 持续 2 分钟连不上 MySQL（`mysql_up != 1`） | critical |
| MySQLConnectionsRejected | 10 分钟内有连接因 `max_connections` 打满被拒绝 | critical |
| MySQLTooManyConnections | 连接数持续 5 分钟超过 `max_connections`（151）的 80% | warning |
| MySQLSlowQueries | 10 分钟内出现超过 `long_query_time`（10 秒）的查询 | warning |
| MySQLBackupStale | `mysql-backup` 超过 26 小时没有成功 | warning |
| EtcdPeerLinkFailing | 某个 etcd 成员发往另一成员的消息持续 5 分钟有失败（控制面之间 WireGuard 链路问题） | warning |
| ContainerRestarted | `kube-system` / `stander-forward` / `mysql` / `monitoring` / `edge` 里容器 15 分钟内有重启 | warning |

自带规则还会覆盖：etcd（无 leader、成员掉线、leader 频繁切换、fsync / commit 慢、库快满等），节点内存 / 磁盘 / 时钟、Pod CrashLoop、Job 失败、PVC 快满（含 MySQL 数据卷 `mysql/data-mysql-0`）、
apiserver 错误率、Prometheus 自身故障、exporter 抓取失败（TargetDown）等。
临时屏蔽某条告警用 Grafana 的 Silences（见上文「查看和静默」）。

改规则后先在本地校验再上线：

```bash
kubectl -n monitoring exec -i prometheus-kps-prometheus-0 -c prometheus -- promtool check rules /dev/stdin \
  < <(sed -n '/^spec:/,$p' deploy/monitoring/rules.yaml | tail -n +2 | sed 's/^  //')
kubectl apply -k deploy/monitoring        # Prometheus Operator 约 1 分钟内重新加载
```

## MySQL

- **账号**：`exporter@'%'`，`MAX_USER_CONNECTIONS 3`，权限只有 `PROCESS, REPLICATION CLIENT ON *.*` 和
  `SELECT ON performance_schema.*`，读不到 `stander` 等业务库的数据。`install.sh` 在 Secret `monitoring/mysqld-exporter`
  不存在时生成随机密码、用 `mysql-0` 里的 root 建号并写入 Secret。**换密码**：
  `kubectl -n monitoring delete secret mysqld-exporter && deploy/monitoring/install.sh && kubectl -n monitoring rollout restart deploy/mysqld-exporter`。
- **看板**：Grafana →「MySQL」，`instance` 选 `mysql.mysql:3306`。看板文件是 mysqld_exporter 上游 mysqld-mixin 的原样 JSON，
  升级 exporter 时一起替换：`curl -fsSL -o mysql/mysql-overview.json https://raw.githubusercontent.com/prometheus/mysqld_exporter/<版本>/mysqld-mixin/dashboards/mysql-overview.json`。
  其中 Query Cache、TokuDB 等面板是 MySQL 5.x 的，8.0 下为空，属正常。
- **不要用 `Aborted_connects` 判断异常**：`mysql-0` 的 readiness / liveness 是 tcpSocket 探针，每分钟约 18 次只建 TCP 不握手，
  都计入 `Aborted_connects`（已累计 60 多万）。以后改 MySQL 清单时可以把探针换成 `mysqladmin ping`。
- **没有采集表 / 库大小**（`info_schema.tables`、`schema_size` 需要业务库的 SELECT 权限）；磁盘占用看 PVC
  `data-mysql-0` 的使用率（看板 `Kubernetes / Persistent Volumes`）。

## etcd

- **抓取**：三台控制面的 etcd 静态 Pod 加了 `--listen-metrics-urls=http://127.0.0.1:2381,http://10.200.0.X:2381`，
  即在 WireGuard 地址上多监听一份 HTTP 指标（只有 `/metrics` 和 `/health`，没有数据接口，公网不可达）。values 里的
  `kubeEtcd.endpoints` 列出这三个 IP，chart 据此在 `kube-system` 建 Service `kps-kube-etcd`（job `kube-etcd`）。
  宿主机侧的改动和注意事项见 [`deploy/k8s/README.md`](../k8s/README.md)「控制面高可用」。
- **看板**：Grafana →「etcd」。`instance` 是 `10.200.0.X:2381`，对应 k8s-0X。
- **成员 ID ↔ 节点**（告警和 `etcd_network_peer_*` 指标里的 `To` / `From` 标签）：

  | 成员 ID | 节点 |
  | --- | --- |
  | `6e0b0a72e4d6270` | k8s-01（10.200.0.1） |
  | `234ac1a7f4c0a75f` | k8s-02（10.200.0.2） |
  | `97a184d9d62c0e78` | k8s-03（10.200.0.3） |

  成员变化后用 `kubectl -n kube-system exec etcd-k8s-01 -- etcdctl --cacert=/etc/kubernetes/pki/etcd/ca.crt
  --cert=/etc/kubernetes/pki/etcd/healthcheck-client.crt --key=/etc/kubernetes/pki/etcd/healthcheck-client.key member list` 重新对照。
- **`etcd_network_peer_sent_failures_total` 平时没有数据**：这个计数器在第一次失败后才出现，没有序列是正常的。

## 已知限制

- **部分控制面组件没监控**：kube-scheduler（10259）、kube-controller-manager（10257）、kube-proxy（10249）的 metrics
  只监听 127.0.0.1，values 里已关闭对它们的抓取和规则。要开需改各节点 `/etc/kubernetes/manifests/*.yaml` 的绑定地址和
  kube-proxy ConfigMap，再把 values 里对应的 `enabled` 打开（etcd 已开，见上文「etcd」）。
- **metrics-server 跳过 kubelet 证书校验**（`--kubelet-insecure-tls`）：集群没开 kubelet `serverTLSBootstrap`。
- **数据卷绑定节点**：local-path 卷在哪台机器上，Prometheus / Alertmanager / Grafana 就只能调度到那台；该节点宕机期间
  监控不可用（集群外的 healthchecks.io 会报警）。数据丢了也只影响历史指标，重新安装即可。
- **node-exporter 用 9796（hostNetwork，只绑定内网 IP）**：DaemonSet 覆盖所有节点，新节点加入后自动纳入（kubelet 指标同理）。
  不用默认 9100 是因为 k8s-01 同时是转发节点，gost 规则占用了 9101–9103，规则端口又由用户任意填写。
  **在任何集群节点上新增转发规则时都不要用 9796 端口**（控制面只检查规则之间的端口冲突，不检查宿主机上的占用）。
- k8s-01 宿主机上原有一个 node_exporter v0.18.1（systemd `node-exporter.service`，监听 `0.0.0.0:9100`，公网可访问，
  只有扫描器在访问），已于 2026-12-08 `systemctl disable --now` 停用，二进制和 unit 文件保留。
- **alert-feishu 没有鉴权**：flannel 不执行 NetworkPolicy，集群内任何 Pod 都能调用它向飞书群发消息。

## 卸载

先从 `deploy/edge/nginx/edge.conf` 删掉 `upstream grafana` 和 grafana.byte.gs 的 server 并 `kubectl apply -k deploy/edge`
（上游 Service 不存在时边缘 nginx 的 `nginx -t` 会失败、无法 reload），再在 Cloudflare 删掉 `grafana.byte.gs` 的 A 记录。

```bash
kubectl delete -k deploy/monitoring
helm -n monitoring uninstall kps
helm -n kube-system uninstall metrics-server
kubectl delete crd $(kubectl get crd -o name | grep monitoring.coreos.com | cut -d/ -f2)   # Helm 不删 CRD
kubectl -n monitoring delete pvc --all && kubectl delete ns monitoring
kubectl -n mysql exec mysql-0 -- sh -c 'MYSQL_PWD="$MYSQL_ROOT_PASSWORD" mysql -uroot -e "DROP USER IF EXISTS exporter@\"%\""'
kubectl delete -k deploy/monitoring/local-path     # 确认没有其它 PVC 在用 local-path 后
```
