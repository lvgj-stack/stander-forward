package config

import (
	"errors"
	"io/fs"
	"log"

	"github.com/joho/godotenv"
)

// Init 加载 .env（可选）。文件不存在时直接使用进程环境变量，
// 容器 / K8s 部署通过环境变量注入 Mysql、JWT_SIGNING_KEY 等配置。
func Init() {
	if err := godotenv.Load(".env"); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			log.Println(".env not found, using process environment")
			return
		}
		log.Fatal("Error loading .env file: ", err)
	}
}
