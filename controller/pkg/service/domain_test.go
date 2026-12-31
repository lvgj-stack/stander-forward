package service

import (
	"strings"
	"testing"

	"github.com/Mr-LvGJ/stander/pkg/rpc"
)

// 经正常的参数绑定路径遍历所有 domain action，普通用户和无身份都应在访问数据库前被拒。
func TestDomainPermissions(t *testing.T) {
	const body = `{"RuleId":1,"Version":"1","ID":1,"DomainId":1,"Mode":"lookup","Name":"example.com","Host":"@","Type":"A","Content":"192.0.2.1","TTL":1,"RecordId":"abcdabcdabcdabcdabcdabcdabcdabcd"}`
	for action, handler := range ControllerHandlers() {
		if !strings.HasPrefix(action, "domain/") {
			continue
		}
		for _, role := range []string{"USER", ""} {
			c := callerCtx(3, role)
			c.Request.Header.SetMethod("POST")
			c.Request.Header.Set("Content-Type", "application/json")
			c.Request.SetBodyString(body)
			if _, err := rpc.Invoke(t.Context(), c, handler); err != permissionDenyError {
				t.Errorf("%s as %q: %v", action, role, err)
			}
		}
	}
}
