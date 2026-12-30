#!/usr/bin/env bash
# install.sh 的场景测试（spec 0004）：用 PATH 中的桩命令模拟 curl / systemctl / uname，不需要 root、systemd 与网络。
# 兼容 macOS 自带的 bash 3.2。运行：bash controller/scripts/install_test.sh
# 断言统一写成 `条件 && ok || fail`（ok 恒返回 0）
# shellcheck disable=SC2015
set -uo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
SCRIPT="$HERE/install.sh"
BASE="https://example.invalid/releases"
PASS=0
FAIL=0
CURRENT=""
ROOT=""

sha() {
	if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | awk '{print $1}'; else shasum -a 256 "$1" | awk '{print $1}'; fi
}

# 生成一个「二进制」：ELF 头 + 标记文本。内容含 CRASH 时桩 systemctl 让服务起不来。
mkbin() { printf '\177ELF %s\n' "$2" >"$1"; }

# 发布一个 release：$1 版本 $2 架构列表 $3 标记（CRASH 表示启动即崩溃）$4 是否写 sha256sums（1/0）
publish() {
	local ver="$1" arches="$2" mark="$3" sums="$4" dir a
	dir="$ROOT/releases/download/$ver"
	mkdir -p "$dir"
	: >"$dir/sha256sums.txt.tmp"
	for a in $arches; do
		mkbin "$dir/stander-linux-$a" "$ver-$a $mark"
		echo "$(sha "$dir/stander-linux-$a")  stander-linux-$a" >>"$dir/sha256sums.txt.tmp"
	done
	if [ "$sums" = "1" ]; then mv "$dir/sha256sums.txt.tmp" "$dir/sha256sums.txt"; else rm -f "$dir/sha256sums.txt.tmp"; fi
}

set_latest() {
	rm -rf "$ROOT/releases/latest"
	mkdir -p "$ROOT/releases/latest"
	ln -s "$ROOT/releases/download/$1" "$ROOT/releases/latest/download"
}

setup() {
	ROOT="$(mktemp -d)"
	mkdir -p "$ROOT/bin" "$ROOT/usr/bin" "$ROOT/systemd" "$ROOT/svc" "$ROOT/state"
	export FAKE_ROOT="$ROOT" FAKE_ARCH="x86_64"
	export STANDER_INSTALL_DIR="$ROOT/usr/bin" STANDER_SYSTEMD_DIR="$ROOT/systemd" STANDER_STATE_DIR="$ROOT/state"
	export STANDER_HEALTH_SECONDS=3 STANDER_SKIP_ROOT_CHECK=1

	cat >"$ROOT/bin/curl" <<'EOF'
#!/usr/bin/env bash
out="" url=""
while [ $# -gt 0 ]; do
	case "$1" in
	-o) out="$2"; shift 2 ;;
	--retry | --connect-timeout) shift 2 ;;
	-*) shift ;;
	*) url="$1"; shift ;;
	esac
done
echo "curl $url" >>"$FAKE_ROOT/calls"
src="$FAKE_ROOT/releases/${url#https://example.invalid/releases/}"
[ -f "$src" ] || exit 22
cp "$src" "$out"
EOF
	cat >"$ROOT/bin/uname" <<'EOF'
#!/usr/bin/env bash
echo "$FAKE_ARCH"
EOF
	cat >"$ROOT/bin/sleep" <<'EOF'
#!/usr/bin/env bash
exit 0
EOF
	cat >"$ROOT/bin/journalctl" <<'EOF'
#!/usr/bin/env bash
echo "fake journal"
EOF
	# 服务状态：$FAKE_ROOT/svc/<name>.active（存在即 active）、<name>.pid、<name>.enabled
	cat >"$ROOT/bin/systemctl" <<'EOF'
#!/usr/bin/env bash
echo "systemctl $*" >>"$FAKE_ROOT/calls"
S="$FAKE_ROOT/svc"
now=0
args=""
for a in "$@"; do
	case "$a" in
	--quiet) ;;
	--now) now=1 ;;
	*) args="$args $a" ;;
	esac
