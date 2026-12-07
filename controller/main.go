package main

import (
	"fmt"
	"log"
	"net/http"
	_ "net/http/pprof" // 匿名导入
	"strconv"

	"github.com/spf13/pflag"

	"github.com/Mr-LvGJ/stander/pkg"
	"github.com/Mr-LvGJ/stander/pkg/buildinfo"
	"github.com/Mr-LvGJ/stander/pkg/client"
	"github.com/Mr-LvGJ/stander/pkg/common"
	"github.com/Mr-LvGJ/stander/pkg/config"
	"github.com/Mr-LvGJ/stander/pkg/gost"
	"github.com/Mr-LvGJ/stander/pkg/tune"
)

// version 由构建时 -ldflags "-X main.version=…" 注入：release 为 tag，镜像为 sha-xxx。
var version = "dev"

var (
	showVersion    bool
	configPath     string
	controllerAddr string
	nodeKey        string
	ip             string
	ipv6           string
	managerIp      string
	port           int32
	logLevel       int
	preferIpv6     bool
	enableUdp      bool
	enableGost     bool
	gostCertFile   string
	gostKeyFile    string
	gostCAFile     string
	gostLogLevel   string
	listenIp       string
	gogc           int
	memoryLimit    int64
)

func init() {
	pflag.BoolVarP(&showVersion, "version", "", false, "打印版本并退出")
	pflag.StringVarP(&configPath, "config-path", "c", "stander.yaml", "define config path")
	pflag.StringVarP(&controllerAddr, "controller-addr", "a", "", "controller host:port，或 base URL（如 https://sf.byte.gs）")
	pflag.StringVarP(&nodeKey, "node-key", "k", "", "node specify key")
	pflag.StringVarP(&ip, "ip", "", "", "ip")
	pflag.StringVarP(&ipv6, "ipv6", "", "", "ipv6")
	pflag.StringVarP(&managerIp, "manager-ip", "", "", "控制节点下发规则的ip")
	pflag.StringVarP(&listenIp, "listen-ip", "", "", "listen ip")
	pflag.Int32VarP(&port, "port", "p", 18123, "http port")
	pflag.IntVarP(&logLevel, "log-level", "", 3, "log level")
	pflag.BoolVarP(&preferIpv6, "prefer-ipv6", "", false, "prefer ipv6")
	pflag.BoolVarP(&enableUdp, "enable-udp", "", true, "prefer ipv6")
	pflag.BoolVarP(&enableGost, "enable-gost", "", false, "使用内置 gost 引擎转发（无需再单独部署 gost）")
	pflag.StringVarP(&gostCertFile, "gost-cert-file", "", gost.DefaultCertFile, "控制面未下发证书时（旧版控制面）使用的本地 relay+tls 证书（原生转发与内置 gost 共用）")
	pflag.StringVarP(&gostKeyFile, "gost-key-file", "", gost.DefaultKeyFile, "控制面未下发证书时使用的本地 relay+tls 私钥（原生转发与内置 gost 共用）")
	pflag.StringVarP(&gostCAFile, "gost-ca-file", "", "", "控制面未下发证书时使用的 CA，留空使用系统根证书（原生转发与内置 gost 共用）")
	pflag.StringVarP(&gostLogLevel, "gost-log-level", "", "warn", "内置 gost 日志级别：trace/debug/info/warn/error")
	pflag.IntVarP(&gogc, "gogc", "", tune.DefaultGOGC, "agent 的 GC 百分比（调高可提升短连接吞吐）；0 表示不调整，沿用 GOGC 环境变量或 Go 默认 100")
	pflag.Int64VarP(&memoryLimit, "memory-limit", "", 0, "agent 的内存软上限（MiB）；0 自动取可用内存的 1/2，-1 不设置")
	pflag.Parse()
}

func main() {
	buildinfo.Version = version
	if showVersion {
		fmt.Println(version)
		return
	}
	c := &config.Config{
		Server: &config.Server{},
		Agent:  &config.Agent{},
	}
	go func() {
		if err := http.ListenAndServe(":48123", nil); err != nil {
			log.Println(err)
		}
	}()
	if controllerAddr != "" {
		if nodeKey == "" {
			panic("empty node key")
		}
		addr, err := client.NormalizeControllerAddr(controllerAddr)
		if err != nil {
			panic(err)
		}
		controllerAddr = addr
		c.Server.NodeRole = string(common.Agent)
		c.Server.Port = strconv.Itoa(int(port))
		c.Server.LogLevel = logLevel
		c.Agent.ControllerAddr = controllerAddr
		c.Agent.NodeKey = nodeKey
		c.Agent.IP = ip
		c.Agent.IPv6 = ipv6
		c.Agent.Port = port
		c.Agent.PreferIpv6 = preferIpv6
		c.Agent.EnableUdp = enableUdp
		c.Agent.EnableGost = enableGost
		c.Agent.GostCertFile = gostCertFile
		c.Agent.GostKeyFile = gostKeyFile
		c.Agent.GostCAFile = gostCAFile
		c.Agent.GostLogLevel = gostLogLevel
		c.Agent.ListenIp = listenIp
		c.Agent.ManagerIp = managerIp
		config.SetConfig(c)
		log.Printf("stander agent %s", version)
		tune.ApplyGC(tune.GCConfig{
			GOGC:           gogc,
			GOGCSet:        pflag.CommandLine.Changed("gogc"),
			MemoryLimitMiB: memoryLimit,
			MemoryLimitSet: pflag.CommandLine.Changed("memory-limit"),
		})
		pkg.RunAgent(c)
	} else {
		c = config.InitConfig(configPath)
		pkg.RunController(c)
	}
}
