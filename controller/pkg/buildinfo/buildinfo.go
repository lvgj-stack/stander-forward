// Package buildinfo 保存构建信息，供控制面接口与 agent 注册上报使用（spec 0008）。
package buildinfo

// Version 是构建版本：release 为 tag，镜像为 sha-xxx，本地构建为 dev。
// 由 main 在启动时从 ldflags 注入的 main.version 赋值。
var Version = "dev"
