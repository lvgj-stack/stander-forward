package req

import (
	"encoding/json"
	"strings"
	"testing"
)

// 新增的 AgentVersion 是可选字段：不填时不出现在请求里，旧控制面也能忽略它（spec 0008）。
func TestRegisterNodeReqAgentVersion(t *testing.T) {
	b, err := json.Marshal(RegisterNodeReq{Port: 8123})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "AgentVersion") {
		t.Errorf("empty AgentVersion should be omitted: %s", b)
	}

	b, err = json.Marshal(RegisterNodeReq{Port: 8123, AgentVersion: "v1.2.0"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"AgentVersion":"v1.2.0"`) {
		t.Errorf("AgentVersion missing: %s", b)
	}

	// v1.1.0 的请求体没有该字段，解析后为空
	var r RegisterNodeReq
	if err := json.Unmarshal([]byte(`{"Port":8123,"IP":"1.2.3.4","Ipv4":"1.2.3.4","Ipv6":"","PreferIpv6":false,"ManagerIp":"1.2.3.4"}`), &r); err != nil {
		t.Fatal(err)
	}
	if r.AgentVersion != "" {
		t.Errorf("AgentVersion = %q, want empty", r.AgentVersion)
	}
}
