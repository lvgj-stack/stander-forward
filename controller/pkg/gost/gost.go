// Package gost 把 gost v3（github.com/go-gost/x）作为库嵌入 stander-agent 进程，
// 取代原来「单独部署 gost 二进制 + 通过 127.0.0.1:19123 的 HTTP API 下发配置 + HTTP observer 回调上报流量」的方式。
//
// 服务、链路的配置结构与 gost 的 API / 配置文件完全一致（x/config），
// 创建流程与 gost API 的 createService / createChain 相同：解析配置 -> 注册到 registry -> 启动服务。
package gost

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cloudwego/hertz/pkg/common/hlog"
	"github.com/go-gost/core/logger"
	"github.com/go-gost/x/config"
	"github.com/go-gost/x/config/parsing"
	chain_parser "github.com/go-gost/x/config/parsing/chain"
	service_parser "github.com/go-gost/x/config/parsing/service"
	xlogger "github.com/go-gost/x/logger"
	"github.com/go-gost/x/registry"
)

const (
	observerName = "obs-0"

	// 控制面没有下发证书时（旧版控制面）使用的本地证书，与旧版 gost 部署一致
	DefaultCertFile   = "/etc/gost/certFile.pem"
	DefaultKeyFile    = "/etc/gost/key.pem"
	DefaultServerName = "sf.byte.gs"
)

type Options struct {
	// gost 内部日志级别：trace / debug / info / warn / error
	LogLevel string
	// 规则端口的统计（agent 注入 forward.StatsOf），gost 服务的统计事件汇入这里，由 agent 统一上报
	Stats StatsFunc
}

// TLSFiles 是 relay+tls 隧道使用的证书文件。
type TLSFiles struct {
	CertFile string
	KeyFile  string
	// 非空时：作为客户端只信任该 CA；作为服务端要求对端出示该 CA 签发的证书（mTLS）。
	// 为空时：客户端用系统根证书校验服务端，服务端不校验客户端。
	CAFile     string
	ServerName string
}

var (
	initOnce sync.Once

	tlsMu    sync.RWMutex
	tlsFiles = TLSFiles{CertFile: DefaultCertFile, KeyFile: DefaultKeyFile, ServerName: DefaultServerName}

	// gost 服务把统计事件交给 observer 的周期；只是汇入进程内统计，真正上报由 agent 的上报器按 60 秒进行
	observerPeriod = 5 * time.Second

	observerInst *trafficObserver
)

// Init 初始化内置 gost 引擎，进程内只需调用一次。
func Init(o Options) error {
	var err error
	initOnce.Do(func() {
		err = doInit(o)
	})
	return err
}

func doInit(o Options) error {
	if o.LogLevel == "" {
		o.LogLevel = string(logger.WarnLevel)
	}

	// gost 内部组件都通过 logger.Default() 打日志，未设置时为 nil，必须先初始化
	logger.SetDefault(xlogger.NewLogger(
		xlogger.NameOption("gost"),
		xlogger.LevelOption(logger.LogLevel(o.LogLevel)),
	))

	// 与 gost 二进制启动时的行为一致：准备一个全局默认 TLS 证书，供未显式配置证书的 TLS 服务使用
	tlsCfg, err := parsing.BuildDefaultTLSConfig(nil)
	if err != nil {
		return fmt.Errorf("build default tls config: %w", err)
	}
	parsing.SetDefaultTLSConfig(tlsCfg)

	observerInst = newTrafficObserver(o.Stats)
	if err := registry.ObserverRegistry().Register(observerName, observerInst); err != nil {
		return fmt.Errorf("register observer: %w", err)
	}
	return nil
}

// SetTLS 设置之后创建的 relay+tls 服务 / 链路使用的证书，已创建的不受影响。
func SetTLS(t TLSFiles) {
	if t.ServerName == "" {
		t.ServerName = DefaultServerName
	}
	tlsMu.Lock()
	tlsFiles = t
	tlsMu.Unlock()
	hlog.Infof("[gost] relay tls: cert %s, serverName %s, mTLS %v", t.CertFile, t.ServerName, t.CAFile != "")
}

func currentTLS() TLSFiles {
	tlsMu.RLock()
	defer tlsMu.RUnlock()
	return tlsFiles
}

