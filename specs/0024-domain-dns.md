# 0024 域名管理与 DNS 解析

- 状态：已完成
- 负责人：Codex
- 涉及模块：controller / web

## 背景与目标

现有规则可以转发到域名。管理员还需要集中登记域名、查看控制面实际解析到的值，以及将子域名指向入口节点。
所有域名都可以查询；首个可选的 DNS 写入服务商是 Cloudflare，接入已有的区域。域名注册续费、NS 委派、动态跟随节点 IP 属于独立需求。

## 需求与验收标准

| # | 验收标准 | 验证方式 |
| --- | --- | --- |
| R1 | 只有当前角色为 SUPER_ADMIN 的用户可见菜单、进入路由及调用全部 domain 接口 | 权限单测、mock 切换角色 |
| R2 | 管理员能登记、搜索、编辑备注与接入方式、移除域名。域名规范化后唯一，移除后可重新登记，远端区域与记录保留 | 域名单测、MySQL 集成测试、页面操作 |
| R3 | 查询根域或指定子域时，从控制面返回 A、AAAA、CNAME 最终规范名、MX、TXT、NS；空结果与查询错误分别呈现。未配置服务商时可用 | 本地解析器测试、页面操作 |
| R4 | 接入 Cloudflare 时按域名精确匹配唯一的已有区域；管理员能分页查看和搜索其记录，增改 A、AAAA、CNAME、MX、TXT，确认后可删除记录 | 模拟 Cloudflare HTTP 测试、mock 页面、实区手工验证 |
| R5 | 写入前校验主机名、地址族、别名、优先级和 TTL。A / AAAA 可从入口节点一次性填入对应地址；默认仅 DNS。上游失败显示错误，令牌仅由控制面读取 | 单测、mock 页面 |

## 接口变更

```go
{Group: "domain", Name: "ListDomains", From: Web, Req: req.EmptyReq{}, Resp: resp.ListDomainsResp{}, Doc: "列出登记的域名及控制面是否配置 Cloudflare（仅超级管理员）。"},
{Group: "domain", Name: "AddDomain", From: Web, Req: req.AddDomainReq{}, Resp: resp.AddDomainResp{}, View: Field("ID"), Doc: "登记域名，Mode 为 lookup 或 cloudflare，后者匹配已有区域（仅超级管理员）。"},
{Group: "domain", Name: "EditDomain", From: Web, Req: req.EditDomainReq{}, Resp: resp.EmptyResp{}, View: Empty(), Doc: "修改域名备注与接入方式（仅超级管理员）。"},
{Group: "domain", Name: "DeleteDomain", From: Web, Req: req.DeleteDomainReq{}, Resp: resp.EmptyResp{}, View: Empty(), Doc: "移除本地登记，保留服务商的区域和解析记录（仅超级管理员）。"},
{Group: "domain", Name: "ResolveDomain", From: Web, Req: req.ResolveDomainReq{}, Resp: resp.ResolveDomainResp{}, Doc: "从控制面查询指定域名的 A、AAAA、CNAME 最终规范名、MX、TXT、NS；Host 填相对主机名，@ 表示根域（仅超级管理员）。"},
{Group: "domain", Name: "ListDNSRecords", From: Web, Req: req.ListDNSRecordsReq{}, Resp: resp.ListDNSRecordsResp{}, View: Page("Records", "TotalCount"), Doc: "分页读取 Cloudflare 记录，可按完整域名中的关键词筛选（仅超级管理员）。"},
{Group: "domain", Name: "AddDNSRecord", From: Web, Req: req.DNSRecordReq{}, Resp: resp.EmptyResp{}, View: Empty(), Doc: "在 Cloudflare 新建 A、AAAA、CNAME、MX 或 TXT 记录。Host 填相对主机名，@ 表示根域，TTL 为 1 表示自动（仅超级管理员）。"},
{Group: "domain", Name: "EditDNSRecord", From: Web, Req: req.DNSRecordReq{}, Resp: resp.EmptyResp{}, View: Empty(), Doc: "按 RecordId 修改 Cloudflare 解析记录，字段同新建（仅超级管理员）。"},
{Group: "domain", Name: "DeleteDNSRecord", From: Web, Req: req.DeleteDNSRecordReq{}, Resp: resp.EmptyResp{}, View: Empty(), Doc: "按 RecordId 删除 Cloudflare 的线上解析记录（仅超级管理员）。"},
```