done
set -- $args
cmd="$1"
shift || true
start() {
	if [ "$1" = "stander-agent" ] && grep -q CRASH "$STANDER_INSTALL_DIR/stander-agent" 2>/dev/null; then
		rm -f "$S/$1.active"
		return 0
	fi
	touch "$S/$1.active"
	echo $((RANDOM + 1)) >"$S/$1.pid"
}
case "$cmd" in
is-active) [ -f "$S/$1.active" ] ;;
show) # show -p MainPID name
	name="$3"
	if [ -f "$S/$name.active" ]; then echo "MainPID=$(cat "$S/$name.pid")"; else echo "MainPID=0"; fi ;;
start | restart) start "$1" ;;
stop) rm -f "$S/$1.active" ;;
enable) touch "$S/$1.enabled"; [ "$now" = 0 ] || start "$1" ;;
disable) rm -f "$S/$1.enabled"; [ "$now" = 0 ] || rm -f "$S/$1.active" ;;
daemon-reload) ;;
*) echo "unexpected systemctl $cmd" >&2; exit 1 ;;
esac
EOF
	# sysctl：$FAKE_ROOT/sysctl/<key> 存当前值；FAKE_SYSCTL_DENY 中的 key 写入失败（模拟容器无权限）
	cat >"$ROOT/bin/sysctl" <<'EOF'
#!/usr/bin/env bash
echo "sysctl $*" >>"$FAKE_ROOT/calls"
D="$FAKE_ROOT/sysctl"
set_key() {
	case " ${FAKE_SYSCTL_DENY:-} " in *" $1 "*) echo "sysctl: permission denied on key \"$1\"" >&2; return 1 ;; esac
	printf '%s\n' "$2" >"$D/$1"
}
case "$1" in
-n) [ -f "$D/$2" ] && cat "$D/$2" ;;
-w) set_key "${2%%=*}" "${2#*=}" ;;
-e)
	[ "$2" = "-p" ] || exit 2
	rc=0
	while IFS= read -r line; do
		case "$line" in "" | "#"*) continue ;; esac
		set_key "${line%% = *}" "${line#* = }" || rc=1
	done <"$3"
	exit $rc
	;;
*) exit 2 ;;
esac
EOF
	cat >"$ROOT/bin/modprobe" <<'EOF'
#!/usr/bin/env bash
echo "modprobe $*" >>"$FAKE_ROOT/calls"
EOF
	mkdir -p "$ROOT/sysctl" "$ROOT/sysctl.d" "$ROOT/modules-load.d"
	echo "reno cubic bbr" >"$ROOT/sysctl/net.ipv4.tcp_available_congestion_control"
	echo cubic >"$ROOT/sysctl/net.ipv4.tcp_congestion_control"
	echo pfifo_fast >"$ROOT/sysctl/net.core.default_qdisc"
	printf '4096\t131072\t6291456\n' >"$ROOT/sysctl/net.ipv4.tcp_rmem"
	echo 212992 >"$ROOT/sysctl/net.core.rmem_max"
	echo 4096 >"$ROOT/sysctl/net.core.somaxconn"
	export STANDER_SYSCTL_DIR="$ROOT/sysctl.d" STANDER_MODULES_DIR="$ROOT/modules-load.d"
	unset FAKE_SYSCTL_DENY
	chmod +x "$ROOT/bin/"*
	export PATH="$ROOT/bin:$PATH"
	: >"$ROOT/calls"

	publish v1.0.3 "" "" 0
	mkbin "$ROOT/releases/download/v1.0.3/stander" "v1.0.3-legacy"
	publish v5.0.0 "amd64 arm64" "" 0
	publish v2.0.0 "amd64 arm64" "" 1
	publish v3.0.0 "amd64 arm64" "" 1
	publish v9.9.9 "amd64 arm64" "CRASH" 1
	set_latest v2.0.0
}

teardown() { rm -rf "$ROOT"; }

# 子命令必须是第一个参数，所以 --base-url 追加在最后
run_install() { bash "$SCRIPT" "$@" --base-url "$BASE" >"$ROOT/out" 2>&1; }

fail() {
	echo "  FAIL [$CURRENT] $*"
	echo "  ---- 输出 ----"
	sed 's/^/  | /' "$ROOT/out" 2>/dev/null || true
	FAIL=$((FAIL + 1))
}
ok() { PASS=$((PASS + 1)); }

