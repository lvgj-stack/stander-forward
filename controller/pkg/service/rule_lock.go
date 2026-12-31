package service

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Mr-LvGJ/stander/pkg/model"
	"github.com/Mr-LvGJ/stander/pkg/model/entity"
	"gorm.io/gorm"
)

const ruleMutationTimeout = 30 * time.Second

type ruleLock struct{ conn *sql.Conn }

var errLockLost = errors.New("规则锁连接已失效，请核查节点状态")

func ruleLockName(id int64) string { return fmt.Sprintf("stander:rule:%d", id) }

func (l *ruleLock) check(ctx context.Context, id int64) error {
	var owned int
	if l.conn.QueryRowContext(ctx, "SELECT IS_USED_LOCK(?) = CONNECTION_ID()", ruleLockName(id)).Scan(&owned) != nil || owned != 1 {
		return errLockLost
	}
	return nil
}

// Pin writes to the lock-owning session. A pooled connection could otherwise
// commit a stale result between an ownership check and the actual update.
func (l *ruleLock) session(ctx context.Context) *gorm.DB {
	tx := model.GetDb().WithContext(ctx)
	tx.Statement.ConnPool = l.conn
	return tx
}

func (l *ruleLock) row(ctx context.Context, id int64) *gorm.DB {
	return l.session(ctx).Model(&entity.Rule{}).Where("id=? AND IS_USED_LOCK(?) = CONNECTION_ID()", id, ruleLockName(id))
}

func (l *ruleLock) release() {
	conn := l.conn
	defer conn.Close()
	timeout, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := conn.ExecContext(timeout, "SELECT RELEASE_ALL_LOCKS()"); err != nil {
		_ = conn.Raw(func(any) error { return driver.ErrBadConn })
	}
}

// MySQL advisory locks are connection-scoped. Keep a dedicated connection
// across the node call without holding a row transaction open.
func lockRules(ctx context.Context, ids ...int64) (*ruleLock, error) {
	db, err := model.GetDb().DB()
	if err != nil {
		return nil, err
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	lock := &ruleLock{conn: conn}
	ordered := slices.Clone(ids)
	slices.Sort(ordered)
	for _, id := range slices.Compact(ordered) {
		var ok int
		if conn.QueryRowContext(ctx, "SELECT GET_LOCK(?, 3)", ruleLockName(id)).Scan(&ok) != nil || ok != 1 {
			lock.release()
			return nil, errors.New("规则正在变更，请稍后重试")
		}
	}
	return lock, nil
}
