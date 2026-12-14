package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/cloudwego/hertz/pkg/app"
	"gorm.io/gorm"

	"github.com/Mr-LvGJ/stander/pkg/common"
	"github.com/Mr-LvGJ/stander/pkg/model"
	"github.com/Mr-LvGJ/stander/pkg/model/dal"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
	"github.com/Mr-LvGJ/stander/pkg/service/resp"
)

// 节点 / 中转链授权（spec 0022）。授权表里 user_id 行表示「本人的资源」（创建者，可编辑 / 删除），
// role_code 行表示「当前角色为该角色的用户可以选用」。这里只读写 role_code 行，且不碰 SUPER_ADMIN 行
// （超级管理员本来就能看到全部，这些行是历史遗留）。两张表都没有主键，写入时整体删除再插入，不会重复。

// grantTarget 描述一种可授权的资源。
type grantTarget struct {
	mapping string // 授权表
	idCol   string // 授权表里的资源 ID 列
	table   string // 资源表
	label   string // 报错用的资源名
}

var (
	nodeGrants  = grantTarget{mapping: "user_role_node_mappings", idCol: "node_id", table: "nodes", label: "节点"}
	chainGrants = grantTarget{mapping: "user_role_chain_mappings", idCol: "chain_id", table: "chains", label: "中转链"}
)

// normalizeGrantRoles 去掉首尾空白、去重并排序；出现空角色或 SUPER_ADMIN 时报错。不修改入参。
func normalizeGrantRoles(codes []string) ([]string, error) {
	out := make([]string, 0, len(codes))
	for _, code := range codes {
		code = strings.TrimSpace(code)
		switch code {
		case "":
			return nil, errors.New("角色不能为空")
		case common.SUPER_ADMIN:
			return nil, errors.New("超级管理员本来就能使用全部资源，不需要授权")
		}
		out = append(out, code)
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// grantRow 是授权表中的一行角色授权。
type grantRow struct {
	ID       int64
	RoleCode string
}

// groupGrants 把按 (id, role_code) 排好序、已去重的行聚合成每个资源一条。
func groupGrants(rows []grantRow) []*resp.GrantVO {
	out := []*resp.GrantVO{}
	for _, r := range rows {
		if n := len(out); n > 0 && out[n-1].ID == r.ID {
			out[n-1].RoleCodes = append(out[n-1].RoleCodes, r.RoleCode)
			continue
		}
		out = append(out, &resp.GrantVO{ID: r.ID, RoleCodes: []string{r.RoleCode}})
	}
	return out
}

func (g grantTarget) list(ctx context.Context) (*resp.ListGrantsResp, error) {
	var rows []grantRow
	err := model.GetDb().WithContext(ctx).Raw(fmt.Sprintf(`SELECT DISTINCT m.%[1]s AS id, m.role_code
FROM %[2]s m JOIN %[3]s r ON r.id = m.%[1]s AND r.deleted_at IS NULL
WHERE m.user_id IS NULL AND m.role_code IS NOT NULL AND m.role_code <> '' AND m.role_code <> ?
ORDER BY id, m.role_code`, g.idCol, g.mapping, g.table), common.SUPER_ADMIN).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	return &resp.ListGrantsResp{Items: groupGrants(rows)}, nil
}

func (g grantTarget) set(ctx context.Context, r *req.SetGrantsReq) error {
	codes, err := normalizeGrantRoles(r.RoleCodes)
	if err != nil {
		return err
	}
	db := model.GetDb().WithContext(ctx)
	var cnt int64
	if err := db.Raw(fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE id = ? AND deleted_at IS NULL", g.table), r.ID).
		Scan(&cnt).Error; err != nil {
		return err
	}
	if cnt == 0 {
		return fmt.Errorf("%s %d 不存在", g.label, r.ID)
	}
	if len(codes) > 0 {
		var found []string
		if err := db.Raw("SELECT code FROM role WHERE code IN ?", codes).Scan(&found).Error; err != nil {
			return err
		}
		for _, code := range codes {
			if !slices.Contains(found, code) {
				return fmt.Errorf("角色 %s 不存在", code)
			}
		}
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(fmt.Sprintf(`DELETE FROM %s WHERE %s = ? AND user_id IS NULL
AND (role_code IS NULL OR role_code <> ?)`, g.mapping, g.idCol), r.ID, common.SUPER_ADMIN).Error; err != nil {
			return err
		}
		if len(codes) == 0 {
			return nil
		}
		values := make([]string, 0, len(codes))
		args := make([]any, 0, len(codes)*2)
		for _, code := range codes {
			values = append(values, "(?, ?)")
			args = append(args, r.ID, code)
		}
		return tx.Exec(fmt.Sprintf("INSERT INTO %s (%s, role_code) VALUES %s",
			g.mapping, g.idCol, strings.Join(values, ", ")), args...).Error
	})
}

func listNodeGrants(ctx context.Context, c *app.RequestContext, _ *req.EmptyReq) (*resp.ListGrantsResp, error) {
	if !callerOf(c).superAdmin() {
		return nil, permissionDenyError
	}
	return nodeGrants.list(ctx)
}

func setNodeGrants(ctx context.Context, c *app.RequestContext, r *req.SetGrantsReq) (*resp.EmptyResp, error) {
	if !callerOf(c).superAdmin() {
		return nil, permissionDenyError
	}
	if err := nodeGrants.set(ctx, r); err != nil {
		return nil, err
	}
	return &resp.EmptyResp{}, nil
}

func listChainGrants(ctx context.Context, c *app.RequestContext, _ *req.EmptyReq) (*resp.ListGrantsResp, error) {
	if !callerOf(c).superAdmin() {
		return nil, permissionDenyError
	}
	return chainGrants.list(ctx)
}

func setChainGrants(ctx context.Context, c *app.RequestContext, r *req.SetGrantsReq) (*resp.EmptyResp, error) {
	if !callerOf(c).superAdmin() {
		return nil, permissionDenyError
	}
	if err := chainGrants.set(ctx, r); err != nil {
		return nil, err
	}
	return &resp.EmptyResp{}, nil
}

// chainCandidates 返回调用者在规则中可以选用的中转链：超级管理员为全部（all = true），
// 其他用户为授权给本人（含本人创建）或当前角色的中转链。入口的可选出口过滤由调用方另做。
func chainCandidates(ctx context.Context, who caller) (all bool, ids []int64, err error) {
	if who.superAdmin() {
		return true, nil, nil
	}
	err = dal.UserRoleChainMapping.WithContext(ctx).Select(dal.UserRoleChainMapping.ChainID).
		Where(dal.UserRoleChainMapping.UserID.Eq(who.UserID)).
		Or(dal.UserRoleChainMapping.RoleCode.Eq(who.Role)).Scan(&ids)
	return false, ids, err
}

// checkChainUsable 校验调用者能否在规则中使用中转链 chainID。
func checkChainUsable(ctx context.Context, who caller, chainID int64) error {
	all, ids, err := chainCandidates(ctx, who)
	if err != nil {
		return err
	}
	if !all && !slices.Contains(ids, chainID) {
		return permissionDenyError
	}
	return nil
}

// checkNodeUsable 校验调用者能否在节点 nodeID 上建规则（与 ListNodes 默认场景一致）。
func checkNodeUsable(ctx context.Context, who caller, nodeID int64) error {
	if who.superAdmin() {
		return nil
	}
	ids, err := visibleNodeIDs(ctx, who)
	if err != nil {
		return err
	}
	if !slices.Contains(ids, nodeID) {
		return permissionDenyError
	}
	return nil
}
