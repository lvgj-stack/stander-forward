create table chains
(
    id         bigint unsigned auto_increment
        primary key,
    created_at datetime(3)  null,
    updated_at datetime(3)  null,
    deleted_at datetime(3)  null,
    chain_name varchar(255) null,
    ip         varchar(255) null,
    port       int          null,
    protocol   varchar(255) null,
    `key`      varchar(255) null,
    node_id    bigint       not null
);

create index idx_chains_deleted_at
    on chains (deleted_at);

create table nodes
(
    id         bigint unsigned auto_increment
        primary key,
    created_at datetime(3)                 null,
    updated_at datetime(3)                 null,
    deleted_at datetime(3)                 null,
    node_name  varchar(255)                null,
    ip         varchar(255)                null,
    port       int                         null,
    `key`      varchar(255)                null,
    status     varchar(255) default '8123' null,
    node_type  varchar(255)                null,
    ipv4       varchar(255)                null,
    ipv6       varchar(255)                null,
    agent_version varchar(64)              null
);

create table permission
(
    id          int          null,
    name        varchar(255) null,
    code        varchar(50)  null,
    type        varchar(255) null,
    parentId    int          null,
    path        varchar(255) null,
    redirect    varchar(255) null,
    icon        varchar(255) null,
    component   varchar(255) null,
    layout      varchar(255) null,
    keepAlive   tinyint      null,
    method      varchar(255) null,
    description varchar(255) null,
    `show`      tinyint      null,
    enable      tinyint      null,
    `order`     int          null
);

create table profile
(
    id       int          null,
    gender   int          null,
    avatar   varchar(255) null,
    address  varchar(255) null,
    email    varchar(255) null,
    userId   int          null,
    nickName varchar(10)  null
);

create table role
(
    id     int         null,
    code   varchar(50) null,
    name   varchar(50) null,
    enable tinyint     null
);

create table role_permissions_permission
(
    roleId       int null,
    permissionId int null
);

create table rules
(
    id          bigint unsigned auto_increment
        primary key,
    created_at  datetime(3)      null,
    updated_at  datetime(3)      null,
    deleted_at  datetime(3)      null,
    rule_name   varchar(255)     null,
    node_id     bigint           null,
    chain_id    bigint           null,
    listen_port int              null,
    remote_addr varchar(255)     null,
    protocol    varchar(255)     null,
    traffic     bigint default 0 not null,
    user_id     int              null,
    -- 已暂停（spec 0021）：agent 上不监听，注册时不下发。老库由控制面启动时 model.Migrate 自动补齐。
    paused      tinyint(1) default 0 not null comment '已暂停：agent 上不监听，注册时不下发'
);

create table user
(
    id                 int          null,
    username           varchar(50)  null,
    password           varchar(255) null,
    enable             tinyint      null,
    createTime         datetime(6)  null,
    updateTime         datetime(6)  null,
    -- 套餐（spec 0013）：plan_id = 0 表示未绑定；expiration_time 为空表示永不过期；
    -- reset_traffic_time 是当前流量周期的结束时刻；period_used 是当前周期已用计费流量（字节）。
    -- period_used 由控制面启动时 model.Migrate 自动补齐（老库）。
    plan_id            bigint       not null default 0,
    expiration_time    datetime(3)  null,
    reset_traffic_time datetime(3)  null,
    period_used        bigint       not null default 0 comment '当前流量周期已用计费流量（字节）'
);

-- 流量套餐。period：0 月 / 1 季 / 2 半年 / 3 年；total_traffic 为每个周期的计费流量（字节）。
create table traffic_plan
(
    id            bigint unsigned auto_increment
        primary key,
    created_at    datetime(3)  null,
    updated_at    datetime(3)  null,
    deleted_at    datetime(3)  null,
    total_traffic bigint       not null comment '消耗',
    period        int          null,
    plan_name     varchar(255) null
);

create index idx_udt_deleted_at
    on traffic_plan (deleted_at);

-- 用户每日计费流量（spec 0011 写入），用于近 30 天流量图。
create table user_daily_traffic
(
    created_at    datetime(3) null,
    updated_at    datetime(3) null,
    deleted_at    datetime(3) null,
    date          date        not null,
    total_traffic bigint      not null comment '消耗',
    user_id       int         not null,
    primary key (date, user_id)
);

