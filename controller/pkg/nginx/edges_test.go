package nginx

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestRuleSitePresetsAndOptions(t *testing.T) {
	// Byte-for-byte compatibility check for standard preset on legacy wildcard edge.
	const wantLegacyHTTP = `# Managed by Stander rule 42. Change the domain binding on the rule.
server {
    listen 443 ssl;
    http2 on;
    server_name relay.example.org;

    location / {
        include /etc/nginx/conf.d/proxy_headers.inc;
        proxy_pass http://192.0.2.10:8080;
    }
}
`
	s := RuleSite{RuleID: 42, Name: "relay.example.org", Target: "192.0.2.10:8080", Mode: "http"}
	got, err := s.Config()
	if err != nil || got != wantLegacyHTTP {
		t.Fatalf("standard http mismatch:\ngot:\n%s\nwant:\n%s\nerr:%v", got, wantLegacyHTTP, err)
	}

	originCerts := map[string]OriginCert{
		"backend-selfsigned": {Path: "/etc/nginx/ssl/backend-origin.crt", Name: "203.0.113.91"},
	}

	for _, tlsMode := range []string{TLSModeWildcard, TLSModeACME} {
		for _, http2Mode := range []string{HTTP2Directive, HTTP2Listen, HTTP2Off} {
			pol := Policy{
				Domains:     []string{"example.org"},
				Targets:     []string{"app:9000"},
				TLSMode:     tlsMode,
				HTTP2Mode:   http2Mode,
				OriginCerts: originCerts,
				ruleTarget:  "192.0.2.10:3443",
			}
			for _, preset := range []string{"", PresetStandard, PresetStream, PresetAIGateway} {
				for _, mode := range []string{"http", "https"} {
					for _, oc := range []string{"", "backend-selfsigned"} {
						if oc != "" && mode != "https" {
							site := RuleSite{RuleID: 7, Name: "api.example.org", Target: "192.0.2.10:3443", Mode: mode, Preset: preset, OriginCert: oc}
							opts, err := pol.renderOptions(oc)
							if err != nil {
								t.Fatal(err)
							}
							if _, err := site.ConfigWith(opts); err == nil {
								t.Errorf("accepted origin cert on mode=%s", mode)
							}
							continue
						}
						site := RuleSite{RuleID: 7, Name: "api.example.org", Target: "192.0.2.10:3443", Mode: mode, Preset: preset, OriginCert: oc}
						opts, err := pol.renderOptions(oc)
						if err != nil {
							t.Fatal(err)
						}
						conf, err := site.ConfigWith(opts)
						if err != nil {
							t.Fatalf("tls=%s http2=%s preset=%s mode=%s oc=%s: %v", tlsMode, http2Mode, preset, mode, oc, err)
						}
						if err := pol.validate(conf); err != nil {
							t.Fatalf("policy rejected generated config tls=%s http2=%s preset=%s mode=%s oc=%s: %v\n%s", tlsMode, http2Mode, preset, mode, oc, err, conf)
						}
						if preset == PresetStream || preset == PresetAIGateway {
							if !strings.Contains(conf, "proxy_buffering off;") || !strings.Contains(conf, "proxy_read_timeout 1h;") {
								t.Errorf("missing streaming directives for preset=%s:\n%s", preset, conf)
							}
						}
						if preset == PresetAIGateway {
							if !strings.Contains(conf, `location ~ ^/v1(beta)?(/|$)`) || !strings.Contains(conf, `proxy_set_header Cookie "";`) || !strings.Contains(conf, "access_log off;") {
								t.Errorf("missing ai-gateway directives:\n%s", conf)
							}
						}
						if oc != "" {
							if !strings.Contains(conf, "proxy_ssl_trusted_certificate /etc/nginx/ssl/backend-origin.crt;") ||
								!strings.Contains(conf, "proxy_ssl_name 203.0.113.91;") ||
								!strings.Contains(conf, "proxy_ssl_verify_depth 1;") {
								t.Errorf("missing pinned origin cert directives:\n%s", conf)
							}
						}
						if tlsMode == TLSModeACME {
							if !strings.Contains(conf, "listen 80;") || !strings.Contains(conf, "ssl_certificate /etc/nginx/ssl/api.example.org.pem;") {
								t.Errorf("missing acme directives:\n%s", conf)
							}
							if hosts := ensureCertHosts(conf); !reflect.DeepEqual(hosts, []string{"api.example.org"}) {
								t.Errorf("ensureCertHosts=%v", hosts)
							}
						}
					}
				}
			}
		}
	}

	if _, err := NormalizePreset("bogus"); err == nil {
		t.Fatal("accepted unknown preset")
	}
}