assert_bin() { grep -q "$1" "$STANDER_INSTALL_DIR/stander-agent" 2>/dev/null && ok || fail "二进制应为 $1，实际: $(cat "$STANDER_INSTALL_DIR/stander-agent" 2>/dev/null)"; }
assert_unit_has() { grep -qF -- "$1" "$STANDER_SYSTEMD_DIR/stander-agent.service" && ok || fail "unit 应包含: $1"; }
assert_active() { [ -f "$ROOT/svc/$1.active" ] && ok || fail "$1 应为 active"; }
assert_inactive() { [ ! -f "$ROOT/svc/$1.active" ] && ok || fail "$1 应为 inactive"; }
assert_out() { grep -qF -- "$1" "$ROOT/out" && ok || fail "输出应包含: $1"; }
assert_no_call() { grep -qF -- "$1" "$ROOT/calls" && fail "不应调用: $1" || ok; }
assert_call() { grep -qF -- "$1" "$ROOT/calls" && ok || fail "应调用: $1"; }
net_conf() { echo "$ROOT/sysctl.d/99-stander-net.conf"; }
assert_conf_has() { grep -qxF -- "$1" "$(net_conf)" 2>/dev/null && ok || fail "网络调优配置应包含: $1"; }
assert_sysctl() { [ "$(cat "$ROOT/sysctl/$1" 2>/dev/null)" = "$2" ] && ok || fail "sysctl $1 应为 $2，实际: $(cat "$ROOT/sysctl/$1" 2>/dev/null)"; }

t() {
	CURRENT="$1"
	setup
	"$1"
	teardown
}

# R1：前端现有命令格式的全新安装
test_fresh_install() {
	run_install 1.2.3.4:8123 KEY123 "--prefer-ipv6 --port 18124" || fail "安装应成功"
	assert_bin "v2.0.0-amd64"
	assert_unit_has "ExecStart=$STANDER_INSTALL_DIR/stander-agent -a 1.2.3.4:8123 -k KEY123 --prefer-ipv6 --port 18124"
	assert_unit_has "RestartSec=10"
	assert_active stander-agent
	[ -f "$ROOT/svc/stander-agent.enabled" ] && ok || fail "应 enable"
	assert_out "sha256 校验通过"
}

# R1：install 子命令 + arm64
test_install_subcommand_arm64() {
	FAKE_ARCH=aarch64
	run_install install -a ctl:8123 -k K --extra "--enable-gost" || fail "安装应成功"
	assert_bin "v2.0.0-arm64"
	assert_unit_has "-a ctl:8123 -k K --enable-gost"
}

test_install_missing_key() {
	run_install 1.2.3.4:8123 && fail "缺少密钥应失败" || ok
	assert_out "缺少节点密钥"
}

# R2：已安装节点再次执行安装命令 = 升级 + 重写 unit，并备份
test_reinstall_upgrades() {
	run_install 1.2.3.4:8123 KEY || fail "首次安装应成功"
	set_latest v3.0.0
	run_install 5.6.7.8:8123 KEY2 || fail "覆盖安装应成功"
	assert_out "检测到已安装的 agent"
	assert_bin "v3.0.0-amd64"
	assert_unit_has "-a 5.6.7.8:8123 -k KEY2"
	grep -q "v2.0.0-amd64" "$ROOT/state/backup/stander-agent" && ok || fail "应备份旧二进制"
	grep -qF -- "-a 1.2.3.4:8123" "$ROOT/state/backup/stander-agent.service" && ok || fail "应备份旧 unit"
}

# R2：老脚本装的节点（unit 参数不同、二进制不支持 --version）直接执行安装命令
test_reinstall_over_legacy() {
	mkbin "$STANDER_INSTALL_DIR/stander-agent" "v1.0.3-legacy"
	printf '[Service]\nExecStart=%s -a old:8123 -k OLD \nRestartSec=120\n' "$STANDER_INSTALL_DIR/stander-agent" >"$STANDER_SYSTEMD_DIR/stander-agent.service"
	touch "$ROOT/svc/stander-agent.active"
	echo 100 >"$ROOT/svc/stander-agent.pid"
	run_install old:8123 OLD || fail "覆盖安装应成功"
	assert_bin "v2.0.0-amd64"
	assert_unit_has "RestartSec=10"
	assert_active stander-agent
}

