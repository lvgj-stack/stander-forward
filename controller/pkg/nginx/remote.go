package nginx

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// RemoteSnapshot is the wire format exchanged with stander edge-agent.
type RemoteSnapshot struct {
	Version string            `json:"version"`
	Files   map[string]string `json:"files"`
	Backup  *Backup           `json:"backup,omitempty"`
}

// RemoteChange is the wire payload sent to edge-agent /v1/check and /v1/publish.
type RemoteChange struct {
	Version     string   `json:"version"`
	Name        string   `json:"name"`
	Content     string   `json:"content,omitempty"`
	Delete      bool     `json:"delete,omitempty"`
	UserID      int32    `json:"userId,omitempty"`
	EnsureCerts []string `json:"ensureCerts,omitempty"`
}

type remoteStore struct {
	endpoint string
	token    string
	http     *http.Client
}

func newRemoteStore(endpoint, token, caFile string) (*remoteStore, error) {
	u, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("远端边缘 endpoint 必须为有效的 http:// 或 https:// 地址")
	}
	token = strings.TrimSpace(token)
	if len(token) < 16 {
		return nil, errors.New("远端边缘认证令牌缺失或长度不足（至少 16 位）")
	}
	transport := &http.Transport{DisableKeepAlives: true}
	if u.Scheme == "https" {
		tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
		if strings.TrimSpace(caFile) != "" {
			pemData, err := os.ReadFile(strings.TrimSpace(caFile))
			if err != nil {
				return nil, fmt.Errorf("无法读取远端边缘 CA 证书：%w", err)
			}
			pool := x509.NewCertPool()
			if !pool.AppendCertsFromPEM(pemData) {
				return nil, errors.New("远端边缘 CA 证书格式无效")
			}
			tlsCfg.RootCAs = pool
		}
		transport.TLSClientConfig = tlsCfg
	}
	base := strings.TrimRight(u.String(), "/")
	return &remoteStore{
		endpoint: base,
		token:    token,
		http:     &http.Client{Transport: transport, Timeout: 90 * time.Second, CheckRedirect: noRedirect},
	}, nil
}

func (r *remoteStore) do(ctx context.Context, method, path string, payload any, timeout time.Duration) (*http.Response, error) {
	var body io.Reader
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(data)
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	req, err := http.NewRequestWithContext(cctx, method, r.endpoint+path, body)
	if err != nil {
		cancel()
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+r.token)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := r.http.Do(req)
	if err != nil {
		cancel()
		return nil, errors.New("无法连接远端边缘节点，请检查 edge-agent 服务和网络")
	}
	// Wrap body so cancel runs when body closes.
	res.Body = cancelReadCloser{ReadCloser: res.Body, cancel: cancel}
	return res, nil
}

type cancelReadCloser struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c cancelReadCloser) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()
	return err
}

func (r *remoteStore) decodeSnapshot(body io.Reader) (*rawState, error) {
	var snap RemoteSnapshot
	if json.NewDecoder(io.LimitReader(body, 8<<20)).Decode(&snap) != nil || snap.Version == "" || snap.Files == nil {
		return nil, errors.New("远端边缘返回的配置快照无效")
	}
	st := &rawState{Version: snap.Version, Files: snap.Files}
	if snap.Backup != nil && siteFile.MatchString(snap.Backup.Name) {
		st.Backup = snap.Backup
	}
	return st, nil
}

func (r *remoteStore) get(ctx context.Context) (*rawState, error) {
	res, err := r.do(ctx, http.MethodGet, "/v1/snapshot", nil, 10*time.Second)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
		return r.decodeSnapshot(res.Body)
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, errors.New("远端边缘认证失败，请检查边缘令牌")
	default:
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 512))
		return nil, fmt.Errorf("读取远端边缘配置失败（HTTP %d）：%s", res.StatusCode, strings.TrimSpace(string(msg)))
	}
}

func (r *remoteStore) check(ctx context.Context, version, name, content string, del bool, _ map[string]string) error {
	res, err := r.do(ctx, http.MethodPost, "/v1/check", RemoteChange{
		Version: version, Name: name, Content: content, Delete: del,
	}, 20*time.Second)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusNoContent:
		return nil
	case http.StatusConflict:
		return conflict
	case http.StatusUnauthorized, http.StatusForbidden:
		return errors.New("远端边缘认证失败，请检查边缘令牌")
	case http.StatusUnprocessableEntity:
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 2048))
		return fmt.Errorf("nginx -t 未通过：%s", strings.TrimSpace(string(msg)))
	default:
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 512))
		return fmt.Errorf("远端边缘校验失败（HTTP %d）：%s", res.StatusCode, strings.TrimSpace(string(msg)))
	}
}

func (r *remoteStore) publish(ctx context.Context, version, name, content string, del bool, _ map[string]string, ensureCerts []string, userID int32) (*rawState, error) {
	res, err := r.do(ctx, http.MethodPost, "/v1/publish", RemoteChange{
		Version: version, Name: name, Content: content, Delete: del, UserID: userID, EnsureCerts: ensureCerts,
	}, 90*time.Second)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
		return r.decodeSnapshot(res.Body)
	case http.StatusConflict:
		return nil, conflict
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, errors.New("远端边缘认证失败，请检查边缘令牌")
	case http.StatusUnprocessableEntity:
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 2048))
		return nil, fmt.Errorf("远端边缘发布失败：%s", strings.TrimSpace(string(msg)))
	default:
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 512))
		return nil, fmt.Errorf("远端边缘发布失败（HTTP %d）：%s", res.StatusCode, strings.TrimSpace(string(msg)))
	}
}
