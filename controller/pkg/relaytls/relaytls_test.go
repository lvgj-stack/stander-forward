package relaytls

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/Mr-LvGJ/stander/pkg/config"
)

func TestGenerate(t *testing.T) {
	b, err := Generate(DefaultServerName)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Validate(); err != nil {
		t.Fatalf("generated bundle invalid: %v", err)
	}
	if b.CA != b.Cert || b.ServerName != DefaultServerName {
		t.Fatalf("unexpected bundle: ca==cert %v, serverName %q", b.CA == b.Cert, b.ServerName)
	}

	// 证书能被自身 CA 校验，且同时可用于服务端和客户端认证
	block, _ := pem.Decode([]byte(b.Cert))
	c, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM([]byte(b.CA))
	for _, usage := range []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth} {
		if _, err := c.Verify(x509.VerifyOptions{Roots: pool, DNSName: DefaultServerName, KeyUsages: []x509.ExtKeyUsage{usage}}); err != nil {
			t.Fatalf("verify usage %v: %v", usage, err)
		}
	}

	// 每次生成的证书不同
	b2, _ := Generate(DefaultServerName)
	if b2.Cert == b.Cert || b2.Key == b.Key {
		t.Fatal("expected different certificates")
	}
}

func TestLoadFiles(t *testing.T) {
	b, _ := Generate("sf.byte.gs")
	dir := t.TempDir()
	certFile, keyFile, caFile := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem"), filepath.Join(dir, "ca.pem")
	_ = os.WriteFile(certFile, []byte(b.Cert), 0o600)
	_ = os.WriteFile(keyFile, []byte(b.Key), 0o600)
	_ = os.WriteFile(caFile, []byte(b.CA), 0o600)

	// 不配 CA、不配 ServerName：沿用旧版部署方式（系统根证书校验、sf.byte.gs）
	got, err := LoadFiles(&config.RelayTLS{CertFile: certFile, KeyFile: keyFile})
	if err != nil {
		t.Fatal(err)
	}
	if got.CA != "" || got.ServerName != LegacyServerName || got.Cert != b.Cert || got.Key != b.Key {
		t.Fatalf("unexpected bundle: %+v", got)
	}

	got, err = LoadFiles(&config.RelayTLS{CertFile: certFile, KeyFile: keyFile, CAFile: caFile, ServerName: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if got.CA != b.CA || got.ServerName != "x" {
		t.Fatalf("unexpected bundle: %+v", got)
	}

	// 证书与私钥不匹配
	other, _ := Generate("sf.byte.gs")
	_ = os.WriteFile(keyFile, []byte(other.Key), 0o600)
	if _, err := LoadFiles(&config.RelayTLS{CertFile: certFile, KeyFile: keyFile}); err == nil {
		t.Fatal("expected mismatched key error")
	}

	if _, err := LoadFiles(&config.RelayTLS{CertFile: filepath.Join(dir, "missing"), KeyFile: keyFile}); err == nil {
		t.Fatal("expected missing file error")
	}
}

func TestValidateRejectsGarbage(t *testing.T) {
	b, _ := Generate(DefaultServerName)
	cases := map[string]*Bundle{
		"empty":  {},
		"bad ca": {Cert: b.Cert, Key: b.Key, CA: "not a pem"},
	}
	for name, c := range cases {
		if err := c.Validate(); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
	if _, err := tls.X509KeyPair([]byte(b.Cert), []byte(b.Key)); err != nil {
		t.Fatal(err)
	}
}

// TestLoadOrCreateMySQL 需要一个可写的 MySQL，例如：
//
//	docker run -d --rm -p 13306:3306 -e MYSQL_ROOT_PASSWORD=pw -e MYSQL_DATABASE=stander mysql:8
//	STANDER_TEST_MYSQL_DSN='root:pw@tcp(127.0.0.1:13306)/stander?parseTime=True' go test ./pkg/relaytls
func TestLoadOrCreateMySQL(t *testing.T) {
	dsn := os.Getenv("STANDER_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("STANDER_TEST_MYSQL_DSN not set")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	_ = db.Migrator().DropTable(&SystemSetting{})
	t.Cleanup(func() { _ = db.Migrator().DropTable(&SystemSetting{}) })

	// 模拟多个控制面副本同时首次启动：最终只能有一份证书，且所有副本拿到的一致
	const n = 8
	results := make([]*Bundle, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = LoadOrCreate(context.Background(), db)
		}(i)
	}
	wg.Wait()
	for i := 0; i < n; i++ {
		if errs[i] != nil {
			t.Fatalf("replica %d: %v", i, errs[i])
		}
		if results[i].Cert != results[0].Cert {
			t.Fatalf("replica %d got a different certificate", i)
		}
	}

	var count int64
	db.Model(&SystemSetting{}).Count(&count)
	if count != 1 {
		t.Fatalf("expected 1 row, got %d", count)
	}

	// 重启后复用同一份证书
	again, err := LoadOrCreate(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	if again.Cert != results[0].Cert || again.Key != results[0].Key {
		t.Fatal("certificate changed after restart")
	}

	// Init 不配置文件时走数据库
	if err := Init(context.Background(), &config.RelayTLS{}, db); err != nil {
		t.Fatal(err)
	}
	if Current().Cert != results[0].Cert {
		t.Fatal("Init did not use stored certificate")
	}
}