# R3：upgrade 只换二进制，保留 unit（含手工修改）
test_upgrade_keeps_unit() {
	run_install 1.2.3.4:8123 KEY || fail "安装应成功"
	echo "Environment=FOO=bar" >>"$STANDER_SYSTEMD_DIR/stander-agent.service"
	run_install upgrade --version v3.0.0 || fail "升级应成功"
	assert_bin "v3.0.0-amd64"
	assert_unit_has "Environment=FOO=bar"
	assert_active stander-agent
}

test_upgrade_not_installed() {
	run_install upgrade && fail "未安装时升级应失败" || ok
	assert_out "未安装 agent"
}

# R4：版本一致时不重启；--force 时重启
test_upgrade_same() {
	run_install 1.2.3.4:8123 KEY || fail "安装应成功"
	: >"$ROOT/calls"
	run_install upgrade || fail "升级应成功"
	assert_out "已是该版本"
	assert_no_call "systemctl restart"
	run_install upgrade --force || fail "强制升级应成功"
	assert_call "systemctl restart stander-agent"
}

test_reinstall_same_noop() {
	run_install 1.2.3.4:8123 KEY || fail "安装应成功"
	: >"$ROOT/calls"
	run_install 1.2.3.4:8123 KEY || fail "重复安装应成功"
	assert_out "无需重启"
	assert_no_call "systemctl restart"
}

# R5：指定版本 / latest
test_version_pin() {
	run_install 1.2.3.4:8123 KEY --version v3.0.0 || fail "安装应成功"
	assert_bin "v3.0.0-amd64"
	assert_call "curl $BASE/download/v3.0.0/stander-linux-amd64"
	assert_unit_has "-k KEY"
	grep -qF -- "--version" "$STANDER_SYSTEMD_DIR/stander-agent.service" && fail "--version 不应写入 unit" || ok
}

# spec 0008 R10：控制台生成的命令（--version + 勾选的开关 + 其他参数，逐个 shell 单词传入）
test_console_options() {
	run_install 1.2.3.4:8123 KEY --version v3.0.0 --enable-gost --prefer-ipv6 --enable-udp=false --listen-ip 0.0.0.0 || fail "安装应成功"
	assert_bin "v3.0.0-amd64"
	assert_unit_has "ExecStart=$STANDER_INSTALL_DIR/stander-agent -a 1.2.3.4:8123 -k KEY --enable-gost --prefer-ipv6 --enable-udp=false --listen-ip 0.0.0.0"
	grep -qF -- "--version" "$STANDER_SYSTEMD_DIR/stander-agent.service" && fail "--version 不应写入 unit" || ok
}

# spec 0023 R1：两种安装方式都仅在 [Service] 中关闭输出，保留 agent 参数
assert_no_log_unit() {
	local unit="$STANDER_SYSTEMD_DIR/stander-agent.service"
	grep -qxF "ExecStart=$STANDER_INSTALL_DIR/stander-agent -a ctl:8123 -k K $1" "$unit" && ok || fail "ExecStart 应保留 agent 参数并排除 --no-log"
	awk '/^\[/{service = ($0 == "[Service]")}
		service && $0 == "StandardOutput=null" {out = 1}
		service && $0 == "StandardError=null" {err = 1}
		END {exit !(out && err)}' "$unit" && ok || fail "[Service] 应丢弃标准输出和标准错误"
}

test_no_log_subcommand() {
	run_install install -a ctl:8123 -k K --extra "--enable-gost --no-log" && fail "不应把 --no-log 传给 agent" || ok
	assert_out "独立安装选项"
	assert_no_call "curl "
	run_install install -a ctl:8123 -k K --no-log --extra "--enable-gost" || fail "安装应成功"
	assert_no_log_unit "--enable-gost"
	run_install upgrade --no-log && fail "升级不应接受 --no-log" || ok
	assert_out "仅适用于安装"
	run_install upgrade --version v9.9.9 && fail "升级失败应回滚" || ok
	assert_out "当前服务已关闭 agent 日志"
	assert_out "已回滚"
	assert_no_log_unit "--enable-gost"
}

