package service

import (
	"context"
	"slices"
	"strconv"
	"time"

	"github.com/Mr-LvGJ/stander/pkg/model"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
	"github.com/Mr-LvGJ/stander/pkg/sse"
	"github.com/cloudwego/hertz/pkg/app"
)

// The event store is shared across replicas. Recheck ownership before every
// payload and on heartbeat; a reconnect only needs the last committed sequence.
func assistantStream(ctx context.Context, c *app.RequestContext, w *sse.Writer) error {
	after, err := strconv.ParseInt(c.Query("after"), 10, 64)
	if c.Query("after") == "" {
		after = 0
	} else if err != nil || after < 0 {
		return unavailable
	}
	c.Set("assistant.console", true)
	q := req.GetRunReq{RunID: c.Query("run"), After: after}
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	var heartbeat time.Time
	for {
		if time.Now().After(heartbeat) {
			if _, err := loadRun(ctx, c, q.RunID); err != nil {
				return unavailable
			}
			if err := w.Comment("ok"); err != nil {
				return err
			}
			heartbeat = time.Now().Add(12 * time.Second)
		}
		var version int64
		if model.GetDb().WithContext(ctx).Model(&run{}).Select("version").Where("id=?", q.RunID).Take(&version).Error != nil {
			return unavailable
		}
		if version > q.After || q.After == after {
			out, err := getRun(ctx, c, &q)
			if err != nil || q.After > out.Version {
				return unavailable
			}
			if err := w.Event("run", out); err != nil {
				return err
			}
			for _, e := range out.Events {
				q.After = e.Seq
			}
			after = -1
			if out.HasMore {
				continue
			}
			if !slices.Contains(active, out.State) {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
