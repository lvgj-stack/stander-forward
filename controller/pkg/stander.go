package pkg

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/cloudwego/hertz/pkg/common/hlog"

	"github.com/Mr-LvGJ/stander/pkg/agentlink"
	"github.com/Mr-LvGJ/stander/pkg/buildinfo"
	"github.com/Mr-LvGJ/stander/pkg/client"
	"github.com/Mr-LvGJ/stander/pkg/config"
	"github.com/Mr-LvGJ/stander/pkg/forward"
	"github.com/Mr-LvGJ/stander/pkg/gost"
	"github.com/Mr-LvGJ/stander/pkg/manager"
	"github.com/Mr-LvGJ/stander/pkg/model"
	"github.com/Mr-LvGJ/stander/pkg/relaytls"
	"github.com/Mr-LvGJ/stander/pkg/rpc"
	"github.com/Mr-LvGJ/stander/pkg/server"
	"github.com/Mr-LvGJ/stander/pkg/service"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
	"github.com/Mr-LvGJ/stander/pkg/service/resp"
	"github.com/Mr-LvGJ/stander/pkg/sysinfo"
	"github.com/Mr-LvGJ/stander/pkg/utils"
)

func RunController(c *config.Config) {
	model.InitMysql(c.Database)
	added, err := model.Migrate(model.GetDb())
	if err != nil {
		// 缺列不阻止启动（查询用 SELECT *）：缺 agent_version 只影响节点版本展示（注册时写版本失败会被忽略）；
		// 缺 period_used 时套餐用量不计量、周期不顺延，流量统计照常落库（spec 0013）
		hlog.Errorf("[model] migrate failed: %v", err)
	}
	service.ConfigurePlanUsage(model.HasPeriodUsed(model.GetDb()), slices.Contains(added, model.ColPeriodUsed))
	schema, err := model.EnsureStatsTables(model.GetDb())
	if err != nil {
		// 建表失败只影响统计落库：ReportStats 会失败，agent 会保留批次重试；
		// 只是缺 exit_node_id 列时统计照常落库，按机器的流量查询不可用（spec 0017）
		hlog.Errorf("[model] %v", err)
	}
	service.ConfigureNodeTraffic(schema.ExitNodeReady, schema.ExitNodeAdded)
	if err := model.EnsureNodeExitTables(model.GetDb()); err != nil {
		// 建表失败不阻止启动：配置 / 查看可选出口报错；没有表就没有配置，规则侧按不限制处理（spec 0020）
		hlog.Errorf("[model] %v", err)
	}
	if err := model.EnsureDomainTable(model.GetDb()); err != nil {
		hlog.Errorf("[model] create domains table failed: %v", err)
	}
	if err := model.EnsureRuleDomains(model.GetDb()); err != nil {
		hlog.Errorf("[model] create rule_domains table failed: %v", err)
	}
	if err := relaytls.Init(context.Background(), c.RelayTLS, model.GetDb()); err != nil {
		// 隧道证书不可用不影响控制面其它功能：不下发证书，agent 上的 TLS 规则 / 中转链不可用
		hlog.Errorf("[relaytls] init failed, relay tls will not be provided to agents: %v", err)
	}
	if c.EnableRelay {
		go func() {
			mgr, err := manager.Init()
			if err != nil {
				panic(err)
			}
			defer mgr.Shutdown()
		}()
	}
	service.StartAssistant()
	server.InitController(c)
}

func RunAgent(c *config.Config) {
	req := &req.RegisterNodeReq{}
	req.Port = 8123
	req.Ipv4 = utils.GetOutBoundIPv4()
	if utils.IsPrivateIP(req.Ipv4) {
		req.Ipv4 = utils.GetOutBoundIPv4V2()
	}
	req.Ipv6 = utils.GetOutBoundIPv6()
	req.IP = req.Ipv4
	req.PreferIpv6 = c.Agent.PreferIpv6
	req.WantRelayTLS = true
	req.AgentVersion = buildinfo.Version

	if c.Agent.Port != 0 {
		req.Port = c.Agent.Port
	}
	if c.Agent.IP != "" {
		req.IP = c.Agent.IP
		req.Ipv4 = c.Agent.IP
	}
	if c.Agent.IPv6 != "" {
		req.Ipv6 = c.Agent.IPv6
	}
	if req.PreferIpv6 {
		req.IP = req.Ipv6
	}

	req.ManagerIp = req.IP
	if c.Agent.ManagerIp != "" {
		req.ManagerIp = c.Agent.ManagerIp
	}
	if c.Agent.EnableGost {
		if err := initGost(c.Agent); err != nil {
			panic(err)
		}
	}
	initInfo, err := client.Call[resp.RegisterNodeResp](c.Agent.ControllerAddr, "node", "RegisterNode", c.Agent.NodeKey, req)
	if err != nil {
		panic(err)
	}
	// 响应里有隧道证书私钥，只打印摘要
	hlog.Infof("register node: %d chains, %d rules, relay tls provided: %v",
		len(initInfo.Chains), len(initInfo.Rules), initInfo.RelayTLS != nil)
	if err := applyRelayTLS(c.Agent, initInfo.RelayTLS); err != nil {
		panic(err)
	}
	// 原生转发与内置 gost 的统计都汇入 forward 的端口统计，由同一个上报器每周期批量上报（spec 0011）
	forward.StartStatsReporter(statsReportPeriod, reportStats(c.Agent), reportTraffic(c.Agent))
	startAgentLink(c.Agent)
	manager.InitAgent(initInfo)
	server.InitAgent(c)
}

// 统计上报周期，也是控制面判断节点在线的心跳周期
const statsReportPeriod = 60 * time.Second

var agentStartedAt = time.Now()

