package console

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"gorm.io/gorm"

	"github.com/Mr-LvGJ/stander/pkg/assistant"
)

var errPermissionDeny = errors.New("permission deny")

type userDetail struct {
	Assistant string `json:"assistant,omitempty"`
	userRow
	Profile     *profileRow `json:"profile"`
	Roles       []*roleRow  `json:"roles"`
	CurrentRole *roleRow    `json:"currentRole"`
}

func (s *Console) userDetail(ctx context.Context, c *app.RequestContext) {
	claims := claimsOf(c)
	db := s.db().WithContext(ctx)
	var d userDetail
	d.Assistant = assistant.Access(int64(claims.UID))
	var p profileRow
	err := errors.Join(
		db.Where("id = ?", claims.UID).Limit(1).Find(&d.userRow).Error,
		db.Where("userId = ?", claims.UID).Limit(1).Find(&p).Error,
		db.Where("id IN (?)", db.Model(&userRoleRow{}).Where("userId = ?", claims.UID).Select("roleId")).Find(&d.Roles).Error,
	)
	if err != nil {
		fail(c, codeFailed, err.Error())
		return
	}
	if p.ID != 0 {
		d.Profile = &p
	}
	for _, r := range d.Roles {
		if r.Code == claims.CurrentRoleCode {
			d.CurrentRole = r
		}
	}
	succ(c, d)
}

type userListItem struct {
	ID         int        `json:"id"`
	Username   string     `json:"username"`
	Enable     bool       `json:"enable"`
	CreateTime time.Time  `json:"createTime"`
	UpdateTime time.Time  `json:"updateTime"`
	Gender     int        `json:"gender"`
	Avatar     string     `json:"avatar"`
	Address    string     `json:"address"`
	Email      string     `json:"email"`
	Roles      []*roleRow `json:"roles"`
}

type userList struct {
	PageData []userListItem `json:"pageData"`
	Total    int64          `json:"total"`
}

type listUsersReq struct {
	Gender   string `query:"gender"`
	Enable   string `query:"enable"`
	Username string `query:"username"`
	PageNo   int    `query:"pageNo" default:"1"`
	PageSize int    `query:"pageSize" default:"10"`
}

func (s *Console) listUsers(ctx context.Context, c *app.RequestContext) {
	var r listUsersReq
	if err := c.BindAndValidate(&r); err != nil {
		fail(c, codeFailed, err.Error())
		return
	}
	if r.PageNo < 1 {
		r.PageNo = 1
	}
	db := s.db().WithContext(ctx)
	q := db.Model(&profileRow{})
	if r.Gender != "" {
		q = q.Where("gender = ?", r.Gender)
	}
	if r.Enable != "" {
		q = q.Where("userId IN (?)", db.Model(&userRow{}).Where("enable = ?", r.Enable).Select("id"))
	}
	if r.Username != "" {
		q = q.Where("nickName LIKE ?", "%"+r.Username+"%")
	}
	out := userList{PageData: make([]userListItem, 0)}
	var profiles []profileRow
	if err := errors.Join(
		q.Count(&out.Total).Error,
		q.Offset((r.PageNo-1)*r.PageSize).Limit(r.PageSize).Find(&profiles).Error,
	); err != nil {
		fail(c, codeFailed, err.Error())
		return
	}
	for _, p := range profiles {
		var u userRow
		var roles []*roleRow
		if err := errors.Join(
			db.Where("id = ?", p.UserID).Limit(1).Find(&u).Error,
			db.Where("id IN (?)", db.Model(&userRoleRow{}).Where("userId = ?", p.UserID).Select("roleId")).Find(&roles).Error,
		); err != nil {
			fail(c, codeFailed, err.Error())
			return
		}
		out.PageData = append(out.PageData, userListItem{
			ID: u.ID, Username: u.Username, Enable: u.Enable, CreateTime: u.CreateTime, UpdateTime: u.UpdateTime,
			Gender: p.Gender, Avatar: p.Avatar, Address: p.Address, Email: p.Email, Roles: roles,
		})
	}
	succ(c, out)
}

func (s *Console) listRoles(ctx context.Context, c *app.RequestContext) {
	roles := make([]*roleRow, 0)
	if err := s.db().WithContext(ctx).Find(&roles).Error; err != nil {
		fail(c, codeFailed, err.Error())
		return
	}
	succ(c, roles)
}

type addUserReq struct {
	Username string `json:"username,required"`
	Password string `json:"password,required"`
	Enable   bool   `json:"enable"`
	RoleIDs  []int  `json:"roleIds"`
	PlanID   int64  `json:"planId"` // 0 表示不绑定套餐
}

func (s *Console) addUser(ctx context.Context, c *app.RequestContext) {
	var r addUserReq
	if err := c.BindAndValidate(&r); err != nil {
		fail(c, codeFailed, err.Error())
		return
	}
	var id int
	err := s.db().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&userRow{}).Select("COALESCE(MAX(id), 0)").Scan(&id).Error; err != nil {
			return err
		}
		id++
		now := time.Now()
		u := userRow{ID: id, Username: r.Username, Password: hashPassword(r.Password), Enable: r.Enable, CreateTime: now, UpdateTime: now}
		if err := tx.Create(&u).Error; err != nil {
			return err
		}
		if err := tx.Create(&profileRow{ID: id, UserID: id, NickName: r.Username}).Error; err != nil {
			return err
		}
		for _, rid := range r.RoleIDs {
			if err := tx.Create(&userRoleRow{UserID: id, RoleID: rid}).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		fail(c, codeFailed, err.Error())
		return
	}
	// PlanID 为 0 表示不绑定套餐（spec 0013）。绑定失败时用户已经建好，提示里说明，避免管理员重复创建
	if err := s.associatePlan(ctx, int32(id), r.PlanID); err != nil {
		fail(c, codeFailed, "用户已创建，但绑定套餐失败："+err.Error())
		return
	}
	succ(c, "")
}

