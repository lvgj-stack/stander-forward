package dns

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"
)

type Answer struct {
	Type   string   `json:"type"`
	Values []string `json:"values"`
	Error  string   `json:"error,omitempty"`
}

// Resolve 并行查询，每种类型独立报告错误。根点阻止系统附加本机的搜索域。
func Resolve(ctx context.Context, resolver *net.Resolver, name string) []Answer {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	types := []string{"A", "AAAA", "CNAME", "MX", "TXT", "NS"}
	answers := make([]Answer, len(types))
	var wg sync.WaitGroup
	for i, typ := range types {
		wg.Go(func() {
			values, err := lookup(ctx, resolver, name+".", typ)
			answer := Answer{Type: typ, Values: values}
			if answer.Values == nil {
				answer.Values = []string{}
			}
			answer.Error = lookupError(err)
			answers[i] = answer
		})
	}
	wg.Wait()
	return answers
}

func lookupError(err error) string {
	dnsErr, ok := errors.AsType[*net.DNSError](err)
	switch {
	case err == nil || ok && dnsErr.IsNotFound:
		return ""
	case errors.Is(err, context.DeadlineExceeded) || ok && dnsErr.Timeout():
		return "查询超时"
	default:
		return "解析器查询失败"
	}
}

func lookup(ctx context.Context, resolver *net.Resolver, name, typ string) ([]string, error) {
	var values []string
	switch typ {
	case "A", "AAAA":
		network := "ip4"
		if typ == "AAAA" {
			network = "ip6"
		}
		ips, err := resolver.LookupNetIP(ctx, network, name)
		for _, ip := range ips {
			values = append(values, ip.String())
		}
		return values, err
	case "CNAME":
		canonical, err := resolver.LookupCNAME(ctx, name)
		// 有地址但没有别名时 LookupCNAME 也会成功，返回原名。
		canonical = strings.TrimSuffix(canonical, ".")
		if canonical != "" && !strings.EqualFold(canonical, strings.TrimSuffix(name, ".")) {
			values = append(values, canonical)
		}
		return values, err
	case "MX":
		records, err := resolver.LookupMX(ctx, name)
		for _, mx := range records {
			values = append(values, fmt.Sprintf("%d %s", mx.Pref, mx.Host))
		}
		return values, err
	case "NS":
		records, err := resolver.LookupNS(ctx, name)
		for _, ns := range records {
			values = append(values, strings.TrimSuffix(ns.Host, "."))
		}
		return values, err
	default:
		return resolver.LookupTXT(ctx, name)
	}
}
