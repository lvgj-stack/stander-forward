#!/usr/bin/env bash
# 安装 / 升级集群监控（P0）：local-path-provisioner、metrics-server、kube-prometheus-stack、飞书告警转发与自定义规则。
# 可重复执行：helm upgrade --install / kubectl apply 都是幂等的，改了 values 或规则后重新跑一遍即可。
#   deploy/monitoring/install.sh
# 需要本机有 kubectl、helm（brew install helm）、openssl。说明见同目录 README.md。
set -euo pipefail
cd "$(dirname "$0")"

KPS_VERSION=94.5.0             # prometheus-community/kube-prometheus-stack
METRICS_SERVER_VERSION=3.14.0  # metrics-server/metrics-server

helm repo add prometheus-community https://prometheus-community.github.io/helm-charts --force-update >/dev/null
helm repo add metrics-server https://kubernetes-sigs.github.io/metrics-server/ --force-update >/dev/null
helm repo update prometheus-community metrics-server >/dev/null

echo "==> local-path-provisioner"
kubectl apply -k local-path
kubectl -n local-path-storage rollout status deploy/local-path-provisioner --timeout=180s

echo "==> metrics-server"
helm upgrade --install metrics-server metrics-server/metrics-server --version "$METRICS_SERVER_VERSION" \
  -n kube-system -f values/metrics-server.yaml --wait --timeout 5m

echo "==> namespace monitoring、Grafana 管理员、飞书 Secret"
kubectl apply -f namespace.yaml
if ! kubectl -n monitoring get secret grafana-admin >/dev/null 2>&1; then
  kubectl -n monitoring create secret generic grafana-admin \
    --from-literal=admin-user=admin --from-literal=admin-password="$(openssl rand -hex 16)"
fi
if [[ -f secret.yaml ]]; then
  kubectl apply -f secret.yaml
else
  echo "    （没有 secret.yaml：飞书通知和心跳暂不发送，参考 secret.example.yaml 创建）"
fi

echo "==> kube-prometheus-stack"
helm upgrade --install kps prometheus-community/kube-prometheus-stack --version "$KPS_VERSION" \
  -n monitoring -f values/kube-prometheus-stack.yaml --wait --timeout 10m

echo "==> MySQL 监控账号"
# 只在 Secret 不存在时建号 / 重置密码：生成随机密码，用 mysql-0 里的 root 执行，再写进 Secret。
# 权限：PROCESS、REPLICATION CLIENT（状态 / 线程 / InnoDB），performance_schema 只读；不给业务库 SELECT。
if ! kubectl -n monitoring get secret mysqld-exporter >/dev/null 2>&1; then
  pw="$(openssl rand -hex 16)"
  kubectl -n mysql exec -i mysql-0 -- sh -c 'MYSQL_PWD="$MYSQL_ROOT_PASSWORD" exec mysql -uroot' <<SQL
CREATE USER IF NOT EXISTS 'exporter'@'%' IDENTIFIED BY '${pw}' WITH MAX_USER_CONNECTIONS 3;
ALTER USER 'exporter'@'%' IDENTIFIED BY '${pw}' WITH MAX_USER_CONNECTIONS 3;
GRANT PROCESS, REPLICATION CLIENT ON *.* TO 'exporter'@'%';
GRANT SELECT ON performance_schema.* TO 'exporter'@'%';
SQL
  kubectl -n monitoring create secret generic mysqld-exporter --from-literal=password="$pw"
  unset pw
fi

echo "==> 飞书告警转发、MySQL exporter、公网拨测、自定义规则和看板"
kubectl apply -k .
kubectl -n monitoring rollout status deploy/alert-feishu --timeout=180s
kubectl -n monitoring rollout status deploy/mysqld-exporter --timeout=180s
kubectl -n monitoring rollout status deploy/blackbox-exporter --timeout=180s

echo "==> Grafana 首页设为「总览」"
# Grafana 容器里没有 shell，借 dashboard sidecar（python，带管理员账号的环境变量）在 Pod 内调 API，密码不出集群。
# 存在 Grafana 的数据库（PVC）里，重装或数据卷丢失后重跑本脚本即可
kubectl -n monitoring exec -i deploy/kps-grafana -c grafana-sc-dashboard -- python - <<'PY'
import base64, json, os, time, urllib.request

auth = base64.b64encode(f"{os.environ['REQ_USERNAME']}:{os.environ['REQ_PASSWORD']}".encode()).decode()

def call(method, path, body=None):
    req = urllib.request.Request("http://localhost:3000" + path, method=method,
                                 data=None if body is None else json.dumps(body).encode(),
                                 headers={"Authorization": "Basic " + auth, "Content-Type": "application/json"})
    with urllib.request.urlopen(req, timeout=10) as r:
        return json.load(r)

for _ in range(60):  # sidecar 加载看板需要几秒
    try:
        call("GET", "/api/dashboards/uid/sf-overview")
        break
    except Exception:
        time.sleep(2)
else:
    raise SystemExit("Grafana 里找不到看板 sf-overview（dashboards/overview.json）")
call("PATCH", "/api/org/preferences", {"homeDashboardUID": "sf-overview"})
print("    homeDashboardUID =", call("GET", "/api/org/preferences").get("homeDashboardUID"))
PY

echo
kubectl -n monitoring get pods -o wide
