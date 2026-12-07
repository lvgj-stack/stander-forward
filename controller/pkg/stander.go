package pkg

import (
	"context"
	"fmt"
	"time"

	"github.com/cloudwego/hertz/pkg/common/hlog"

	"github.com/Mr-LvGJ/stander/pkg/buildinfo"
	"github.com/Mr-LvGJ/stander/pkg/client"
	"github.com/Mr-LvGJ/stander/pkg/config"
	"github.com/Mr-LvGJ/stander/pkg/forward"
	"github.com/Mr-LvGJ/stander/pkg/gost"
	"github.com/Mr-LvGJ/stander/pkg/manager"
	"github.com/Mr-LvGJ/stander/pkg/model"
	"github.com/Mr-LvGJ/stander/pkg/relaytls"
	"github.com/Mr-LvGJ/stander/pkg/server"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
	"github.com/Mr-LvGJ/stander/pkg/service/resp"
	"github.com/Mr-LvGJ/stander/pkg/utils"
)

func RunController(c *config.Config) {
	model.InitMysql(c.Database)
	if err := model.Migrate(model.GetDb()); err != nil {
		// 缺列只影响节点版本展示：查询用 SELECT *，注册时写版本失败会被忽略
		hlog.Errorf("[model] migrate failed, agent version will not be recorded: %v", err)
	}
	if err := relaytls.Init(context.Background(), c.RelayTLS, model.GetDb()); err != nil {
		// 隧道证书不可用不影响控制面其它功能：不下发证书，agent 会退回使用本地证书文件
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
	// 原生转发（pkg/forward）的流量上报；gost 模式下的 gost 服务由 gost 的 observer 上报
	forward.StartTrafficReporter(trafficReportPeriod, reportTraffic(c.Agent))
	manager.InitAgent(initInfo)
	server.InitAgent(c)
}

// 流量上报周期，与内置 gost 的 observer 周期一致
const trafficReportPeriod = 60 * time.Second

func reportTraffic(a *config.Agent) func(port int32, traffic int64) error {
	return func(port int32, traffic int64) error {
		_, err := client.Call[resp.ReportNetworkTrafficResp](a.ControllerAddr, "data", "ReportNetworkTraffic", a.NodeKey,
			&req.ReportNetworkTrafficReq{Port: port, Traffic: traffic})
		return err
	}
}

// initGost 初始化内置 gost 引擎，流量统计直接上报到控制面。
func initGost(a *config.Agent) error {
	return gost.Init(gost.Options{
		LogLevel: a.GostLogLevel,
		Reporter: reportTraffic(a),
	})
}

// applyRelayTLS 设置 relay+tls 隧道证书（原生转发与内置 gost 共用）：优先使用控制面下发的证书，
// 控制面是旧版本（没有下发）时退回本地证书文件（--gost-cert-file 等，默认沿用旧版 /etc/gost）。
// 原生转发拿不到证书时只记录告警：TLS 规则 / 中转链会返回错误，TCP 不受影响。
func applyRelayTLS(a *config.Agent, t *resp.RelayTLSVO) error {
	if t != nil && t.Cert != "" && t.Key != "" {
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

	hlog.Warnf("controller did not provide relay tls, fallback to local files: %s", a.GostCertFile)
	if rt, err := forward.LoadRelayTLSFiles(a.GostCertFile, a.GostKeyFile, a.GostCAFile, gost.DefaultServerName); err != nil {
		hlog.Warnf("[forward] load local relay tls failed, tls relay unavailable: %v", err)
	} else {
		forward.SetRelayTLS(rt)
	}
	if a.EnableGost {
		gost.SetTLS(gost.TLSFiles{
			CertFile:   a.GostCertFile,
			KeyFile:    a.GostKeyFile,
			CAFile:     a.GostCAFile,
			ServerName: gost.DefaultServerName,
		})
	}
	return nil
}