# spec 0023 R2：切换日志会更新 unit，相同配置不重启，升级保留配置，回滚恢复配置
test_no_log_reinstall() {
	local unit="$STANDER_SYSTEMD_DIR/stander-agent.service"
	run_install ctl:8123 K --prefer-ipv6 --port 18124 || fail "安装应成功"
	grep -qE '^Standard(Output|Error)=' "$unit" && fail "默认不应重定向输出" || ok
	cp "$unit" "$ROOT/default.unit"
	: >"$ROOT/calls"
	run_install ctl:8123 K --prefer-ipv6 --no-log --port 18124 || fail "关闭日志应成功"
	assert_call "systemctl restart stander-agent"
	assert_no_log_unit "--prefer-ipv6 --port 18124"
	cp "$unit" "$ROOT/quiet.unit"
	: >"$ROOT/calls"
	run_install ctl:8123 K --prefer-ipv6 --no-log --port 18124 || fail "重复安装应成功"
	assert_no_call "systemctl restart"
	set_latest v3.0.0
	run_install upgrade || fail "升级应成功"
	assert_bin "v3.0.0-amd64"
	cmp -s "$unit" "$ROOT/quiet.unit" && ok || fail "升级应保留关闭日志的 unit"
	: >"$ROOT/calls"
	run_install ctl:8123 K --prefer-ipv6 --port 18124 || fail "恢复日志应成功"
	assert_call "systemctl restart stander-agent"
	cmp -s "$unit" "$ROOT/default.unit" && ok || fail "去掉 --no-log 应恢复默认 unit"
	run_install rollback || fail "回滚应成功"
	cmp -s "$unit" "$ROOT/quiet.unit" && ok || fail "回滚应恢复关闭日志的 unit"
}

# spec 0012 R5：不再支持 v1.0.3（只有旧资产名 stander），不回退
test_legacy_asset_unsupported() {
	run_install 1.2.3.4:8123 KEY --version v1.0.3 && fail "v1.0.3 应失败" || ok
	assert_out "下载失败"
	assert_no_call "releases/download/v1.0.3/stander "
	[ ! -f "$STANDER_INSTALL_DIR/stander-agent" ] && ok || fail "失败时不应安装"
}

# spec 0012 R6：release 没有 sha256sums.txt 时中止，节点不变
test_missing_checksums() {
	run_install 1.2.3.4:8123 KEY || fail "安装应成功"
	run_install upgrade --version v5.0.0 && fail "缺少校验文件应失败" || ok
	assert_out "下载 sha256sums.txt 失败"
	assert_bin "v2.0.0-amd64"
	assert_active stander-agent
}

# R6：校验失败 / 下载失败 / 非 ELF，节点不变
test_checksum_mismatch() {
	run_install 1.2.3.4:8123 KEY || fail "安装应成功"
	echo "tampered" >>"$ROOT/releases/download/v3.0.0/stander-linux-amd64"
	run_install upgrade --version v3.0.0 && fail "校验不一致应失败" || ok
	assert_out "sha256 校验失败"
	assert_bin "v2.0.0-amd64"
	assert_active stander-agent
}

test_download_fail() {
	run_install 1.2.3.4:8123 KEY --version v7.7.7 && fail "不存在的版本应失败" || ok
	assert_out "下载失败"
	[ ! -f "$STANDER_SYSTEMD_DIR/stander-agent.service" ] && ok || fail "失败时不应写 unit"
}

test_not_elf() {
	mkdir -p "$ROOT/releases/download/v4.0.0"
	echo "<html>404</html>" >"$ROOT/releases/download/v4.0.0/stander-linux-amd64"
	echo "$(sha "$ROOT/releases/download/v4.0.0/stander-linux-amd64")  stander-linux-amd64" >"$ROOT/releases/download/v4.0.0/sha256sums.txt"
	run_install 1.2.3.4:8123 KEY --version v4.0.0 && fail "非 ELF 应失败" || ok
	assert_out "不是 Linux 可执行文件"
}

# R7：新版本起不来 → 自动回滚
test_health_fail_rollback() {
	run_install 1.2.3.4:8123 KEY || fail "安装应成功"
	run_install upgrade --version v9.9.9 && fail "健康检查失败应返回非 0" || ok
	assert_out "已回滚"
	assert_bin "v2.0.0-amd64"
	assert_active stander-agent
}

test_health_fail_no_rollback() {
	run_install 1.2.3.4:8123 KEY || fail "安装应成功"
	run_install upgrade --version v9.9.9 --no-rollback && fail "应返回非 0" || ok
	assert_out "未回滚"
	assert_bin "v9.9.9-amd64"
}

test_fresh_install_health_fail() {
	run_install 1.2.3.4:8123 KEY --version v9.9.9 && fail "应返回非 0" || ok
	assert_out "没有可回滚的旧版本"
}