func (s *Console) deleteUser(ctx context.Context, c *app.RequestContext) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		fail(c, codeFailed, "invalid id")
		return
	}
	err = s.db().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return errors.Join(
			tx.Where("id = ?", id).Delete(&userRow{}).Error,
			tx.Where("userId = ?", id).Delete(&userRoleRow{}).Error,
			tx.Where("userId = ?", id).Delete(&profileRow{}).Error,
		)
	})
	if err != nil {
		fail(c, codeFailed, err.Error())
		return
	}
	succ(c, "")
}

type updateUserReq struct {
	ID          int     `json:"id,required"`
	Enable      *bool   `json:"enable"`
	RoleIDs     *[]int  `json:"roleIds"`
	Password    *string `json:"password"`
	Username    *string `json:"username"`
	OldPassword *string `json:"oldPassword"`
	NewPassword *string `json:"newPassword"`
}

// checkUpdateUser：超级管理员可以修改任何用户的任何字段；其他用户只能用「原密码 + 新密码」修改自己的密码。
func checkUpdateUser(claims *Claims, r *updateUserReq) error {
	if claims.superAdmin() {
		return nil
	}
	selfPassword := r.ID == claims.UID && r.OldPassword != nil && r.NewPassword != nil &&
		r.Enable == nil && r.RoleIDs == nil && r.Password == nil && r.Username == nil
	if !selfPassword {
		return errPermissionDeny
	}
	return nil
}

func (s *Console) updateUser(ctx context.Context, c *app.RequestContext) {
	var r updateUserReq
	if err := c.BindAndValidate(&r); err != nil {
		fail(c, codeFailed, err.Error())
		return
	}
	if c.Param("id") != strconv.Itoa(r.ID) {
		fail(c, codeFailed, "id mismatch")
		return
	}
	if err := checkUpdateUser(claimsOf(c), &r); err != nil {
		fail(c, codeForbidden, err.Error())
		return
	}
	err := s.db().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		user := func() *gorm.DB { return tx.Model(&userRow{}).Where("id = ?", r.ID) }
		if r.OldPassword != nil {
			var n int64
			if err := user().Where("password = ?", hashPassword(*r.OldPassword)).Count(&n).Error; err != nil {
				return err
			}
			if n == 0 {
				return errors.New("原密码不正确")
			}
		}
		updates := map[string]any{}
		if r.NewPassword != nil {
			updates["password"] = hashPassword(*r.NewPassword)
		}
		if r.Password != nil {
			updates["password"] = hashPassword(*r.Password)
		}
		if r.Enable != nil {
			updates["enable"] = *r.Enable
		}
		if r.Username != nil {
			updates["username"] = *r.Username
			if err := tx.Model(&profileRow{}).Where("userId = ?", r.ID).Update("nickName", *r.Username).Error; err != nil {
				return err
			}
		}
		if len(updates) > 0 {
			if err := user().Updates(updates).Error; err != nil {
				return err
			}
		}
		if r.RoleIDs != nil {
			if err := tx.Where("userId = ?", r.ID).Delete(&userRoleRow{}).Error; err != nil {
				return err
			}
			for _, rid := range *r.RoleIDs {
				if err := tx.Create(&userRoleRow{UserID: r.ID, RoleID: rid}).Error; err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		fail(c, codeFailed, err.Error())
		return
	}
	succ(c, nil)
}

type updateProfileReq struct {
	ID       int    `json:"id,required"`
	Gender   int    `json:"gender"`
	NickName string `json:"nickName"`
	Address  string `json:"address"`
	Email    string `json:"email"`
	Avatar   string `json:"avatar"`
}

// updateProfile 修改资料：超级管理员可以改任何人的，其他用户只能改自己的。
func (s *Console) updateProfile(ctx context.Context, c *app.RequestContext) {
	var r updateProfileReq
	if err := c.BindAndValidate(&r); err != nil {
		fail(c, codeFailed, err.Error())
		return
	}
	claims := claimsOf(c)
	db := s.db().WithContext(ctx)
	var p profileRow
	if err := db.Where("id = ?", r.ID).Limit(1).Find(&p).Error; err != nil {
		fail(c, codeFailed, err.Error())
		return
	}
	if p.ID == 0 {
		fail(c, codeFailed, "profile not found")
		return
	}
	if !claims.superAdmin() && p.UserID != claims.UID {
		fail(c, codeForbidden, errPermissionDeny.Error())
		return
	}
	// 与原实现一致：Updates(struct) 只更新非零字段
	if err := db.Model(&profileRow{}).Where("id = ?", r.ID).Updates(profileRow{
		Gender: r.Gender, Address: r.Address, Email: r.Email, NickName: r.NickName, Avatar: r.Avatar,
	}).Error; err != nil {
		fail(c, codeFailed, err.Error())
		return
	}
	succ(c, nil)
}
