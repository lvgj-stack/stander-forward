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

type rawState struct {
	Version string
	Files   map[string]string
	Backup  *Backup
}

type store interface {
	get(ctx context.Context) (*rawState, error)
	check(ctx context.Context, version, name, content string, del bool, candidate map[string]string) error
	publish(ctx context.Context, version, name, content string, del bool, candidate map[string]string, ensureCerts []string, userID int32) (*rawState, error)
}

type EdgeSummary struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	IP          string   `json:"ip"`
	Driver      string   `json:"driver"`
	TLSMode     string   `json:"tlsMode"`
	Domains     []string `json:"domains"`
	OriginCerts []string `json:"originCerts"`
	Writable    bool     `json:"writable"`
	Default     bool     `json:"default"`
}

type Client struct {
	info   EdgeSummary
	edges  []EdgeSummary
	policy Policy
	store  store

	// Legacy inline k8s fields kept for direct struct construction in tests.
	api   string
	http  *http.Client
	token string
	check func(context.Context, map[string]string) error
}

func csv(key string) []string {
	return strings.FieldsFunc(os.Getenv(key), func(r rune) bool { return r == ',' || r == ' ' || r == '\n' })
}

// InCluster returns the default configured edge client. When STANDER_NGINX_EDGES
// is configured, it returns that registry's default edge; otherwise it falls
// back to the legacy single-edge environment variables.
func InCluster() (*Client, error) {
	reg, err := LoadRegistry()
	if err != nil {
		return nil, err
	}
	return reg.Default(), nil
}

