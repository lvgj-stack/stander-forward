# 构建与发布

## 镜像

```bash
docker build -t stander controller
docker build -t stander-web web
```

```
推送 main ──► GitHub Actions 按目录变化构建镜像（latest + sha-xxxxxxx，amd64 / arm64）
          ──► 测试环境每 2 分钟检查 latest，有变化自动滚动更新
          ──► 验证通过后，把 deploy/k8s/kustomization.yaml 的标签改成该 sha，kubectl apply -k deploy/k8s
```

## agent release

推送 `v*` tag（如 `git tag v1.1.0 && git push origin v1.1.0`），`.github/workflows/release.yml` 会跑测试、
构建 `stander-linux-amd64` / `stander-linux-arm64`、生成 `sha256sums.txt`，连同 `install.sh` 发布到该 tag 的 release，并成为 latest。
节点如何安装 / 升级见 [agent.md](agent.md)。

## 部署文档

| 文档 | 内容 |
| --- | --- |
| [`deploy/k8s/README.md`](../deploy/k8s/README.md) | 生产：部署步骤、stander-gateway、升级到内置 gost、发布 agent、回滚 |
| [`deploy/k8s-test/README.md`](../deploy/k8s-test/README.md) | 测试环境：跟随 latest 自动更新、与生产的区别 |
| [`deploy/mysql/README.md`](../deploy/mysql/README.md) | 数据库备份与恢复 |
| [`deploy/monitoring/README.md`](../deploy/monitoring/README.md) | 集群监控：Prometheus / Grafana / Alertmanager、etcd、MySQL、公网拨测、飞书告警、集群外心跳 |

## 仓库历史

本仓库由三个仓库合并而来，原提交历史均已保留：

- `controller/`：原 stander-forward（即本仓库）
- `admin/`：原 [lvgj-stack/naive-admin-go](https://github.com/lvgj-stack/naive-admin-go)（已归档），已合并进控制面（`controller/pkg/console`，见 [spec 0003](../specs/0003-merge-admin-into-controller.md)）
- `web/`：原 [lvgj-stack/stander-web](https://github.com/lvgj-stack/stander-web)（已归档）

README 中的架构图源文件在 [`diagrams/`](diagrams)（`*.html`，浅色 / 深色各一份），SVG 由其导出；
横幅在 [`assets/readme/`](assets/readme)，截图由 `web` 的 mock 后端生成（见 [development.md](development.md#跑起来)）。