create index idx_udt_deleted_at
    on user_daily_traffic (deleted_at);

create table user_roles_role
(
    userId int null,
    roleId int null
);


INSERT INTO `permission` VALUES (1,'资源管理','Resource_Mgt','MENU',2,'/pms/resource',NULL,'i-fe:list','/src/views/pms/resource/index.vue',NULL,NULL,NULL,NULL,1,1,1),(2,'系统管理','SysMgt','MENU',NULL,NULL,NULL,'i-fe:grid',NULL,NULL,NULL,NULL,NULL,1,1,2),(3,'角色管理','RoleMgt','MENU',2,'/pms/role',NULL,'i-fe:user-check','/src/views/pms/role/index.vue',NULL,NULL,NULL,NULL,1,1,2),(4,'用户管理','UserMgt','MENU',2,'/pms/user',NULL,'i-fe:user','/src/views/pms/user/index.vue',NULL,1,NULL,NULL,1,1,3),(5,'分配用户','RoleUser','MENU',3,'/pms/role/user/:roleId',NULL,'i-fe:user-plus','/src/views/pms/role/role-user.vue','full',NULL,NULL,NULL,0,1,1),(6,'业务示例','Demo','MENU',NULL,NULL,NULL,'i-fe:grid',NULL,NULL,NULL,NULL,NULL,1,1,1),(7,'图片上传','ImgUpload','MENU',6,'/demo/upload',NULL,'i-fe:image','/src/views/demo/upload/index.vue','',1,NULL,NULL,1,1,2),(8,'个人资料','UserProfile','MENU',NULL,'/profile',NULL,'i-fe:user','/src/views/profile/index.vue',NULL,NULL,NULL,NULL,0,1,99),(9,'基础功能','Base','MENU',NULL,'',NULL,'i-fe:grid',NULL,'',NULL,NULL,NULL,1,1,0),(10,'基础组件','BaseComponents','MENU',9,'/base/components',NULL,'i-me:awesome','/src/views/base/index.vue',NULL,NULL,NULL,NULL,1,1,1),(11,'Unocss','Unocss','MENU',9,'/base/unocss',NULL,'i-me:awesome','/src/views/base/unocss.vue',NULL,NULL,NULL,NULL,1,1,2),(12,'KeepAlive','KeepAlive','MENU',9,'/base/keep-alive',NULL,'i-me:awesome','/src/views/base/keep-alive.vue',NULL,1,NULL,NULL,1,1,3),(13,'创建新用户','AddUser','BUTTON',4,NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,1,1,1),(14,'图标 Icon','Icon','MENU',9,'/base/icon',NULL,'i-fe:feather','/src/views/base/unocss-icon.vue','',NULL,NULL,NULL,1,1,0),(15,'MeModal','TestModal','MENU',9,'/testModal',NULL,'i-me:dialog','/src/views/base/test-modal.vue',NULL,NULL,NULL,NULL,1,1,5),(21,'服务器','Server','MENU',NULL,'/servers','','i-fe:server','/src/views/servers/index.vue','',0,'','',1,1,10),(22,'转发链','Chain','MENU',NULL,'/chains','','i-fe:fast-forward','/src/views/chains/index.vue','',0,'','',1,1,11),(23,'转发规则','Rule','MENU',NULL,'/rules','','i-fe:list','/src/views/rule/index.vue','',0,'/src/views/rule/index.vue','',1,1,12);
INSERT INTO `profile` VALUES (1,0,'https://wpimg.wallstcn.com/f778738c-e4f8-4870-b634-56703b4acafe.gif?imageView2/1/w/80/h/80','123123',NULL,1,'admin'),(3,0,'https://api.dicebear.com/7.x/miniavs/svg?seed=412','asdas','lvgj1998@gmail.com',3,'user01');
INSERT INTO `role` VALUES (1,'SUPER_ADMIN','超级管理员',1),(2,'ROLE_QA','质检员',1),(4,'USER','普通用户',1);
INSERT INTO `role_permissions_permission` VALUES (2,1),(2,2),(2,3),(2,4),(2,5),(2,9),(2,10),(2,11),(2,12),(2,14),(2,15),(4,8),(4,21),(4,22),(4,23);
INSERT INTO `user` (id, username, password, enable, createTime, updateTime) VALUES (1,'admin','53d3c4c5c5f07891133f49250f6f13d9',1,'2023-11-18 16:18:59.150632','2024-10-12 08:07:01.652188'),(3,'user01','53d3c4c5c5f07891133f49250f6f13d9',1,'2024-10-13 22:55:16.601588','2024-10-13 22:55:16.601588');
INSERT INTO `user_roles_role` VALUES (1,1),(1,2),(1,4),(3,4);
-- 控制面通用键值配置。目前只有 relay_tls：节点间 relay+tls 隧道证书（见 pkg/relaytls）。
-- 控制面启动时也会 CREATE TABLE IF NOT EXISTS，此处 DDL 须与 relaytls.createTableSQL 保持一致。
create table if not exists system_settings
(
    name       varchar(64) not null
        primary key,
    value      mediumtext  not null,
    created_at datetime(3) null,
    updated_at datetime(3) null
) default charset = utf8mb4;

