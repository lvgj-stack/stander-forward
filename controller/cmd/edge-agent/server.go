package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Mr-LvGJ/stander/pkg/dns"
	"github.com/Mr-LvGJ/stander/pkg/nginx"
)

var (
	validConfigFile = regexp.MustCompile(`^[a-zA-Z0-9_-][a-zA-Z0-9_.-]*\.(conf|inc)$`)
	validSiteFile   = regexp.MustCompile(`^zz-[a-z0-9][a-z0-9.-]{0,119}\.conf$`)
	certLineRe      = regexp.MustCompile(`(?m)^([ \t]*ssl_certificate(?:_key)?[ \t]+)([^; \t\r\n]+)(;)`)
)

// Config holds runtime settings for stander edge-agent.
type Config struct {
	Listen            string
	ConfDir           string
	CertDir           string
	AcmeWebroot       string
	StateDir          string
	Token             string
	TLSCert           string
	TLSKey            string
	AllowInsecureHTTP bool
	NginxBin          string
	ReloadCmd         []string
	AcmeBin           string
	// IssueCert optionally overrides ACME issuance (primarily for tests or custom hooks).
	IssueCert func(ctx context.Context, domain, certPath, keyPath, webroot string) error
}

type Server struct {
	cfg Config
	mu  sync.Mutex
}

func NewServer(cfg Config) (*Server, error) {
	if len(strings.TrimSpace(cfg.Token)) < 32 {
		return nil, errors.New("edge-agent 认证令牌长度不能少于 32 字符")
	}
	if cfg.ConfDir == "" {
		cfg.ConfDir = "/etc/nginx/conf.d"
	}
	if cfg.CertDir == "" {
		cfg.CertDir = "/etc/nginx/ssl"
	}
	if cfg.AcmeWebroot == "" {
		cfg.AcmeWebroot = "/var/www/acme-challenge"
	}
	if cfg.StateDir == "" {
		cfg.StateDir = "/var/lib/stander-edge"
	}
	if cfg.NginxBin == "" {
		cfg.NginxBin = "/usr/sbin/nginx"
	}
	if len(cfg.ReloadCmd) == 0 {
		cfg.ReloadCmd = []string{cfg.NginxBin, "-s", "reload"}
	}
	if cfg.AcmeBin == "" {
		cfg.AcmeBin = "/root/.acme.sh/acme.sh"
	}
	for _, dir := range []string{cfg.ConfDir, cfg.StateDir} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return nil, fmt.Errorf("无法创建目录 %s: %w", dir, err)
		}
	}
	return &Server{cfg: cfg}, nil
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/health", s.auth(s.handleHealth))
	mux.HandleFunc("GET /v1/snapshot", s.auth(s.handleSnapshot))
	mux.HandleFunc("POST /v1/check", s.auth(s.handleCheck))
	mux.HandleFunc("POST /v1/publish", s.auth(s.handlePublish))
	return mux
}

func (s *Server) auth(next http.HandlerFunc) http.HandlerFunc {
	expected := []byte("Bearer " + s.cfg.Token)
	return func(w http.ResponseWriter, r *http.Request) {
		got := []byte(r.Header.Get("Authorization"))
		if subtle.ConstantTimeCompare(got, expected) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":          true,
		"confDir":     s.cfg.ConfDir,
		"certDir":     s.cfg.CertDir,
		"acmeWebroot": s.cfg.AcmeWebroot,
	})
}

func (s *Server) handleSnapshot(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	snap, err := s.readSnapshot()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(snap)
}