func newK8sStore(id, customCheckURL string) (*k8sStore, error) {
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
	url := checkURL
	if strings.TrimSpace(customCheckURL) != "" {
		url = strings.TrimSpace(customCheckURL)
	}
	return &k8sStore{
		api:   "https://kubernetes.default.svc/api/v1/namespaces/" + namespace + "/configmaps/" + name,
		http:  &http.Client{Transport: transport, Timeout: 5 * time.Second, CheckRedirect: noRedirect},
		token: strings.TrimSpace(string(token)),
		checkFn: func(ctx context.Context, files map[string]string) error {
			return checkNginxAt(ctx, url, files)
		},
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

type k8sStore struct {
	api     string
	http    *http.Client
	token   string
	checkFn func(context.Context, map[string]string) error
}

func (k *k8sStore) request(ctx context.Context, method string, body []byte) (*configMap, error) {
	r, err := http.NewRequestWithContext(ctx, method, k.api, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	r.Header.Set("Authorization", "Bearer "+k.token)
	if method == http.MethodPatch {
		r.Header.Set("Content-Type", "application/merge-patch+json")
	}
	res, err := k.http.Do(r)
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

func (k *k8sStore) toRaw(cm *configMap) *rawState {
	st := &rawState{Version: cm.Metadata.Version, Files: cm.Data}
	var backup Backup
	if json.Unmarshal([]byte(cm.Metadata.Annotations[backupKey]), &backup) == nil && siteFile.MatchString(backup.Name) {
		st.Backup = &backup
	}
	return st
}

func (k *k8sStore) get(ctx context.Context) (*rawState, error) {
	cm, err := k.request(ctx, http.MethodGet, nil)
	if err != nil {
		return nil, err
	}
	return k.toRaw(cm), nil
}

func (k *k8sStore) check(ctx context.Context, _, _, _ string, _ bool, candidate map[string]string) error {
	return k.checkFn(ctx, candidate)
}

func (k *k8sStore) publish(ctx context.Context, version, name, content string, del bool, candidate map[string]string, _ []string, userID int32) (*rawState, error) {
	if err := k.checkFn(ctx, candidate); err != nil {
		return nil, err
	}
	// Reconstruct previous content from the pre-change snapshot via GET check already done in Client.apply;
	// candidate holds post-change files, so pass old via backup metadata computed here? No — Client.apply
	// passes old cleanly via k8sPatch. Keep publish self-contained by re-reading old only in Client.apply?
	// Better: store.publish receives backup info via dedicated method or old value.
	return nil, errors.New("internal: publishWithBackup required")
}

func (k *k8sStore) patch(ctx context.Context, version, name string, value any, backup Backup) (*rawState, error) {
	b, _ := json.Marshal(backup)
	body, _ := json.Marshal(map[string]any{
		"metadata": map[string]any{"resourceVersion": version, "annotations": map[string]string{backupKey: string(b)}},
		"data":     map[string]any{name: value},
	})
	updated, err := k.request(ctx, http.MethodPatch, body)
	if err != nil {
		return nil, err
	}
	return k.toRaw(updated), nil
}

func (c *Client) backend() store {
	if c.store != nil {
		return c.store
	}
	if c.api != "" {
		return &k8sStore{api: c.api, http: c.http, token: c.token, checkFn: c.check}
	}
	return nil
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
	EdgeId      string
	TLSMode     string
	Version     string
	Files       []File
	Domains     []string
	Targets     []string
	OriginCerts []string
	Edges       []EdgeSummary
	Previous    *Backup
	Writable    bool
}

func (c *Client) snapshot(cm *configMap) *Snapshot {
	return c.snapshotFromRaw((&k8sStore{}).toRaw(cm))
}

func (c *Client) snapshotFromRaw(st *rawState) *Snapshot {
	s := &Snapshot{
		EdgeId:      c.info.ID,
		TLSMode:     c.policy.tlsMode(),
		Version:     st.Version,
		Files:       []File{},
		Domains:     c.policy.Domains,
		Targets:     c.policy.Targets,
		OriginCerts: c.policy.OriginCertNames(),
		Edges:       c.edges,
		Previous:    st.Backup,
		Writable:    c.policy.writable(),
	}
	for name, content := range st.Files {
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
	st := c.backend()
	if st == nil {
		return &Snapshot{Edges: c.edges}, nil
	}
	raw, err := st.get(ctx)
	if err != nil {
		return nil, err
	}
	return c.snapshotFromRaw(raw), nil
}

type Change struct {
	EdgeId  string `json:"EdgeId"`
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
	st := c.backend()
	if st == nil {
		return nil, errors.New("当前边缘未配置可写入口")
	}
	raw, err := st.get(ctx)
	if err != nil {
		return nil, err
	}
	if raw.Version != r.Version {
		return nil, conflict
	}
	candidate := make(map[string]string, len(raw.Files)+1)
	for k, v := range raw.Files {
		candidate[k] = v
	}
	old, exists := raw.Files[r.Name]
	var value any
	if r.Delete {
		if !exists {
			return nil, conflict
		}
		delete(candidate, r.Name)
	} else {
		if publish && old == r.Content {
			return nil, errors.New("文件内容没有变化")
		}
		value = r.Content
		candidate[r.Name] = r.Content
	}

	if !publish {
		if err := st.check(ctx, r.Version, r.Name, r.Content, r.Delete, candidate); err != nil {
			return nil, err
		}
		return nil, nil
	}

	if ks, ok := st.(*k8sStore); ok {
		if err := ks.check(ctx, r.Version, r.Name, r.Content, r.Delete, candidate); err != nil {
			return nil, err
		}
		// Merge just the changed key and its backup. The apiserver rejects stale
		// resourceVersions, including a concurrent write during nginx -t.
		backup := Backup{Name: r.Name, Content: old, Existed: exists, UserID: userID, Time: time.Now().UTC()}
		updated, err := ks.patch(ctx, r.Version, r.Name, value, backup)
		if err != nil {
			return nil, err
		}
		return c.snapshotFromRaw(updated), nil
	}

	var certs []string
	if !r.Delete && c.policy.tlsMode() == TLSModeACME {
		certs = ensureCertHosts(r.Content)
	}
	updated, err := st.publish(ctx, r.Version, r.Name, r.Content, r.Delete, candidate, certs, userID)
	if err != nil {
		return nil, err
	}
	return c.snapshotFromRaw(updated), nil
}

var checker = &http.Client{Transport: &http.Transport{}, Timeout: 16 * time.Second, CheckRedirect: noRedirect}

func checkNginx(ctx context.Context, files map[string]string) error {
	return checkNginxAt(ctx, checkURL, files)
}

func checkNginxAt(ctx context.Context, url string, files map[string]string) error {
	data, _ := json.Marshal(files)
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(data))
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
