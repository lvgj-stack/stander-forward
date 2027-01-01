package req

import "github.com/Mr-LvGJ/stander/pkg/nginx"

type ListNginxConfigsReq struct {
	EdgeId string `json:"EdgeId"`
}

type NginxConfigReq nginx.Change

type RuleDomainReq struct {
	RuleId     int64  `json:"RuleId,required"`
	DomainId   int64  `json:"DomainId,required"`
	Host       string `json:"Host,required"`
	Mode       string `json:"Mode,required"`
	EdgeId     string `json:"EdgeId"`
	Preset     string `json:"Preset"`
	OriginCert string `json:"OriginCert"`
	Revision   string `json:"Revision"`
}

type UnbindRuleDomainReq struct {
	ID int64 `json:"ID,required"`
}

type AddDomainReq struct {
	Name   string `json:"Name,required"`
	Remark string `json:"Remark"`
	Mode   string `json:"Mode,required"`
}

type EditDomainReq struct {
	ID     int64  `json:"ID,required"`
	Remark string `json:"Remark"`
	Mode   string `json:"Mode,required"`
}

type DeleteDomainReq struct {
	ID int64 `json:"ID,required"`
}

type ResolveDomainReq struct {
	DomainId int64  `json:"DomainId,required"`
	Host     string `json:"Host,required"`
}

type ListDNSRecordsReq struct {
	DomainId int64  `json:"DomainId,required"`
	Name     string `json:"Name"`
	PageNo   int32  `json:"PageNo"`
	PageSize int32  `json:"PageSize"`
}

type DNSRecordReq struct {
	DomainId int64  `json:"DomainId,required"`
	RecordId string `json:"RecordId"`
	Host     string `json:"Host,required"`
	Type     string `json:"Type,required"`
	Content  string `json:"Content,required"`
	TTL      int    `json:"TTL,required"`
	Priority *int   `json:"Priority"`
	Proxied  bool   `json:"Proxied"`
}

type DeleteDNSRecordReq struct {
	DomainId int64  `json:"DomainId,required"`
	RecordId string `json:"RecordId,required"`
}