func TestSitePolicyACMEAndOriginCertSecurity(t *testing.T) {
	acmePol := Policy{
		Domains:     []string{"example.org"},
		Targets:     []string{"203.0.113.91:3443"},
		TLSMode:     TLSModeACME,
		CertDir:     "/etc/nginx/ssl",
		AcmeWebroot: "/var/www/acme-challenge",
		HTTP2Mode:   HTTP2Listen,
		OriginCerts: map[string]OriginCert{
			"origin": {Path: "/etc/nginx/ssl/backend-origin.crt", Name: "203.0.113.91"},
		},
	}

	validACME := `server {
    listen 80;
    server_name api.example.org;
    location ^~ /.well-known/acme-challenge/ {
        root /var/www/acme-challenge;
        default_type "text/plain";
    }
    location / {
        return 308 https://$host$request_uri;
    }
}
server {
    listen 443 ssl http2;
    server_name api.example.org;
    ssl_certificate /etc/nginx/ssl/api.example.org.pem;
    ssl_certificate_key /etc/nginx/ssl/api.example.org.key;
    ssl_protocols TLSv1.2 TLSv1.3;
    location / {
        include /etc/nginx/conf.d/proxy_headers.inc;
        proxy_ssl_verify on;
        proxy_ssl_verify_depth 1;
        proxy_ssl_trusted_certificate /etc/nginx/ssl/backend-origin.crt;
        proxy_ssl_name 203.0.113.91;
        proxy_pass https://203.0.113.91:3443;
    }
}
`
	if err := acmePol.validate(validACME); err != nil {
		t.Fatalf("valid acme site rejected: %v", err)
	}

	// Wildcard policy must still reject ACME directives.
	if err := policy.validate(validACME); err == nil {
		t.Fatal("wildcard policy accepted acme config")
	}

	badCases := []struct {
		name string
		cfg  string
	}{
		{"wrong cert host", strings.Replace(validACME, "api.example.org.pem", "other.example.org.pem", 1)},
		{"wrong key path", strings.Replace(validACME, "/etc/nginx/ssl/api.example.org.key", "/etc/shadow", 1)},
		{"missing ssl_certificate", strings.Replace(validACME, "ssl_certificate /etc/nginx/ssl/api.example.org.pem;", "", 1)},
		{"proxy_pass on port 80", strings.Replace(validACME, "return 308 https://$host$request_uri;", "proxy_pass https://203.0.113.91:3443;", 1)},
		{"arbitrary root on port 80", strings.Replace(validACME, "root /var/www/acme-challenge;", "root /etc;", 1)},
		{"root inside 443", strings.Replace(validACME, "proxy_ssl_verify_depth 1;", "root /var/www/acme-challenge;", 1)},
		{"unregistered origin cert", strings.Replace(validACME, "/etc/nginx/ssl/backend-origin.crt", "/etc/nginx/ssl/unlisted.crt", 1)},
		{"bad verify depth", strings.Replace(validACME, "proxy_ssl_verify_depth 1;", "proxy_ssl_verify_depth 9;", 1)},
		{"weak ssl_protocols", strings.Replace(validACME, "TLSv1.2 TLSv1.3", "TLSv1 TLSv1.2", 1)},
		{"port 80 only without 443", `server { listen 80; server_name api.example.org; location / { return 308 https://$host$request_uri; } }`},
		{"non-redirect return on 80", strings.Replace(validACME, "return 308 https://$host$request_uri;", "return 200 ok;", 1)},
	}
	for _, tc := range badCases {
		if err := acmePol.validate(tc.cfg); err == nil {
			t.Errorf("case %q unexpectedly accepted", tc.name)
		}
	}
}