-- 流量统计与运行指标（spec 0011）。控制面启动时也会 CREATE TABLE IF NOT EXISTS，此处 DDL 须与 pkg/model/stats.go 保持一致。
CREATE TABLE IF NOT EXISTS rule_traffic_hourly (
  rule_id      BIGINT   NOT NULL,
  hour         DATETIME NOT NULL,
  node_id      BIGINT   NOT NULL,
  exit_node_id BIGINT   NOT NULL DEFAULT 0 COMMENT '出口节点（隧道所在节点），直连为 0',
  user_id      INT      NOT NULL DEFAULT 0,
  up_bytes     BIGINT   NOT NULL DEFAULT 0,
  down_bytes   BIGINT   NOT NULL DEFAULT 0,
  raw_bytes    BIGINT   NOT NULL DEFAULT 0,
  billed_bytes BIGINT   NOT NULL DEFAULT 0,
  conns        BIGINT   NOT NULL DEFAULT 0,
  dial_ok      BIGINT   NOT NULL DEFAULT 0,
  dial_fails   BIGINT   NOT NULL DEFAULT 0,
  dial_millis  BIGINT   NOT NULL DEFAULT 0,
  peak_conns   BIGINT   NOT NULL DEFAULT 0,
  PRIMARY KEY (rule_id, hour),
  KEY idx_rth_hour (hour),
  KEY idx_rth_user_hour (user_id, hour),
  KEY idx_rth_node_hour (node_id, hour),
  KEY idx_rth_exit_hour (exit_node_id, hour)
) DEFAULT CHARSET = utf8mb4;

CREATE TABLE IF NOT EXISTS rule_status (
  rule_id      BIGINT      NOT NULL PRIMARY KEY,
  node_id      BIGINT      NOT NULL,
  active_conns BIGINT      NOT NULL DEFAULT 0,
  udp_sessions BIGINT      NOT NULL DEFAULT 0,
  up_rate      BIGINT      NOT NULL DEFAULT 0,
  down_rate    BIGINT      NOT NULL DEFAULT 0,
  updated_at   DATETIME(3) NOT NULL
) DEFAULT CHARSET = utf8mb4;

CREATE TABLE IF NOT EXISTS node_status (
  node_id        BIGINT      NOT NULL PRIMARY KEY,
  last_report_at DATETIME(3) NULL,
  last_full_at   DATETIME(3) NULL,
  agent_uptime   BIGINT      NOT NULL DEFAULT 0,
  cpus           INT         NOT NULL DEFAULT 0,
  cpu_percent    DOUBLE      NOT NULL DEFAULT 0,
  load1          DOUBLE      NOT NULL DEFAULT 0,
  mem_total      BIGINT      NOT NULL DEFAULT 0,
  mem_used       BIGINT      NOT NULL DEFAULT 0,
  net_rx         BIGINT      NOT NULL DEFAULT 0,
  net_tx         BIGINT      NOT NULL DEFAULT 0,
  rx_rate        BIGINT      NOT NULL DEFAULT 0,
  tx_rate        BIGINT      NOT NULL DEFAULT 0,
  active_conns   BIGINT      NOT NULL DEFAULT 0,
  udp_sessions   BIGINT      NOT NULL DEFAULT 0,
  goroutines     INT         NOT NULL DEFAULT 0
) DEFAULT CHARSET = utf8mb4;

