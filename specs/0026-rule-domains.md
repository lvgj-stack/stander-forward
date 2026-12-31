# 0026 从转发规则绑定域名

- 状态：已完成
- 涉及模块：controller / web / 部署文档

## 背景与目标

管理员已有转发规则后，需要直接用域名访问服务。网页走泛证书入口，Nginx 回源到规则监听端口，保留直连或中转链。非网页服务可直接使用域名和端口。不能要求用户手抄 IP、端口，或给每条规则单独配上游白名单。

## 需求与验收标准

| # | 验收标准 | 验证方式 |
| --- | --- | --- |
| R1 | 超级管理员可在已有规则或创建规则后选托管域名、填子域名，查看完整访问地址、DNS 和转发路径 | 浏览器、权限测试 |
| R2 | 网页模式自动提交独立 HTTPS 站点，回源 HTTP 或 HTTPS 到节点监听地址。DNS 指向入口。仅 DNS 模式指向节点，保留端口且不依赖 Nginx | Go、MySQL、容器和模拟服务联调 |
| R3 | 先预览后确认，拒绝暂停、过期、非法主机名、未授权泛域名、冲突解析和同名站点。只复用同地址的仅 DNS 记录。原始 Nginx 编辑接口不能绕过白名单 | 策略测试、冲突测试 |
| R4 | 持久显示绑定和未完成步骤，允许重试与解绑。操作中断后可继续处理，不删除复用或外部修改的资源。绑定期间避免误删规则、节点、区域或改监听端口 | 故障注入、数据库测试 |
| R5 | 已有原文、DNS、agent 协议保持兼容。写入发生在管理员确认后。入口热重载和 DNS 传播为异步 | make check、部署检查 |

## 接口变更

```go
{Group:"domain", Name:"ListRuleDomains", From:Web, Req:req.EmptyReq{}, Resp:resp.ListRuleDomainsResp{}},
{Group:"domain", Name:"PreviewRuleDomain", From:Web, Req:req.RuleDomainReq{}, Resp:resp.RuleDomainPlan{}},
{Group:"domain", Name:"BindRuleDomain", From:Web, Req:req.RuleDomainReq{}, Resp:resp.RuleDomainVO{}},
{Group:"domain", Name:"UnbindRuleDomain", From:Web, Req:req.UnbindRuleDomainReq{}, Resp:resp.EmptyResp{}, View:Empty()},
type RuleDomainReq struct { RuleId, DomainId int64; Host, Mode, Revision string }
type UnbindRuleDomainReq struct { ID int64 }
type ListRuleDomainsResp struct { Bindings []RuleDomainVO; EdgeIP string; Domains []string }
type RuleDomainVO struct { ID, RuleId, DomainId int64; Name, Mode, Address, Target, File, State string; Reused, Stale bool }
type RuleDomainPlan struct { Binding RuleDomainVO; Config, Revision, RemoteAddr, ChainName string; CreateSite, CreateRecord bool }
```

新增 domain 动作沿用 SUPER_ADMIN 校验。除解除绑定返回空值外均原样返回。Web AddRule 在原有结果上增加 RuleId，支持创建后直接绑定。ListRules 支持按 RuleId 在原权限范围内精确查询。controller → agent 的 AddRule 和所有已部署协议保持原样。

## 数据与设计

- 新建 rule_domains，以完整域名唯一，记录规则、区域、模式、节点与监听端口快照、解析目标、归属标记、记录 ID、状态。启动补表，db_init.sql 同步，make dal 生成。
- 模式 http、https 表示回源协议，公网始终 HTTPS。dns 表示仅解析。服务端读取真实规则与节点，拒绝私网和管理端口。只给程序生成的独立文件临时授权精确回源。泛证书域由入口配置限定，DNS 通过固定边缘 IP 与仅 DNS 的 A/AAAA 记录接入。
- 请求预检读精确 DNS、完整站点文件并运行 nginx -t。确认时重新读取并比对预览。先登记 pending，再按版本写单个站点，最后写解析，成功标记 active。失败可用原标记重试或解绑，删除中标记 removing。只删除归属和内容仍匹配的资源。复用解析仅保留。单副本串行处理绑定和相关高风险改动。
- 源地址变更后提示重新绑定。暂停保留域名，停止原规则监听。域名页、规则页和 Nginx 页提供关联信息，现有手工站点继续按原方式维护。

## 任务

- [x] T1 数据表、精确 DNS 查询、专用 Nginx 站点模板与限制
- [x] T2 绑定与解绑流程、关联保护、接口和故障测试
- [x] T3 规则与域名页面、mock、浏览器验证
- [x] 收尾：make gen、make check、联调、文档、更新索引

## 验收记录

- `make gen`、`make check`（含安装脚本 134 项断言）、容器 ShellCheck、`pnpm build`、service / nginx / dns / api/spec / console 的 Go race 测试通过。
- 在独立空库 MySQL 8.0.23 执行 `STANDER_TEST_DSN_ADDR=127.0.0.1:<port> go test -tags mysql ./pkg/service -count=1` 全绿。模拟入口和 Cloudflare 验证冲突、预览过期、写入中断、丢响应重试、已有解析复用、外部修改保护、地址变更提示及解绑。此测试会重建表，只可使用临时库。新版 8.0 的旧出口流量迁移测试对 INSTANT_COLS 的断言不适用，绑定测试本身通过。
- 真实 Nginx 1.27 容器使用生成的 HTTP 和 HTTPS 两份站点、自签测试证书及隔离 TCP 转发，`nginx -t` 通过。两条请求经端口转发后返回 200，Host、路径和查询参数保持，原拒绝站点仍为 404。
- 浏览器配合本地 mock 验证新建中转后绑定、已有规则预览、同名冲突、域名页及解析记录和 Nginx 双向跳转、手机仅 DNS、解绑及普通角色不可见。生产只做只读预览，部署参数见 [接入文档](../docs/nginx/README.md)。
