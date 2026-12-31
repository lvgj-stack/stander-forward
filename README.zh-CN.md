<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/readme/banner-dark.svg">
  <img src="docs/assets/readme/banner-light.svg" alt="stander-forward：带 Web 控制台的多节点端口转发" width="100%">
</picture>

[English](README.md) · 简体中文

### 在你的服务器之间搭建「入口 → 隧道 → 出口」转发链路，<br>节点、隧道和规则都在一个 Web 控制台里管理。

[![check](https://img.shields.io/github/actions/workflow/status/lvgj-stack/stander-forward/check.yml?branch=main&label=check)](https://github.com/lvgj-stack/stander-forward/actions/workflows/check.yml)
[![release](https://img.shields.io/github/v/release/lvgj-stack/stander-forward?label=agent)](https://github.com/lvgj-stack/stander-forward/releases/latest)
[![Go](https://img.shields.io/github/go-mod/go-version/lvgj-stack/stander-forward?filename=controller%2Fgo.mod)](controller/go.mod)
[![Vue 3](https://img.shields.io/badge/Vue-3-42b883?logo=vuedotjs&logoColor=white)](web)
[![gost v3](https://img.shields.io/badge/engine-gost%20v3-6366f1)](docs/agent.md#转发引擎)
[![Kubernetes](https://img.shields.io/badge/deploy-Kubernetes-326ce5?logo=kubernetes&logoColor=white)](docs/deploy.md)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

[特性](#特性) · [工作原理](#工作原理) · [快速开始](#快速开始) · [文档](#文档)

</div>

<br>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/readme/dashboard-dark.webp">
  <img src="docs/assets/readme/dashboard-light.webp" alt="控制台概览：转发线路图，从入口节点经 TLS / TCP 隧道画到目标地址，线上的数据包表示实时流量；下方是累计流量、规则数、在线节点数与隧道数" width="100%">
</picture>

<table>
  <tr>
    <td width="50%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/assets/readme/rules-dark.webp">
        <img src="docs/assets/readme/rules-light.webp" alt="转发规则：每条规则展示入口节点与端口、经过的 TLS / TCP 隧道、目标地址以及已用流量">
      </picture>
    </td>
    <td width="50%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/assets/readme/nodes-dark.webp">
        <img src="docs/assets/readme/nodes-light.webp" alt="节点：入口 / 出口节点的地址、流量倍率与接入状态，每个节点都有一键安装命令">
      </picture>
    </td>
  </tr>
</table>

<p align="center"><sub>演示模式，数据均为虚构。</sub></p>

## 特性

- **入口 → 隧道 → 出口，点几下就通。** 规则在入口节点监听端口，可经隧道转到出口节点，再转发到任意 `host:port`（IPv4、IPv6 或域名）。[概念](#工作原理)
- **隧道与负载均衡组。** 隧道是出口节点上的 TLS / TCP 监听端口；多条隧道可组成隧道组，按权重分流、按失败次数摘除，并能自动切换到备用隧道。
- **内置 gost v3，自动 mTLS。** 加 `--enable-gost` 就改用编译进 agent 的 gost 转发；隧道证书由控制面在节点注册时下发，不用到处拷证书文件。[agent](docs/agent.md#转发引擎)
- **规则先到节点、再进数据库。** 新建 / 修改规则时先下发到 agent，成功后才落库；每条规则都能一键测速，看到每一跳的延迟。
- **一行命令安装，升级可回滚。** 支持 linux amd64 / arm64，带校验和检查、启动后健康检查与自动回滚；老脚本装的节点可以原地升级。[agent](docs/agent.md)
- **用户、套餐与节点倍率。** 流量按节点倍率计费并计入用户套餐；普通用户只能看到被授权的节点、隧道和规则。
- **[AI 运维助手](specs/0028-agent-runtime.md#使用与部署)。** 在规则页巡检可见节点和流量下降，查看专项诊断，逐次确认单条规则的暂停或恢复。默认关闭，可按账号开放变更。
- **一个二进制，一份接口 spec。** 控制面和 agent 是同一个二进制；所有接口只声明一次，路由、控制台放行表、接口文档和前端类型都由它派生。[开发](docs/development.md#接口只声明一次)

## 工作原理

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/diagrams/architecture-dark.svg">
  <img alt="stander-forward 系统架构：Web 控制台 → controller（控制台接口 + 控制面）→ MySQL；controller 向入口 / 出口节点 agent 下发规则与隧道，agent 回报注册与流量；客户端流量经入口、出口节点转发到目标服务" src="docs/diagrams/architecture.svg">
</picture>

**controller** 既提供 Web 控制台的接口，也是控制面。每台参与转发的服务器上运行 **agent**：它与 controller 是同一个二进制，用 `-a <控制面地址> -k <节点 key>` 启动。agent 用节点 key 注册，接收控制面下发的规则和隧道，并定时上报流量。用户流量不经过控制面，直接走 **客户端 → 入口节点 →（隧道）→ 出口节点 → 目标服务**。

| 概念 | 说明 |
| --- | --- |
| **节点** | 运行 agent 的服务器，分为入口和出口两种；每个节点有自己的 key 和流量倍率 |
| **隧道**（中转链） | 出口节点上的 TLS / TCP 监听端口，入口节点把流量转进来；多条隧道可组成**隧道组** |
| **规则** | 入口节点的 `ListenPort` →（隧道，可省略、直连）→ `RemoteAddr` |
| **用户 / 套餐** | 用户只能看到被授权的资源；流量计入套餐 |

## 快速开始

- **先看看？** 用内置 mock 后端运行控制台，不需要数据库：`cd web && pnpm install && (pnpm mock & pnpm dev)`，账号 `admin` / `123456`。
- **自己部署：** 用 Docker 镜像部署控制面和控制台（见[构建与发布](docs/deploy.md)，其中写了哪些接口不能暴露到公网），然后在控制台添加节点，到各服务器上执行一键安装命令，见 [agent](docs/agent.md)。
- **从源码开发：** [本地开发](docs/development.md) · [构建与发布](docs/deploy.md) · [spec](specs) · [给 agent 的工作手册](CLAUDE.md)

## 文档

[接入节点（安装 / 升级 / gost / 证书）](docs/agent.md) · [本地开发](docs/development.md) · [构建与发布](docs/deploy.md) · [接口文档](docs/api.md) · [全部文档](docs/README.md)

## Star History

<a href="https://www.star-history.com/#lvgj-stack/stander-forward&Date">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/svg?repos=lvgj-stack/stander-forward&type=Date&theme=dark" />
    <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/svg?repos=lvgj-stack/stander-forward&type=Date" />
    <img alt="Star History Chart" src="https://api.star-history.com/svg?repos=lvgj-stack/stander-forward&type=Date" />
  </picture>
</a>

## 许可证

stander-forward 以 [MIT 许可证](LICENSE)发布。
