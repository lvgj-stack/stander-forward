#!/bin/sh
# 首次部署测试环境时运行：在测试控制面上创建两个测试节点并把密钥写入 Secret test-agent-keys。
# 已存在则跳过。需要 kubectl 指向集群。
set -eu
NS=stander-forward-test
if kubectl -n $NS get secret test-agent-keys >/dev/null 2>&1; then
  echo "test-agent-keys 已存在，跳过"; exit 0
fi
TOKEN=$(kubectl -n $NS get secret stander-secrets -o jsonpath='{.data.INTERNAL_TOKEN}' | base64 -d)
add() { # name type rate
  kubectl -n $NS run "addnode-$1" --rm -i --quiet --restart=Never --image=curlimages/curl:8.11.1 -- \
    curl -fsS -X POST "http://stander-controller:8123/api/v1/node?Action=AddNode" \
    -H 'Content-Type: application/json' -H 'X-Role-Id: SUPER_ADMIN' -H 'X-User-Id: 1' -H "X-Internal-Token: $TOKEN" \
    -d "{\"NodeName\":\"$1\",\"NodeType\":\"$2\",\"Rate\":$3}" | sed -E 's/.*"Key":"([^"]+)".*/\1/'
}
IN=$(add test-in inbound 1)
OUT=$(add test-out outbound 1)
kubectl -n $NS create secret generic test-agent-keys --from-literal=inbound="$IN" --from-literal=outbound="$OUT"
kubectl -n $NS rollout restart deploy/test-agent-in deploy/test-agent-out