// startAgentLink 与控制面建立常驻 WebSocket（spec 0016）：有控制台在看本节点时按要求推送实时状态。
// 控制面不支持（旧版本 / 网关未放行）时客户端自己长间隔重试，不影响注册、规则与上报。
func startAgentLink(a *config.Agent) {
	u, err := agentlink.URL(a.ControllerAddr)
	if err != nil {
		hlog.Errorf("[agentlink] %v, live status disabled", err)
		return
	}
	cl := &agentlink.Client{URL: u, Key: a.NodeKey, Sample: liveStatus()}
	go cl.Run(context.Background())
}

// liveStatus 采集推给控制台的实时状态；与上报用的采集器相互独立，不影响 60 秒统计窗口。
func liveStatus() func() agentlink.Status {
	var live sysinfo.Live
	return func() agentlink.Status {
		s := live.Sample()
		active, udp := forward.PortGauges()
		return agentlink.Status{
			AgentVersion: buildinfo.Version, Uptime: int64(time.Since(agentStartedAt) / time.Second),
			CPUs: s.CPUs, CPUPercent: s.CPUPercent, Load1: s.Load1, MemTotal: s.MemTotal, MemUsed: s.MemUsed,
			RxRate: s.RxRate, TxRate: s.TxRate, ActiveConns: active, UDPSessions: udp, Goroutines: runtime.NumGoroutine(),
		}
	}
}

// reportStats 把一个批次连同节点运行指标上报给控制面；控制面没有 ReportStats（旧版本）时返回 ErrStatsUnsupported。
func reportStats(a *config.Agent) forward.StatsReportFunc {
	var sys sysinfo.Collector
	return func(b *forward.StatsBatch, age time.Duration) error {
		r := &req.ReportStatsReq{
			BatchID: b.ID,
			Age:     int64(age / time.Second),
			Period:  int64(statsReportPeriod / time.Second),
			Rules:   make([]req.RulePortStats, 0, len(b.Ports)),
		}
		for _, p := range b.Ports {
			r.Rules = append(r.Rules, req.RulePortStats{
				Port: p.Port, TCPUp: p.TCPUp, TCPDown: p.TCPDown, UDPUp: p.UDPUp, UDPDown: p.UDPDown,
				Conns: p.Conns, DialOK: p.DialOK, DialFails: p.DialFails, DialMillis: p.DialMillis,
				ActiveConns: p.ActiveConns, UDPSessions: p.UDPSessions,
			})
		}
		s := sys.Collect()
		r.Node = &req.NodeSysStats{
			Uptime: int64(time.Since(agentStartedAt) / time.Second), CPUs: s.CPUs, CPUPercent: s.CPUPercent, Load1: s.Load1,
			MemTotal: s.MemTotal, MemUsed: s.MemUsed, NetRx: s.NetRx, NetTx: s.NetTx, Goroutines: runtime.NumGoroutine(),
		}
		_, err := client.Call[resp.EmptyResp](a.ControllerAddr, "data", "ReportStats", a.NodeKey, r)
		if statsUnsupported(err) {
			return fmt.Errorf("%w: %v", forward.ErrStatsUnsupported, err)
		}
		return err
	}
}

// statsUnsupported 判断 ReportStats 是否不可用，此时 agent 退回按端口调用 ReportNetworkTraffic，避免计费卡住：
// 控制面是旧版本（action not found），或者控制面前面的网关 / 反向代理还没放行该接口（403 / 404）。
func statsUnsupported(err error) bool {
	if err == nil {
		return false
	}
	var se *client.StatusError
	if errors.As(err, &se) && (se.Code == http.StatusForbidden || se.Code == http.StatusNotFound) {
		return true
	}
	return strings.Contains(err.Error(), rpc.ErrActionNotFound.Error())
}

func reportTraffic(a *config.Agent) forward.LegacyReportFunc {
	return func(port int32, traffic int64) error {
		_, err := client.Call[resp.ReportNetworkTrafficResp](a.ControllerAddr, "data", "ReportNetworkTraffic", a.NodeKey,
			&req.ReportNetworkTrafficReq{Port: port, Traffic: traffic})
		return err
	}
}

// initGost 初始化内置 gost 引擎，gost 服务的统计汇入 forward 的端口统计，随批次一起上报。
func initGost(a *config.Agent) error {
	return gost.Init(gost.Options{
		LogLevel: a.GostLogLevel,
		Stats:    func(port int32) gost.PortStats { return forward.StatsOf(port) },
	})
}

// applyRelayTLS 设置控制面下发的 relay+tls 隧道证书（原生转发与内置 gost 共用）。
// 控制面没有下发时只记录告警：TLS 规则 / 中转链不可用（原生返回 relay tls is not configured），TCP 不受影响。
func applyRelayTLS(a *config.Agent, t *resp.RelayTLSVO) error {
	if t == nil || t.Cert == "" || t.Key == "" {
		hlog.Warnf("controller did not provide relay tls, tls relay unavailable")
		return nil
	}
	serverName := t.ServerName
	if serverName == "" {
		serverName = gost.DefaultServerName
	}
	if rt, err := forward.NewRelayTLS([]byte(t.Cert), []byte(t.Key), []byte(t.CA), serverName); err != nil {
		hlog.Errorf("[forward] invalid relay tls from controller, tls relay unavailable: %v", err)
	} else {
		forward.SetRelayTLS(rt)
		hlog.Infof("[forward] relay tls from controller, serverName %s, mTLS %v", serverName, t.CA != "")
	}
	if a.EnableGost {
		files, err := gost.WriteTLS(t.Cert, t.Key, t.CA, t.ServerName)
		if err != nil {
			return fmt.Errorf("write relay tls from controller: %w", err)
		}
		gost.SetTLS(files)
	}
	return nil
}