# R8：--enable-gost 节点停用独立 gost，回滚时恢复
test_gost_disabled_and_restored() {
	run_install 1.2.3.4:8123 KEY --enable-gost || fail "安装应成功"
	touch "$ROOT/svc/gost.active" "$ROOT/svc/gost.enabled"
	run_install upgrade --version v9.9.9 && fail "应失败并回滚" || ok
	assert_call "systemctl disable --now gost"
	assert_active gost
	[ -f "$ROOT/svc/gost.enabled" ] && ok || fail "回滚后 gost 应重新 enable"
}

test_gost_untouched_without_flag() {
	touch "$ROOT/svc/gost.active"
	run_install 1.2.3.4:8123 KEY || fail "安装应成功"
	assert_active gost
	assert_no_call "disable --now gost"
}

test_gost_upgrade_success() {
	run_install 1.2.3.4:8123 KEY --enable-gost || fail "安装应成功"
	touch "$ROOT/svc/gost.active" "$ROOT/svc/gost.enabled"
	run_install upgrade --version v3.0.0 || fail "升级应成功"
	assert_inactive gost
	[ -f "$ROOT/state/backup/gost-disabled" ] && ok || fail "应记录 gost 已停用"
	# 再次升级应清除标记，之后回滚不再启用 gost
	run_install upgrade --version v2.0.0 || fail "再次升级应成功"
	[ ! -f "$ROOT/state/backup/gost-disabled" ] && ok || fail "新一次操作应清除 gost 标记"
}

# R9：rollback / uninstall
test_rollback_command() {
	run_install 1.2.3.4:8123 KEY || fail "安装应成功"
	run_install upgrade --version v3.0.0 || fail "升级应成功"
	run_install rollback || fail "回滚应成功"
	assert_bin "v2.0.0-amd64"
	assert_active stander-agent
}

test_rollback_without_backup() {
	run_install rollback && fail "无备份应失败" || ok
	assert_out "没有可回滚的备份"
}

test_uninstall() {
	run_install 1.2.3.4:8123 KEY || fail "安装应成功"
	touch "$ROOT/svc/gost.active"
	run_install uninstall || fail "卸载应成功"
	[ ! -f "$STANDER_INSTALL_DIR/stander-agent" ] && [ ! -f "$STANDER_SYSTEMD_DIR/stander-agent.service" ] && ok || fail "应删除二进制与 unit"
	assert_inactive stander-agent
	assert_active gost
}

test_unknown_option() {
	run_install upgrade --bogus && fail "未知参数应失败" || ok
	assert_out "未知参数"
}

# R6：单独执行网络调优，记录原值（多个数字的值归一为单个空格）
test_tune_net() {
	run_install tune-net || fail "tune-net 应成功"
	assert_conf_has "net.ipv4.tcp_congestion_control = bbr"
	assert_conf_has "net.core.default_qdisc = fq"
	assert_conf_has "net.ipv4.tcp_rmem = 4096 131072 33554432"
	assert_conf_has "# 原值 net.ipv4.tcp_congestion_control = cubic"
	assert_conf_has "# 原值 net.ipv4.tcp_rmem = 4096 131072 6291456"
	assert_sysctl net.ipv4.tcp_congestion_control bbr
	assert_sysctl net.core.rmem_max 33554432
	grep -qx tcp_bbr "$ROOT/modules-load.d/stander-bbr.conf" && ok || fail "应写 modules-load 配置"
	assert_out "当前拥塞控制: bbr"
	assert_no_call "systemctl"
}

# R9：重复执行时沿用第一次记录的原值，而不是已经调过的值
test_tune_net_twice() {
	run_install tune-net || fail "tune-net 应成功"
	run_install tune-net || fail "再次 tune-net 应成功"
	assert_conf_has "# 原值 net.ipv4.tcp_congestion_control = cubic"
	assert_conf_has "# 原值 net.core.rmem_max = 212992"
}

