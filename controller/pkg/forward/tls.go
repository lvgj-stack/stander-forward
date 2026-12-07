package forward

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"sync/atomic"
)

// RelayTLS 是 relay+tls 隧道两端使用的 TLS 配置，由同一份证书生成（与内置 gost 使用的证书一致）。
type RelayTLS struct {
	Server *tls.Config
	Client *tls.Config
}

// ErrRelayTLSNotConfigured 表示没有可用的隧道证书（控制面未下发）。
var ErrRelayTLSNotConfigured = errors.New("relay tls is not configured")

var relayTLS atomic.Pointer[RelayTLS]

// NewRelayTLS 由 PEM 构造隧道 TLS 配置，语义与 gost 一致：
//   - 配置了 CA：服务端要求客户端出示该 CA 签发的证书（mTLS），客户端只信任该 CA；
//   - 未配置 CA：服务端不校验客户端，客户端用系统根证书校验服务端。
//
// 客户端都会带上证书，并按 serverName 校验服务端证书。
func NewRelayTLS(certPEM, keyPEM, caPEM []byte, serverName string) (*RelayTLS, error) {
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, fmt.Errorf("load relay certificate: %w", err)
	}
	server := &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{cert},
	}
	client := &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{cert},
		ServerName:   serverName,
		// 会话恢复：再次连同一中转节点时跳过证书链校验与签名，降低握手 CPU 开销
		ClientSessionCache: tls.NewLRUClientSessionCache(256),
	}
	if len(caPEM) > 0 {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(caPEM) {
			return nil, errors.New("load relay ca: no certificate found")
		}
		server.ClientAuth = tls.RequireAndVerifyClientCert
		server.ClientCAs = pool
		client.RootCAs = pool
	}
	return &RelayTLS{Server: server, Client: client}, nil
}

// SetRelayTLS 设置之后创建的 TLS 中转服务 / 规则使用的配置，已创建的不受影响。
func SetRelayTLS(t *RelayTLS) { relayTLS.Store(t) }

// CurrentRelayTLS 返回当前隧道 TLS 配置，未设置时返回 ErrRelayTLSNotConfigured。
func CurrentRelayTLS() (*RelayTLS, error) {
	t := relayTLS.Load()
	if t == nil {
		return nil, ErrRelayTLSNotConfigured
	}
	return t, nil
}
