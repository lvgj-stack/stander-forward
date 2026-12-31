package resp

import (
	"time"

	"github.com/Mr-LvGJ/stander/pkg/dns"
	"github.com/Mr-LvGJ/stander/pkg/nginx"
)

type ListNginxConfigsResp nginx.Snapshot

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
