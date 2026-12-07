package console

import "time"

// 登录 / 用户 / 角色相关的表（原 naive-admin-go 的表，与控制面同库）。
// 控制面 pkg/model 由 make dal 生成且需要真实数据库，这几张表只在控制台里用，沿用手写结构体。

type userRow struct {
	ID         int       `json:"id"`
	Username   string    `json:"username"`
	Password   string    `json:"-"`
	Enable     bool      `json:"enable"`
	CreateTime time.Time `json:"createTime" gorm:"column:createTime"`
	UpdateTime time.Time `json:"updateTime" gorm:"column:updateTime"`
}

func (userRow) TableName() string { return "user" }

type profileRow struct {
	ID       int    `json:"id"`
	Gender   int    `json:"gender"`
	Avatar   string `json:"avatar"`
	Address  string `json:"address"`
	Email    string `json:"email"`
	UserID   int    `json:"userId" gorm:"column:userId"`
	NickName string `json:"nickName" gorm:"column:nickName"`
}

func (profileRow) TableName() string { return "profile" }

type roleRow struct {
	ID     int    `json:"id"`
	Code   string `json:"code"`
	Name   string `json:"name"`
	Enable bool   `json:"enable"`
}

func (roleRow) TableName() string { return "role" }

type userRoleRow struct {
	UserID int `gorm:"column:userId"`
	RoleID int `gorm:"column:roleId"`
}

func (userRoleRow) TableName() string { return "user_roles_role" }
