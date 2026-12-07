package server

import (
	"context"
	"time"

	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/common/hlog"
	"github.com/hertz-contrib/logger/accesslog"

	"github.com/Mr-LvGJ/stander/pkg/agentlink"
	"github.com/Mr-LvGJ/stander/pkg/api"
	"github.com/Mr-LvGJ/stander/pkg/config"
	"github.com/Mr-LvGJ/stander/pkg/service"
)

func newHertz(c *config.Config) *server.Hertz {
	h := server.Default(server.WithHostPorts(":" + c.Server.Port))
	if location, err := time.LoadLocation("Asia/Shanghai"); err == nil {
		h.Use(accesslog.New(accesslog.WithTimeZoneLocation(location)))
	} else {
		h.Use(accesslog.New())
	}
	hlog.SetLevel(hlog.Level(c.Server.LogLevel))
	return h
}

func InitController(c *config.Config) {
	h := newHertz(c)
	agentlink.PrepareEngine(h.Engine) // agent 常驻 WebSocket（spec 0016）
	service.Setup(context.Background())
	api.InitControllerRoute(h)
	api.InitConsoleRoute(h)
	h.Spin()
}

func InitAgent(c *config.Config) {
	h := newHertz(c)
	api.InitAgentRoute(h)
	h.Spin()
}
