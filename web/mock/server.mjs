// 本地演示用 mock 后端：模拟控制面的控制台接口，便于在无数据库环境下预览前端
// 用法：node mock/server.mjs  然后 pnpm dev（默认代理到 :8123）
import http from 'node:http'
import { createHash } from 'node:crypto'
import { isIP } from 'node:net'
import { domainToASCII } from 'node:url'

const now = Date.now()
const iso = (offsetMs = 0) => new Date(now + offsetMs).toISOString()
const DAY = 86400000
const GB = 1024 ** 3

const roles = [
  { id: 1, code: 'SUPER_ADMIN', name: '超级管理员', enable: true },
  { id: 2, code: 'USER', name: '普通用户', enable: true },
  { id: 3, code: 'TEST_ACCOUNT', name: '测试账号', enable: true },
]
// 当前角色：/auth/current-role/switch/:code 切换，用来预览普通用户看到的范围（spec 0022）
let currentRole = 'SUPER_ADMIN'
const plans = [
  { id: 1, planName: '基础版', totalTraffic: 200 * GB, period: 0 },
  { id: 2, planName: '专业版', totalTraffic: 1000 * GB, period: 0 },
  { id: 3, planName: '年付旗舰', totalTraffic: 5000 * GB, period: 3 },
]
// used 为本期已用（GB）；resetTrafficTime 为当前流量周期结束（spec 0013）
const users = [
  { id: 1, username: 'admin', enable: true, createTime: iso(-200 * DAY), roles: [roles[0], roles[1]], planId: 2, expirationTime: iso(42 * DAY), resetTrafficTime: iso(18 * DAY), used: 386 },
  { id: 2, username: 'alice', enable: true, createTime: iso(-90 * DAY), roles: [roles[1]], planId: 1, expirationTime: iso(5 * DAY), resetTrafficTime: iso(5 * DAY), used: 212 },
  { id: 3, username: 'bob', enable: false, createTime: iso(-40 * DAY), roles: [roles[1]], planId: 3, expirationTime: iso(-3 * DAY), resetTrafficTime: iso(325 * DAY), used: 920 },
  { id: 4, username: 'carol', enable: true, createTime: iso(-12 * DAY), roles: [roles[1]], planId: 1, expirationTime: null, resetTrafficTime: iso(18 * DAY), used: 24 },
  { id: 5, username: 'dave', enable: true, createTime: iso(-2 * DAY), roles: [roles[1]], planId: 0, expirationTime: null, resetTrafficTime: null, used: 0 },
]
const PERIOD_MONTHS = { 0: 1, 1: 3, 2: 6, 3: 12 }
const afterPeriod = (period) => { const d = new Date(now); d.setMonth(d.getMonth() + (PERIOD_MONTHS[period] ?? 1)); return d.toISOString() }
// 与控制面 planStatusOf 一致：未绑定 / 已过期（优先）/ 流量用尽 / 正常
function planStatus(u) {
  const p = plans.find((x) => x.id === u.planId)
  if (!p) return 'none'
  if (u.expirationTime && new Date(u.expirationTime).getTime() <= Date.now()) return 'expired'
  if (p.totalTraffic > 0 && u.used * GB >= p.totalTraffic) return 'exceeded'
  return 'active'
}
// 套餐属性校验（spec 0019）：id 为被编辑的套餐（新建为 0），oldName 不变时不查重
function checkPlan(b, id, oldName) {
  const planName = (b.PlanName || '').trim()
  if (!planName) throw new Error('套餐名称不能为空')
  if ([...planName].length > 64) throw new Error('套餐名称不能超过 64 个字符')
  if (!(b.TotalTraffic > 0)) throw new Error('每周期流量必须大于 0')
  const period = b.Period ?? 0
  if (!(period >= 0 && period <= 3)) throw new Error(`套餐周期 ${period} 无效（0 月 / 1 季 / 2 半年 / 3 年）`)
  if (planName !== oldName && plans.some((x) => x.id !== id && x.planName === planName)) throw new Error(`套餐名称「${planName}」已存在`)
  return { planName, totalTraffic: b.TotalTraffic, period }
}
let nodes = [
  { id: 1, nodeName: '上海-电信-入口', nodeType: 'inbound', ipv4: '101.89.12.34', ip: '101.89.12.34', managerIp: '101.89.12.34', port: 8123, rate: 1, agentVersion: 'v1.2.0', key: '5f0c3a2e-1b7d-4c1e-9a8f-2d6e4b1c7a90' },
  { id: 2, nodeName: '广州-移动-入口', nodeType: 'inbound', ipv4: '120.232.5.66', ip: '120.232.5.66', ipv6: '2409:8c54:1000::66', managerIp: '120.232.5.66', port: 8123, rate: 1.5, key: 'a1b2c3d4-0000-4c1e-9a8f-2d6e4b1c7a91' },
  { id: 3, nodeName: '东京-IIJ-出口', nodeType: 'outbound', ipv4: '45.76.200.11', ip: '45.76.200.11', managerIp: '45.76.200.11', port: 8123, rate: 0.5, agentVersion: 'v1.1.0', key: 'b1b2c3d4-0000-4c1e-9a8f-2d6e4b1c7a92' },
  { id: 4, nodeName: '香港-HKT-出口', nodeType: 'outbound', ipv4: '103.152.8.90', ip: '103.152.8.90', ipv6: '2404:c140::90', managerIp: '103.152.8.90', port: 8123, rate: 1, key: 'c1b2c3d4-0000-4c1e-9a8f-2d6e4b1c7a93' },
  { id: 5, nodeName: '新加坡-出口(待接入)', nodeType: 'outbound', rate: 1, key: 'd1b2c3d4-0000-4c1e-9a8f-2d6e4b1c7a94' },
].map((n, i) => ({ ...n, protocol: 0, iepl: 0, createdAt: iso(-(30 - i) * DAY), updatedAt: iso(-(i * 3 + 1) * 3600000) }))
let chains = [
  { id: 1, chainName: '东京-TLS', ip: '45.76.200.11', port: 10443, protocol: 'TLS', nodeId: 3 },
  { id: 2, chainName: '香港-TLS', ip: '103.152.8.90', port: 10443, protocol: 'TLS', nodeId: 4 },
  { id: 3, chainName: '香港-TCP', ip: '103.152.8.90', port: 10080, protocol: 'TCP', nodeId: 4 },
].map((c, i) => ({ ...c, createdAt: iso(-(20 - i) * DAY), updatedAt: iso(-(i + 1) * DAY) }))
let rules = [
  { id: 1, ruleName: '游戏加速-东京', nodeId: 1, chainId: 1, listenPort: 30001, remoteAddr: '139.162.88.10:27015', traffic: 182.4 * GB },
  { id: 2, ruleName: 'Web 服务-香港', nodeId: 2, chainId: 2, listenPort: 30443, remoteAddr: 'hk.example.com:443', traffic: 96.2 * GB },
  { id: 3, ruleName: 'SSH 跳板', nodeId: 1, chainId: 0, listenPort: 30022, remoteAddr: '10.0.0.8:22', traffic: 1.3 * GB, paused: true },
  { id: 4, ruleName: '视频流-香港 TCP', nodeId: 2, chainId: 3, listenPort: 31080, remoteAddr: '203.0.113.50:8080', traffic: 51.7 * GB },
  { id: 5, ruleName: 'API 网关', nodeId: 1, chainId: 2, listenPort: 32000, remoteAddr: '[2001:db8::10]:8443', traffic: 12.9 * GB },
].map((r, i) => ({ ...r, createdAt: iso(-(15 - i * 2) * DAY), updatedAt: iso(-i * DAY), protocol: 'TLS', userId: 1 }))
let groups = [
  { ChainGroupID: 'cg-7f3a9b21', ChainGroupName: '亚太负载池', Chains: [
    { ID: 1, ChainName: '东京-TLS', Weight: 3, MaxFails: 2, Timeout: 10, Backup: false },
    { ID: 2, ChainName: '香港-TLS', Weight: 1, MaxFails: 2, Timeout: 10, Backup: false },
    { ID: 3, ChainName: '香港-TCP', Weight: 1, MaxFails: 3, Timeout: 10, Backup: true },
  ] },
]
let seq = 100
// 入口可选出口（spec 0020）：nodeId -> 出口节点 ID；没有键 = 不限制
const nodeExits = new Map([[2, [4]]])
const exitsOf = (nodeId) => (nodeExits.get(nodeId) || []).filter((id) => nodes.some((n) => n.id === id))
const exitAllowed = (nodeId, chainId) => {
  const set = exitsOf(nodeId)
  const c = chains.find((x) => x.id === chainId)
  return !c || !set.length || set.includes(c.nodeId)
}
const exitDenied = (nodeId, chainId) => {
  const c = chains.find((x) => x.id === chainId)
  const name = (id) => nodes.find((n) => n.id === id)?.nodeName ?? `#${id}`
  return new Error(`入口「${name(nodeId)}」不能使用出口「${name(c.nodeId)}」的隧道（管理员已限制该入口的可选出口）`)
}