func (s *Server) handleCheck(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var req nginx.RemoteChange
	if err := decodeChange(r, &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	snap, err := s.readSnapshot()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if req.Version != snap.Version {
		http.Error(w, "version conflict", http.StatusConflict)
		return
	}
	candidate, err := applyCandidate(snap.Files, req, false)
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	if err := s.testCandidate(r.Context(), candidate, true); err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handlePublish(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var req nginx.RemoteChange
	if err := decodeChange(r, &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	snap, err := s.readSnapshot()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if req.Version != snap.Version {
		http.Error(w, "version conflict", http.StatusConflict)
		return
	}
	candidate, err := applyCandidate(snap.Files, req, true)
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}

	if !req.Delete {
		for _, host := range req.EnsureCerts {
			if err := s.ensureCert(r.Context(), host, snap.Files); err != nil {
				http.Error(w, fmt.Sprintf("证书签发失败（%s）：%v", host, err), http.StatusUnprocessableEntity)
				return
			}
		}
	}

	// Real validation against actual cert files before mutating live confDir.
	if err := s.testCandidate(r.Context(), candidate, false); err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}

	oldContent, existed := snap.Files[req.Name]
	targetPath := filepath.Join(s.cfg.ConfDir, req.Name)

	// Guard against symlink swap in confDir.
	if info, statErr := os.Lstat(targetPath); statErr == nil && !info.Mode().IsRegular() {
		http.Error(w, "目标文件不是普通文件", http.StatusUnprocessableEntity)
		return
	}

	if req.Delete {
		if err := os.Remove(targetPath); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	} else {
		if err := atomicWrite(targetPath, []byte(req.Content), 0644); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}

	if err := s.verifyAndReloadLive(r.Context()); err != nil {
		// Roll back live file automatically on reload failure.
		if existed {
			_ = atomicWrite(targetPath, []byte(oldContent), 0644)
		} else {
			_ = os.Remove(targetPath)
		}
		http.Error(w, fmt.Sprintf("重载 Nginx 失败，已自动回滚：%v", err), http.StatusUnprocessableEntity)
		return
	}

	backup := nginx.Backup{
		Name:    req.Name,
		Content: oldContent,
		Existed: existed,
		UserID:  req.UserID,
		Time:    time.Now().UTC(),
	}
	if b, err := json.Marshal(backup); err == nil {
		_ = atomicWrite(filepath.Join(s.cfg.StateDir, "previous.json"), b, 0600)
	}

	updated, err := s.readSnapshot()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(updated)
}

func decodeChange(r *http.Request, out *nginx.RemoteChange) error {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		return errors.New("content-type must be application/json")
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<20)).Decode(out); err != nil {
		return errors.New("invalid json payload")
	}
	if out.Version == "" || !validSiteFile.MatchString(out.Name) {
		return errors.New("仅允许操作 zz-*.conf 站点文件且必须提供 version")
	}
	if out.Delete && out.Content != "" {
		return errors.New("删除操作不能附带内容")
	}
	return nil
}

func applyCandidate(current map[string]string, req nginx.RemoteChange, publish bool) (map[string]string, error) {
	cand := make(map[string]string, len(current)+1)
	for k, v := range current {
		cand[k] = v
	}
	old, exists := current[req.Name]
	if req.Delete {
		if !exists {
			return nil, errors.New("目标站点文件不存在")
		}
		delete(cand, req.Name)
		return cand, nil
	}
	if publish && old == req.Content {
		return nil, errors.New("文件内容没有变化")
	}
	cand[req.Name] = req.Content
	return cand, nil
}

func (s *Server) readSnapshot() (*nginx.RemoteSnapshot, error) {
	entries, err := os.ReadDir(s.cfg.ConfDir)
	if err != nil {
		return nil, err
	}
	files := make(map[string]string)
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		name := e.Name()
		if !validConfigFile.MatchString(name) {
			continue
		}
		info, err := os.Lstat(filepath.Join(s.cfg.ConfDir, name))
		if err != nil {
			return nil, err
		}
		// Never follow symlinks inside confDir.
		if !info.Mode().IsRegular() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(s.cfg.ConfDir, name))
		if err != nil {
			return nil, err
		}
		files[name] = string(data)
		names = append(names, name)
	}
	slices.Sort(names)
	h := sha256.New()
	for _, name := range names {
		h.Write([]byte(name))
		h.Write([]byte{0})
		h.Write([]byte(files[name]))
		h.Write([]byte{0})
	}
	version := hex.EncodeToString(h.Sum(nil))[:16]

	var backup *nginx.Backup
	if raw, err := os.ReadFile(filepath.Join(s.cfg.StateDir, "previous.json")); err == nil {
		var b nginx.Backup
		if json.Unmarshal(raw, &b) == nil && validSiteFile.MatchString(b.Name) {
			backup = &b
		}
	}
	return &nginx.RemoteSnapshot{Version: version, Files: files, Backup: backup}, nil
}

