package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Mr-LvGJ/stander/pkg/nginx"
)

func writeFakeScript(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	return p
}

func writeTestHostCert(t *testing.T, certPath, keyPath, host string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(42),
		Subject:      pkix.Name{CommonName: host},
		DNSNames:     []string{host},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(30 * 24 * time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	priv, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: priv}), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestEdgeAgentLifecycleAndRollback(t *testing.T) {
	root := t.TempDir()
	confDir := filepath.Join(root, "conf.d")
	certDir := filepath.Join(root, "ssl")
	webroot := filepath.Join(root, "acme")
	stateDir := filepath.Join(root, "state")
	binDir := filepath.Join(root, "bin")
	if err := os.MkdirAll(binDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := InitCommon(confDir, certDir, webroot); err != nil {
		t.Fatal(err)
	}

	// Symlink inside confDir must be ignored by snapshot.
	secretFile := filepath.Join(root, "secret.conf")
	_ = os.WriteFile(secretFile, []byte("secret"), 0600)
	_ = os.Symlink(secretFile, filepath.Join(confDir, "zz-link.conf"))

	failFlag := filepath.Join(root, "fail-reload")
	fakeNginx := writeFakeScript(t, binDir, "nginx", `
for a in "$@"; do
  if [ "$a" = "-c" ]; then
    shift
    conf="$1"
    # Verify any referenced ssl_certificate exists inside scratch test
    grep -Eo 'ssl_certificate(_key)?[[:space:]]+[^;]+' "$conf" 2>/dev/null || true
    for f in $(dirname "$conf")/conf.d/*.conf; do
      for p in $(awk '/ssl_certificate/{gsub(/;/,"",$2); print $2}' "$f"); do
        if [ ! -f "$p" ]; then
          echo "nginx: [emerg] cannot load certificate \"$p\"" >&2
          exit 1
        fi
      done
    done
    exit 0
  fi
  shift
done
exit 0
`)
	fakeReload := writeFakeScript(t, binDir, "reload", `
if [ -f "`+failFlag+`" ]; then
  echo "reload refused" >&2
  exit 1
fi
exit 0
`)

	const token = "0123456789abcdef0123456789abcdef"
	// Weak token rejected
	if _, err := NewServer(Config{Token: "short"}); err == nil {
		t.Fatal("accepted weak token")
	}

	var issued []string
	srv, err := NewServer(Config{
		ConfDir:     confDir,
		CertDir:     certDir,
		AcmeWebroot: webroot,
		StateDir:    stateDir,
		Token:       token,
		NginxBin:    fakeNginx,
		ReloadCmd:   []string{fakeReload},
		IssueCert: func(_ context.Context, domain, certPath, keyPath, _ string) error {
			issued = append(issued, domain)
			writeTestHostCert(t, certPath, keyPath, domain)
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	doReq := func(method, path string, body any, auth string) *http.Response {
		t.Helper()
		var r io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			r = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, ts.URL+path, r)
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := ts.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}

	// Auth failure
	if res := doReq(http.MethodGet, "/v1/snapshot", nil, ""); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", res.StatusCode)
	}

	// Snapshot ignores symlink and returns InitCommon files
	res := doReq(http.MethodGet, "/v1/snapshot", nil, "Bearer "+token)
	var snap nginx.RemoteSnapshot
	if err := json.NewDecoder(res.Body).Decode(&snap); err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if _, hasLink := snap.Files["zz-link.conf"]; hasLink {
		t.Fatal("snapshot leaked symlink")
	}
	if _, ok := snap.Files["proxy_headers.inc"]; !ok {
		t.Fatal("missing InitCommon proxy_headers.inc")
	}

	// Preview check succeeds with dummy cert even before real cert exists!
	siteConf := `server {
    listen 443 ssl;
    server_name api.example.org;
    ssl_certificate ` + certDir + `/api.example.org.pem;
    ssl_certificate_key ` + certDir + `/api.example.org.key;
    location / {
        include ` + confDir + `/proxy_headers.inc;
        proxy_pass http://192.0.2.1:8080;
    }
}
`
	res = doReq(http.MethodPost, "/v1/check", nginx.RemoteChange{
		Version: snap.Version, Name: "zz-api.example.org.conf", Content: siteConf,
	}, "Bearer "+token)
	res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("preview check failed: %d", res.StatusCode)
	}

	// Reject non-zz filename / path traversal
	res = doReq(http.MethodPost, "/v1/check", nginx.RemoteChange{
		Version: snap.Version, Name: "../evil.conf", Content: siteConf,
	}, "Bearer "+token)
	res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for path traversal, got %d", res.StatusCode)
	}

	// Reject stale version
	res = doReq(http.MethodPost, "/v1/check", nginx.RemoteChange{
		Version: "stale", Name: "zz-api.example.org.conf", Content: siteConf,
	}, "Bearer "+token)
	res.Body.Close()
	if res.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 for stale version, got %d", res.StatusCode)
	}

	// Publish with EnsureCerts issues cert, writes file, reloads, returns new version
	res = doReq(http.MethodPost, "/v1/publish", nginx.RemoteChange{
		Version:     snap.Version,
		Name:        "zz-api.example.org.conf",
		Content:     siteConf,
		UserID:      7,
		EnsureCerts: []string{"api.example.org"},
	}, "Bearer "+token)
	var snap2 nginx.RemoteSnapshot
	if res.StatusCode != http.StatusOK || json.NewDecoder(res.Body).Decode(&snap2) != nil {
		t.Fatalf("publish failed: status=%d", res.StatusCode)
	}
	res.Body.Close()
	if len(issued) != 1 || issued[0] != "api.example.org" {
		t.Fatalf("issued=%v", issued)
	}
	if snap2.Version == snap.Version || snap2.Files["zz-api.example.org.conf"] != siteConf || snap2.Backup == nil || snap2.Backup.UserID != 7 {
		t.Fatalf("unexpected snap2: %+v", snap2)
	}

	// Simulate reload failure on update -> automatic rollback!
	_ = os.WriteFile(failFlag, []byte("1"), 0600)
	updatedConf := siteConf + "# updated\n"
	res = doReq(http.MethodPost, "/v1/publish", nginx.RemoteChange{
		Version: snap2.Version, Name: "zz-api.example.org.conf", Content: updatedConf, UserID: 7,
	}, "Bearer "+token)
	res.Body.Close()
	if res.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 on reload failure, got %d", res.StatusCode)
	}
	onDisk, _ := os.ReadFile(filepath.Join(confDir, "zz-api.example.org.conf"))
	if string(onDisk) != siteConf {
		t.Fatalf("rollback failed, on disk:\n%s", string(onDisk))
	}
	_ = os.Remove(failFlag)

	// Delete succeeds
	res = doReq(http.MethodPost, "/v1/publish", nginx.RemoteChange{
		Version: snap2.Version, Name: "zz-api.example.org.conf", Delete: true, UserID: 7,
	}, "Bearer "+token)
	var snap3 nginx.RemoteSnapshot
	if res.StatusCode != http.StatusOK || json.NewDecoder(res.Body).Decode(&snap3) != nil {
		t.Fatalf("delete failed: status=%d", res.StatusCode)
	}
	res.Body.Close()
	if _, exists := snap3.Files["zz-api.example.org.conf"]; exists {
		t.Fatal("deleted file still present")
	}
	if snap3.Backup == nil || !snap3.Backup.Existed || !strings.Contains(snap3.Backup.Content, "api.example.org") {
		t.Fatalf("missing backup after delete: %+v", snap3.Backup)
	}
}
