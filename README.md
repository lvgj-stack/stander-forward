<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/readme/banner-dark.svg">
  <img src="docs/assets/readme/banner-light.svg" alt="stander-forward: multi-node port forwarding with a web console" width="100%">
</picture>

English · [简体中文](README.zh-CN.md)

### Build entry → relay → exit forwarding paths across your servers,<br>and manage every node, tunnel and rule from one web console.

[![check](https://img.shields.io/github/actions/workflow/status/lvgj-stack/stander-forward/check.yml?branch=main&label=check)](https://github.com/lvgj-stack/stander-forward/actions/workflows/check.yml)
[![release](https://img.shields.io/github/v/release/lvgj-stack/stander-forward?label=agent)](https://github.com/lvgj-stack/stander-forward/releases/latest)
[![Go](https://img.shields.io/github/go-mod/go-version/lvgj-stack/stander-forward?filename=controller%2Fgo.mod)](controller/go.mod)
[![Vue 3](https://img.shields.io/badge/Vue-3-42b883?logo=vuedotjs&logoColor=white)](web)
[![gost v3](https://img.shields.io/badge/engine-gost%20v3-6366f1)](docs/agent.md#转发引擎内置-gost)
[![Kubernetes](https://img.shields.io/badge/deploy-Kubernetes-326ce5?logo=kubernetes&logoColor=white)](deploy/k8s/README.md)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

[Features](#features) · [How it works](#how-it-works) · [Get started](#get-started) · [Docs](#docs)

</div>

<br>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/readme/dashboard-dark.webp">
  <img src="docs/assets/readme/dashboard-light.webp" alt="stander-forward console overview: a live route map drawn from entry nodes through TLS or TCP tunnels to target addresses, with packets showing traffic, above totals for traffic, rules, online nodes and tunnels" width="100%">
</picture>

<table>
  <tr>
    <td width="50%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/assets/readme/rules-dark.webp">
        <img src="docs/assets/readme/rules-light.webp" alt="Forwarding rules: each rule shows its path from entry node and port, through a TLS or TCP tunnel, to the target address, with traffic used">
      </picture>
    </td>
    <td width="50%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/assets/readme/nodes-dark.webp">
        <img src="docs/assets/readme/nodes-light.webp" alt="Nodes: entry and exit nodes with addresses, traffic rate and connection status, each with a one-click install command">
      </picture>
    </td>
  </tr>
</table>

<p align="center"><sub>Demo mode with made-up data. The console UI is currently in Chinese.</sub></p>

## Features

- **Entry → relay → exit, in a few clicks.** A rule listens on a port of an entry node and forwards, optionally through a tunnel to an exit node, to any `host:port` (IPv4, IPv6 or domain). [Concepts](#how-it-works)
- **Tunnels and load-balanced groups.** Tunnels are TLS or TCP listeners on exit nodes; group them with weights, failure thresholds and backup tunnels that take over automatically.
- **Embedded gost v3 with automatic mTLS.** Turn on `--enable-gost` and the agent forwards with gost compiled in. The controller issues the tunnel certificate when a node registers, so there are no certificate files to copy around. [Agent](docs/agent.md#转发引擎内置-gost)
- **Rules reach the node before the database.** New and edited rules are pushed to the agent first and saved only once the agent accepts them. Each rule has a speed test that reports latency at each hop.
- **One-line install, safe upgrades.** linux amd64 / arm64, checksum verification, a health check after start and automatic rollback; nodes installed by older scripts upgrade in place. [Agent](docs/agent.md)
- **Users, plans and per-node rates.** Traffic is metered × each node's rate and counted against the user's plan; regular users only see the nodes, tunnels and rules they've been granted.
- **One binary, one API spec.** Controller and agent are the same binary. Every API is declared once, and routes, the console allow-list, API docs and frontend types are all derived from it. [Development](docs/development.md#接口只声明一次)

## How it works

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/diagrams/architecture-dark.svg">
  <img alt="Architecture: web console → controller (console API + control plane) → MySQL; the controller pushes rules and tunnels to agents on entry and exit nodes, agents report registration and traffic; client traffic flows through the entry and exit nodes to the target" src="docs/diagrams/architecture.svg">
</picture>

The **controller** serves the web console and is the control plane. Every server you forward through runs an **agent**, the same binary started with `-a <controller> -k <node key>`. Agents register with their node key, receive rules and tunnels from the controller, and report traffic. User traffic never touches the controller: it goes **client → entry node → (tunnel) → exit node → target**.

| Concept | Meaning |
| --- | --- |
| **Node** | A server running the agent, either an entry or an exit node. Each node has a key and a traffic rate. |
| **Tunnel** (relay chain) | A TLS or TCP listener on an exit node that entry nodes forward into. Several tunnels can form a **tunnel group**. |
| **Rule** | `ListenPort` on an entry node → tunnel (optional; omit for direct) → `RemoteAddr`. |
| **User / plan** | Users see only what they're granted; traffic counts against their plan. |

## Get started

- **Just looking?** Run the console with the built-in mock backend, with no database needed: `cd web && pnpm install && (pnpm mock & pnpm dev)`, then sign in as `admin` / `123456`.
- **Run your own:** deploy the controller and console with Docker images or the [Kubernetes manifests](deploy/k8s/README.md), then add nodes from the console and run the one-line install command on each server. See [Agent](docs/agent.md).
- **From source:** [development](docs/development.md) · [build and release](docs/deploy.md) · [specs](specs) · [Agent guide](CLAUDE.md)

## Docs

The docs are in Chinese: [Agent: install, upgrade, gost and certificates](docs/agent.md) · [Development](docs/development.md) · [Build and release](docs/deploy.md) · [API reference](docs/api.md) · [Production deploy](deploy/k8s/README.md) · [Test environment](deploy/k8s-test/README.md) · [All docs](docs/README.md)

## Star History

<a href="https://www.star-history.com/#lvgj-stack/stander-forward&Date">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/svg?repos=lvgj-stack/stander-forward&type=Date&theme=dark" />
    <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/svg?repos=lvgj-stack/stander-forward&type=Date" />
    <img alt="Star History Chart" src="https://api.star-history.com/svg?repos=lvgj-stack/stander-forward&type=Date" />
  </picture>
</a>

## License

stander-forward is licensed under the [MIT License](LICENSE).