func (s *Server) testCandidate(ctx context.Context, files map[string]string, allowDummyCert bool) error {
	scratch, err := os.MkdirTemp("", "stander-edge-check-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(scratch)

	confDir := filepath.Join(scratch, "conf.d")
	tlsDir := filepath.Join(scratch, "tls")
	if err := os.MkdirAll(confDir, 0700); err != nil {
		return err
	}
	if err := os.MkdirAll(tlsDir, 0700); err != nil {
		return err
	}

	var dummyCert, dummyKey string
	if allowDummyCert {
		dummyCert, dummyKey, err = writeSelfSigned(tlsDir)
		if err != nil {
			return err
		}
	}

	confPrefix := filepath.Clean(s.cfg.ConfDir) + "/"
	certPrefix := filepath.Clean(s.cfg.CertDir) + "/"
	for name, content := range files {
		if !validConfigFile.MatchString(name) {
			return fmt.Errorf("无效配置文件名 %s", name)
		}
		rewritten := strings.ReplaceAll(content, "include "+confPrefix, "include "+confDir+"/")
		if allowDummyCert {
			rewritten = certLineRe.ReplaceAllStringFunc(rewritten, func(line string) string {
				m := certLineRe.FindStringSubmatch(line)
				if len(m) != 4 {
					return line
				}
				p := m[2]
				if !strings.HasPrefix(p, certPrefix) {
					return line
				}
				if _, err := os.Stat(p); err == nil {
					return line
				}
				if strings.Contains(m[1], "_key") {
					return m[1] + dummyKey + m[3]
				}
				return m[1] + dummyCert + m[3]
			})
		}
		if err := os.WriteFile(filepath.Join(confDir, name), []byte(rewritten), 0600); err != nil {
			return err
		}
	}

	mainConf := fmt.Sprintf(`pid %s/nginx.pid;
error_log %s/error.log warn;
events { worker_connections 64; }
http {
    client_body_temp_path %s/body;
    proxy_temp_path %s/proxy;
    fastcgi_temp_path %s/fastcgi;
    uwsgi_temp_path %s/uwsgi;
    scgi_temp_path %s/scgi;
    include %s/*.conf;
}
`, scratch, scratch, scratch, scratch, scratch, scratch, scratch, confDir)
	mainPath := filepath.Join(scratch, "nginx.conf")
	if err := os.WriteFile(mainPath, []byte(mainConf), 0600); err != nil {
		return err
	}

	cctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, s.cfg.NginxBin, "-t", "-q", "-c", mainPath).CombinedOutput()
	if cctx.Err() != nil {
		return errors.New("nginx -t 执行超时")
	}
	return parseNginxTestOutput(out, err)
}

func (s *Server) verifyAndReloadLive(ctx context.Context) error {
	cctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, s.cfg.NginxBin, "-t", "-q").CombinedOutput()
	if err := parseNginxTestOutput(out, err); err != nil {
		return err
	}
	rctx, rcancel := context.WithTimeout(ctx, 15*time.Second)
	defer rcancel()
	cmd := exec.CommandContext(rctx, s.cfg.ReloadCmd[0], s.cfg.ReloadCmd[1:]...)
	if rout, rerr := cmd.CombinedOutput(); rerr != nil {
		return fmt.Errorf("%v: %s", rerr, strings.TrimSpace(string(rout)))
	}
	return nil
}

func parseNginxTestOutput(out []byte, err error) error {
	var issues []string
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, `nginx: [warn] the "user" directive makes sense only if the master process runs with super-user privileges`) {
			continue
		}
		issues = append(issues, line)
	}
	if err != nil || len(issues) > 0 {
		if len(issues) == 0 {
			return err
		}
		return errors.New(strings.Join(issues, "\n"))
	}
	return nil
}

func (s *Server) ensureCert(ctx context.Context, domain string, liveFiles map[string]string) error {
	norm, err := dns.DomainName(domain)
	if err != nil || norm != domain || strings.Contains(domain, "/") || strings.Contains(domain, "..") {
		return fmt.Errorf("无效证书域名 %q", domain)
	}
	certPath := filepath.Join(s.cfg.CertDir, domain+".pem")
	keyPath := filepath.Join(s.cfg.CertDir, domain+".key")
	if certValidFor(certPath, keyPath, domain, 7*24*time.Hour) {
		return nil
	}
	if err := os.MkdirAll(s.cfg.CertDir, 0755); err != nil {
		return err
	}
	if err := os.MkdirAll(s.cfg.AcmeWebroot, 0755); err != nil {
		return err
	}

	if s.cfg.IssueCert != nil {
		if err := s.cfg.IssueCert(ctx, domain, certPath, keyPath, s.cfg.AcmeWebroot); err != nil {
			return err
		}
	} else {
		// Temporarily expose HTTP-01 challenge for this domain if no live file serves it yet.
		cleanup, err := s.maybeStageHTTP01Bootstrap(ctx, domain, liveFiles)
		if err != nil {
			return err
		}
		defer cleanup()
		if err := s.runAcmeSh(ctx, domain, certPath, keyPath); err != nil {
			return err
		}
	}

	if err := os.Chmod(keyPath, 0600); err != nil {
		return err
	}
	if !certValidFor(certPath, keyPath, domain, 24*time.Hour) {
		return errors.New("签发后的证书校验失败或未覆盖该域名")
	}
	return nil
}