func TestRemoteStoreLifecycle(t *testing.T) {
	const token = "super-secret-edge-token-32-chars-min"
	files := map[string]string{
		"proxy_headers.inc": "# shared\n",
	}
	version := "v1"
	var backup *Backup
	var gotCerts []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/v1/snapshot":
			_ = json.NewEncoder(w).Encode(RemoteSnapshot{Version: version, Files: files, Backup: backup})
		case "/v1/check":
			var req RemoteChange
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.Version != version {
				w.WriteHeader(http.StatusConflict)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case "/v1/publish":
			var req RemoteChange
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.Version != version {
				w.WriteHeader(http.StatusConflict)
				return
			}
			gotCerts = req.EnsureCerts
			old, existed := files[req.Name]
			backup = &Backup{Name: req.Name, Content: old, Existed: existed, UserID: req.UserID, Time: time.Now().UTC()}
			if req.Delete {
				delete(files, req.Name)
			} else {
				files[req.Name] = req.Content
			}
			version = version + "x"
			_ = json.NewEncoder(w).Encode(RemoteSnapshot{Version: version, Files: files, Backup: backup})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	st, err := newRemoteStore(srv.URL, token, "")
	if err != nil {
		t.Fatal(err)
	}
	pol := Policy{
		Domains: []string{"example.org"},
		Targets: []string{"203.0.113.91:3443"},
		TLSMode: TLSModeACME,
		OriginCerts: map[string]OriginCert{
			"origin": {Path: "/etc/nginx/ssl/origin.crt", Name: "203.0.113.91"},
		},
	}
	c := &Client{
		info:   EdgeSummary{ID: "eu", Name: "欧洲", IP: "198.51.100.23", Driver: DriverRemote, TLSMode: TLSModeACME, Domains: pol.Domains, OriginCerts: pol.OriginCertNames(), Writable: true},
		policy: pol,
		store:  st,
	}
	ctx := t.Context()
	snap, err := c.List(ctx)
	if err != nil || snap.Version != "v1" || snap.TLSMode != TLSModeACME || !reflect.DeepEqual(snap.OriginCerts, []string{"origin"}) {
		t.Fatalf("list: %+v %v", snap, err)
	}

	site := RuleSite{RuleID: 9, Name: "gateway.example.org", Target: "203.0.113.91:3443", Mode: "https", Preset: PresetAIGateway, OriginCert: "origin"}
	if err := c.ApplyRule(ctx, site, snap.Version, 5, false, false); err != nil {
		t.Fatalf("preview: %v", err)
	}
	if err := c.ApplyRule(ctx, site, snap.Version, 5, false, true); err != nil {
		t.Fatalf("publish: %v", err)
	}
	if !reflect.DeepEqual(gotCerts, []string{"gateway.example.org"}) {
		t.Fatalf("ensureCerts=%v", gotCerts)
	}
	snap2, err := c.List(ctx)
	if err != nil || snap2.Version != "v1x" || snap2.Previous == nil || snap2.Previous.UserID != 5 {
		t.Fatalf("after publish: %+v %v", snap2, err)
	}
	present, err := c.InspectRule(snap2, site, true, false)
	if err != nil || !present {
		t.Fatalf("inspect after publish: present=%v err=%v", present, err)
	}
	// Delete via ApplyRule
	if err := c.ApplyRule(ctx, site, snap2.Version, 5, true, true); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if _, ok := files[site.File()]; ok {
		t.Fatal("file not deleted")
	}

	// Wrong token rejected
	badStore, _ := newRemoteStore(srv.URL, "wrong-token-but-long-enough-1234", "")
	if _, err := badStore.get(ctx); err == nil {
		t.Fatal("accepted wrong token")
	}
}

func TestRemoteStorePinnedCA(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IsCA:                  true,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	caPath := filepath.Join(dir, "ca.crt")
	if err := os.WriteFile(caPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(RemoteSnapshot{Version: "1", Files: map[string]string{}})
	}))
	defer srv.Close()
	// Replace TLS server cert with our generated one or write srv.Certificate() to caPath:
	srvPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	if err := os.WriteFile(caPath, srvPEM, 0600); err != nil {
		t.Fatal(err)
	}
	st, err := newRemoteStore(srv.URL, "token-length-over-sixteen-chars", caPath)
	if err != nil {
		t.Fatal(err)
	}
	if raw, err := st.get(t.Context()); err != nil || raw.Version != "1" {
		t.Fatalf("pinned tls get failed: %+v %v", raw, err)
	}
}