// WriteTLS 把控制面下发的证书（PEM）写入一个新建的私有临时目录，返回对应的文件路径。
// gost 的 TLS 配置只接受文件路径，所以需要落盘；每次启动重新写入，不复用旧文件。
func WriteTLS(cert, key, ca, serverName string) (TLSFiles, error) {
	dir, err := os.MkdirTemp("", "stander-relay-tls-")
	if err != nil {
		return TLSFiles{}, err
	}
	t := TLSFiles{
		CertFile:   filepath.Join(dir, "cert.pem"),
		KeyFile:    filepath.Join(dir, "key.pem"),
		ServerName: serverName,
	}
	files := map[string]string{t.CertFile: cert, t.KeyFile: key}
	if ca != "" {
		t.CAFile = filepath.Join(dir, "ca.pem")
		files[t.CAFile] = ca
	}
	for path, content := range files {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			_ = os.RemoveAll(dir)
			return TLSFiles{}, err
		}
	}
	return t, nil
}

// AddService 创建并启动一个 gost 服务，等价于 gost API 的 POST /config/services。
func AddService(cfg *config.ServiceConfig) error {
	name := strings.TrimSpace(cfg.Name)
	if name == "" {
		return errors.New("service name is required")
	}
	cfg.Name = name
	if registry.ServiceRegistry().IsRegistered(name) {
		return fmt.Errorf("service %s already exists", name)
	}

	// 所有服务统一开启流量统计，每个周期通过 observer 上报一次增量
	cfg.Observer = observerName
	if cfg.Metadata == nil {
		cfg.Metadata = map[string]any{}
	}
	cfg.Metadata[parsing.MDKeyEnableStats] = true
	cfg.Metadata[parsing.MDKeyObserverPeriod] = observerPeriod.String()
	cfg.Metadata[parsing.MDKeyObserverResetTraffic] = true

	hlog.Infof("[gost] add service: %s, addr: %s", name, cfg.Addr)
	svc, err := service_parser.ParseService(cfg)
	if err != nil {
		return fmt.Errorf("create service %s failed: %w", name, err)
	}
	if err := registry.ServiceRegistry().Register(name, svc); err != nil {
		_ = svc.Close()
		return fmt.Errorf("service %s already exists", name)
	}
	go func() {
		err := svc.Serve()
		// 通过 DeleteService 主动关闭时 Serve 也会返回错误，此时服务已从 registry 移除，不需要告警
		if err != nil && registry.ServiceRegistry().Get(name) == svc {
			hlog.Errorf("[gost] service %s stopped unexpectedly: %v", name, err)
		}
	}()
	return nil
}

// DeleteService 停止并删除服务，等价于 gost API 的 DELETE /config/services/{name}。
func DeleteService(name string) error {
	svc := registry.ServiceRegistry().Get(name)
	if svc == nil {
		return fmt.Errorf("service %s not found", name)
	}
	hlog.Infof("[gost] delete service: %s", name)
	registry.ServiceRegistry().Unregister(name)
	// 与 gost API 一致忽略 Close 的返回值：关闭监听时总会带出 use of closed network connection
	_ = svc.Close()
	if observerInst != nil {
		observerInst.forget(name)
	}
	return nil
}

// AddChain 创建转发链，等价于 gost API 的 POST /config/chains。
func AddChain(cfg *config.ChainConfig) error {
	name := strings.TrimSpace(cfg.Name)
	if name == "" {
		return errors.New("chain name is required")
	}
	cfg.Name = name
	if registry.ChainRegistry().IsRegistered(name) {
		return fmt.Errorf("chain %s already exists", name)
	}
	hlog.Infof("[gost] add chain: %s", name)
	c, err := chain_parser.ParseChain(cfg, logger.Default())
	if err != nil {
		return fmt.Errorf("create chain %s failed: %w", name, err)
	}
	if err := registry.ChainRegistry().Register(name, c); err != nil {
		return fmt.Errorf("chain %s already exists", name)
	}
	return nil
}

// ---- stander 的转发场景 ----

func tcpServiceName(port string) string   { return "tcp-" + port }
func udpServiceName(port string) string   { return "udp-" + port }
func chainServiceName(port string) string { return "chain-" + port }

