#!/usr/bin/env bash
# stander agent 安装 / 升级脚本（spec 0004）
#
# 用法：
#   install.sh <控制端地址> <节点密钥> [--no-log] [额外 agent 参数…]   安装；已安装时覆盖安装（升级二进制 + 按新参数重写 unit）
#   install.sh install -a <地址> -k <密钥> [--no-log] [--extra "<额外 agent 参数>"]
#   install.sh upgrade                                   只升级二进制，保留现有 systemd unit
#   install.sh rollback                                  恢复上一次安装 / 升级之前的二进制、unit 与 gost 状态
#   install.sh uninstall                                 停用并删除 agent（不动 gost），并撤销网络调优
#   install.sh tune-net                                  只做节点网络调优（BBR + fq + TCP 窗口等 sysctl，spec 0010）
#   install.sh untune-net                                撤销网络调优，按记录的原值恢复
#
# 安装选项：--no-log  让 systemd 丢弃 agent 的标准输出和标准错误（含内置 gost）
# 通用选项：
#   --version vX.Y.Z   安装指定 release（默认 latest）
#   --base-url URL     release 地址前缀（默认 https://github.com/lvgj-stack/stander-forward/releases，可换镜像）
#   --force            二进制未变化也重启
#   --no-rollback      健康检查失败时不自动回滚
#   --tune-net         安装 / 升级成功后同时做网络调优（不会写进 agent 启动参数）
#
# 一键执行：bash <(curl -fsSL <本脚本地址>) <控制端地址> <节点密钥>
#           bash <(curl -fsSL <本脚本地址>) upgrade
set -euo pipefail

SERVICE_NAME="stander-agent"
BIN_NAME="stander-agent"
INSTALL_DIR="${STANDER_INSTALL_DIR:-/usr/local/bin}"
SYSTEMD_DIR="${STANDER_SYSTEMD_DIR:-/etc/systemd/system}"
STATE_DIR="${STANDER_STATE_DIR:-/var/lib/stander-agent}"
HEALTH_SECONDS="${STANDER_HEALTH_SECONDS:-15}"
BIN="$INSTALL_DIR/$BIN_NAME"
UNIT="$SYSTEMD_DIR/$SERVICE_NAME.service"
BACKUP_DIR="$STATE_DIR/backup"
GOST_MARK="$BACKUP_DIR/gost-disabled"
SYSCTL_FILE="${STANDER_SYSCTL_DIR:-/etc/sysctl.d}/99-stander-net.conf"
MODULES_FILE="${STANDER_MODULES_DIR:-/etc/modules-load.d}/stander-bbr.conf"

BASE_URL="https://github.com/lvgj-stack/stander-forward/releases"
VERSION="latest"
FORCE=0
NO_ROLLBACK=0
TUNE_NET=0
NO_LOG=0
CONTROLLER_ADDR=""
NODE_KEY=""
EXTRA_ARGS=""
TMP_DIR=""

log() { echo "==> $*"; }
warn() { echo "警告: $*" >&2; }
die() {
	echo "错误: $*" >&2
	exit 1
}

usage() {
	cat <<'USAGE'
用法：
  install.sh <控制端地址> <节点密钥> [--no-log] [额外 agent 参数…]   安装；已安装时覆盖安装（升级 + 按新参数重写 unit）
  install.sh install -a <地址> -k <密钥> [--no-log] [--extra "<额外 agent 参数>"]
  install.sh upgrade                                   只升级二进制，保留现有 systemd unit
  install.sh rollback                                  恢复上一次安装 / 升级之前的状态
  install.sh uninstall                                 停用并删除 agent（不动 gost），并撤销网络调优
  install.sh tune-net                                  只做节点网络调优（BBR + fq + TCP 窗口）
  install.sh untune-net                                撤销网络调优
安装选项：--no-log（丢弃 agent 和内置 gost 的输出，含错误日志；去掉该选项覆盖安装可恢复）
通用选项：--version vX.Y.Z（默认 latest）  --base-url URL  --force  --no-rollback
          --tune-net（安装 / 升级成功后同时做网络调优）
USAGE
}

cleanup() {
	if [ -n "$TMP_DIR" ]; then rm -rf "$TMP_DIR"; fi
}
trap cleanup EXIT

append_extra() {
	if [ -z "$EXTRA_ARGS" ]; then EXTRA_ARGS="$1"; else EXTRA_ARGS="$EXTRA_ARGS $1"; fi
}

