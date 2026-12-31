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
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	serviceAccount = "/var/run/secrets/kubernetes.io/serviceaccount/"
	backupKey      = "stander.io/nginx-previous"
	checkURL       = "http://127.0.0.1:18123/check"
)

var (
	resource = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*/[a-z0-9][a-z0-9.-]*$`)
	conflict = errors.New("入口配置已变更，请保留草稿并刷新后重新核对")
)

type Client struct {
	api    string
	http   *http.Client
	token  string
	policy Policy
	check  func(context.Context, map[string]string) error
}

func csv(key string) []string {
	return strings.FieldsFunc(os.Getenv(key), func(r rune) bool { return r == ',' || r == ' ' || r == '\n' })
}

func InCluster() (*Client, error) {
	id := os.Getenv("STANDER_NGINX_CONFIGMAP")
	if id == "" {
		return &Client{}, nil
	}
	// The legacy /api/v1 route accepts role headers when its shared token is
	// absent. Never grant that compatibility mode access to an ingress.
	if strings.TrimSpace(os.Getenv("STANDER_INTERNAL_TOKEN")) == "" {
		return nil, errors.New("接入 Nginx 前请先设置 STANDER_INTERNAL_TOKEN")
	}
	if !resource.MatchString(id) {
		return nil, errors.New("STANDER_NGINX_CONFIGMAP 应为命名空间/名称")
	}
	namespace, name, _ := strings.Cut(id, "/")
	ca, err := os.ReadFile(serviceAccount + "ca.crt")
	roots := x509.NewCertPool()
	if err != nil || !roots.AppendCertsFromPEM(ca) {
		return nil, errors.New("无法加载集群 CA")
	}
	// Read the current projected token on each action so rotation needs no restart.
	token, err := os.ReadFile(serviceAccount + "token")
	if err != nil || len(token) == 0 {
		return nil, errors.New("无法读取入口管理凭据")
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}, DisableKeepAlives: true}
	return &Client{
		api:    "https://kubernetes.default.svc/api/v1/namespaces/" + namespace + "/configmaps/" + name,
		http:   &http.Client{Transport: transport, Timeout: 5 * time.Second, CheckRedirect: noRedirect},
		token:  strings.TrimSpace(string(token)),
		policy: Policy{Domains: csv("STANDER_NGINX_DOMAINS"), Targets: csv("STANDER_NGINX_TARGETS")},
		check:  checkNginx,
	}, nil
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

type configMap struct {
	Metadata struct {
		Version     string            `json:"resourceVersion"`
		Annotations map[string]string `json:"annotations"`
	} `json:"metadata"`
	Data       map[string]string `json:"data"`
	BinaryData map[string]string `json:"binaryData"`
}

func (c *Client) request(ctx context.Context, method string, body []byte) (*configMap, error) {
	r, err := http.NewRequestWithContext(ctx, method, c.api, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	r.Header.Set("Authorization", "Bearer "+c.token)
	if method == http.MethodPatch {
		r.Header.Set("Content-Type", "application/merge-patch+json")
	}
	res, err := c.http.Do(r)
	if err != nil {
		return nil, errors.New("无法连接集群，请刷新核对入口版本")
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusConflict:
		return nil, conflict
	case http.StatusForbidden, http.StatusUnauthorized:
		return nil, errors.New("没有访问入口 ConfigMap 的权限")
	default:
		return nil, fmt.Errorf("入口 ConfigMap 请求失败（HTTP %d），请检查资源、大小限制和权限", res.StatusCode)
	}
	var cm configMap
	if json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&cm) != nil || cm.Metadata.Version == "" || cm.Data == nil {
		return nil, errors.New("无法读取入口配置，请刷新核对版本")
	}
	if len(cm.BinaryData) > 0 {
		return nil, errors.New("入口 ConfigMap 含二进制文件，请单独挂载")
	}
	return &cm, nil
}

type File struct {
	Name     string   `json:"name"`
	Content  string   `json:"content"`
	Hosts    []string `json:"hosts"`
	Editable bool     `json:"editable"`
}

type Backup struct {
	Name    string    `json:"name"`
	Content string    `json:"content"`
	Existed bool      `json:"existed"`
	UserID  int32     `json:"userId"`
	Time    time.Time `json:"time"`
}

type Snapshot struct {
	Version  string
	Files    []File
	Domains  []string
	Targets  []string
	Previous *Backup
	Writable bool
}

func (c *Client) snapshot(cm *configMap) *Snapshot {
	s := &Snapshot{Version: cm.Metadata.Version, Files: []File{}, Domains: c.policy.Domains, Targets: c.policy.Targets, Writable: c.policy.writable()}
	var backup Backup
	if json.Unmarshal([]byte(cm.Metadata.Annotations[backupKey]), &backup) == nil && siteFile.MatchString(backup.Name) {
		s.Previous = &backup
	}
	for name, content := range cm.Data {
		if !configFile.MatchString(name) {
			continue
		}
		file := File{Name: name, Content: content, Editable: s.Writable && siteFile.MatchString(name) && !IsRuleFile(name), Hosts: []string{}}
		for _, match := range names.FindAllStringSubmatch(content, -1) {
			for _, host := range strings.Fields(match[1]) {
				if host != "_" && !slices.Contains(file.Hosts, host) {
					file.Hosts = append(file.Hosts, host)
				}
			}
		}
		s.Files = append(s.Files, file)
	}
	slices.SortFunc(s.Files, func(a, b File) int {
		if a.Editable != b.Editable {
			if a.Editable {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return s
}

func (c *Client) List(ctx context.Context) (*Snapshot, error) {
	if c.api == "" {
		return &Snapshot{}, nil
	}
	cm, err := c.request(ctx, http.MethodGet, nil)
	if err != nil {
		return nil, err
	}
	return c.snapshot(cm), nil
}

type Change struct {
	Version string `json:"Version,required"`
	Name    string `json:"Name,required"`
	Content string `json:"Content"`
	Delete  bool   `json:"Delete"`
}

// Apply always builds and tests the full candidate, even after a successful preview.
func (c *Client) Apply(ctx context.Context, r Change, userID int32, publish bool) (*Snapshot, error) {
	if IsRuleFile(r.Name) {
		return nil, errors.New("此文件由转发规则维护，请从规则管理域名绑定")
	}
	return c.apply(ctx, r, userID, publish)
}

func (c *Client) apply(ctx context.Context, r Change, userID int32, publish bool) (*Snapshot, error) {
	if !c.policy.writable() || !siteFile.MatchString(r.Name) {
		return nil, errors.New("该配置不可编辑，仅允许管理 zz-*.conf 站点文件")
	}
	if !r.Delete {
		if err := c.policy.validate(r.Content); err != nil {
			return nil, err
		}
	} else if r.Content != "" {
		return nil, errors.New("移除站点文件不能附带内容")
	}
	cm, err := c.request(ctx, http.MethodGet, nil)
	if err != nil {
		return nil, err
	}
	if cm.Metadata.Version != r.Version {
		return nil, conflict
	}
	old, exists := cm.Data[r.Name]
	var value any
	if r.Delete {
		if !exists {
			return nil, conflict
		}
		delete(cm.Data, r.Name)
	} else {
		if publish && old == r.Content {
			return nil, errors.New("文件内容没有变化")
		}
		value = r.Content
		cm.Data[r.Name] = r.Content
	}
	if err := c.check(ctx, cm.Data); err != nil {
		return nil, err
	}
	if !publish {
		return nil, nil
	}

	// Merge just the changed key and its backup. The apiserver rejects stale
	// resourceVersions, including a concurrent write during nginx -t.
	backup, _ := json.Marshal(Backup{Name: r.Name, Content: old, Existed: exists, UserID: userID, Time: time.Now().UTC()})
	body, _ := json.Marshal(map[string]any{
		"metadata": map[string]any{"resourceVersion": r.Version, "annotations": map[string]string{backupKey: string(backup)}},
		"data":     map[string]any{r.Name: value},
	})
	updated, err := c.request(ctx, http.MethodPatch, body)
	if err != nil {
		return nil, err
	}
	return c.snapshot(updated), nil
}

var checker = &http.Client{Transport: &http.Transport{}, Timeout: 16 * time.Second, CheckRedirect: noRedirect}

func checkNginx(ctx context.Context, files map[string]string) error {
	data, _ := json.Marshal(files)
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, checkURL, bytes.NewReader(data))
	if err != nil {
		return err
	}
	r.Header.Set("Content-Type", "application/json")
	res, err := checker.Do(r)
	if err != nil {
		return errors.New("无法完成 nginx -t，请检查本地校验容器")
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusNoContent:
		return nil
	case http.StatusUnprocessableEntity:
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 2048))
		return fmt.Errorf("nginx -t 未通过：%s", strings.TrimSpace(string(msg)))
	default:
		return errors.New("Nginx 校验服务暂不可用，请稍后重试")
	}
}