// AddForwardRule 在 src 上同时监听 TCP 和 UDP，把流量转发到 raddr。
// relayAddr 非空时经由 relay+tls 隧道（对端是 AddRelayTLSServer 启动的服务）转发，否则直连 raddr。
func AddForwardRule(src, relayAddr, raddr string) error {
	ss := strings.Split(src, ":")
	port := ss[len(ss)-1]

	chainName := ""
	if relayAddr != "" {
		chainName = "chain-" + relayAddr
		if err := AddChain(relayTLSChain(chainName, relayAddr)); err != nil && !strings.Contains(err.Error(), "already exists") {
			return err
		}
	}

	keepalive := func(extra map[string]any) map[string]any {
		m := map[string]any{"ttl": "10s", "keepalive": true}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	target := []*config.ForwardNodeConfig{{Name: "target-" + raddr, Addr: raddr}}

	if err := AddService(&config.ServiceConfig{
		Name: tcpServiceName(port),
		Addr: src,
		Handler: &config.HandlerConfig{
			Type:     "tcp",
			Chain:    chainName,
			Metadata: keepalive(nil),
		},
		Listener: &config.ListenerConfig{
			Type:     "tcp",
			Metadata: keepalive(nil),
		},
		Forwarder: &config.ForwarderConfig{Nodes: target},
		Metadata:  keepalive(nil),
	}); err != nil {
		return err
	}

	if err := AddService(&config.ServiceConfig{
		Name: udpServiceName(port),
		Addr: src,
		Handler: &config.HandlerConfig{
			Type:     "udp",
			Chain:    chainName,
			Metadata: keepalive(nil),
		},
		Listener: &config.ListenerConfig{
			Type:     "udp",
			Metadata: keepalive(map[string]any{"relay": "udp", "readBufferSize": 4096}),
		},
		Forwarder: &config.ForwarderConfig{Nodes: target},
		Metadata:  keepalive(map[string]any{"relay": "udp"}),
	}); err != nil {
		// UDP 起不来时回滚 TCP，避免留下半个规则导致后续重试一直报 already exists
		_ = DeleteService(tcpServiceName(port))
		return err
	}
	return nil
}

// DeleteForwardRule 删除 AddForwardRule 创建的 TCP / UDP 服务。
func DeleteForwardRule(port int32) error {
	p := strconv.Itoa(int(port))
	errTCP := DeleteService(tcpServiceName(p))
	errUDP := DeleteService(udpServiceName(p))
	return errors.Join(errTCP, errUDP)
}

// AddRelayTLSServer 在 port 上启动 relay+tls 隧道服务端，供其它节点的 AddForwardRule 经由本节点中转。
func AddRelayTLSServer(port int32) error {
	p := strconv.Itoa(int(port))
	t := currentTLS()
	return AddService(&config.ServiceConfig{
		Name:    chainServiceName(p),
		Addr:    ":" + p,
		Handler: &config.HandlerConfig{Type: "relay"},
		Listener: &config.ListenerConfig{
			Type: "tls",
			TLS: &config.TLSConfig{
				CertFile: t.CertFile,
				KeyFile:  t.KeyFile,
				// 配置了 CA 时要求客户端出示同一 CA 签发的证书，避免 relay 端口被任意客户端当代理使用
				CAFile:     t.CAFile,
				Secure:     true,
				ServerName: t.ServerName,
			},
		},
	})
}

// DeleteRelayTLSServer 删除 AddRelayTLSServer 启动的服务。
func DeleteRelayTLSServer(port int32) error {
	return DeleteService(chainServiceName(strconv.Itoa(int(port))))
}

func relayTLSChain(name, relayAddr string) *config.ChainConfig {
	t := currentTLS()
	return &config.ChainConfig{
		Name: name,
		Hops: []*config.HopConfig{{
			Name: "hop-" + relayAddr,
			Nodes: []*config.NodeConfig{{
				Name:      "node-" + relayAddr,
				Addr:      relayAddr,
				Connector: &config.ConnectorConfig{Type: "relay"},
				Dialer: &config.DialerConfig{
					Type: "tls",
					TLS: &config.TLSConfig{
						CertFile:   t.CertFile,
						KeyFile:    t.KeyFile,
						CAFile:     t.CAFile,
						Secure:     true,
						ServerName: t.ServerName,
					},
				},
			}},
		}},
	}
}