# 解析脚本选项；返回 0 表示已消费（SHIFT_N 个参数）
SHIFT_N=0
parse_common() {
	SHIFT_N=1
	case "$1" in
	--version)
		[ $# -ge 2 ] || die "--version 需要参数"
		VERSION="$2"
		SHIFT_N=2
		;;
	--version=*) VERSION="${1#*=}" ;;
	--base-url)
		[ $# -ge 2 ] || die "--base-url 需要参数"
		BASE_URL="$2"
		SHIFT_N=2
		;;
	--base-url=*) BASE_URL="${1#*=}" ;;
	--force) FORCE=1 ;;
	--no-rollback) NO_ROLLBACK=1 ;;
	--tune-net) TUNE_NET=1 ;;
	--no-log) NO_LOG=1 ;;
	*) return 1 ;;
	esac
	return 0
}

check_env() {
	if [ "${STANDER_SKIP_ROOT_CHECK:-0}" != "1" ] && [ "$(id -u)" -ne 0 ]; then
		die "请以 root 用户运行该脚本"
	fi
	command -v systemctl >/dev/null 2>&1 || die "需要 systemd（未找到 systemctl）"
	command -v curl >/dev/null 2>&1 || die "需要 curl"
}

detect_arch() {
	case "$(uname -m)" in
	x86_64 | amd64) echo amd64 ;;
	aarch64 | arm64) echo arm64 ;;
	*) die "不支持的架构: $(uname -m)（仅支持 amd64 / arm64）" ;;
	esac
}

sha256_of() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | awk '{print $1}'
	else
		shasum -a 256 "$1" | awk '{print $1}'
	fi
}

release_url() {
	if [ "$VERSION" = "latest" ]; then
		echo "$BASE_URL/latest/download/$1"
	else
		echo "$BASE_URL/download/$VERSION/$1"
	fi
}

fetch() {
	curl -fsSL --retry 3 --connect-timeout 10 -o "$2" "$1"
}

# 下载并校验二进制，成功后路径为 $TMP_DIR/stander
download() {
	local arch asset url
	arch="$(detect_arch)"
	TMP_DIR="$(mktemp -d)"
	asset="stander-linux-$arch"
	url="$(release_url "$asset")"
	log "下载 $url"
	fetch "$url" "$TMP_DIR/stander" || die "下载失败: ${url}，请检查版本号 / 网络（可用 --base-url 指定镜像；不支持 v1.0.3）"

	local want got
	fetch "$(release_url sha256sums.txt)" "$TMP_DIR/sha256sums.txt" 2>/dev/null ||
		die "下载 sha256sums.txt 失败，无法校验: $(release_url sha256sums.txt)"
	want="$(awk -v f="$asset" '$2 == f || $2 == "*" f {print $1}' "$TMP_DIR/sha256sums.txt")"
	[ -n "$want" ] || die "sha256sums.txt 中没有 $asset"
	got="$(sha256_of "$TMP_DIR/stander")"
	[ "$want" = "$got" ] || die "sha256 校验失败: 期望 ${want}，实际 $got"
	log "sha256 校验通过"

	[ "$(head -c 4 "$TMP_DIR/stander" | tail -c 3)" = "ELF" ] || die "下载的文件不是 Linux 可执行文件"
	chmod 0755 "$TMP_DIR/stander"
}

version_of() {
	"$1" --version 2>/dev/null || echo "未知"
}

render_unit() {
	cat <<EOF
[Unit]
Description=Stander 转发 agent
After=network-online.target
Wants=network-online.target
ConditionFileIsExecutable=$BIN
StartLimitIntervalSec=0

[Service]
ExecStart=$BIN -a $CONTROLLER_ADDR -k $NODE_KEY${EXTRA_ARGS:+ $EXTRA_ARGS}
WorkingDirectory=/root
Restart=always
RestartSec=10
LimitNOFILE=1048576
EOF
	if [ "$NO_LOG" = "1" ]; then
		echo "StandardOutput=null"
		echo "StandardError=null"
	fi
	cat <<EOF

[Install]
WantedBy=multi-user.target
EOF
}

unit_wants_gost() {
	grep -q -- '--enable-gost' <<<"$(grep -E '^ExecStart=' "$1")"
}

gost_active() {
	systemctl is-active --quiet gost 2>/dev/null
}

main_pid() {
	systemctl show -p MainPID "$SERVICE_NAME" 2>/dev/null | cut -d= -f2
}

show_failure_logs() {
	# 升级和回滚沿用已有 unit，不能只看本次命令行的 --no-log。
	if grep -qxF 'StandardError=null' "$UNIT"; then
		warn "当前服务已关闭 agent 日志，下方可能只有服务事件和历史日志。排查时可去掉 --no-log 覆盖安装。"
	fi
	journalctl -u "$SERVICE_NAME" -n 30 --no-pager 2>/dev/null || true
}