// 节点 / 隧道授权（spec 0022）：id -> 角色 code；mock 里没有「本人的资源」，非超级管理员只看授权
const nodeGrants = new Map([[1, ['USER']], [3, ['USER']]])
const chainGrants = new Map([[1, ['USER']]])
const isAdmin = () => currentRole === 'SUPER_ADMIN'
const granted = (grants, id) => isAdmin() || (grants.get(id) || []).includes(currentRole)
const listGrants = (grants, alive) => [...grants.entries()].filter(([id, codes]) => codes.length && alive(id))
  .sort(([a], [b]) => a - b).map(([ID, codes]) => ({ ID, RoleCodes: [...codes].sort() }))
function setGrants(grants, b, exists, label) {
  if (!isAdmin()) throw new Error('permission deny')
  if (!exists(b.ID)) throw new Error(`${label} ${b.ID} 不存在`)
  const codes = [...new Set((b.RoleCodes || []).map((c) => c.trim()))].sort()
  if (codes.some((c) => !c)) throw new Error('角色不能为空')
  if (codes.includes('SUPER_ADMIN')) throw new Error('超级管理员本来就能使用全部资源，不需要授权')
  const bad = codes.find((c) => !roles.some((r) => r.code === c))
  if (bad) throw new Error(`角色 ${bad} 不存在`)
  if (codes.length) grants.set(b.ID, codes)
  else grants.delete(b.ID)
  return null
}

const withRel = {
  chain: (c) => ({ ...c, node: nodes.find((n) => n.id === c.nodeId) || {} }),
  rule: (r) => ({ ...r, node: nodes.find((n) => n.id === r.nodeId) || {}, chain: r.chainId ? withRel.chain(chains.find((c) => c.id === r.chainId) || {}) : { id: 0 } }),
}
// 某台机器上各规则最近 hours 小时的流量（mock）：入口为 rule.nodeId，出口为隧道所在节点
function nodeRuleTraffic(nodeId, hours) {
  const out = []
  const add = (r, role, i) => {
    const raw = Math.round((r.traffic / 40) * (hours / 24) * (1 - (i % 3) * 0.07)), up = Math.round(raw * 0.12)
    out.push({ RuleId: r.id, RuleName: r.ruleName, Deleted: !!r.deleted, UserId: r.userId, Username: users.find((u) => u.id === r.userId)?.username || '', Role: role, Up: up, Down: raw - up, Raw: raw })
  }
  const all = [...rules, { id: 99, ruleName: '旧-视频流', nodeId: 2, chainId: 3, traffic: 8 * GB, userId: 2, deleted: true }]
  all.forEach((r, i) => {
    if (r.nodeId === nodeId) add(r, 'entry', i)
    else if (r.chainId && chains.find((c) => c.id === r.chainId)?.nodeId === nodeId) add(r, 'exit', i)
  })
  return out
}
const page = (arr, no = 1, size = 10) => {
  if (no === -1) return arr
  return arr.slice((no - 1) * size, no * size)
}

function ok(res, data, url) {
  res.writeHead(200, { 'Content-Type': 'application/json' })
  res.end(JSON.stringify({ code: 0, message: 'OK', data, originUrl: url }))
}
function err(res, msg, code = 20001) {
  res.writeHead(200, { 'Content-Type': 'application/json' })
  res.end(JSON.stringify({ code, message: msg, error: 'error some' }))
}

// 域名登记与模拟服务商分开存放，移除再登记时仍能看到原来的记录。
const domains = [
  { id: 1, name: 'example.com', remark: '亚太转发入口', mode: 'cloudflare', createdAt: iso(-3 * DAY) },
  { id: 2, name: 'example.net', remark: '备用域名', mode: 'lookup', createdAt: iso(-10 * DAY) },
]
const zones = new Map([
  ['example.com', [
    { id: 'a1', name: 'example.com', type: 'A', content: nodes[0].ipv4, ttl: 300, proxied: false },
    { id: 'a2', name: 'gz.example.com', type: 'AAAA', content: nodes[1].ipv6, ttl: 1, proxied: false },
    { id: 'a3', name: 'www.example.com', type: 'CNAME', content: 'example.com', ttl: 1, proxied: true },
  ]],
  ['example.net', [{ id: 'b1', name: 'example.net', type: 'A', content: '192.0.2.1', ttl: 300, proxied: false }]],
])
function domainOf(id) {
  const d = domains.find((item) => item.id === id)
  if (!d) throw new Error('域名不存在')
  return d
}
function recordsOf(id) {
  const d = domainOf(id)
  if (d.mode !== 'cloudflare') throw new Error('请先为该域名接入 Cloudflare')
  return zones.get(d.name)
}
function recordName(domain, host) {
  if (host === '@') return domain
  if (!/^(\*|[\w-]+)(\.[\w-]+)*$/.test(host)) throw new Error('请输入有效的主机记录')
  return host.toLowerCase() + '.' + domain
}
function recordData(b) {
  const name = recordName(domainOf(b.DomainId).name, b.Host)
  const content = b.Content.trim()
  if ((b.Type === 'A' && isIP(content) !== 4) || (b.Type === 'AAAA' && isIP(content) !== 6)) {
    throw new Error('A 记录需要 IPv4 地址，AAAA 记录需要 IPv6 地址')
  }
  if (b.Type === 'CNAME' && name === content.toLowerCase()) throw new Error('CNAME 不能指向自身')
  return { name, type: b.Type, content, ttl: b.TTL, priority: b.Priority, proxied: b.Proxied }
}