# R7：内核不支持 BBR
test_tune_net_no_bbr() {
	echo "reno cubic" >"$ROOT/sysctl/net.ipv4.tcp_available_congestion_control"
	run_install tune-net || fail "tune-net 应成功"
	assert_out "内核不支持 BBR"
	grep -q "tcp_congestion_control = bbr" "$(net_conf)" && fail "不应启用 bbr" || ok
	assert_conf_has "net.core.rmem_max = 33554432"
	[ ! -f "$ROOT/modules-load.d/stander-bbr.conf" ] && ok || fail "不应写 modules-load 配置"
	assert_sysctl net.ipv4.tcp_congestion_control cubic
}

# R8：部分参数没权限只警告
test_tune_net_sysctl_fail() {
	export FAKE_SYSCTL_DENY="net.core.rmem_max"
	run_install tune-net || fail "部分失败时 tune-net 仍应成功"
	assert_out "以下参数未能生效（容器 / OpenVZ 等环境可能没有权限）: net.core.rmem_max；"
	assert_sysctl net.ipv4.tcp_congestion_control bbr
}

# R6：安装带 --tune-net，参数不进 unit；已是该版本时升级也会执行调优
test_install_tune_net() {
	run_install 1.2.3.4:8123 KEY --tune-net --listen-ip 0.0.0.0 || fail "安装应成功"
	assert_unit_has "-k KEY --listen-ip 0.0.0.0"
	grep -q -- "--tune-net" "$STANDER_SYSTEMD_DIR/stander-agent.service" && fail "--tune-net 不应写进 unit" || ok
	assert_conf_has "net.ipv4.tcp_congestion_control = bbr"
	rm -f "$(net_conf)"
	run_install upgrade --tune-net || fail "升级应成功"
	assert_out "已是该版本"
	assert_conf_has "net.ipv4.tcp_congestion_control = bbr"
}

# R6：安装失败回滚时不做调优
test_install_fail_no_tune() {
	run_install 1.2.3.4:8123 KEY || fail "安装应成功"
	run_install 1.2.3.4:8123 KEY --version v9.9.9 --tune-net && fail "应失败" || ok
	[ ! -f "$(net_conf)" ] && ok || fail "失败时不应调优"
}

# R9：撤销并恢复原值
test_untune_net() {
	run_install tune-net || fail "tune-net 应成功"
	run_install untune-net || fail "untune-net 应成功"
	[ ! -f "$(net_conf)" ] && [ ! -f "$ROOT/modules-load.d/stander-bbr.conf" ] && ok || fail "应删除配置文件"
	assert_sysctl net.ipv4.tcp_congestion_control cubic
	assert_sysctl net.core.default_qdisc pfifo_fast
	assert_sysctl net.ipv4.tcp_rmem "4096 131072 6291456"
	run_install untune-net || fail "未调优时 untune-net 应成功"
	assert_out "无需撤销"
}

# R9：卸载时一并撤销
test_uninstall_untunes() {
	run_install 1.2.3.4:8123 KEY --tune-net || fail "安装应成功"
	run_install uninstall || fail "卸载应成功"
	[ ! -f "$(net_conf)" ] && ok || fail "卸载应删除网络调优配置"
	assert_sysctl net.ipv4.tcp_congestion_control cubic
}

TESTS="
test_fresh_install
test_install_subcommand_arm64
test_install_missing_key
test_reinstall_upgrades
test_reinstall_over_legacy
test_upgrade_keeps_unit
test_upgrade_not_installed
test_upgrade_same
test_reinstall_same_noop
test_version_pin
test_console_options
test_no_log_subcommand
test_no_log_reinstall
test_legacy_asset_unsupported
test_missing_checksums
test_checksum_mismatch
test_download_fail
test_not_elf
test_health_fail_rollback
test_health_fail_no_rollback
test_fresh_install_health_fail
test_gost_disabled_and_restored
test_gost_untouched_without_flag
test_gost_upgrade_success
test_rollback_command
test_rollback_without_backup
test_uninstall
test_unknown_option
test_tune_net
test_tune_net_twice
test_tune_net_no_bbr
test_tune_net_sysctl_fail
test_install_tune_net
test_install_fail_no_tune
test_untune_net
test_uninstall_untunes
"

ORIG_PATH="$PATH"
for name in $TESTS; do
	PATH="$ORIG_PATH"
	before=$FAIL
	t "$name"
	if [ "$FAIL" -eq "$before" ]; then echo "ok   $name"; else echo "FAIL $name"; fi
done
echo "install.sh 场景测试：$PASS 项断言通过，$FAIL 项失败"
[ "$FAIL" -eq 0 ]
