# 构建与发布

## 镜像

```bash
docker build -t stander controller
docker build -t stander-web web
```

```
推送 main ──► GitHub Actions 按目录变化构建镜像（latest + sha-xxxxxxx，amd64 / arm64）
          ──► 测试环境每 2 分钟检查 latest，有变化自动滚动更新
          ──► 验证通过后，在 k8s-deploy 仓库把 stander/kustomization.yaml 的标签改成该 sha，kubectl apply -k stander
```

## agent release

推送 `v*` tag（如 `git tag v1.1.0 && git push origin v1.1.0`），`.github/workflows/release.yml` 会跑测试、
构建 `stander-linux-amd64` / `stander-linux-arm64`、生成 `sha256sums.txt`，连同 `install.sh` 发布到该 tag 的 release，并成为 latest。
节点如何安装 / 升级见 [agent.md](agent.md)。

## 自己部署要点

- 控制面的 `/api/v1` **没有登录鉴权**，直接信任请求头 `X-User-Id` / `X-Role-Id`，绝不能暴露到公网。公网只放行 agent 用的
  `POST /api/v1/node?Action=RegisterNode`、`POST /api/v1/data?Action=ReportNetworkTraffic` / `ReportStats` 和
  `GET /api/v1/agent/ws`（agent 常驻 WebSocket，控制面按 `X-Key` 鉴权）；用一个反向代理做白名单，并把查询参数改写成固定值，
  防止重复参数或编码参数绕过检查。其余请求一律 403。
- 再加一道：设置 `STANDER_INTERNAL_TOKEN`，控制面会要求其余 `/api/v1` 请求带 `X-Internal-Token`（见 `controller/pkg/api/auth.go`）。
- 前端走控制台接口（`/api/{auth,user,role,stander}`，JWT 鉴权，`JWT_SIGNING_KEY` 用随机值），web 镜像的 nginx 已拒绝 `/api/api/*`。
- 控制面只能单副本运行（验证码存在进程内存里）。

## 部署清单

作者自己的生产 / 测试环境清单、MySQL 备份、监控、边缘入口在私有仓库 k8s-deploy（`~/code/k8s-deploy`，2026-12 从本仓库
`deploy/` 移出，历史已保留在那边）。

## 仓库历史

本仓库由三个仓库合并而来，原提交历史均已保留：

- `controller/`：原 stander-forward（即本仓库）
- `admin/`：原 [lvgj-stack/naive-admin-go](https://github.com/lvgj-stack/naive-admin-go)（已归档），已合并进控制面（`controller/pkg/console`，见 [spec 0003](../specs/0003-merge-admin-into-controller.md)）
- `web/`：原 [lvgj-stack/stander-web](https://github.com/lvgj-stack/stander-web)（已归档）

README 中的架构图源文件在 [`diagrams/`](diagrams)（`*.html`，浅色 / 深色各一份），SVG 由其导出；
横幅在 [`assets/readme/`](assets/readme)，截图由 `web` 的 mock 后端生成（见 [development.md](development.md#跑起来)）。
