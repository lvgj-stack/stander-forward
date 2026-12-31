package service

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/cloudwego/hertz/pkg/app"

	"github.com/Mr-LvGJ/stander/pkg/client"
	"github.com/Mr-LvGJ/stander/pkg/common"
	"github.com/Mr-LvGJ/stander/pkg/model/entity"
	"github.com/Mr-LvGJ/stander/pkg/utils"
)

var permissionDenyError = errors.New("permission deny")

const gb = 1 << 30

// caller 是当前登录用户：控制台按 JWT 写入（console.stander），/api/v1 按请求头写入（api.InitControllerRoute）。
type caller struct {
	UserID int32
	Role   string
}

func callerOf(c *app.RequestContext) caller {
	return caller{UserID: c.GetInt32(common.HeaderUserKey), Role: c.GetString(common.HeaderRoleKey)}
}

func (u caller) superAdmin() bool { return u.Role == common.SUPER_ADMIN }

// likeEscaper 转义 LIKE 通配符（MySQL 默认转义符为 \），让用户输入按字面匹配。
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// likeContains 返回「包含 s」的 LIKE 模式（spec 0014）。
func likeContains(s string) string { return "%" + likeEscaper.Replace(s) + "%" }

// pageOf 把 (PageNo, PageSize) 规范为 (offset, limit)：默认第 1 页、每页 10 条；PageNo == -1 表示前 1000 条。
func pageOf(no, size int32) (offset, limit int) {
	if size == 0 {
		size = 10
	}
	if no == 0 {
		no = 1
	}
	if no == -1 {
		size = 1000
	}
	return int((no - 1) * size), int(size)
}

// callAgent 调用节点上 agent 的 action（控制面 → agent）。
func callAgent[T any](node *entity.Node, group, action string, r any) (*T, error) {
	return callAgentContext[T](context.Background(), node, group, action, r)
}

func callAgentContext[T any](ctx context.Context, node *entity.Node, group, action string, r any) (*T, error) {
	return client.CallContext[T](ctx, utils.GenIpAndPort(node.ManagerIP, *node.Port), group, action, *node.Key, r)
}

// chainAddrOf 返回中转链入口地址，chain 为空时返回 ""。
func chainAddrOf(chain *entity.Chain) string {
	if chain == nil || chain.IP == nil || chain.Port == nil {
		return ""
	}
	return utils.GenIpAndPort(*chain.IP, *chain.Port)
}

// addPeriod 把 t 平移 n 个套餐周期（n 可为负），再额外平移 days 天；未知周期原样返回。
func addPeriod(t time.Time, period entity.PlanPeriod, n, days int) time.Time {
	years, months := 0, 0
	switch period {
	case entity.Month:
		months = 1
	case entity.Quarter:
		months = 3
	case entity.HalfYear:
		months = 6
	case entity.Year:
		years = 1
	default:
		return t // 未知周期不平移（与历史行为一致）
	}
	return t.AddDate(years*n, months*n, days)
}

// agentGoneRe 匹配 agent 删除端口时「服务本就不存在」的报错：
// 内置 gost 的 agent 返回 "service tcp-8000 not found"。
var agentGoneRe = regexp.MustCompile(`service \S+ not found`)

// agentAlreadyRemoved 判断调用 agent 删除规则 / 中转链失败是否只是因为 agent 上已经没有对应服务
// （agent 重启后未恢复、此前下发失败等）。此时删除的目标已达成，控制面应继续删库，否则记录永远删不掉。
func agentAlreadyRemoved(err error) bool {
	return err != nil && agentGoneRe.MatchString(err.Error())
}

// deref 返回 *p，p 为 nil 时返回零值（entity 的可空列）。
func deref[T any](p *T) T {
	if p == nil {
		var zero T
		return zero
	}
	return *p
}

func isDuplicate(err error) bool {
	return err != nil && strings.Contains(err.Error(), "Duplicate entry")
}