func (s *Server) maybeStageHTTP01Bootstrap(ctx context.Context, domain string, liveFiles map[string]string) (func(), error) {
	for _, content := range liveFiles {
		if strings.Contains(content, domain) && strings.Contains(content, ".well-known/acme-challenge") {
			return func() {}, nil
		}
	}
	sum := sha256.Sum256([]byte(domain))
	bootFile := filepath.Join(s.cfg.ConfDir, fmt.Sprintf("zz-stander-acme-%x.conf", sum[:6]))
	bootConf := fmt.Sprintf(`server {
    listen 80;
    server_name %s;

    location ^~ /.well-known/acme-challenge/ {
        root %s;
        default_type "text/plain";
    }
}
`, domain, filepath.Clean(s.cfg.AcmeWebroot))
	if err := atomicWrite(bootFile, []byte(bootConf), 0644); err != nil {
		return nil, err
	}
	cleanup := func() {
		_ = os.Remove(bootFile)
	}
	if err := s.verifyAndReloadLive(ctx); err != nil {
		cleanup()
		return nil, fmt.Errorf("ACME HTTP-01 临时配置加载失败：%w", err)
	}
	return cleanup, nil
}

func (s *Server) runAcmeSh(ctx context.Context, domain, certPath, keyPath string) error {
	cctx, cancel := context.WithTimeout(ctx, 75*time.Second)
	defer cancel()
	issue := exec.CommandContext(cctx, s.cfg.AcmeBin,
		"--issue", "--server", "letsencrypt",
		"-d", domain,
		"-w", s.cfg.AcmeWebroot,
		"--keylength", "ec-256",
	)
	if out, err := issue.CombinedOutput(); err != nil {
		// acme.sh returns exit code 2 when cert is already valid and skipped; proceed to install-cert.
		var ee *exec.ExitError
		if !errors.As(err, &ee) || ee.ExitCode() != 2 {
			return fmt.Errorf("acme.sh 签发失败：%s", strings.TrimSpace(string(out)))
		}
	}
	reloadStr := strings.Join(s.cfg.ReloadCmd, " ")
	install := exec.CommandContext(cctx, s.cfg.AcmeBin,
		"--install-cert", "-d", domain, "--ecc",
		"--key-file", keyPath,
		"--fullchain-file", certPath,
		"--reloadcmd", s.cfg.NginxBin+" -t && "+reloadStr,
	)
	if out, err := install.CombinedOutput(); err != nil {
		return fmt.Errorf("acme.sh 安装证书失败：%s", strings.TrimSpace(string(out)))
	}
	return nil
}

func certValidFor(certPath, keyPath, domain string, minRemaining time.Duration) bool {
	if _, err := os.Stat(keyPath); err != nil {
		return false
	}
	raw, err := os.ReadFile(certPath)
	if err != nil {
		return false
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		return false
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return false
	}
	if time.Until(cert.NotAfter) < minRemaining {
		return false
	}
	return cert.VerifyHostname(domain) == nil
}

func writeSelfSigned(dir string) (string, string, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", err
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "stander-edge-check"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().AddDate(1, 0, 0),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return "", "", err
	}
	priv, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return "", "", err
	}
	certPath := filepath.Join(dir, "dummy.pem")
	keyPath := filepath.Join(dir, "dummy.key")
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: priv}), 0600); err != nil {
		return "", "", err
	}
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil {
		return "", "", err
	}
	return certPath, keyPath, nil
}

func atomicWrite(target string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(target)
	tmp, err := os.CreateTemp(dir, ".stander-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, target); err != nil {
		return err
	}
	ok = true
	return nil
}
