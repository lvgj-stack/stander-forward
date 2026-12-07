// Package relaytls 管理节点之间 relay+tls 隧道使用的证书，由控制面在节点注册时下发给 agent。
//
// 证书来源（优先级从高到低）：
//  1. stander.yaml 的 RelayTLS.CertFile / KeyFile（可选 CAFile）：用于沿用已有证书，
//     例如生产环境升级期间继续下发旧节点 /etc/gost 下的 sf.byte.gs 证书，保证新旧节点互通；
//  2. 数据库表 system_settings 中保存的证书：控制面首次启动时自动生成一张自签证书（同时作为 CA），
//     之后一直复用。配置了 CA 时隧道两端互相校验证书（mTLS），没有证书的客户端无法使用 relay 端口。
package relaytls

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"sync/atomic"
	"time"

	"github.com/cloudwego/hertz/pkg/common/hlog"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/Mr-LvGJ/stander/pkg/config"
)

const (
	// 自动生成证书使用的 TLS ServerName，只在节点之间校验用，不需要能解析
	DefaultServerName = "stander-relay"
	// 指定证书文件但没写 ServerName 时的默认值，与旧版 gost 部署一致
	LegacyServerName = "sf.byte.gs"

	settingName = "relay_tls"
	validity    = 20 * 365 * 24 * time.Hour
)

// Bundle 是下发给 agent 的证书材料（PEM）。
type Bundle struct {
	CA         string `json:"CA,omitempty"` // 为空时 agent 用系统根证书校验对端，且不开启 mTLS
	Cert       string `json:"Cert"`
	Key        string `json:"Key"`
	ServerName string `json:"ServerName"`
}

var current atomic.Pointer[Bundle]

// Current 返回控制面当前下发的证书，未初始化时为 nil。
func Current() *Bundle {
	return current.Load()
}

// Init 在控制面启动时调用：优先使用配置文件指定的证书，否则从数据库加载（不存在时自动生成）。
func Init(ctx context.Context, cfg *config.RelayTLS, db *gorm.DB) error {
	var (
		b   *Bundle
		err error
	)
	if cfg != nil && (cfg.CertFile != "" || cfg.KeyFile != "") {
		b, err = LoadFiles(cfg)
		if err != nil {
			return fmt.Errorf("load relay tls from files: %w", err)
		}
		hlog.Infof("[relaytls] using certificate from %s, serverName: %s, mTLS: %v", cfg.CertFile, b.ServerName, b.CA != "")
	} else {
		b, err = LoadOrCreate(ctx, db)
		if err != nil {
			return fmt.Errorf("load relay tls from database: %w", err)
		}
		hlog.Infof("[relaytls] using auto-generated certificate, serverName: %s", b.ServerName)
	}
	current.Store(b)
	return nil
}

// LoadFiles 从配置的文件路径读取证书。
func LoadFiles(cfg *config.RelayTLS) (*Bundle, error) {
	cert, err := os.ReadFile(cfg.CertFile)
	if err != nil {
		return nil, err
	}
	key, err := os.ReadFile(cfg.KeyFile)
	if err != nil {
		return nil, err
	}
	b := &Bundle{Cert: string(cert), Key: string(key), ServerName: cfg.ServerName}
	if cfg.CAFile != "" {
		ca, err := os.ReadFile(cfg.CAFile)
		if err != nil {
			return nil, err
		}
		b.CA = string(ca)
	}
	if b.ServerName == "" {
		b.ServerName = LegacyServerName
	}
	if err := b.Validate(); err != nil {
		return nil, err
	}
	return b, nil
}

// Validate 检查证书和私钥能否配对、证书是否在有效期内。
func (b *Bundle) Validate() error {
	if b == nil || b.Cert == "" || b.Key == "" {
		return errors.New("empty certificate or key")
	}
	if _, err := tls.X509KeyPair([]byte(b.Cert), []byte(b.Key)); err != nil {
		return err
	}
	block, _ := pem.Decode([]byte(b.Cert))
	if block == nil {
		return errors.New("invalid certificate pem")
	}
	c, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return err
	}
	if now := time.Now(); now.Before(c.NotBefore) || now.After(c.NotAfter) {
		return fmt.Errorf("certificate is not valid now (valid from %s to %s)", c.NotBefore, c.NotAfter)
	}
	if b.CA != "" && !x509.NewCertPool().AppendCertsFromPEM([]byte(b.CA)) {
		return errors.New("invalid CA pem")
	}
	return nil
}

// Generate 生成一张自签证书，同时作为 CA 使用（所有节点共用，双向校验）。
func Generate(serverName string) (*Bundle, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, err
	}
	now := time.Now()
	tpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: serverName, Organization: []string{"stander"}},
		DNSNames:              []string{serverName},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(validity),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	keyDer, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}
	cert := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	return &Bundle{
		CA:         cert,
		Cert:       cert,
		Key:        string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDer})),
		ServerName: serverName,
	}, nil
}

// SystemSetting 是控制面的通用键值配置表，目前只用来保存 relay 证书。
type SystemSetting struct {
	Name      string    `gorm:"column:name;type:varchar(64);primaryKey"`
	Value     string    `gorm:"column:value;type:mediumtext;not null"`
	CreatedAt time.Time `gorm:"column:created_at"`
	UpdatedAt time.Time `gorm:"column:updated_at"`
}

func (SystemSetting) TableName() string { return "system_settings" }

const createTableSQL = `CREATE TABLE IF NOT EXISTS system_settings (
  name       VARCHAR(64) NOT NULL PRIMARY KEY,
  value      MEDIUMTEXT  NOT NULL,
  created_at DATETIME(3) NULL,
  updated_at DATETIME(3) NULL
) DEFAULT CHARSET = utf8mb4`

// LoadOrCreate 从数据库读取证书，不存在时生成并保存。
// 多个控制面副本同时启动时用 INSERT IGNORE 语义保证只有一份证书生效。
func LoadOrCreate(ctx context.Context, db *gorm.DB) (*Bundle, error) {
	db = db.WithContext(ctx)
	// 不用 AutoMigrate：多个副本同时启动时并发建表会报 Table already exists
	if err := db.Exec(createTableSQL).Error; err != nil {
		return nil, fmt.Errorf("create table system_settings: %w", err)
	}

	if b, err := loadSetting(db); err == nil {
		return b, nil
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	b, err := Generate(DefaultServerName)
	if err != nil {
		return nil, err
	}
	v, err := json.Marshal(b)
	if err != nil {
		return nil, err
	}
	if err := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&SystemSetting{Name: settingName, Value: string(v)}).Error; err != nil {
		return nil, err
	}
	// 重新读取，以并发插入时胜出的那一份为准
	return loadSetting(db)
}

func loadSetting(db *gorm.DB) (*Bundle, error) {
	var s SystemSetting
	// 用 Find 而不是 First：首次启动时记录不存在是正常情况，First 会让 gorm 打一条 record not found 错误日志
	res := db.Where("name = ?", settingName).Limit(1).Find(&s)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	var b Bundle
	if err := json.Unmarshal([]byte(s.Value), &b); err != nil {
		return nil, fmt.Errorf("decode %s: %w", settingName, err)
	}
	if err := b.Validate(); err != nil {
		return nil, fmt.Errorf("stored %s invalid: %w", settingName, err)
	}
	return &b, nil
}
