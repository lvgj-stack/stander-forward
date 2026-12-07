# web — 控制台前端

Vue 3 + TypeScript + Vite + Naive UI + Pinia + ECharts。所有请求发往控制面的控制台接口（默认同源 `/api`，开发时 Vite 代理到 `VITE_PROXY_TARGET`，默认 `localhost:8123`）。

## 目录

| 路径 | 职责 |
| --- | --- |
| `src/api/http.ts` | axios 实例、统一解包 `{code, message, data}`、401 处理；`http.action(group, action, body)` 调控制面 |
| `src/api/index.ts` | 按资源分组的接口函数（`nodeApi`、`ruleApi`…），页面只调这里 |
| `src/api/types.ts` | 返回数据的 TS 类型（字段名与 controller `entity` 的 json tag 一致，camelCase） |
| `src/api/actions.gen.ts` | **生成的**可调用 action 清单（来自 controller spec），勿手改 |
| `src/composables/useTable.ts` | 分页表格通用逻辑 |
| `src/api/stream.ts`、`src/composables/useNodeStatus.ts` | 控制台 SSE（`GET /stream/{name}`，fetch 读流、空闲看门狗）；节点页实时状态订阅与上报兜底（spec 0016） |
| `src/views/` | 页面；`src/components/` 通用组件；`src/stores/` Pinia |
| `mock/server.mjs` | 无后端时的 mock（`pnpm mock`） |

## 调用控制面接口

1. 确认 action 已在 `docs/api.md` 中且调用方为 `web`（否则先按 skill `add-action` 在 controller 加接口并 `make gen`）。
2. 在 `src/api/index.ts` 对应分组加一行：`http.action<返回类型>('rule', 'ListRules', body)`。group / action 拼错会在 `pnpm typecheck` 时报错。
3. 返回类型按文档「前端返回」一列：`Page` → `PageData<T>`，`Field` → 字段类型，`null` → 不需要泛型。

## 约定

- 请求体字段名与 controller `req` 结构体的 json 名一致（多为 PascalCase，如 `PageNo`、`NodeId`）；返回实体字段是 camelCase。
- 校验：`pnpm typecheck`（`make web-check`），提交前随 `make check` 一起跑。
