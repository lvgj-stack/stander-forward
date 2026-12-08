package manager

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cloudwego/hertz/pkg/common/hlog"
	"gorm.io/gorm"

	"github.com/Mr-LvGJ/stander/pkg/client"
	"github.com/Mr-LvGJ/stander/pkg/common"
	"github.com/Mr-LvGJ/stander/pkg/config"
	"github.com/Mr-LvGJ/stander/pkg/forward"
	"github.com/Mr-LvGJ/stander/pkg/gost"
	"github.com/Mr-LvGJ/stander/pkg/model/dal"
	"github.com/Mr-LvGJ/stander/pkg/model/entity"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
	"github.com/Mr-LvGJ/stander/pkg/service/resp"
	"github.com/Mr-LvGJ/stander/pkg/utils"
)

type Manager struct{}

var mgr = &Manager{}

func Init() (*Manager, error) {
	ctx := context.TODO()
	chains, err := dal.Q.Chain.WithContext(ctx).Find()
	if err != nil {
		return nil, err
	}
	wg1 := sync.WaitGroup{}
	for _, chain := range chains {
		hlog.Infof("init chain: %v", chain)
		wg1.Add(1)
		node, err := dal.Q.Node.WithContext(ctx).Where(dal.Node.ID.Eq(chain.NodeID)).First()
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
		tNode := node
		tChain := chain
		go func(node *entity.Node, chain *entity.Chain) {
			for {
				r := &req.AddChainReq{
					Port:      *chain.Port,
					ChainType: *chain.Protocol,
				}
				_, err = client.DoRequest(fmt.Sprintf("%s:%d", node.ManagerIP, *node.Port), "chain", "AddChain", *node.Key, r)
				if err != nil {
					if strings.Contains(err.Error(), "address already in use") ||
						strings.Contains(err.Error(), "already exists") {
						hlog.Infof("CHAIN agent port already in use, begin to delete port: %s", *chain.Port)
						dr := &req.DelChainReq{
							Port: *chain.Port,
						}
						_, _ = client.DoRequest(fmt.Sprintf("%s:%d", node.ManagerIP, *node.Port), "chain", "DeleteChain", *node.Key, dr)
					}
					hlog.Error(err)
					time.Sleep(3 * time.Second)
					continue
				}
				break
			}
			wg1.Done()
		}(tNode, tChain)
	}
	wg1.Wait()
	rules, err := dal.Q.Rule.WithContext(ctx).Find()
	if err != nil {
		return nil, err
	}
	for _, rule := range rules {
		if rule.Paused { // 已暂停的规则不下发（spec 0021）
			continue
		}
		hlog.Infof("init rule: %v", rule)
		wg1.Add(1)
		node, err := dal.Q.Node.WithContext(ctx).Where(dal.Node.ID.Eq(*rule.NodeID)).First()
		if err != nil {
			return nil, err
		}
		chain, err := dal.Q.Chain.WithContext(ctx).Where(dal.Chain.ID.Eq(*rule.ChainID)).First()
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
		tNode := node
		tChain := chain
		tRule := rule
		go func() {
			for {
				chainAddr := ""
				if tChain != nil {
					chainAddr = utils.GenIpAndPort(*tChain.IP, *tChain.Port)
				}
				r := &req.AddRuleReq{
					ListenPort: *tRule.ListenPort,
					ChainAddr:  chainAddr,
					RemoteAddr: *tRule.RemoteAddr,
					ChainType:  *tRule.Protocol,
				}
				hlog.Infof("RULE add port: %d", *tRule.ListenPort)
				_, err = client.DoRequest(fmt.Sprintf("%s:%d", tNode.ManagerIP, *tNode.Port), "rule", "AddRule", *tNode.Key, r)
				if err != nil {
					if strings.Contains(err.Error(), "address already in use") ||
						strings.Contains(err.Error(), "already exists") {
						hlog.Infof("RULE agent port already in use, begin to delete port: %d", *tRule.ListenPort)
						dr := &req.DelRuleReq{
							Port: *tRule.ListenPort,
						}
						_, _ = client.DoRequest(fmt.Sprintf("%s:%d", node.ManagerIP, *node.Port), "rule", "DeleteRule", *node.Key, dr)
					}
					hlog.Error(err)
					time.Sleep(3 * time.Second)
					continue
				}
				break
			}
			wg1.Done()
		}()
	}
	wg1.Wait()

	return mgr, nil
}

func InitAgent(cfg *resp.RegisterNodeResp) {
	hlog.Infof("init agent: %d chains, %d rules", len(cfg.Chains), len(cfg.Rules))
	// 单条规则 / 中转链失败（端口被占、证书不可用等）只记录错误，不影响其它规则，也不让 agent 崩溃重启
	for _, chain := range cfg.Chains {
		_ = DelPort(chain.Port, ChainPortType)
		if err := AddChain(chain.Port, common.ConnectorType(chain.ChainType)); err != nil {
			hlog.Errorf("[InitAgent] add chain %d failed: %v", chain.Port, err)
		}
	}
	for _, rule := range cfg.Rules {
		if err := AddRule(config.GetAgentConfig().ListenIp+":"+strconv.Itoa(int(rule.ListenPort)), rule.ChainAddr, rule.RemoteAddr, common.ConnectorType(rule.ChainType)); err != nil {
			hlog.Errorf("[InitAgent] add rule %d failed: %v", rule.ListenPort, err)
		}
	}
}

