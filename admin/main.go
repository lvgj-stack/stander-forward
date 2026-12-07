package main

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"

	"naive-admin-go/config"
	"naive-admin-go/db"
	"naive-admin-go/pkg/log"
	"naive-admin-go/router"
)

func main() {
	var Loc, _ = time.LoadLocation("Asia/Shanghai")
	time.Local = Loc
	log.InitLog()
	config.Init()
	app := gin.Default()
	app.Use(cors.New(corsConfig()))
	db.Init()
	router.Init(app)
	app.Run(fmt.Sprintf(":%s", os.Getenv("APP_PORT")))
}

// corsConfig 读取 CORS_ORIGINS（逗号分隔，如 "https://console.example.com,http://localhost:3200"）。
// 未设置或为 "*" 时允许任意来源。认证只用 Bearer token、验证码不依赖 cookie，因此无需 AllowCredentials。
func corsConfig() cors.Config {
	cfg := cors.Config{
		AllowMethods:  []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowHeaders:  []string{"Origin", "Content-Type", "Accept", "Authorization"},
		ExposeHeaders: []string{"Content-Length", "X-Captcha-Id"},
		MaxAge:        12 * time.Hour,
	}
	var origins []string
	for _, o := range strings.Split(os.Getenv("CORS_ORIGINS"), ",") {
		if o = strings.TrimSpace(o); o != "" {
			origins = append(origins, o)
		}
	}
	if len(origins) == 0 || (len(origins) == 1 && origins[0] == "*") {
		cfg.AllowAllOrigins = true
	} else {
		cfg.AllowOrigins = origins
	}
	return cfg
}
