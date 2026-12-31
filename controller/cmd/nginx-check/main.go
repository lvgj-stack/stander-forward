// nginx-check runs only inside a dedicated nginx sidecar. It has no cluster
// credentials, production certificates, or access to the running edge process.
package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"log"
	"math/big"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const configDir = "/etc/nginx/conf.d"
const tlsDir = "/etc/nginx/tls"

func main() {
	for _, path := range []string{configDir, tlsDir} {
		if err := scratch(path); err != nil {
			log.Fatal(err)
		}
	}
	if err := testCert(); err != nil {
		log.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /check", check)
	server := &http.Server{Addr: "127.0.0.1:18123", Handler: mux, ReadTimeout: 5 * time.Second, WriteTimeout: 15 * time.Second}
	log.Fatal(server.ListenAndServe())
}

// Fail closed if the command was accidentally started against real nginx
// directories. Empty volumes can survive a checker restart in the same Pod.
const marker = ".stander-nginx-check"

func scratch(dir string) error {
	items, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	if len(items) == 0 {
		return os.WriteFile(filepath.Join(dir, marker), nil, 0600)
	}
	for _, item := range items {
		if item.Name() == marker && item.Type().IsRegular() {
			return nil
		}
	}
	return errors.New("nginx-check requires dedicated empty volumes")
}

// The stock edge config refers to these paths at http scope. Only emptyDir
// volumes are mounted here. Never copy a live key into the validator.
func testCert() error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	t := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now(), NotAfter: time.Now().AddDate(1, 0, 0)}
	der, err := x509.CreateCertificate(rand.Reader, t, t, &key.PublicKey, key)
	if err != nil {
		return err
	}
	private, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return err
	}
	if err = os.WriteFile(tlsDir+"/tls.key", pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: private}), 0600); err != nil {
		return err
	}
	return os.WriteFile(tlsDir+"/tls.crt", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600)
}

var busy = make(chan struct{}, 1)
var validKey = regexp.MustCompile(`^[a-zA-Z0-9_-][a-zA-Z0-9_.-]*\.(conf|inc)$`)

func check(w http.ResponseWriter, r *http.Request) {
	select {
	case busy <- struct{}{}:
		defer func() { <-busy }()
	default:
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	var files map[string]string
	if r.Header.Get("Content-Type") != "application/json" || json.NewDecoder(http.MaxBytesReader(w, r.Body, 7<<20)).Decode(&files) != nil || len(files) == 0 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if err := stage(configDir, files); err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/sbin/nginx", "-t", "-q").CombinedOutput()
	if ctx.Err() != nil || (err != nil && len(out) == 0) {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	// nginx exits successfully even when it silently ignores a conflicting vhost.
	var issues []string
	for _, line := range strings.Split(string(out), "\n") {
		if line != "" && !strings.HasPrefix(line, `nginx: [warn] the "user" directive makes sense only if the master process runs with super-user privileges, ignored in /etc/nginx/nginx.conf:`) {
			issues = append(issues, line)
		}
	}
	if err != nil || len(issues) > 0 {
		http.Error(w, strings.Join(issues, "\n"), http.StatusUnprocessableEntity)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// One request at a time owns this scratch volume. Remove stale files left
// by a restarted checker, including ones missing from a deletion candidate.
func stage(dir string, files map[string]string) error {
	for name := range files {
		if !validKey.MatchString(name) {
			return errors.New("配置集合只支持 .conf 和 .inc 文件")
		}
	}
	old, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, item := range old {
		if item.Name() == marker {
			continue
		}
		if !validKey.MatchString(item.Name()) || !item.Type().IsRegular() {
			return errors.New("请使用独立的临时配置目录")
		}
		if err := os.Remove(filepath.Join(dir, item.Name())); err != nil {
			return err
		}
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			return err
		}
	}
	return nil
}