```go
type AddDomainReq struct { Name, Remark, Mode string }
type EditDomainReq struct { ID int64; Remark, Mode string }
type DeleteDomainReq struct { ID int64 }
type ResolveDomainReq struct { DomainId int64; Host string }
type ListDNSRecordsReq struct { DomainId int64; Name string; PageNo, PageSize int32 }
type DNSRecordReq struct { DomainId int64; RecordId, Host, Type, Content string; TTL int; Priority *int; Proxied bool }
type DeleteDNSRecordReq struct { DomainId int64; RecordId string }

type ListDomainsResp struct { Domains []DomainVO; CloudflareConfigured bool }
type DomainVO struct { ID int64; Name, Remark, Mode string; CreatedAt time.Time }
type AddDomainResp struct { ID int64 }
type ResolveDomainResp struct { Name string; Results []dns.Answer }
type ListDNSRecordsResp struct { Records []dns.Record; TotalCount int }
```

兼容性：新增 Web 组 domain，沿用控制台 JWT、内部令牌和响应整形。agent v1.1.0 起的线上协议及转发规则沿用原实现。

## 数据变更与设计

- 新增 domains（自增 id、唯一 name、remark、zone_id、created_at）。db_init.sql 与控制面启动时的 CREATE TABLE IF NOT EXISTS 同步，make dal 生成模型。域名转小写 ASCII / IDNA，去末尾根点。名称固定，修改接入方式时更新区域 ID，空值表示只查询。
- callerOf(c) 校验当前角色。全部记录操作按本地 ID 读取所属域名。主机名使用相对值，后端拼接已登记的域名，支持根域 @、多级主机和记录通配符。系统解析使用绝对名称和超时。验证泛解析时需输入具体子域名，避免系统解析器把通配符当作无效名称。
- 控制面从 STANDER_CLOUDFLARE_API_TOKEN 读取令牌，只向固定的 Cloudflare API 发送。可见区域需匹配域名，记录路径使用已验证的区域与记录 ID。记录直接读写服务商，更新使用 PATCH，保留额外属性。失败后允许刷新确认结果。
- 控制台沿用 admin 路由与 Naive UI；域名列表进入查询或记录面板，查询可用相对主机名。解析记录表单预览完整名称，可选填节点地址。移除域名、删除记录分别说明作用范围。

## 任务

- [x] T1 域名表、服务商接入、DNS 校验与查询（make dal、go test ./pkg/dns）
- [x] T2 接口登记、权限、域名持久化和记录操作（make gen、go test ./pkg/...、本地 MySQL）
- [x] T3 控制台、mock 与接入说明（make web-check、浏览器验证）
- [x] 收尾：make gen + make check 全绿，更新本文状态与 specs/README.md 索引

## 验收记录

2026-12-31，`make dal`、`make gen`、`make check`、`pnpm build` 通过。生成物比较使用临时 Git 索引。安装脚本通过 134 项断言，本机缺少的 ShellCheck 通过本地 Docker 镜像单独执行通过。

| # | 验收结果 |
| --- | --- |
| R1 | `TestDomainPermissions` 逐个调用 9 个 action。Hertz 路由联调确认普通角色 JWT 被拒、内部令牌缺失返回 403。浏览器切换到普通角色后，菜单隐藏且直接打开 /domains 跳转到概览。 |
| R2 | 本地隔离 MySQL 8.0 执行 db_init.sql，按已有实体补齐历史表结构后运行 make dal。通过 `STANDER_TEST_DSN_ADDR=127.0.0.1:32768 go test -tags mysql -run '^TestMySQLDomains$' ./pkg/service`，覆盖重复建表、去重、接入失败后原值保留、清空备注、解除接入、移除与重新登记。 |
| R3 | `TestResolve` 用本地 UDP 服务覆盖 DNS 应答、空结果与服务端错误，`TestLookupTimeout` 覆盖超时。通过控制台接口实际查询 example.org，收到 A、AAAA、MX、TXT、NS，CNAME 为空。浏览器验证了根域、子域及泛解析的具体主机查询。 |
| R4 | `TestCloudflareRecords`、`TestCloudflareFailures` 通过。Hertz + MySQL + 模拟 Cloudflare HTTP 传输联调验证区域匹配、记录读写、分页整形、MX 优先级 0 和返回字段。浏览器通过 mock 验证五种记录、新增、编辑、搜索、删除确认及重新登记保留记录。 |
| R5 | `TestDomainName`、`TestRecordName`、`TestRecordValidation` 和 `go test -race ./pkg/dns` 通过。浏览器验证按地址族填入入口 IP、自定义 TTL、无效 IP 的错误恢复、令牌缺失提示，以及 390px 窄屏和桌面布局。 |

待真实 Cloudflare 区域验证。为一个测试区域配置限定范围的令牌并重启控制面，登记该域名并选 Cloudflare，新建临时 A 记录指向测试入口，查询并核对。改值后等待 TTL，再次查询。移除后重新接入，确认记录仍在，再确认删除测试记录，刷新服务商列表核对。