# 服务需在 HEALTH_SECONDS 内持续 active 且主进程不变
health_check() {
	local pid i now
	log "健康检查（${HEALTH_SECONDS}s）"
	sleep 1
	pid="$(main_pid)"
	i=0
	while [ "$i" -lt "$HEALTH_SECONDS" ]; do
		if ! systemctl is-active --quiet "$SERVICE_NAME"; then
			echo "服务未处于 active 状态" >&2
			return 1
		fi
		now="$(main_pid)"
		if [ -z "$now" ] || [ "$now" = "0" ] || [ "$now" != "$pid" ]; then
			echo "服务进程已退出或重启（MainPID $pid → ${now:-无}）" >&2
			return 1
		fi
		sleep 1
		i=$((i + 1))
	done
	return 0
}

backup() {
	mkdir -p "$BACKUP_DIR"
	rm -f "$BACKUP_DIR/$BIN_NAME" "$BACKUP_DIR/$SERVICE_NAME.service" "$GOST_MARK"
	if [ -f "$BIN" ]; then cp -p "$BIN" "$BACKUP_DIR/$BIN_NAME"; fi
	if [ -f "$UNIT" ]; then cp -p "$UNIT" "$BACKUP_DIR/$SERVICE_NAME.service"; fi
}

restore() {
	[ -f "$BACKUP_DIR/$BIN_NAME" ] || die "没有可回滚的备份（${BACKUP_DIR}）"
	log "恢复备份"
	systemctl stop "$SERVICE_NAME" 2>/dev/null || true
	install -m 0755 "$BACKUP_DIR/$BIN_NAME" "$BIN"
	if [ -f "$BACKUP_DIR/$SERVICE_NAME.service" ]; then
		cp -p "$BACKUP_DIR/$SERVICE_NAME.service" "$UNIT"
	fi
	systemctl daemon-reload || true
	if [ -f "$GOST_MARK" ]; then
		log "重新启用独立 gost 服务"
		systemctl enable --now gost || warn "启用 gost 失败"
		rm -f "$GOST_MARK"
	fi
	systemctl enable "$SERVICE_NAME" >/dev/null 2>&1 || true
	systemctl restart "$SERVICE_NAME" || true
}

# 安装 / 升级的公共流程。$1 = 新 unit 内容所在文件（为空表示保留现有 unit）
deploy() {
	local new_unit="$1" unit_for_gost
	backup

	unit_for_gost="${new_unit:-$UNIT}"
	if unit_wants_gost "$unit_for_gost" && gost_active; then
		log "agent 已内置 gost，停用独立 gost 服务（文件保留，回滚时恢复）"
		systemctl disable --now gost
		touch "$GOST_MARK"
	fi

	log "停止服务并替换二进制"
	systemctl stop "$SERVICE_NAME" 2>/dev/null || true
	install -m 0755 "$TMP_DIR/stander" "$BIN"
	if [ -n "$new_unit" ]; then
		cp "$new_unit" "$UNIT"
		chmod 0644 "$UNIT"
	fi
	# 以下失败交给健康检查判定并回滚，不能让 set -e 直接退出
	systemctl daemon-reload || true
	systemctl enable "$SERVICE_NAME" >/dev/null 2>&1 || warn "systemctl enable 失败"
	systemctl restart "$SERVICE_NAME" || true

	if health_check; then
		log "完成，当前版本: $(version_of "$BIN")"
		return 0
	fi
	show_failure_logs
	if [ "$NO_ROLLBACK" = "1" ]; then
		die "新版本启动失败（--no-rollback，未回滚），请查看上方日志"
	fi
	if [ -f "$BACKUP_DIR/$BIN_NAME" ]; then
		restore
		die "新版本启动失败，已回滚到之前的版本，请查看上方日志"
	fi
	die "新版本启动失败，且没有可回滚的旧版本，请查看上方日志"
}

unchanged() {
	# $1 = 新 unit 文件（可为空）
	[ "$FORCE" = "0" ] || return 1
	[ -f "$BIN" ] || return 1
	[ "$(sha256_of "$BIN")" = "$(sha256_of "$TMP_DIR/stander")" ] || return 1
	if [ -n "$1" ]; then cmp -s "$1" "$UNIT" || return 1; fi
	systemctl is-active --quiet "$SERVICE_NAME"
}

# ---- 节点网络调优（spec 0010）----

