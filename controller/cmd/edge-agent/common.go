package main

import (
	"fmt"
	"os"
	"path/filepath"
)

const standerWSMapConf = `# Managed by stander edge-agent (--init-common).
map $http_upgrade $connection_upgrade {
    default upgrade;
    ''      '';
}
`

const standerProxyHeadersInc = `# Managed by stander edge-agent (--init-common).
proxy_http_version 1.1;
proxy_set_header Connection        $connection_upgrade;
proxy_set_header Upgrade           $http_upgrade;
proxy_set_header Host              $host;
proxy_set_header X-Real-IP         $remote_addr;
proxy_set_header X-Forwarded-For   $remote_addr;
proxy_set_header X-Forwarded-Proto $scheme;
`

// InitCommon bootstraps shared nginx helper files and the ACME webroot on a
// standalone edge host without overwriting existing operator-maintained files.
func InitCommon(confDir, certDir, acmeWebroot string) error {
	for _, dir := range []string{confDir, certDir, acmeWebroot} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return fmt.Errorf("创建目录 %s 失败: %w", dir, err)
		}
	}
	files := map[string]string{
		"00-stander-map.conf": standerWSMapConf,
		"proxy_headers.inc":   standerProxyHeadersInc,
	}
	for name, content := range files {
		p := filepath.Join(confDir, name)
		if _, err := os.Stat(p); err == nil {
			continue
		}
		if err := atomicWrite(p, []byte(content), 0644); err != nil {
			return fmt.Errorf("写入 %s 失败: %w", p, err)
		}
	}
	return nil
}
