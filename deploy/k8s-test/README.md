# 测试环境

命名空间 `stander-forward-test`，入口 **https://sf-test.byte.gs** 或 **https://sf.byte.gs:8444**（页面顶部有「测试环境」标记），
都经 k8s-04 的边缘入口（`sf-test.byte.gs` 的 A 记录 2026-12-08 起指向 `103.80.19.254`，见 [`../edge`](../edge/README.md)）。

## 发布流程

```
推送 main ──► GitHub Actions 构建镜像（latest + sha-xxxxxxx）
          ──► 测试环境 image-updater 每 2 分钟检查 latest 的 digest，有变化自动滚动更新
          ──► 在测试环境验证
          ──► 把 deploy/k8s/kustomization.yaml 里的标签改成验证过的 sha-xxxxxxx
          ──► kubectl apply -k deploy/k8s   （发布到生产）
```

生产环境固定使用 `sha-xxxxxxx` 标签，Pod 重启不会拉到未经测试的代码。

## 和生产的区别

| | 生产 `stander-forward` | 测试 `stander-forward-test` |
| --- | --- | --- |
| 镜像 | 固定 sha 标签 | 跟随 `latest`，自动更新 |
| 数据库 | `stander`（账号 `stander_forward`） | `stander_test`（账号 `stander_test`） |
| 数据 | 真实数据 | 复制了用户 / 角色 / 套餐；**没有任何生产节点、隧道、规则** |
| 节点 | 真实服务器上的 agent | 集群内两个测试 agent：`test-in`（入口）、`test-out`（出口） |
| agent 接入 | `sf.byte.gs:8123`，经 stander-gateway | 集群内直连 `stander-controller:8123` |
| JWT 密钥 | 生产密钥 | 独立密钥（两边的登录态互不通用） |

测试数据库里不能出现生产节点：控制面增删规则、测速时会实时调用节点上的 agent，
如果测试库里有生产节点，在测试环境里的操作就会作用到线上服务器。

在测试环境里新建隧道 / 规则时，地址用集群内的服务名，例如目标地址填
`stander-web.stander-forward-test.svc.cluster.local:80`，然后在集群内访问
`test-agent-in:<监听端口>` 验证转发。

## 首次部署

```bash
# 1. 数据库：创建 stander_test 库和账号（从生产库复制后清空 nodes / chains / chain_groups / rules
#    / node_chain_mappings / user_role_chain_mappings / user_role_node_mappings）
# 2. Secret：stander-secrets（stander.yaml、JWT_SIGNING_KEY、INTERNAL_TOKEN）和 ghcr，格式同生产；
#    INTERNAL_TOKEN 不要和生产相同
kubectl apply -k deploy/k8s-test
sh deploy/k8s-test/setup-agents.sh     # 创建 test-in / test-out 节点，密钥写入 Secret test-agent-keys
```

边缘入口的配置在 `deploy/edge/nginx/test_site.inc`（回源 Service `stander-web.stander-forward-test`，并通过 `sub_filter`
注入「测试环境」标记）。k8s-01 上原来的宿主机 nginx 配置 `/etc/nginx/conf.d/sf-test.conf`（反代到 `10.200.0.1:30081`）保留，回滚时用。

## 常用命令

```bash
kubectl -n stander-forward-test get pods
kubectl -n stander-forward-test logs job/$(kubectl -n stander-forward-test get jobs -o name | grep image-updater | tail -1 | cut -d/ -f2)
kubectl -n stander-forward-test create job --from=cronjob/image-updater update-now   # 立即检查镜像更新
```