# 「key = value」，value 中的多个数字用单个空格分隔
NET_SYSCTLS="net.core.rmem_max = 33554432
net.core.wmem_max = 33554432
net.ipv4.tcp_rmem = 4096 131072 33554432
net.ipv4.tcp_wmem = 4096 65536 33554432
net.ipv4.tcp_slow_start_after_idle = 0
net.ipv4.tcp_mtu_probing = 1
net.core.somaxconn = 4096
net.ipv4.tcp_max_syn_backlog = 8192"
BBR_SYSCTLS="net.core.default_qdisc = fq
net.ipv4.tcp_congestion_control = bbr"

require_root() {
	if [ "${STANDER_SKIP_ROOT_CHECK:-0}" != "1" ] && [ "$(id -u)" -ne 0 ]; then
		die "请以 root 用户运行该脚本"
	fi
	command -v sysctl >/dev/null 2>&1 || die "需要 sysctl"
}

sysctl_get() {
	{ sysctl -n "$1" 2>/dev/null || true; } | tr -s '[:space:]' ' ' | sed 's/^ //; s/ $//'
}

bbr_available() {
	modprobe tcp_bbr >/dev/null 2>&1 || true
	grep -qx bbr <<<"$(sysctl_get net.ipv4.tcp_available_congestion_control | tr ' ' '\n')"
}

# 生成配置文件：头部以注释记录原值（已有本脚本的配置时沿用其中记录的原值），便于 untune-net 恢复
render_sysctl() {
	local lines="$1" key old
	echo "# stander agent 网络调优（install.sh tune-net 生成，install.sh untune-net 撤销，spec 0010）"
	printf '%s\n' "$lines" | while IFS= read -r line; do
		key="${line%% = *}"
		old=""
		if [ -f "$SYSCTL_FILE" ]; then
			old="$({ grep -m1 "^# 原值 $key = " "$SYSCTL_FILE" || true; } | sed "s/^# 原值 $key = //")"
		fi
		[ -n "$old" ] || old="$(sysctl_get "$key")"
		[ -z "$old" ] || echo "# 原值 $key = $old"
	done
	printf '%s\n' "$lines"
}

cmd_tune_net() {
	require_root
	local lines="$NET_SYSCTLS" tmp
	if bbr_available; then
		lines="$BBR_SYSCTLS
$lines"
		mkdir -p "$(dirname "$MODULES_FILE")"
		echo tcp_bbr >"$MODULES_FILE"
	else
		warn "内核不支持 BBR（需要 4.9+ 且有 tcp_bbr 模块），跳过拥塞控制，只调整 TCP 窗口等参数"
	fi
	mkdir -p "$(dirname "$SYSCTL_FILE")"
	tmp="$SYSCTL_FILE.tmp"
	render_sysctl "$lines" >"$tmp"
	mv "$tmp" "$SYSCTL_FILE"
	chmod 0644 "$SYSCTL_FILE"
	sysctl -e -p "$SYSCTL_FILE" >/dev/null 2>&1 || true
	# 逐项读回校验：busybox 等实现写入失败时退出码仍为 0
	local failed
	failed="$(printf '%s\n' "$lines" | while IFS= read -r line; do
		[ "$(sysctl_get "${line%% = *}")" = "${line#* = }" ] || printf ' %s' "${line%% = *}"
	done)"
	if [ -z "$failed" ]; then
		log "网络调优已生效（${SYSCTL_FILE}）"
	else
		warn "以下参数未能生效（容器 / OpenVZ 等环境可能没有权限）:${failed}；配置已写入 $SYSCTL_FILE"
	fi
	log "当前拥塞控制: $(sysctl_get net.ipv4.tcp_congestion_control)"
}

cmd_untune_net() {
	require_root
	if [ ! -f "$SYSCTL_FILE" ]; then
		rm -f "$MODULES_FILE"
		log "未做过网络调优，无需撤销"
		return 0
	fi
	local restore
	restore="$({ grep "^# 原值 " "$SYSCTL_FILE" || true; } | sed 's/^# 原值 //')"
	rm -f "$SYSCTL_FILE" "$MODULES_FILE"
	printf '%s\n' "$restore" | while IFS= read -r line; do
		[ -n "$line" ] || continue
		sysctl -w "${line%% = *}=${line#* = }" >/dev/null 2>&1 || warn "恢复 ${line%% = *} 失败"
	done
	log "已撤销网络调优（删除配置文件并按原值恢复）"
}

# 安装 / 升级带 --tune-net 时执行；失败不影响已经成功的安装
maybe_tune_net() {
	[ "$TUNE_NET" = "1" ] || return 0
	(cmd_tune_net) || warn "网络调优失败，可稍后执行 install.sh tune-net 重试"
}

