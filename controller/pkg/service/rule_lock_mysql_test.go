//go:build mysql

package service

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Mr-LvGJ/stander/pkg/model"
	"github.com/Mr-LvGJ/stander/pkg/model/entity"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
)

func TestMySQLRuleLockDeadline(t *testing.T) {
	setupMySQL(t)
	started := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		started <- struct{}{}
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	}))
	defer srv.Close()
	port := int32(srv.Listener.Addr().(*net.TCPAddr).Port)
	node := entity.Node{Key: ptr("test"), ManagerIP: "127.0.0.1", Port: &port}
	db := model.GetDb()
	if err := db.Create(&node).Error; err != nil {
		t.Fatal(err)
	}
	rule := entity.Rule{UserID: ptr(int32(1)), NodeID: &node.ID, ListenPort: ptr(int32(1234)), RemoteAddr: ptr("127.0.0.1:4321"), Protocol: ptr("TCP")}
	if err := db.Create(&rule).Error; err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := modifyRule(ctx, webCtx(1, "USER"), &req.ModifyRuleReq{ID: rule.ID, RemoteAddr: "127.0.0.1:5432"})
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("node not reached")
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("unexpected success")
		}
	case <-time.After(time.Second):
		t.Fatal("node ignored cancellation while holding lock")
	}
	var free int
	if err := db.Raw("SELECT IS_FREE_LOCK(CONCAT('stander:rule:',?))", rule.ID).Scan(&free).Error; err != nil || free != 1 {
		t.Fatal("lock not released", err)
	}
}