CREATE TABLE IF NOT EXISTS stats_batches (
  node_id    BIGINT      NOT NULL,
  batch_id   VARCHAR(64) NOT NULL,
  created_at DATETIME(3) NOT NULL,
  PRIMARY KEY (node_id, batch_id),
  KEY idx_sb_created_at (created_at)
) DEFAULT CHARSET = utf8mb4;

-- 入口可选出口（spec 0020）：某个节点（规则所在的入口）没有行表示不限制，可选全部出口。
-- 控制面启动时也会 CREATE TABLE IF NOT EXISTS，此处 DDL 须与 pkg/model/node_exits.go 保持一致。
CREATE TABLE IF NOT EXISTS node_allowed_exits (
  node_id      BIGINT      NOT NULL COMMENT '规则所在节点（入口）',
  exit_node_id BIGINT      NOT NULL COMMENT '允许使用其隧道的出口节点',
  created_at   DATETIME(3) NOT NULL,
  PRIMARY KEY (node_id, exit_node_id),
  KEY idx_nae_exit (exit_node_id)
) DEFAULT CHARSET = utf8mb4;

-- 域名登记（spec 0024），zone_id 为空表示仅查询。与 pkg/model/domains.go 保持一致。
CREATE TABLE IF NOT EXISTS domains (
  id         BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  name       VARCHAR(253) CHARACTER SET ascii NOT NULL,
  remark     VARCHAR(255) NOT NULL DEFAULT '',
  zone_id    VARCHAR(32) NOT NULL DEFAULT '',
  created_at DATETIME(3) NOT NULL,
  UNIQUE KEY uk_domains_name (name)
) DEFAULT CHARSET = utf8mb4;

-- 规则域名绑定（spec 0026 / 0033）。owner 为空表示复用已有解析，解绑时保留。
CREATE TABLE IF NOT EXISTS rule_domains (
  id          BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  rule_id     BIGINT UNSIGNED NOT NULL,
  domain_id   BIGINT UNSIGNED NOT NULL,
  node_id     BIGINT UNSIGNED NOT NULL,
  name        VARCHAR(253) CHARACTER SET ascii NOT NULL,
  mode        VARCHAR(8) NOT NULL,
  address     VARCHAR(45) NOT NULL,
  target      VARCHAR(64) NOT NULL,
  record_id   VARCHAR(32) NOT NULL DEFAULT '',
  owner       VARCHAR(36) NOT NULL DEFAULT '',
  state       VARCHAR(16) NOT NULL,
  edge_id     VARCHAR(32) NOT NULL DEFAULT '',
  preset      VARCHAR(24) NOT NULL DEFAULT '',
  origin_cert VARCHAR(64) NOT NULL DEFAULT '',
  created_at  DATETIME(3) NOT NULL,
  UNIQUE KEY uk_rule_domains_name (name),
  KEY idx_rule_domains_rule (rule_id),
  KEY idx_rule_domains_node (node_id),
  KEY idx_rule_domains_domain (domain_id)
) DEFAULT CHARSET = utf8mb4;

CREATE TABLE IF NOT EXISTS assistant_run (
  id CHAR(36) PRIMARY KEY, uid BIGINT NOT NULL, role_code VARCHAR(64) NOT NULL,
  request_id CHAR(36) NOT NULL, request_digest CHAR(64) NOT NULL, rule_id BIGINT NOT NULL,
  state VARCHAR(24) NOT NULL, version BIGINT NOT NULL DEFAULT 1,
  checkpoint JSON NOT NULL, proposal JSON, expires_at DATETIME(6),
  operation_id CHAR(36) UNIQUE, lease_owner VARCHAR(128), lease_until DATETIME(6),
  created_at DATETIME(6) NOT NULL, updated_at DATETIME(6) NOT NULL,
  UNIQUE KEY dedup (uid, request_id), KEY queue_scan (state, lease_until),
  KEY history (uid, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS assistant_event (
  run_id CHAR(36) NOT NULL, seq BIGINT NOT NULL, kind VARCHAR(32) NOT NULL,
  actor VARCHAR(96) NOT NULL, payload JSON NOT NULL, created_at DATETIME(6) NOT NULL,
  PRIMARY KEY (run_id, seq), KEY retention (created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