const nginx = {
  Version: '101', Writable: true, Previous: null,
  Domains: ['example.com'], Targets: ['files:8080', 'notes:3000'],
  Files: [
    { name: 'zz-files.conf', editable: true, hosts: ['files.example.com', 'login.example.com'], content: `upstream files_app {
    server files:8080;
    keepalive 8;
}

server {
    listen 443 ssl;
    http2 on;
    server_name files.example.com;

    # 只开放分享链接
    location /share/ {
        include /etc/nginx/conf.d/proxy_headers.inc;
        proxy_pass http://files_app;
    }
    location / { return 404; }
}

server {
    listen 443 ssl;
    http2 on;
    server_name login.example.com;
    location / {
        include /etc/nginx/conf.d/proxy_headers.inc;
        proxy_pass http://files_app;
    }
}
` },
    { name: 'zz-notes.conf', editable: true, hosts: ['notes.example.com'], content: 'server {\n    listen 443 ssl;\n    server_name notes.example.com;\n    location / { proxy_pass http://notes:3000; }\n}\n' },
    { name: 'edge.conf', editable: false, hosts: ['www.example.com'], content: 'ssl_certificate /etc/nginx/tls/tls.crt;\nssl_certificate_key /etc/nginx/tls/tls.key;\nserver {\n    listen 443 ssl default_server;\n    server_name www.example.com;\n    return 404;\n}\n' },
    { name: 'proxy_headers.inc', editable: false, hosts: [], content: 'proxy_http_version 1.1;\nproxy_set_header Host $host;\n' },
  ],
}
const edgePresets = [
  { id: 'standard', label: '标准 Web', description: '通用 HTTP/HTTPS 反向代理，适合常规网站和管理面板' },
  { id: 'stream', label: '流式 / 长连接', description: '关闭代理缓冲、1h 长超时、128m 请求体，适合 SSE、WebSocket 与远程桌面' },
  { id: 'ai-gateway', label: 'AI 网关（Magpie）', description: '流式长连接 + 关闭访问日志 + HSTS + /v1 与 /v1beta 剥离 Cookie' },
]
const edgeStores = {
  hk: {
    summary: { id: 'hk', name: '香港边缘', ip: '192.0.2.10', driver: 'k8s', tlsMode: 'wildcard', domains: nginx.Domains, originCerts: [], writable: true, default: true },
    state: nginx,
  },
  nl: {
    summary: { id: 'nl', name: '荷兰边缘', ip: '198.51.100.23', driver: 'remote', tlsMode: 'acme', domains: ['example.com'], originCerts: ['uk-origin'], writable: true, default: false },
    state: {
      Version: '21',
      Writable: true,
      Domains: ['example.com'],
      Targets: ['198.51.100.91:3443'],
      Previous: null,
      Files: [
        { name: 'proxy_headers.inc', editable: false, hosts: [], content: 'proxy_http_version 1.1;\nproxy_set_header Host $host;\n' },
      ],
    },
  },
}
const edgeSummaries = () => Object.values(edgeStores).map(e => e.summary)
const edgeOf = (id) => edgeStores[id || 'hk'] || (() => { throw new Error('边缘节点不存在') })()
const snapshotOf = (id) => {
  const e = edgeOf(id)
  return { ...e.state, EdgeId: e.summary.id, TLSMode: e.summary.tlsMode, OriginCerts: e.summary.originCerts, Edges: edgeSummaries() }
}
function nginxChange(b, publish) {
  const e = edgeOf(b.EdgeId)
  const st = e.state
  if (b.Name.startsWith('zz-stander-rule-')) throw new Error('请从转发规则管理该站点')
  if (b.Version !== st.Version) throw new Error('入口配置已变更，请刷新后重新核对')
  if (!/^zz-[a-z0-9.-]+\.conf$/.test(b.Name)) throw new Error('配置只读')
  const prev = st.Files.find((f) => f.name === b.Name)
  const hosts = [...b.Content.matchAll(/\bserver_name\s+([^;]+);/g)].flatMap((v) => v[1].split(/\s+/))
  if (!b.Delete && (!hosts.length || !b.Content.includes('listen 443 ssl') || !b.Content.trim().endsWith('}'))) throw new Error('请检查 server 块')
  if (st.Files.some((f) => f !== prev && f.hosts.some((h) => hosts.includes(h)))) throw new Error('站点域名重复')
  if (!publish) return null
  st.Previous = { name: b.Name, content: prev?.content || '', existed: !!prev, userId: 1, time: iso() }
  st.Version = String(Number(st.Version) + 1)
  st.Files = st.Files.filter((f) => f !== prev)
  if (!b.Delete) st.Files.unshift({ name: b.Name, content: b.Content, hosts, editable: true })
  return snapshotOf(e.summary.id)
}