func TestEdgeRegistryValidation(t *testing.T) {
	t.Setenv("STANDER_INTERNAL_TOKEN", "internal-secret")
	t.Setenv("STANDER_EDGE_NL_TOKEN", "nl-edge-token-at-least-32-chars-long")
	t.Setenv("STANDER_NGINX_EDGES_FILE", "")
	t.Setenv("STANDER_NGINX_CONFIGMAP", "")

	configs := []EdgeConfig{
		{
			ID: "edge-a", Name: "边缘 A", IP: "192.0.2.10", Driver: DriverK8s, Default: true,
			ConfigMap: "edge/edge-nginx", Domains: []string{"example.com", "example.org"}, Targets: []string{"app:80"},
		},
		{
			ID: "edge-eu", Name: "欧洲边缘", IP: "198.51.100.23", Driver: DriverRemote,
			Endpoint: "https://198.51.100.23:18443", TokenEnv: "STANDER_EDGE_NL_TOKEN",
			TLSMode: TLSModeACME, HTTP2Mode: HTTP2Listen,
			Domains: []string{"example.com"}, Targets: []string{"203.0.113.91:3443"},
			OriginCerts: map[string]OriginCert{"origin": {Path: "/etc/nginx/ssl/origin.crt", Name: "203.0.113.91"}},
		},
	}
	reg, err := buildRegistry(configs, func(EdgeConfig) (store, error) { return &k8sStore{}, nil })
	if err != nil {
		t.Fatal(err)
	}
	if def := reg.Default(); def.Info().ID != "edge-a" || !def.Info().Default {
		t.Fatalf("unexpected default: %+v", def.Info())
	}
	if c, err := reg.ResolveForDomain("", "example.com"); err != nil || c.Info().ID != "edge-a" {
		t.Fatalf("default resolve failed: %v", err)
	}
	if c, err := reg.ResolveForDomain("edge-eu", "example.com"); err != nil || c.Info().ID != "edge-eu" {
		t.Fatalf("explicit resolve failed: %v", err)
	}
	if _, err := reg.ResolveForDomain("edge-eu", "example.org"); err == nil {
		t.Fatal("accepted uncovered domain on edge-eu")
	}
	if !reflect.DeepEqual(reg.AllRuleDomains(), []string{"example.com", "example.org"}) {
		t.Fatalf("all rule domains=%v", reg.AllRuleDomains())
	}

	// LoadRegistry via STANDER_NGINX_EDGES rejects missing STANDER_INTERNAL_TOKEN
	t.Setenv("STANDER_INTERNAL_TOKEN", "")
	t.Setenv("STANDER_NGINX_EDGES", `[{"id":"edge-eu","driver":"remote","endpoint":"http://127.0.0.1:18443","tokenEnv":"STANDER_EDGE_NL_TOKEN","domains":["example.com"],"targets":["203.0.113.91:3443"]}]`)
	if _, err := LoadRegistry(); err == nil {
		t.Fatal("allowed STANDER_NGINX_EDGES without STANDER_INTERNAL_TOKEN")
	}

	// LoadRegistry succeeds with token and loads remote edge cleanly
	t.Setenv("STANDER_INTERNAL_TOKEN", "internal-secret")
	reg2, err := LoadRegistry()
	if err != nil || len(reg2.Summaries()) != 1 || reg2.Summaries()[0].ID != "edge-eu" {
		t.Fatalf("LoadRegistry remote failed: %v", err)
	}

	// LoadRegistry via STANDER_NGINX_EDGES_FILE
	f := filepath.Join(t.TempDir(), "edges.json")
	if err := os.WriteFile(f, []byte(`[{"id":"edge-eu","name":"EU","ip":"198.51.100.23","driver":"remote","endpoint":"http://127.0.0.1:18443","tokenEnv":"STANDER_EDGE_NL_TOKEN","tlsMode":"acme","domains":["example.com"],"targets":["203.0.113.91:3443"]}]`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("STANDER_NGINX_EDGES", "")
	t.Setenv("STANDER_NGINX_EDGES_FILE", f)
	reg3, err := LoadRegistry()
	if err != nil || reg3.Default().Info().TLSMode != TLSModeACME {
		t.Fatalf("LoadRegistry file failed: %v", err)
	}

	// Reject bad configs
	for _, bad := range [][]EdgeConfig{
		{{ID: "BAD_ID", Driver: DriverRemote}},
		{{ID: "dup", Driver: DriverRemote}, {ID: "dup", Driver: DriverRemote}},
		{{ID: "priv", IP: "10.0.0.1", Driver: DriverRemote}},
		{{ID: "notok", Driver: DriverRemote, Endpoint: "https://198.51.100.23:18443"}},
		{{ID: "badoc", Driver: DriverRemote, Endpoint: "http://127.0.0.1:18443", TokenEnv: "STANDER_EDGE_NL_TOKEN", OriginCerts: map[string]OriginCert{"x": {Path: "../etc/passwd"}}}},
	} {
		if _, err := buildRegistry(bad, nil); err == nil {
			t.Errorf("accepted invalid edge config: %+v", bad)
		}
	}
}
