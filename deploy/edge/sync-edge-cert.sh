#!/bin/sh
# 把 k8s-01 上 acme.sh 续签的 *.byte.gs 证书同步到集群 Secret edge/byte-gs-tls。
# 边缘 nginx 检测到证书文件变化后自动 reload（Secret 同步到 Pod 约需 1 分钟）。
#
# 安装（k8s-01，root）：
#   install -m 0755 deploy/edge/sync-edge-cert.sh /usr/local/sbin/sync-edge-cert.sh
#   并把它加到 acme.sh 的 reloadcmd 末尾，见 deploy/edge/README.md
set -eu

CERT=${CERT:-/etc/nginx/ssl/byte.pem}
KEY=${KEY:-/etc/nginx/ssl/byte.key}
export KUBECONFIG=${KUBECONFIG:-/etc/kubernetes/admin.conf}

kubectl get namespace edge >/dev/null 2>&1 || kubectl create namespace edge
kubectl -n edge create secret tls byte-gs-tls --cert="$CERT" --key="$KEY" --dry-run=client -o yaml \
  | kubectl apply -f -
echo "sync-edge-cert: edge/byte-gs-tls <- $CERT ($(openssl x509 -in "$CERT" -noout -enddate))"
