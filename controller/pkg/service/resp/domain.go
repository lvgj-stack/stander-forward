package resp

import (
	"time"

	"github.com/Mr-LvGJ/stander/pkg/dns"
	"github.com/Mr-LvGJ/stander/pkg/nginx"
)

type ListNginxConfigsResp nginx.Snapshot

type RuleDomainVO struct {
	ID         int64
	RuleId     int64
	DomainId   int64
	Name       string
	Mode       string
	EdgeId     string
	EdgeName   string
	Preset     string
	OriginCert string
	Address    string
	Target     string
	File       string
	State      string
	Reused     bool
	Stale      bool
}

type ListRuleDomainsResp struct {
	Bindings []RuleDomainVO
	EdgeIP   string
	Domains  []string
	Edges    []nginx.EdgeSummary
	Presets  []nginx.PresetInfo
}

type RuleDomainPlan struct {
	Binding      RuleDomainVO
	EdgeName     string
	TLSMode      string
	RemoteAddr   string
	ChainName    string
	CreateSite   bool
	CreateRecord bool
	Config       string
	Revision     string
}

type DomainVO struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Remark    string    `json:"remark"`
	Mode      string    `json:"mode"`
	CreatedAt time.Time `json:"createdAt"`
}

type ListDomainsResp struct {
	Domains              []DomainVO
	CloudflareConfigured bool
}

type AddDomainResp struct {
	ID int64
}

type ResolveDomainResp struct {
	Name    string
	Results []dns.Answer
}

type ListDNSRecordsResp struct {
	Records    []dns.Record
	TotalCount int
}
