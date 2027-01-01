// edge-agent manages zz-*.conf Nginx site files and per-site ACME certificates
// on standalone Linux edge hosts (outside Kubernetes) for stander-controller.
package main

import (
	"crypto/tls"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

func main() {
	var (
		listen            = flag.String("listen", "127.0.0.1:18443", "listen address (host:port)")
		confDir           = flag.String("conf-dir", "/etc/nginx/conf.d", "nginx conf.d directory")
		certDir           = flag.String("cert-dir", "/etc/nginx/ssl", "TLS certificate output directory")
		acmeWebroot       = flag.String("acme-webroot", "/var/www/acme-challenge", "ACME HTTP-01 webroot directory")
		stateDir          = flag.String("state-dir", "/var/lib/stander-edge", "state directory for backups")
		tokenFile         = flag.String("token-file", "", "file containing bearer token (or set STANDER_EDGE_TOKEN)")
		tlsCert           = flag.String("tls-cert", "", "TLS server certificate PEM")
		tlsKey            = flag.String("tls-key", "", "TLS server private key PEM")
		allowInsecureHTTP = flag.Bool("allow-insecure-http", false, "allow plaintext HTTP on non-loopback listen address (e.g. WireGuard)")
		nginxBin          = flag.String("nginx-bin", "/usr/sbin/nginx", "path to nginx binary")
		reloadCmd         = flag.String("reload-cmd", "systemctl reload nginx", "nginx reload command (whitespace-separated)")
		acmeBin           = flag.String("acme-bin", "/root/.acme.sh/acme.sh", "path to acme.sh binary")
		initCommon        = flag.Bool("init-common", false, "initialize 00-stander-map.conf, proxy_headers.inc, and ACME webroot then exit")
	)
	flag.Parse()

	if *initCommon {
		if err := InitCommon(*confDir, *certDir, *acmeWebroot); err != nil {
			log.Fatal(err)
		}
		log.Printf("initialized common files in %s and webroot %s", *confDir, *acmeWebroot)
		return
	}

	token := strings.TrimSpace(os.Getenv("STANDER_EDGE_TOKEN"))
	if *tokenFile != "" {
		raw, err := os.ReadFile(*tokenFile)
		if err != nil {
			log.Fatalf("read token-file: %v", err)
		}
		token = strings.TrimSpace(string(raw))
	}

	hasTLS := *tlsCert != "" || *tlsKey != ""
	if hasTLS && (*tlsCert == "" || *tlsKey == "") {
		log.Fatal("must provide both --tls-cert and --tls-key")
	}
	if !hasTLS && !isLoopbackListen(*listen) && !*allowInsecureHTTP {
		log.Fatal("refusing plaintext HTTP on non-loopback address without --tls-cert/--tls-key (or explicit --allow-insecure-http)")
	}

	srv, err := NewServer(Config{
		Listen:            *listen,
		ConfDir:           *confDir,
		CertDir:           *certDir,
		AcmeWebroot:       *acmeWebroot,
		StateDir:          *stateDir,
		Token:             token,
		TLSCert:           *tlsCert,
		TLSKey:            *tlsKey,
		AllowInsecureHTTP: *allowInsecureHTTP,
		NginxBin:          *nginxBin,
		ReloadCmd:         strings.Fields(*reloadCmd),
		AcmeBin:           *acmeBin,
	})
	if err != nil {
		log.Fatal(err)
	}

	httpSrv := &http.Server{
		Addr:              *listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      120 * time.Second,
	}
	if hasTLS {
		httpSrv.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12}
		log.Printf("stander edge-agent listening on https://%s (conf=%s)", *listen, *confDir)
		log.Fatal(httpSrv.ListenAndServeTLS(*tlsCert, *tlsKey))
	}
	log.Printf("stander edge-agent listening on http://%s (conf=%s)", *listen, *confDir)
	log.Fatal(httpSrv.ListenAndServe())
}

func isLoopbackListen(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
