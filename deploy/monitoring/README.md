# 集群监控

集群级的监控与告警（P0）：资源指标、Prometheus + Grafana + Alertmanager、飞书告警、集群外心跳。

```
                      ┌──────────────── 命名空间 monitoring（都不在 k8s-01 上）────────────────┐
node-exporter ×N ───► │ Prometheus ──告警──► Alertmanager ──webhook──► alert-feishu ──┬──► 飞书群机器人
(DaemonSet, :9796)    │     ▲                                                         └──► healthchecks.io（Watchdog 心跳）
kubelet / apiserver ─►│     │ 查询                                                                   │ 心跳中断
kube-state-metrics ──►│  Grafana（kubectl port-forward 访问）                                          ▼
coredns ────────────► └──────────────────────────────────────────────────────────────────  邮件 / 其它通知
```

| 组件 | 安装方式 | 位置 | 作用 |
| --- | --- | --- | --- |
| local-path-provisioner v0.0.38 | `local-path/`（上游清单 + patch） | `local-path-storage` | StorageClass `local-path`，只在 k8s-02 / k8s-03 的 `/opt/local-path-provisioner` 建卷 |
| metrics-server（chart 3.14.0） | `values/metrics-server.yaml` | `kube-system` | `kubectl top`、HPA |
| kube-prometheus-stack（chart 94.5.0，release `kps`） | `values/kube-prometheus-stack.yaml` | `monitoring` | Prometheus（保留 15 天 / 8GB，PVC 10Gi）、Alertmanager、Grafana、node-exporter、kube-state-metrics、自带看板和告警规则 |
| alert-feishu | `alert-feishu.yaml` + `alert-feishu.py` | `monitoring` | Alertmanager webhook → 飞书卡片；Watchdog → healthchecks.io |
| mysqld_exporter v0.21.0 | `mysql/mysqld-exporter.yaml` | `monitoring` | 采集 `mysql/mysql` 的状态、连接、InnoDB、线程；Grafana 看板「MySQL」（`mysql/mysql-overview.json`） |
| 自定义告警规则 | `rules.yaml` | `monitoring` | 生产单副本服务不可用、MySQL 宕机 / 连接数 / 慢查询、备份超时、关键命名空间容器重启 |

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

只用 ClusterIP，不暴露到公网，通过 port-forward 访问：

```bash
kubectl -n monitoring port-forward svc/kps-grafana 3000:80              # http://localhost:3000
kubectl -n monitoring get secret grafana-admin -o jsonpath='{.data.admin-password}' | base64 -d; echo   # 用户名 admin
kubectl -n monitoring port-forward svc/kps-prometheus 9090:9090         # http://localhost:9090/targets
kubectl -n monitoring port-forward svc/kps-alertmanager 9093:9093       # 当前告警、静默
kubectl top nodes; kubectl top pods -A
```

Grafana 里常用的看板：`Kubernetes / Compute Resources / Cluster`、`… / Namespace (Pods)`、`Node Exporter / Nodes`、`Kubernetes / Persistent Volumes`。

## 告警通知

告警级别：`critical` / `warning` 推送到飞书；`info`（如 CPUThrottlingHigh）只在 Alertmanager / Grafana 里看。
同一告警按 `alertname + namespace` 合并，未恢复时每 4 小时重复一次，恢复时再发一条绿色卡片。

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

没有从公网拨测 `https://sf.byte.gs`、`sf.byte.gs:8123` 的外部服务（UptimeRobot 等需要付费）：集群正常但公网入口不通
（宿主机 nginx、证书、云厂商网络）的情况目前发现不了。

## 自定义告警规则（`rules.yaml`）

| 告警 | 条件 | 级别 |
| --- | --- | --- |
| StanderWorkloadUnavailable | `stander-forward` 里任一 Deployment 持续 3 分钟没有可用副本 | critical |
| MySQLUnavailable | `mysql/mysql` 持续 3 分钟没有 Ready 副本 | critical |
| MySQLDown | exporter 持续 2 分钟连不上 MySQL（`mysql_up != 1`） | critical |
| MySQLConnectionsRejected | 10 分钟内有连接因 `max_connections` 打满被拒绝 | critical |
| MySQLTooManyConnections | 连接数持续 5 分钟超过 `max_connections`（151）的 80% | warning |
| MySQLSlowQueries | 10 分钟内出现超过 `long_query_time`（10 秒）的查询 | warning |
| MySQLBackupStale | `mysql-backup` 超过 26 小时没有成功 | warning |
| ContainerRestarted | `kube-system` / `stander-forward` / `mysql` / `monitoring` 里容器 15 分钟内有重启 | warning |

自带规则还会覆盖：节点内存 / 磁盘 / 时钟、Pod CrashLoop、Job 失败、PVC 快满（含 MySQL 数据卷 `mysql/data-mysql-0`）、
apiserver 错误率、Prometheus 自身故障、exporter 抓取失败（TargetDown）等。
临时屏蔽某条告警用 Alertmanager 页面的 Silence。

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

## 已知限制

- **控制面组件没监控**：kubeadm 默认 etcd（2381）、kube-scheduler（10259）、kube-controller-manager（10257）、
  kube-proxy（10249）的 metrics 只监听 127.0.0.1，values 里已关闭对它们的抓取和规则。要开需改各节点
  `/etc/kubernetes/manifests/*.yaml` 的绑定地址和 kube-proxy ConfigMap，再把 values 里对应的 `enabled` 打开。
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

```bash
kubectl delete -k deploy/monitoring
helm -n monitoring uninstall kps
helm -n kube-system uninstall metrics-server
kubectl delete crd $(kubectl get crd -o name | grep monitoring.coreos.com | cut -d/ -f2)   # Helm 不删 CRD
kubectl -n monitoring delete pvc --all && kubectl delete ns monitoring
kubectl -n mysql exec mysql-0 -- sh -c 'MYSQL_PWD="$MYSQL_ROOT_PASSWORD" mysql -uroot -e "DROP USER IF EXISTS exporter@\"%\""'
kubectl delete -k deploy/monitoring/local-path     # 确认没有其它 PVC 在用 local-path 后
```