// 原生实现（pkg/forward）创建的服务，按端口登记，删除时一并关闭。
// gost 模式下只有 TCP 中转链走原生实现，其余由 pkg/gost 管理。
var native = struct {
	sync.Mutex
	ports map[int32][]io.Closer
}{ports: map[int32][]io.Closer{}}

func normalizeType(typ common.ConnectorType) (common.ConnectorType, error) {
	switch typ {
	case "", common.TCPConnector:
		return common.TCPConnector, nil
	case common.TLSConnector:
		return common.TLSConnector, nil
	}
	return "", fmt.Errorf("unsupported chain type %q", typ)
}

func portOf(addr string) (int32, error) {
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		return 0, err
	}
	port, err := strconv.ParseUint(p, 10, 16)
	if err != nil {
		return 0, fmt.Errorf("invalid port in %q", addr)
	}
	return int32(port), nil
}

// AddRule 在 src 上转发 TCP（以及开启 UDP 时的 UDP）到 raddr；chain 非空时经该中转节点的 relay 隧道（TLS 链为 relay+tls）。
func AddRule(src, chain, raddr string, typ common.ConnectorType) error {
	typ, err := normalizeType(typ)
	if err != nil {
		return err
	}
	if config.GetAgentConfig().EnableGost {
		if typ == common.TCPConnector {
			// TCP 类型规则直连目标，不经过中转链路
			return gost.AddForwardRule(src, "", raddr)
		}
		return gost.AddForwardRule(src, chain, raddr)
	}

	port, err := portOf(src)
	if err != nil {
		return err
	}
	var tlsCfg *tls.Config
	if chain != "" && typ == common.TLSConnector {
		t, err := forward.CurrentRelayTLS()
		if err != nil {
			return err
		}
		tlsCfg = t.Client
	}

	native.Lock()
	defer native.Unlock()
	if _, ok := native.ports[port]; ok {
		return fmt.Errorf("port %d already exists", port)
	}
	var (
		up      forward.Upstream = forward.Direct{}
		closers []io.Closer
	)
	if chain != "" {
		// 经同一中转节点的规则共用预建连接池；关闭顺序：先停服务，再释放连接池
		d := forward.NewRelayDialer(chain, tlsCfg)
		up = d
		defer func() {
			if closers == nil {
				_ = d.Close()
			}
		}()
	}
	tcp, err := forward.ListenTCP(src, up, raddr, forward.StatsOf(port))
	if err != nil {
		return err
	}
	services := []io.Closer{tcp}
	if config.GetAgentConfig().EnableUdp {
		udp, err := forward.ListenUDP(src, up, raddr, forward.StatsOf(port))
		if err != nil {
			// UDP 起不来时回滚 TCP，避免留下半个规则（与 gost 模式一致）
			_ = tcp.Close()
			return err
		}
		services = append(services, udp)
	}
	closers = services
	if d, ok := up.(io.Closer); ok {
		closers = append(closers, d)
	}
	native.ports[port] = closers
	return nil
}

// AddChain 在 port 上启动中转服务端（relay 协议；TLS 链为 relay+tls，TCP 链为明文并兼容旧版协议）。
func AddChain(port int32, typ common.ConnectorType) error {
	typ, err := normalizeType(typ)
	if err != nil {
		return err
	}
	if typ == common.TLSConnector && config.GetAgentConfig().EnableGost {
		return gost.AddRelayTLSServer(port)
	}

	var tlsCfg *tls.Config
	if typ == common.TLSConnector {
		t, err := forward.CurrentRelayTLS()
		if err != nil {
			return err
		}
		tlsCfg = t.Server
	}

	native.Lock()
	defer native.Unlock()
	if _, ok := native.ports[port]; ok {
		return fmt.Errorf("port %d already exists", port)
	}
	s, err := forward.ListenRelay(":"+strconv.Itoa(int(port)), tlsCfg)
	if err != nil {
		return err
	}
	native.ports[port] = []io.Closer{s}
	return nil
}

type PortType string

const (
	ServicePortType = "service"
	ChainPortType   = "chain"
)

// DelPort 删除端口上的规则 / 中转链：先查原生服务，没有再在 gost 模式下删 gost 服务。
// 原生端口不存在时与旧版一致返回 nil。
func DelPort(port int32, typ PortType) error {
	if closeNative(port) {
		return nil
	}
	if config.GetAgentConfig().EnableGost {
		if typ == ChainPortType {
			return gost.DeleteRelayTLSServer(port)
		}
		return gost.DeleteForwardRule(port)
	}
	hlog.Infof("port %d not found", port)
	return nil
}

func closeNative(port int32) bool {
	native.Lock()
	closers, ok := native.ports[port]
	delete(native.ports, port)
	native.Unlock()
	if !ok {
		return false
	}
	hlog.Infof("close port %d", port)
	for _, c := range closers {
		if err := c.Close(); err != nil {
			hlog.Warnf("close port %d: %v", port, err)
		}
	}
	return true
}

func (m *Manager) Shutdown() {
	native.Lock()
	ports := make([]int32, 0, len(native.ports))
	for p := range native.ports {
		ports = append(ports, p)
	}
	native.Unlock()
	for _, p := range ports {
		closeNative(p)
	}
}