const bindings = []
const edgeIP = '192.0.2.10'
const hash = data => createHash('sha256').update(data).digest('hex')
function bound(predicate) {
  if (bindings.some(predicate)) throw new Error('已有域名绑定，请先在转发规则中解绑')
}
function previewBinding({ DomainId, RuleId, Mode, Host, EdgeId, Preset, OriginCert }) {
  const d = domainOf(DomainId)
  const rule = rules.find(r => r.id === RuleId)
  if (!rule || rule.paused) throw new Error('请先启动转发规则')
  const { node, chain } = withRel.rule(rule)
  const ip = node.ipv4 || node.ip
  if (!ip || rule.listenPort === node.port) throw new Error('入口地址或端口不可用')
  if (!/^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/i.test(Host)) throw new Error('请填写一个子域名，例如 files')
  const Name = recordName(d.name, Host)
  bound(b => b.Name === Name)
  const web = Mode !== 'dns'
  const edge = web ? edgeOf(EdgeId || 'hk') : null
  if (web && !edge.summary.domains.includes(d.name)) throw new Error('当前边缘未覆盖该域名')
  if (web && edge.state.Files.some(f => f.hosts.includes(Name))) throw new Error('域名已在其他站点中使用')
  const preset = web ? (Preset || 'standard') : ''
  const originCert = Mode === 'https' ? (OriginCert || '') : ''
  const Target = ip + ':' + rule.listenPort
  const Address = web ? edge.summary.ip : ip
  const matches = recordsOf(DomainId).filter(r => r.name === Name && ['A', 'AAAA', 'CNAME'].includes(r.type))
  if (matches.length > 1 || matches.some(r => r.proxied || r.type !== 'A' || r.content !== Address)) throw new Error('同名解析冲突，未覆盖原记录')
  const File = web ? 'zz-stander-rule-' + RuleId + '-' + hash(Name).slice(0, 20) + '.conf' : ''
  const Binding = {
    ID: 0, DomainId, RuleId, Name, Mode, EdgeId: edge?.summary.id || '', EdgeName: edge?.summary.name || '',
    Preset: preset, OriginCert: originCert, Address, Target, File, Reused: !!matches.length, State: 'pending', Stale: false,
  }
  const tls = Mode === 'https'
    ? (originCert
        ? '        proxy_ssl_server_name on;\n        proxy_ssl_name ' + ip + ';\n        proxy_ssl_trusted_certificate /etc/nginx/ssl/' + originCert + '.crt;\n        proxy_ssl_verify on;\n        proxy_ssl_verify_depth 1;\n'
        : '        proxy_ssl_server_name on;\n        proxy_ssl_name $host;\n        proxy_ssl_trusted_certificate /etc/ssl/certs/ca-certificates.crt;\n        proxy_ssl_verify on;\n')
    : ''
  const streamLines = preset === 'stream' || preset === 'ai-gateway'
    ? '    client_max_body_size 128m;\n    proxy_buffering off;\n    proxy_request_buffering off;\n    proxy_read_timeout 1h;\n    proxy_send_timeout 1h;\n'
    : ''
  const Config = web ? 'server {\n    listen 443 ssl;\n    http2 on;\n    server_name ' + Name +
    ';\n' + streamLines + '    location / {\n        include /etc/nginx/conf.d/proxy_headers.inc;\n' + tls + '        proxy_pass ' + Mode + '://' + Target + ';\n    }\n}\n' : ''
  const plan = {
    Binding, EdgeName: edge?.summary.name || '', TLSMode: edge?.summary.tlsMode || '', Config,
    RemoteAddr: rule.remoteAddr, ChainName: chain.chainName || '', CreateSite: web, CreateRecord: !matches.length,
  }
  return { ...plan, Revision: hash(JSON.stringify([plan, edge?.state.Version || '', matches])) }
}
const handlers = {
  domain: {
    ListRuleDomains: () => ({ Bindings: bindings, EdgeIP: edgeIP, Domains: nginx.Domains, Edges: edgeSummaries(), Presets: edgePresets }),
    PreviewRuleDomain: previewBinding,
    BindRuleDomain: (b) => {
      const { Binding: item, Config, Revision } = previewBinding(b)
      if (Revision !== b.Revision) throw new Error('规则、解析或入口已变更，请重新预览')
      item.ID = ++seq
      item.State = 'active'
      if (!item.Reused) recordsOf(item.DomainId).unshift({ id: 'bind' + item.ID, name: item.Name, type: 'A', content: item.Address, proxied: false, ttl: 1 })
      if (item.File) {
        const st = edgeOf(item.EdgeId).state
        st.Files.unshift({ name: item.File, content: Config, hosts: [item.Name], editable: false })
        st.Version = String(Number(st.Version) + 1)
      }
      bindings.unshift(item)
      return item
    },
    UnbindRuleDomain: ({ ID }) => {
      const item = bindings.find(b => b.ID === ID)
      if (!item) throw new Error('绑定不存在')
      const records = recordsOf(item.DomainId)
      const i = records.findIndex(r => r.id === 'bind' + ID)
      if (i >= 0) records.splice(i, 1)
      if (item.File) {
        const st = edgeOf(item.EdgeId).state
        st.Files = st.Files.filter(f => f.name !== item.File)
        st.Version = String(Number(st.Version) + 1)
      }
      bindings.splice(bindings.indexOf(item), 1)
      return null
    },
    ListNginxConfigs: (b = {}) => snapshotOf(b?.EdgeId),
    CheckNginxConfig: (b) => nginxChange(b, false),
    PublishNginxConfig: (b) => nginxChange(b, true),
    ListDomains: () => ({ Domains: domains, CloudflareConfigured: true }),
    AddDomain: (b) => {
      const input = b.Name.trim().replace(/\.$/, '')
      const name = domainToASCII(input)
      if (!name.includes('.') || isIP(name) || /[\s/:@?#]/.test(input) || name.split('.').some((s) => !/^[a-z0-9-]+$/.test(s))) {
        throw new Error('请输入有效域名，如 example.com')
      }
      if (domains.some((d) => d.name === name)) throw new Error('该域名已添加')
      if (!zones.has(name)) zones.set(name, [])
      domains.unshift({ id: ++seq, name, mode: b.Mode, remark: b.Remark, createdAt: new Date().toISOString() })
      return seq
    },
    EditDomain: (b) => {
      if (b.Mode !== 'cloudflare') bound(item => item.DomainId === b.ID)
      Object.assign(domainOf(b.ID), { remark: b.Remark, mode: b.Mode })
      return null
    },
    DeleteDomain: (b) => {
      bound(item => item.DomainId === b.ID)
      const index = domains.findIndex((d) => d.id === b.ID)
      if (index !== -1) domains.splice(index, 1)
      return null
    },
    ResolveDomain: (b) => {
      const d = domainOf(b.DomainId)
      const Name = recordName(d.name, b.Host)
      if (Name.startsWith('*.')) throw new Error('验证泛解析时，请将 * 替换为具体的子域名')
      const records = zones.get(d.name)
      const matches = records.filter((r) => r.name === Name)
      const rows = matches.length ? matches : records.filter((r) => r.name === Name.replace(/^[^.]+\./, '*.'))
      const Results = ['A', 'AAAA', 'CNAME', 'MX', 'TXT', 'NS'].map((type) => ({
        type, values: rows.filter((r) => r.type === type).map((r) => type === 'MX' ? r.priority + ' ' + r.content : r.content),
      }))
      return { Name, Results }
    },
    ListDNSRecords: (b) => {
      const rows = recordsOf(b.DomainId).filter((r) => r.name.includes((b.Name || '').toLowerCase()))
      return { pageData: page(rows, b.PageNo, b.PageSize), total: rows.length }
    },
    AddDNSRecord: (b) => {
      if (['A', 'AAAA', 'CNAME'].includes(b.Type)) bound(item => item.Name === recordData(b).name)
      recordsOf(b.DomainId).unshift({ id: String(++seq), ...recordData(b) })
      return null
    },
    EditDNSRecord: (b) => {
      const record = recordsOf(b.DomainId).find((r) => r.id === b.RecordId)
      if (!record) throw new Error('记录不存在')
      bound(item => item.Name === record.name || item.Name === recordData(b).name)
      Object.assign(record, recordData(b))
      return null
    },
    DeleteDNSRecord: (b) => {
      const rows = recordsOf(b.DomainId)
      const index = rows.findIndex((r) => r.id === b.RecordId)
      bound(item => item.Name === rows[index]?.name)
      if (index !== -1) rows.splice(index, 1)
      return null
    },
  },
  system: {
    GetVersion: () => ({ Version: 'mock' }),
  },
  node: {
    ListNodes: (b) => {
      let l = nodes.filter((n) => granted(nodeGrants, n.id) && (!b.nodeType || n.nodeType === b.nodeType) && (!b.NodeName || n.nodeName.includes(b.NodeName)))
      return { pageData: page(l, b.PageNo || 1, b.PageSize || 10), total: l.length }
    },
    AddNode: (b) => { const key = crypto.randomUUID(); nodes.unshift({ id: ++seq, nodeName: b.NodeName, nodeType: b.NodeType, rate: b.Rate, key, createdAt: iso(), updatedAt: iso(), protocol: 0, iepl: 0 }); return key },
    EditNode: (b) => { const n = nodes.find((x) => x.id === b.ID); if (b.NodeName) n.nodeName = b.NodeName; if (b.Rate !== undefined) n.rate = b.Rate; return null },
    DeleteNode: (b) => {
      nodes = nodes.filter((n) => n.id !== b.ID)
      nodeExits.delete(b.ID)
      nodeGrants.delete(b.ID)
      for (const [k, v] of nodeExits) nodeExits.set(k, v.filter((id) => id !== b.ID))
      return b.ID
    },
    ListNodeChainRelationShips: (b) => chains.filter((c) => granted(chainGrants, c.id) && exitAllowed(b.NodeId, c.id)).map(withRel.chain),
    ListNodeGrants: () => { if (!isAdmin()) throw new Error('permission deny'); return listGrants(nodeGrants, (id) => nodes.some((n) => n.id === id)) },
    SetNodeGrants: (b) => setGrants(nodeGrants, b, (id) => nodes.some((n) => n.id === id), '节点'),
    ListNodeExits: () => [...nodeExits.keys()].filter((id) => nodes.some((n) => n.id === id)).sort((a, b) => a - b)
      .map((id) => ({ NodeId: id, ExitNodeIds: exitsOf(id).sort((a, b) => a - b) })).filter((x) => x.ExitNodeIds.length),
    SetNodeExits: (b) => {
      if (!nodes.some((n) => n.id === b.NodeId)) throw new Error(`节点 ${b.NodeId} 不存在`)
      const ids = [...new Set(b.ExitNodeIds || [])]
      if (ids.includes(b.NodeId)) throw new Error('不能把节点自身设为出口')
      const bad = ids.find((id) => nodes.find((n) => n.id === id)?.nodeType !== 'outbound')
      if (bad !== undefined) throw new Error(`出口节点 ${bad} 不存在或不是出口节点`)
      if (ids.length) nodeExits.set(b.NodeId, ids)
      else nodeExits.delete(b.NodeId)
      return null
    },
  },
  chain: {
    ListChainGrants: () => { if (!isAdmin()) throw new Error('permission deny'); return listGrants(chainGrants, (id) => chains.some((c) => c.id === id)) },
    SetChainGrants: (b) => setGrants(chainGrants, b, (id) => chains.some((c) => c.id === id), '中转链'),
    ListChains: (b) => { const l = chains.filter((c) => granted(chainGrants, c.id) && (!b.Protocol || c.protocol === b.Protocol) && (!b.ChainName || c.chainName.includes(b.ChainName))).map(withRel.chain); return { pageData: page(l, b.PageNo || 1, b.PageSize || 10), total: l.length } },
    AddChain: (b) => { const n = nodes.find((x) => x.id === b.NodeId); chains.unshift({ id: ++seq, chainName: b.Name, ip: b.PreferIpv6 ? n.ipv6 : n.ipv4, port: b.Port, protocol: b.ChainType, nodeId: b.NodeId, createdAt: iso() }); return {} },
    EditChain: (b) => { chains.find((c) => c.id === b.ID).chainName = b.ChainName; return null },
    DeleteChain: (b) => { chains = chains.filter((c) => c.id !== b.ID); chainGrants.delete(b.ID); return {} },
  },
  'chain-group': {
    ListChainGroups: () => ({ pageData: groups, total: 0 }),
    AddChainGroup: (b) => { groups.push({ ChainGroupID: 'cg-' + Math.random().toString(16).slice(2, 10), ChainGroupName: b.Name, Chains: b.Chains.map((c) => ({ ...c, ChainName: chains.find((x) => x.id === c.ID)?.chainName })) }); return {} },
    DeleteChainGroup: (b) => { groups = groups.filter((g) => g.ChainGroupID !== b.ChainGroupID); return {} },
  },
  rule: {
    ListRules: (b) => {
      // 筛选与控制面一致（spec 0014）：零值不筛，ChainId -1 只看直连，UserId 仅超管生效（mock 当前用户即超管）
      let l = rules.filter((r) =>
        (!b.RuleId || r.id === b.RuleId) &&
        (!b.RuleName || r.ruleName.includes(b.RuleName)) &&
        (!b.NodeId || r.nodeId === b.NodeId) &&
        (!(b.ChainId > 0) || r.chainId === b.ChainId) && (b.ChainId !== -1 || !r.chainId) &&
        (!b.ListenPort || r.listenPort === b.ListenPort) &&
        (!b.RemoteAddr || r.remoteAddr.includes(b.RemoteAddr)) &&
        (!b.UserId || r.userId === b.UserId) &&
        (!b.Status || !!r.paused === (b.Status === 'paused')))
      if (b.OrderBy === 'traffic') l = [...l].sort((x, y) => (b.Asc ? x.traffic - y.traffic : y.traffic - x.traffic))
      // 按时间段计费流量排序（spec 0018）：与 ListRuleStats 同一份数据，同流量按 ID 同向
      if (b.OrderBy === 'range_traffic') {
        const billed = new Map(l.map((r) => [r.id, trafficSeries({ From: b.From, To: b.To, Hours: 24, RuleId: r.id }).reduce((s, p) => s + p.Billed, 0)]))
        l = [...l].sort((x, y) => (billed.get(x.id) - billed.get(y.id) || x.id - y.id) * (b.Asc ? 1 : -1))
      }
      return { pageData: page(l, b.PageNo || 1, b.PageSize || 10).map(withRel.rule), total: l.length }
    },
    AddRule: (b) => { if (!exitAllowed(b.NodeId, b.ChainId)) throw exitDenied(b.NodeId, b.ChainId); rules.unshift({ id: ++seq, ruleName: b.RuleName, nodeId: b.NodeId, chainId: b.ChainId, listenPort: b.ListenPort, remoteAddr: b.RemoteAddr, traffic: 0, protocol: b.ChainType, createdAt: iso(), updatedAt: iso() }); return { RuleId: seq } },
    ModifyRule: (b) => { const r = rules.find((x) => x.id === b.ID); if (b.ListenPort && b.ListenPort !== r.listenPort) bound(item => item.RuleId === b.ID); if (b.ChainId && b.ChainId !== r.chainId && !exitAllowed(r.nodeId, b.ChainId)) throw exitDenied(r.nodeId, b.ChainId); Object.assign(r, { ruleName: b.RuleName || r.ruleName, listenPort: b.ListenPort || r.listenPort, remoteAddr: b.RemoteAddr || r.remoteAddr, chainId: b.ChainId || r.chainId }); return {} },
    DeleteRule: (b) => { bound(item => item.RuleId === b.ID); rules = rules.filter((r) => r.id !== b.ID); return { RuleId: b.ID } },
    // 暂停 / 启动（spec 0021）
    PauseRule: (b) => { rules.find((x) => x.id === b.ID).paused = true; return {} },
    ResumeRule: (b) => { rules.find((x) => x.id === b.ID).paused = false; return {} },
    TestRule: async (b) => {
      await new Promise((r) => setTimeout(r, 900))
      const r = withRel.rule(rules.find((x) => x.id === b.ID))
      if (r.chain?.id) return { inboundName: r.node.nodeName, inboundTo: `${r.chain.ip}:${r.chain.port}`, inboundPing: 38 + Math.round(Math.random() * 20), outboundName: r.chain.node.nodeName, outboundTo: r.remoteAddr, outboundPing: 70 + Math.round(Math.random() * 120) }
      return { outboundName: r.node.nodeName, outboundTo: r.remoteAddr, outboundPing: 12 + Math.round(Math.random() * 10) }
    },
  },
  user: {
    GetUserPlanInfo: (b) => {
      const u = users.find((x) => x.id === b.UserId); const p = plans.find((x) => x.id === u.planId)
      const daily = Array.from({ length: 30 }, (_, i) => ({ Date: iso(-i * DAY), Bytes: Math.round((8 + 10 * Math.sin(i / 3) + Math.random() * 8 + (i % 7 === 5 ? 12 : 0)) * GB * (i === 0 ? 0.37 : 1)) }))
      const DailyTraffics = daily.map((d) => ({ ...d, Traffic: Math.floor(d.Bytes / GB) }))
      const status = planStatus(u)
      if (status === 'none') return { Username: u.username, PlanId: 0, PlanName: '', PlanPeriod: 0, Status: status, ExpirationTime: null, ResetTrafficTime: null, PlanTraffic: 0, UsedTraffic: 0, PlanBytes: 0, UsedBytes: 0, DailyTraffics }
      return { Username: u.username, PlanId: p.id, PlanName: p.planName, PlanPeriod: p.period, Status: status, ExpirationTime: u.expirationTime, ResetTrafficTime: u.resetTrafficTime, PlanTraffic: p.totalTraffic / GB, UsedTraffic: Math.floor(u.used), PlanBytes: p.totalTraffic, UsedBytes: Math.round(u.used * GB), DailyTraffics }
    },
    ListUsers: () => ({ pageData: users.map((u) => { const status = planStatus(u); const used = status === 'none' ? 0 : u.used; return { id: u.id, username: u.username, planId: u.planId, expirationTime: u.expirationTime, resetTrafficTime: u.resetTrafficTime, periodUsed: Math.round(used * GB), traffic_plan: plans.find((p) => p.id === u.planId), Status: status, UsedTraffic: Math.floor(used), UsedBytes: Math.round(used * GB) } }), total: users.length }),
    // 与控制面 editUserFields 一致（spec 0013）
    EditUser: (b) => {
      const u = users.find((x) => x.id === b.ID)
      if (b.ExpirationTime && b.NeverExpire) throw new Error('ExpirationTime 与 NeverExpire 不能同时设置')
      let startNew = !!b.ResetTraffic
      if (b.PlanId !== undefined && b.PlanId !== u.planId) {
        if (b.PlanId !== 0 && !plans.find((p) => p.id === b.PlanId)) throw new Error(`套餐 ${b.PlanId} 不存在`)
        if (b.PlanId === 0) Object.assign(u, { planId: 0, resetTrafficTime: null, used: 0 })
        else { if (!u.planId || !u.resetTrafficTime) startNew = true; u.planId = b.PlanId }
      }
      if (startNew) {
        const p = plans.find((x) => x.id === u.planId)
        if (!p) throw new Error('用户未绑定套餐，无法开始新的流量周期')
        Object.assign(u, { used: 0, resetTrafficTime: afterPeriod(p.period) })
      }
      if (b.ExpirationTime) u.expirationTime = b.ExpirationTime
      if (b.NeverExpire) u.expirationTime = null
      return null
    },
  },
  // 与控制面 planOf / addPlan / editPlan / deletePlan 一致（spec 0019）
  plan: {
    ListPlans: () => ({ Plans: plans, TotalCount: plans.length }),
    AddPlan: (b) => { const p = { id: Math.max(0, ...plans.map((x) => x.id)) + 1, ...checkPlan(b, 0) }; plans.push(p); return p.id },
    EditPlan: (b) => {
      const p = plans.find((x) => x.id === b.ID)
      if (!p) throw new Error(`套餐 ${b.ID} 不存在`)
      Object.assign(p, checkPlan(b, b.ID, p.planName))
      return null
    },
    DeletePlan: (b) => {
      const i = plans.findIndex((x) => x.id === b.ID)
      if (i < 0) throw new Error(`套餐 ${b.ID} 不存在`)
      const n = users.filter((u) => u.planId === b.ID).length
      if (n > 0) throw new Error(`仍有 ${n} 位用户使用该套餐，请先为他们更换或解绑套餐`)
      plans.splice(i, 1)
      return null
    },
  },
  // 流量统计与运行指标（spec 0011）
  stats: {
    GetTrafficSeries: (b) => trafficSeries(b),
    // 带 From / To 时按时间段汇总（spec 0015）：与 GetTrafficSeries 同一份确定性数据，按规则流量占比分摊，留 8% 给「已删除的规则」
    ListRuleStats: (b) => (process.env.MOCK_STATS_FAIL ? (() => { throw new Error('mock: 统计不可用') })() : rules).filter((r) => !b.NodeId || r.nodeId === b.NodeId).map((r, i) => {
      const live = { PeakConns: 64 - i * 9, ActiveConns: i === 2 ? 0 : 24 - i * 4, UDPSessions: i === 0 ? 6 : 0, UpRate: 52000 - i * 9000, DownRate: 410000 - i * 70000, UpdatedAt: iso(-25000) }
      if (b.From || b.To) {
        const pts = trafficSeries({ From: b.From, To: b.To, RuleId: r.id })
        const sum = (f) => pts.reduce((s, p) => s + p[f], 0)
        return { RuleId: r.id, Up: sum('Up'), Down: sum('Down'), Raw: sum('Raw'), Billed: sum('Billed'), Conns: sum('Conns'), DialFails: sum('DialFails'), AvgDialMs: 20 + i * 11, ...live }
      }
      const up = Math.round((r.traffic / 40) * 0.12), down = Math.round((r.traffic / 40) * 0.88)
      return { RuleId: r.id, Up: up, Down: down, Raw: up + down, Billed: up + down, Conns: 1200 - i * 180, DialFails: i === 3 ? 140 : 3 * i, AvgDialMs: 20 + i * 11, ...live }
    }),
    // 按机器的转发流量（spec 0017）：规则流量同时计入入口与出口（隧道所在节点），原始字节
    ListNodeTraffic: (b) => nodes.map((n) => {
      const rs = nodeRuleTraffic(n.id, b.Hours || 24)
      const sum = (role, k) => rs.filter((r) => !role || r.Role === role).reduce((a, r) => a + r[k], 0)
      return { NodeId: n.id, Up: sum(null, 'Up'), Down: sum(null, 'Down'), Raw: sum(null, 'Raw'), EntryRaw: sum('entry', 'Raw'), ExitRaw: sum('exit', 'Raw') }
    }),
    GetNodeTraffic: (b) => {
      const hours = b.Hours || 24
      const rs = nodeRuleTraffic(b.NodeId, hours)
      const total = rs.reduce((a, r) => a + r.Raw, 0)
      const top = new Date(now); top.setMinutes(0, 0, 0)
      const loads = Array.from({ length: hours }, (_, i) => {
        const h = new Date(top.getTime() - (hours - 1 - i) * 3600000).getHours()
        return 0.2 + Math.max(0, Math.sin(((h - 6) / 24) * Math.PI * 2)) + Math.random() * 0.15
      })
      const sumLoad = loads.reduce((a, v) => a + v, 0)
      const Points = loads.map((l, i) => {
        const raw = Math.round((total * l) / sumLoad), up = Math.round(raw * 0.12)
        const conns = Math.round(l * 300)
        return { Time: new Date(top.getTime() - (hours - 1 - i) * 3600000).toISOString(), Up: up, Down: raw - up, Raw: raw, Billed: 0, Conns: conns, DialFails: Math.round(conns * 0.01), AvgDialMs: 20 + Math.round(Math.random() * 20) }
      })
      return { Points, Rules: rs.sort((a, b) => b.Raw - a.Raw) }
    },
    ListNodeStatus: () => nodes.map((n, i) => {
      if (i === 4) return { NodeId: n.id, Status: 'unknown' }
      if (i === 1) return { NodeId: n.id, Status: 'unknown', LastReportAt: iso(-90000) }
      if (i === 3) return { NodeId: n.id, Status: 'offline', LastReportAt: iso(-26 * 60000), CPUs: 2 }
      return { NodeId: n.id, Status: 'online', LastReportAt: iso(-20000), AgentUptime: 86400 * (i + 2) + 7200, CPUs: 2 + i * 2, CPUPercent: [23.4, 0, 78.2][i], Load1: [0.41, 0, 2.7][i], MemTotal: 2 * GB * (i + 1), MemUsed: 1.1 * GB * (i + 1), RxRate: [6.2e6, 0, 1.8e7][i], TxRate: [5.9e6, 0, 1.7e7][i], ActiveConns: [42, 0, 131][i], UDPSessions: [6, 0, 0][i], Goroutines: 180 + i * 40 }
    }),
  },
  // 运维 Agent（spec 0027）：模拟事实采集、模型推理、人工审批、执行与复核状态机
  assistant: {
    ListAssistantSkills: () => ({ Rules: ['diagnose', 'traffic'], Fleet: ['fleet'] }),
    StartRun: (b) => startMockAssistantRun(b),
    GetRun: (b) => getMockAssistantRun(b),
    DecideRun: (b) => decideMockAssistantRun(b),
    CancelRun: (b) => cancelMockAssistantRun(b),
  },
}

const assistantRuns = new Map()
const assistantByReq = new Map()
function pushAssistantEvent(run, state, kind, text, evidence = null) {
  run.State = state
  run.Version += 1
  run.Events.push({ Seq: run.Version, AtUnix: Math.floor(Date.now() / 1000), Kind: kind, Text: text, Evidence: evidence })
}
function snapshotAssistantRun(run, after = 0) {
  return {
    RunID: run.RunID,
    RuleID: run.RuleID,
    State: run.State,
    Version: run.Version,
    Events: run.Events.filter((e) => e.Seq > after),
    HasMore: false,
    Proposal: run.State === 'waiting' ? run.Proposal : null,
  }
}
function startMockAssistantRun(b) {
  const reqKey = String(b.RequestID || '')
  if (reqKey && assistantByReq.has(reqKey)) return snapshotAssistantRun(assistantByReq.get(reqKey), 0)
  const fleet = b.Mode === 'fleet' && b.RuleID === 0
  const rule = fleet ? { id: 0 } : rules.find((r) => r.id === b.RuleID)
  if (!rule) throw new Error('任务或规则不可用')
  const mode = b.Mode || 'diagnose'
  const modeLabels = { fleet: '只读巡检', diagnose: '仅诊断', pause: '申请暂停', resume: '申请恢复' }
  const run = {
    RunID: crypto.randomUUID(),
    RuleID: rule.id,
    Mode: mode,
    State: 'queued',
    Version: 1,
    Proposal: null,
    Timers: [],
    Events: [{ Seq: 1, AtUnix: Math.floor(Date.now() / 1000), Kind: 'queued', Text: `已提交规则诊断 · ${modeLabels[mode] || mode}`, Evidence: null }],
  }
  assistantRuns.set(run.RunID, run)
  if (reqKey) assistantByReq.set(reqKey, run)
  const schedule = (ms, fn) => {
    const id = setTimeout(() => {
      if (['cancelled', 'rejected', 'expired', 'failed', 'done', 'uncertain'].includes(run.State)) return
      fn()
    }, ms)
    run.Timers.push(id)
  }
  if (fleet) {
    schedule(300, () => pushAssistantEvent(run, 'running', 'plan', 'fleet · nodes → drops'))
    schedule(650, () => pushAssistantEvent(run, 'running', 'fleet_nodes', '示例节点 6 个，其中 1 个离线'))
    schedule(900, () => pushAssistantEvent(run, 'running', 'fleet_drops', '示例规则 #1 流量下降 60%'))
    schedule(1200, () => pushAssistantEvent(run, 'running', 'analysis', '建议先核对节点上报，再检查规则 #1 的入口与连接情况。', [3, 4]))
    schedule(1400, () => pushAssistantEvent(run, 'done', 'done', '只读巡检完成'))
    return snapshotAssistantRun(run, 0)
  }
  const routeText = rule.chainId ? '隧道' : '直连'
  const ruleText = rule.paused ? `控制面已暂停，重新注册时不会下发 · ${routeText}` : `控制面记录为运行中 · ${routeText}`
  const trafficText = rule.paused
    ? '最近 24 个小时桶（含本小时）无流量样本'
    : '最近 24 个小时桶（含本小时）原始流量 1489203200 字节，连接 1248 次，拨号失败 3 次'
  schedule(250, () => pushAssistantEvent(run, 'running', 'running', '开始核对规则与上报数据'))
  schedule(500, () => pushAssistantEvent(run, 'running', 'rule', ruleText))
  schedule(750, () => pushAssistantEvent(run, 'running', 'node', '入口节点 online，最近完整上报距今 18 秒'))
  schedule(1000, () => pushAssistantEvent(run, 'running', 'traffic', trafficText))
  schedule(1250, () => pushAssistantEvent(run, 'running', 'model', '正在分析观测结果'))
  schedule(1650, () => {
    const analysisText = rule.paused
      ? '【事实】入口节点在线且上报正常，但控制面已将该规则标记为暂停，最近 24 小时无流量样本。\n【推断】规则处于暂停状态足以解释当前无法接入和无流量的现象。\n【未知项】未直接探测客户端到入口端口的端到端连通性。\n【下一步】如需恢复转发，请确认下方恢复方案。'
      : '【事实】控制面显示该规则正在运行，入口节点在线（18 秒前完成完整上报），近 24 小时有持续连接与极低拨号失败率。\n【推断】转发链路与入口节点当前处于健康工作状态，未见控制面侧异常。\n【未知项】未验证远端目标业务层应用状态。\n【下一步】如仍需下线维护，可通过「申请暂停」生成审批方案。'
    pushAssistantEvent(run, 'running', 'analysis', analysisText, [3, 4, 5])
    if (mode === 'diagnose') {
      pushAssistantEvent(run, 'done', 'done', '诊断完成，未执行变更')
      return
    }
    if (Boolean(rule.paused) === (mode === 'pause')) {
      pushAssistantEvent(run, 'done', 'done', '已处于目标状态，无需变更')
      return
    }
    const expiresUnix = Math.floor(Date.now() / 1000) + 300
    run.Proposal = {
      ProposalID: crypto.randomUUID(),
      RuleID: rule.id,
      Action: mode,
      OwnerID: rule.userId || 1,
      Port: rule.listenPort,
      Before: rule.paused ? '已暂停' : '运行中',
      After: mode === 'pause' ? '已暂停' : '运行中',
      Impact: mode === 'pause' ? '将关闭监听端口，现有连接可能中断' : '将重新开放监听端口，可能产生计费流量',
      ExpiresUnix: expiresUnix,
    }
    pushAssistantEvent(run, 'waiting', 'waiting', `等待确认 · ${run.Proposal.Before} → ${run.Proposal.After} · 端口 ${rule.listenPort}`)
  })
  return snapshotAssistantRun(run, 0)
}
function getMockAssistantRun(b) {
  const run = assistantRuns.get(b.RunID)
  if (!run) throw new Error('任务或规则不可用')
  return snapshotAssistantRun(run, b.After || 0)
}
function decideMockAssistantRun(b) {
  const run = assistantRuns.get(b.RunID)
  if (!run || !run.Proposal || run.Proposal.ProposalID !== b.ProposalID) throw new Error('任务状态已变化，请刷新')
  if (run.State === 'waiting') {
    if (b.Decision === 'reject') {
      pushAssistantEvent(run, 'rejected', 'rejected', '已拒绝变更')
    } else if (b.Decision === 'approve') {
      const p = run.Proposal
      pushAssistantEvent(run, 'approved', 'approved', `用户已确认 · ${p.Before} → ${p.After}`)
      setTimeout(() => {
        if (run.State !== 'approved') return
        pushAssistantEvent(run, 'executing', 'executing', `开始执行 ${p.Action} · ${crypto.randomUUID().slice(0, 8)}`)
        const rule = rules.find((r) => r.id === run.RuleID)
        if (rule) rule.paused = p.Action === 'pause'
        setTimeout(() => {
          pushAssistantEvent(run, 'verifying', 'verifying', '控制面调用成功，正在复核')
          setTimeout(() => {
            const msg = p.Action === 'pause'
              ? '已记录暂停，节点监听状态未独立验证 · 入口节点 online，最近完整上报距今 12 秒'
              : '控制面显示运行中，端到端连通性待验证 · 入口节点 online，最近完整上报距今 12 秒'
            pushAssistantEvent(run, 'done', 'done', msg)
          }, 450)
        }, 450)
      }, 350)
    }
  }
  return snapshotAssistantRun(run, 0)
}
function cancelMockAssistantRun(b) {
  const run = assistantRuns.get(b.RunID)
  if (!run) throw new Error('任务或规则不可用')
  if (!['queued', 'running', 'waiting', 'approved'].includes(run.State)) throw new Error('任务状态已变化，请刷新')
  run.Timers.forEach((id) => clearTimeout(id))
  pushAssistantEvent(run, 'cancelled', 'cancelled', '用户已取消任务')
  return snapshotAssistantRun(run, 0)
}

/* ---------- 流量统计（spec 0011 / 0015）：按小时确定性生成，同一小时多次请求结果一致 ---------- */
const HOUR = 3600000
const rnd = (t, k = 0) => { const x = Math.sin((t / HOUR) * 12.9898 + k * 78.233) * 43758.5453; return x - Math.floor(x) }
const DELETED_SHARE = 0.08 // 已删除规则的流量（记在入口 1 上）
const ruleShare = (r) => (r.traffic / rules.reduce((s, x) => s + x.traffic, 0)) * (1 - DELETED_SHARE)
function trafficSeries(b) {
  const top = new Date(); top.setMinutes(0, 0, 0)
  const limit = top.getTime() + HOUR
  let start, n
  if (b.From || b.To) {
    if (!b.From || b.From < 0 || b.To < 0 || (b.To && b.To <= b.From)) throw new Error('查询时间段不合法')
    start = Math.floor((b.From * 1000) / HOUR) * HOUR
    const end = Math.min(b.To ? Math.ceil((b.To * 1000) / HOUR) * HOUR : limit, limit)
    n = Math.max(0, (end - start) / HOUR)
    if (n > 90 * 24) throw new Error('查询范围不能超过 90 天')
  } else {
    n = Math.min(b.Hours || 24, 744)
    start = top.getTime() - (n - 1) * HOUR
  }
  // 入口 / 全部 = 各规则逐点相加（+ 已删除规则），与按规则汇总严格一致
  const parts = b.RuleId
    ? rules.filter((r) => r.id === b.RuleId).map((r) => [ruleShare(r), r.id])
    : [...rules.filter((r) => !b.NodeId || r.nodeId === b.NodeId).map((r) => [ruleShare(r), r.id]), ...(!b.NodeId || b.NodeId === 1 ? [[DELETED_SHARE, 0]] : [])]
  return Array.from({ length: n }, (_, i) => {
    const t = start + i * HOUR
    const p = { Time: new Date(t).toISOString(), Up: 0, Down: 0, Raw: 0, Billed: 0, Conns: 0, DialFails: 0, AvgDialMs: 18 + Math.round(rnd(t, 3) * 30) }
    for (const [share, k] of parts) {
      const q = hourTraffic(t, share, k)
      for (const f of ['Up', 'Down', 'Raw', 'Billed', 'Conns', 'DialFails']) p[f] += q[f]
    }
    return p
  })
}
/** 某个规则（份额 share）在整点 t 的流量 */
function hourTraffic(t, share, k) {
  const MB = 1024 ** 2
  const h = new Date(t).getHours()
  const day = t - h * HOUR
  const load = (0.25 + 0.75 * Math.max(0, Math.sin(((h - 6) / 24) * Math.PI * 2)) + rnd(t, k) * 0.15) * (0.7 + 0.6 * rnd(day, 1)) * share
  const up = Math.round(load * 180 * MB), down = Math.round(load * 1400 * MB)
  const legacy = (t / HOUR) % 9 === 4 ? Math.round(120 * MB * share) : 0
  const conns = Math.round(load * 900 + rnd(t, k + 2) * 12)
  return { Up: up, Down: down, Raw: up + down + legacy, Billed: Math.round((up + down + legacy) * 1.3), Conns: conns, DialFails: Math.round(conns * (h === 3 ? 0.09 : 0.006)) }
}

// 节点实时状态流（spec 0016）：节点 1、3 的 agent 在线（约 0.8 秒后首次推送，之后每 2 秒），其余节点给上报数据。
// MOCK_STREAM=off 时返回 404，模拟旧控制面（前端退回上报数据）。
function streamNodeStatus(req, res, url) {
  if (process.env.MOCK_STREAM === 'off') return err(res, 'not found', 404)
  const ids = (url.searchParams.get('ids') || '').split(',').map(Number).filter(Boolean)
  const reported = new Map(handlers.stats.ListNodeStatus().map((s) => [s.NodeId, s]))
  const liveIds = ids.filter((id) => id === 1 || id === 3)
  res.writeHead(200, { 'Content-Type': 'text/event-stream', 'Cache-Control': 'no-cache', 'X-Accel-Buffering': 'no' })
  res.write(': ok\n\n')
  const send = (vo) => res.write(`event: status\ndata: ${JSON.stringify(vo)}\n\n`)
  const sendReported = () => ids.filter((id) => !liveIds.includes(id)).forEach((id) =>
    send({ ...(reported.get(id) || { NodeId: id, Status: 'unknown' }), Source: 'report', LiveError: 'not-connected' }))
  const jitter = (v, r) => Math.max(0, v * (1 + (Math.random() - 0.5) * r))
  const sendLive = () => liveIds.forEach((id) => {
    const b = reported.get(id) || {}
    send({ ...b, Status: 'online', Source: 'live', LiveError: undefined, AgentVersion: id === 1 ? 'v1.3.0' : 'v1.3.0-rc1',
      AgentUptime: (b.AgentUptime || 0) + Math.round((Date.now() - now) / 1000),
      CPUPercent: Math.min(100, jitter(b.CPUPercent || 10, 0.6)), Load1: jitter(b.Load1 || 0.2, 0.3),
      RxRate: Math.round(jitter(b.RxRate || 1e5, 0.5)), TxRate: Math.round(jitter(b.TxRate || 1e5, 0.5)),
      ActiveConns: Math.round(jitter(b.ActiveConns || 3, 0.3)) })
  })
  sendReported()
  const first = setTimeout(sendLive, 800)
  const liveTimer = setInterval(sendLive, 2000)
  const reportTimer = setInterval(sendReported, 15000)
  req.on('close', () => { clearTimeout(first); clearInterval(liveTimer); clearInterval(reportTimer) })
}

const CAPTCHA = '<svg xmlns="http://www.w3.org/2000/svg" width="120" height="40"><rect width="120" height="40" fill="#f1f5f9"/><text x="60" y="27" font-family="monospace" font-size="22" text-anchor="middle" fill="#334155" letter-spacing="6">8K2M</text></svg>'

// 设置后登录页走 Turnstile（spec 0032），本地预览用官方测试站点密钥 1x00000000000000000000AA
const TURNSTILE_SITE_KEY = process.env.MOCK_TURNSTILE_SITE_KEY || ''

http.createServer(async (req, res) => {
  res.setHeader('Access-Control-Allow-Origin', '*')
  res.setHeader('Access-Control-Allow-Headers', 'Origin, Content-Type, Accept, Authorization')
  res.setHeader('Access-Control-Allow-Methods', 'GET, POST, PUT, PATCH, DELETE, OPTIONS')
  res.setHeader('Access-Control-Expose-Headers', 'Content-Length, X-Captcha-Id')
  if (req.method === 'OPTIONS') { res.writeHead(204); return res.end() }
  const url = new URL(req.url, 'http://x')
  let body = ''
  for await (const c of req) body += c
  const b = body ? JSON.parse(body) : {}
  const p = url.pathname
  if (p === '/auth/captcha') { res.writeHead(200, { 'Content-Type': 'image/svg+xml', 'X-Captcha-Id': 'mock-' + Date.now() }); return res.end(CAPTCHA) }
  if (p === '/auth/options') return ok(res, { turnstileSiteKey: TURNSTILE_SITE_KEY }, p)
  if (p === '/auth/login' && TURNSTILE_SITE_KEY && !b.turnstileToken) return err(res, '请先完成人机验证')
  if (p === '/auth/login' && !TURNSTILE_SITE_KEY && !b.captchaId) return err(res, '验证码不正确')
  if (p === '/auth/login') return b.username === 'admin' && b.password === '123456' ? ok(res, { accessToken: 'mock-token' }, p) : err(res, '账号或密码不正确')
  if (!req.headers.authorization) return err(res, '请求未携带token，无权限访问', 401)
  if (p === '/auth/logout') return ok(res, true, p)
  if (p.startsWith('/auth/current-role/switch/')) { currentRole = decodeURIComponent(p.split('/').pop()); return ok(res, { accessToken: 'mock-token' }, p) }
  if (p === '/user/detail') { const u = users[0]; return ok(res, { id: 1, username: u.username, enable: true, createTime: u.createTime, assistant: 'propose', profile: { id: 1, nickName: 'Admin', email: '', address: '', gender: 0, avatar: '' }, roles: u.roles, currentRole: roles.find((r) => r.code === currentRole) || roles[0] }, p) }
  if (p === '/user' && req.method === 'GET') return ok(res, { pageData: users.filter((u) => !url.searchParams.get('username') || u.username.includes(url.searchParams.get('username'))), total: users.length }, p)
  if (p === '/user' && req.method === 'POST') { users.push({ id: users.length + 1, username: b.username, enable: b.enable, createTime: iso(), roles: roles.filter((r) => b.roleIds.includes(r.id)), planId: b.planId || 0, expirationTime: b.planId ? afterPeriod(plans.find((x) => x.id === b.planId)?.period) : null, resetTrafficTime: b.planId ? afterPeriod(plans.find((x) => x.id === b.planId)?.period) : null, used: 0 }); return ok(res, '', p) }
  if (p.startsWith('/user') && req.method === 'PATCH') { const u = users.find((x) => x.id === b.id); if (u && b.enable !== undefined) u.enable = b.enable; return ok(res, null, p) }
  if (p.startsWith('/user/') && req.method === 'DELETE') return ok(res, null, p)
  if (p === '/role') return ok(res, roles, p)
  if (p === '/stream/node-status' && req.method === 'GET') return streamNodeStatus(req, res, url)
  const m = p.match(/^\/stander\/([\w-]+)$/)
  if (m) {
    if (m[1] === 'domain' && !isAdmin()) return err(res, 'permission deny')
    const h = handlers[m[1]]?.[url.searchParams.get('Action')]
    if (!h) return err(res, 'action not found')
    try { return ok(res, await h(b), p) } catch (e) { return err(res, String(e)) }
  }
  err(res, 'not found', 404)
}).listen(Number(process.env.MOCK_PORT) || 8123, () => console.log(`mock backend on :${Number(process.env.MOCK_PORT) || 8123}`))