cmd_install() {
	[ -n "$CONTROLLER_ADDR" ] || die "缺少控制端地址"
	[ -n "$NODE_KEY" ] || die "缺少节点密钥"
	case "$CONTROLLER_ADDR$NODE_KEY" in *[[:space:]]*) die "控制端地址 / 节点密钥不能包含空白字符" ;; esac
	if [[ $EXTRA_ARGS =~ (^|[[:space:]])--no-log([[:space:]]|=|$) ]]; then
		die "请将 --no-log 作为独立安装选项传入，不能放在 agent 参数中"
	fi
	check_env
	download
	render_unit >"$TMP_DIR/unit"
	if [ -f "$UNIT" ]; then
		log "检测到已安装的 agent（$(version_of "$BIN")），执行覆盖安装"
	fi
	if unchanged "$TMP_DIR/unit"; then
		log "二进制与配置均未变化，无需重启（$(version_of "$BIN")）；如需强制重启请加 --force"
		maybe_tune_net
		return 0
	fi
	deploy "$TMP_DIR/unit"
	maybe_tune_net
}

cmd_upgrade() {
	check_env
	if [ ! -f "$UNIT" ] || [ ! -f "$BIN" ]; then
		die "未安装 agent（找不到 $UNIT 或 ${BIN}），请使用安装命令"
	fi
	log "当前版本: $(version_of "$BIN")"
	download
	if unchanged ""; then
		log "已是该版本，无需升级；如需强制重启请加 --force"
		maybe_tune_net
		return 0
	fi
	deploy ""
	maybe_tune_net
}

cmd_rollback() {
	check_env
	restore
	if health_check; then
		log "回滚完成，当前版本: $(version_of "$BIN")"
	else
		show_failure_logs
		die "回滚后服务仍未正常运行，请查看上方日志"
	fi
}

cmd_uninstall() {
	check_env
	systemctl disable --now "$SERVICE_NAME" 2>/dev/null || true
	rm -f "$UNIT" "$BIN"
	rm -rf "$STATE_DIR"
	systemctl daemon-reload
	if [ -f "$SYSCTL_FILE" ] || [ -f "$MODULES_FILE" ]; then
		(cmd_untune_net) || warn "撤销网络调优失败"
	fi
	log "已卸载 agent（独立 gost 服务如有需要请自行处理）"
}

main() {
	[ $# -gt 0 ] || {
		usage
		exit 1
	}
	local cmd="$1"
	case "$cmd" in
	-h | --help | help)
		usage
		exit 0
		;;
	install)
		shift
		while [ $# -gt 0 ]; do
			case "$1" in
			-a | --controller)
				[ $# -ge 2 ] || die "$1 需要参数"
				CONTROLLER_ADDR="$2"
				shift 2
				;;
			-k | --key)
				[ $# -ge 2 ] || die "$1 需要参数"
				NODE_KEY="$2"
				shift 2
				;;
			--extra)
				[ $# -ge 2 ] || die "--extra 需要参数"
				append_extra "$2"
				shift 2
				;;
			--)
				shift
				while [ $# -gt 0 ]; do
					append_extra "$1"
					shift
				done
				;;
			*)
				parse_common "$@" || die "未知参数: $1"
				shift "$SHIFT_N"
				;;
			esac
		done
		cmd_install
		;;
	upgrade | rollback | uninstall | tune-net | untune-net)
		shift
		while [ $# -gt 0 ]; do
			parse_common "$@" || die "未知参数: $1"
			shift "$SHIFT_N"
		done
		[ "$NO_LOG" = "0" ] || die "--no-log 仅适用于安装，要修改日志设置请按原参数覆盖安装"
		case "$cmd" in
		tune-net) cmd_tune_net ;;
		untune-net) cmd_untune_net ;;
		*) "cmd_$cmd" ;;
		esac
		;;
	-*)
		die "未知参数: $1（安装请使用: install.sh <控制端地址> <节点密钥>）"
		;;
	*)
		# 兼容旧命令：install.sh <地址> <密钥> [额外参数…]
		CONTROLLER_ADDR="$1"
		shift
		case "${1:-}" in
		"" | -*) ;; # 缺少密钥，交给 cmd_install 报错
		*)
			NODE_KEY="$1"
			shift
			;;
		esac
		while [ $# -gt 0 ]; do
			if parse_common "$@"; then
				shift "$SHIFT_N"
			else
				append_extra "$1"
				shift
			fi
		done
		cmd_install
		;;
	esac
}

main "$@"
