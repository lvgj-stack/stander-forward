#!/usr/bin/env python3
"""生成本目录的 Grafana 看板：overview.json（总览）、node.json（节点详情）、probes.json（公网拨测）。

JSON 是生成物，改看板改这个脚本，然后：
    python3 deploy/monitoring/dashboards/gen.py && kubectl apply -k deploy/monitoring
只用标准库。数据源固定用 values 里的 Prometheus（uid prometheus）。说明见 ../README.md「Grafana 看板」。
"""
import json
import sys
from pathlib import Path

DS = {"type": "prometheus", "uid": "prometheus"}
NE = 'job="node-exporter"'
NIC = 'device=~"eth.*|ens.*|enp.*|eno.*"'  # 公网物理网卡（k8s-01 eth0，k8s-02/03 ens3，k8s-04 ens17）
VIRT_NIC = 'device!~"lo|veth.*|cni.*|flannel.*|docker.*|br-.*|kube-.*|tunl.*|cali.*|vxlan.*"'
# instance（10.200.0.x:9796）→ 节点名
JOIN = f' * on (instance) group_left (nodename) max by (instance, nodename) (node_uname_info{{{NE}}})'

GREEN, ORANGE, RED, BLUE = "green", "orange", "red", "blue"


# ---------------------------------------------------------------- 基础构件
def tgt(expr, legend="", ref="A", instant=False, fmt=None, interval=None):
    t = {"datasource": DS, "refId": ref, "expr": expr, "legendFormat": legend, "range": not instant, "instant": instant}
    if fmt:
        t["format"] = fmt
    if interval:
        t["interval"] = interval
    return t


def steps(*pairs):
    """steps((GREEN, None), (RED, 1)) → thresholds"""
    return {"mode": "absolute", "steps": [{"color": c, "value": v} for c, v in pairs]}


def vmap(mapping):
    """{0: ("全部就绪", GREEN)} → value mappings"""
    return {"type": "value", "options": {str(k): {"text": t, "color": c, "index": i} for i, (k, (t, c)) in enumerate(mapping.items())}}


def stat(title, expr, desc="", unit="none", decimals=None, th=None, mappings=None, no_value="无数据",
         color_mode="background", graph=False, w=3, h=4, links=None, legend="", targets=None, text_mode="auto",
         orientation="auto"):
    d = {"unit": unit, "color": {"mode": "thresholds"}, "thresholds": th or steps((GREEN, None)),
         "mappings": mappings or [], "noValue": no_value}
    if decimals is not None:
        d["decimals"] = decimals
    p = {"type": "stat", "title": title, "description": desc, "datasource": DS, "w": w, "h": h,
         "targets": targets or [tgt(expr, legend, instant=not graph)],
         "fieldConfig": {"defaults": d, "overrides": []},
         "options": {"reduceOptions": {"calcs": ["lastNotNull"], "fields": "", "values": False},
                     "colorMode": color_mode, "graphMode": "area" if graph else "none", "textMode": text_mode,
                     "justifyMode": "center", "orientation": orientation, "wideLayout": True, "showPercentChange": False}}
    if links:
        p["links"] = links
    return p


CALC_NAME = {"mean": "Mean", "max": "Max", "lastNotNull": "Last *"}


def ts(title, targets, desc="", unit="none", w=12, h=9, stack=False, fill=10, minv=0, maxv=None, decimals=None,
       overrides=None, legend_calcs=("mean", "max", "lastNotNull"), legend_mode="table", th=None, draw="line",
       placement="bottom", sort_calc=None, **custom_extra):
    custom = {"drawStyle": draw, "lineWidth": 1, "fillOpacity": fill, "showPoints": "never", "spanNulls": False,
              "lineInterpolation": "linear", "stacking": {"mode": "normal" if stack else "none", "group": "A"},
              "axisSoftMin": minv, **custom_extra}
    d = {"unit": unit, "custom": custom, "color": {"mode": "palette-classic"}}
    if maxv is not None:
        d["max"] = maxv
    if decimals is not None:
        d["decimals"] = decimals
    if th:
        d["thresholds"] = th
        custom["thresholdsStyle"] = {"mode": "dashed"}
    legend = {"displayMode": legend_mode, "placement": placement, "showLegend": True, "calcs": list(legend_calcs)}
    if legend_calcs:  # 图例按数值降序，最值得看的序列排在前面（图例行数多时下面的要滚动）
        legend.update(sortBy=CALC_NAME[sort_calc or legend_calcs[0]], sortDesc=True)
    return {"type": "timeseries", "title": title, "description": desc, "datasource": DS, "w": w, "h": h,
            "targets": targets, "fieldConfig": {"defaults": d, "overrides": overrides or []},
            "options": {"legend": legend, "tooltip": {"mode": "multi", "sort": "desc"}}}


def table(title, targets, rename, order, overrides=None, desc="", w=24, h=7, exclude=(), sort_by=None, no_value=None,
          links=None):
    excl = {"Time": True}
    excl.update({k: True for k in exclude})
    p = {"type": "table", "title": title, "description": desc, "datasource": DS, "w": w, "h": h, "targets": targets,
         "transformations": [
             {"id": "merge", "options": {}},
             {"id": "organize", "options": {"excludeByName": excl, "indexByName": {k: i for i, k in enumerate(order)},
                                             "renameByName": rename}}],
         "fieldConfig": {"defaults": {"custom": {"align": "auto", "cellOptions": {"type": "auto"}, "inspect": False},
                                      "color": {"mode": "thresholds"}, "thresholds": steps((GREEN, None))},
                         "overrides": overrides or []},
         "options": {"showHeader": True, "cellHeight": "sm", "footer": {"show": False, "reducer": ["sum"], "fields": ""}}}
    if no_value:
        p["fieldConfig"]["defaults"]["noValue"] = no_value
    if sort_by:
        p["options"]["sortBy"] = [{"displayName": sort_by[0], "desc": sort_by[1]}]
    if links:
        p["links"] = links
    return p


def col(name, *props):
    return {"matcher": {"id": "byName", "options": name}, "properties": [{"id": k, "value": v} for k, v in props]}


def gauge_col(name, warn=0.7, crit=0.85):
    return col(name, ("unit", "percentunit"), ("min", 0), ("max", 1), ("decimals", 1),
               ("custom.cellOptions", {"type": "gauge", "mode": "basic", "valueDisplayMode": "text"}),
               ("thresholds", steps((GREEN, None), (ORANGE, warn), (RED, crit))))


def negative_y(regex):
    return {"matcher": {"id": "byRegexp", "options": regex}, "properties": [{"id": "custom.transform", "value": "negative-Y"}]}


def row(title):
    return {"type": "row", "title": title, "collapsed": False, "panels": [], "w": 24, "h": 1}


def var_query(name, label, query, hide=0, current=None, include_all=False, regex=""):
    v = {"name": name, "label": label, "type": "query", "datasource": DS, "query": query, "definition": query,
         "refresh": 2, "sort": 1, "hide": hide, "includeAll": include_all, "multi": False, "regex": regex, "options": []}
    v["current"] = {"text": current, "value": current} if current else {}
    return v


def layout(panels):
    """按顺序从左到右排列，放不下就换行；row 独占一行。"""
    out, x, y, line_h = [], 0, 0, 0
    for i, p in enumerate(panels, 1):
        w, h = p.pop("w"), p.pop("h")
        if p["type"] == "row" or x + w > 24:
            y += line_h
            x, line_h = 0, 0
        p["gridPos"] = {"x": x, "y": y, "w": w, "h": h}
        p["id"] = i
        x += w
        line_h = max(line_h, h)
        if p["type"] == "row":
            y += h
            x, line_h = 0, 0
        out.append(p)
    return out


LINKS = [
    {"title": "常用看板", "type": "dashboards", "tags": ["stander"], "asDropdown": True, "includeVars": False,
     "keepTime": True, "icon": "external link", "targetBlank": False},
    {"title": "Kubernetes 命名空间", "type": "link", "url": "/d/85a562078cdf77779eaa1add43ccec1e", "keepTime": True,
     "icon": "dashboard", "tooltip": "内置：Kubernetes / Compute Resources / Namespace (Pods)", "asDropdown": False,
     "includeVars": False, "targetBlank": False, "tags": []},
    {"title": "etcd", "type": "link", "url": "/d/c2f4e12cdf69feb95caa41a5a1b423d9", "keepTime": True,
     "icon": "dashboard", "tooltip": "内置：etcd", "asDropdown": False, "includeVars": False, "targetBlank": False, "tags": []},
]


def dashboard(uid, title, desc, panels, variables=(), time_from="now-6h", refresh="1m"):
    return {
        "uid": uid, "title": title, "description": desc, "tags": ["stander"], "editable": True,
        "graphTooltip": 1, "timezone": "browser", "refresh": refresh, "schemaVersion": 39, "version": 1,
        "time": {"from": time_from, "to": "now"}, "timepicker": {}, "fiscalYearStartMonth": 0,
        "liveNow": False, "weekStart": "", "links": LINKS,
        "annotations": {"list": [{"builtIn": 1, "datasource": {"type": "grafana", "uid": "-- Grafana --"},
                                  "enable": True, "hide": True, "iconColor": "rgba(0, 211, 255, 1)",
                                  "name": "Annotations & Alerts", "type": "dashboard"}]},
        "templating": {"list": list(variables)},
        "panels": layout(panels),
    }


UP_DOWN = [vmap({1: ("正常", GREEN), 0: ("不可达", RED)})]
# Grafana 告警页的 alertmanager 参数是数据源名称（集群里的 Alertmanager），不是 uid
ALERT_LINKS = [{"title": "告警（Alertmanager）", "url": "/alerting/groups?alertmanager=Alertmanager"},
               {"title": "静默", "url": "/alerting/silences?alertmanager=Alertmanager"}]


# ---------------------------------------------------------------- 总览
def overview():
    restart_ns = "kube-system|stander-forward|mysql|monitoring|edge"
    p = [
        row("健康状态"),
        stat("正在告警", f'count(ALERTS{{alertstate="firing", severity=~"critical|warning"}}) or vector(0)',
             "正在触发的 critical / warning 告警数（会推送到飞书）。不含 Watchdog 心跳和 info 级。明细见下方「当前告警」。",
             th=steps((GREEN, None), (RED, 1)), mappings=[vmap({0: ("无", GREEN)})], w=4, links=ALERT_LINKS),
        stat("节点", 'count(kube_node_info) - (sum(kube_node_status_condition{condition="Ready", status="true"}) or vector(0))',
             "未处于 Ready 的节点数（kube-state-metrics）。", unit="suffix: 个未就绪",
             th=steps((GREEN, None), (RED, 1)), mappings=[vmap({0: ("全部就绪", GREEN)})], w=4),
        stat("生产服务", 'count(kube_deployment_status_replicas_available{namespace="stander-forward"} < kube_deployment_spec_replicas{namespace="stander-forward"}) or vector(0)',
             "stander-forward 命名空间里可用副本数少于期望值的 Deployment 个数（控制面 / 网关 / 前端）。Recreate 发布时会短暂变红。",
             unit="suffix: 个不可用", th=steps((GREEN, None), (RED, 1)), mappings=[vmap({0: ("全部可用", GREEN)})], w=4),
        stat("MySQL", 'min(mysql_up)', "mysqld_exporter 能否连上 mysql/mysql。",
             th=steps((RED, None), (GREEN, 1)), mappings=[vmap({1: ("正常", GREEN), 0: ("连不上", RED)})], w=4,
             links=[{"title": "MySQL 看板", "url": "/d/549c2bf8936f7767ea6ac47c47b00f2a"}]),
        stat("etcd", 'sum(1 - (etcd_server_has_leader or on (instance) (up{job="kube-etcd"} * 0)))',
             "抓不到或没有 leader 的 etcd 成员数（三台控制面）。", unit="suffix: 个成员异常",
             th=steps((GREEN, None), (RED, 1)), mappings=[vmap({0: ("正常", GREEN)})], w=4,
             links=[{"title": "etcd 看板", "url": "/d/c2f4e12cdf69feb95caa41a5a1b423d9"}]),
        stat("容器重启 24h", f'round(sum(increase(kube_pod_container_status_restarts_total{{namespace=~"{restart_ns}"}}[24h]))) or vector(0)',
             f"命名空间 {restart_ns.replace('|', ' / ')} 里过去 24 小时的容器重启次数。", decimals=0,
             th=steps((GREEN, None), (ORANGE, 1)), w=4, color_mode="value"),

        stat("控制台", 'min(probe_success{probe="sf-console"})', "从其它节点经公网拨测 https://sf.byte.gs/（每分钟一次）。",
             th=steps((RED, None), (GREEN, 1)), mappings=UP_DOWN, w=4,
             links=[{"title": "公网拨测", "url": "/d/sf-probes"}]),
        stat("agent 入口", 'min(probe_success{probe="sf-agent-entry"})', "从其它节点经公网拨测 http://sf.byte.gs:8123/healthz。",
             th=steps((RED, None), (GREEN, 1)), mappings=UP_DOWN, w=4,
             links=[{"title": "公网拨测", "url": "/d/sf-probes"}]),
        stat("管理接口", 'min(probe_success{probe="sf-admin-api-blocked"})',
             "/api/v1 管理接口必须在公网入口被网关拦下（403 + 网关错误页）。「暴露」说明白名单失效。",
             th=steps((RED, None), (GREEN, 1)), mappings=[vmap({1: ("已拦截", GREEN), 0: ("暴露", RED)})], w=4,
             links=[{"title": "公网拨测", "url": "/d/sf-probes"}]),
        stat("7 天可用率", "", "过去 7 天公网拨测成功的比例（数据不足 7 天时按已有数据算）。", unit="percentunit", decimals=2,
             w=4, color_mode="value", text_mode="value_and_name", th=steps((RED, None), (ORANGE, 0.99), (GREEN, 0.999)),
             targets=[tgt('avg_over_time(probe_success{probe="sf-console"}[7d])', "控制台", "A", instant=True),
                      tgt('avg_over_time(probe_success{probe="sf-agent-entry"}[7d])', "agent 入口", "B", instant=True)]),
        stat("证书剩余", 'min(probe_ssl_earliest_cert_expiry{probe="sf-console"} - time()) / 86400',
             "sf.byte.gs 证书剩余天数（acme.sh 自动续期；不到 14 天会告警）。", unit="suffix: 天", decimals=0,
             th=steps((RED, None), (ORANGE, 7), (GREEN, 14)), w=4, color_mode="value"),
        stat("上次备份", '(time() - max(kube_cronjob_status_last_successful_time{namespace="mysql", cronjob="mysql-backup"})) / 3600',
             "距 MySQL 上次成功备份的小时数。每天 03:30（北京时间）跑一次，超过 26 小时告警。", unit="suffix: 小时前", decimals=1,
             th=steps((GREEN, None), (ORANGE, 26)), w=4, color_mode="value"),

        table("当前告警", [tgt('ALERTS{alertstate="firing", alertname!~"Watchdog|InfoInhibitor"}', instant=True, fmt="table")],
              rename={"alertname": "告警", "severity": "级别", "namespace": "命名空间"},
              order=["alertname", "severity", "namespace"],
              exclude=["Value", "__name__", "alertstate", "prometheus", "container", "endpoint", "job", "service"],
              overrides=[col("级别", ("custom.cellOptions", {"type": "color-text"}),
                             ("mappings", [vmap({"critical": ("critical", RED), "warning": ("warning", ORANGE),
                                                 "info": ("info", BLUE)})]))],
              desc="Prometheus 里正在触发的告警（含不推送的 info 级和测试环境，不含 Watchdog 心跳）。告警详情和静默点右上角链接进 Grafana 告警页。",
              h=5, no_value="当前没有告警", links=ALERT_LINKS),

        row("节点"),
        table("节点一览", [
            tgt(f'count by (nodename) (node_cpu_seconds_total{{{NE}, mode="idle"}}{JOIN})', ref="A", instant=True, fmt="table"),
            tgt(f'sum by (nodename) (rate(node_cpu_seconds_total{{{NE}, mode!~"idle|iowait|steal"}}[5m]){JOIN}) / count by (nodename) (node_cpu_seconds_total{{{NE}, mode="idle"}}{JOIN})', ref="B", instant=True, fmt="table"),
            tgt(f'max by (nodename) (node_memory_MemTotal_bytes{{{NE}}}{JOIN})', ref="C", instant=True, fmt="table"),
            tgt(f'1 - max by (nodename) ((node_memory_MemAvailable_bytes{{{NE}}} / node_memory_MemTotal_bytes{{{NE}}}){JOIN})', ref="D", instant=True, fmt="table"),
            tgt(f'1 - max by (nodename) ((node_filesystem_avail_bytes{{{NE}, mountpoint="/"}} / node_filesystem_size_bytes{{{NE}, mountpoint="/"}}){JOIN})', ref="E", instant=True, fmt="table"),
            tgt(f'sum by (nodename) (rate(node_network_receive_bytes_total{{{NE}, {NIC}}}[5m]){JOIN}) * 8', ref="F", instant=True, fmt="table"),
            tgt(f'sum by (nodename) (rate(node_network_transmit_bytes_total{{{NE}, {NIC}}}[5m]){JOIN}) * 8', ref="G", instant=True, fmt="table"),
            tgt(f'max by (nodename) (node_netstat_Tcp_CurrEstab{{{NE}}}{JOIN})', ref="H", instant=True, fmt="table"),
            tgt(f'max by (nodename) ((time() - node_boot_time_seconds{{{NE}}}){JOIN}) / 86400', ref="I", instant=True, fmt="table"),
        ], rename={"nodename": "节点", "Value #A": "CPU 核", "Value #B": "CPU", "Value #C": "内存", "Value #D": "内存使用",
                   "Value #E": "根分区", "Value #F": "公网入", "Value #G": "公网出", "Value #H": "TCP 连接",
                   "Value #I": "已运行"},
            order=["nodename"] + [f"Value #{c}" for c in "ABCDEFGHI"],
            overrides=[gauge_col("CPU"), gauge_col("内存使用"), gauge_col("根分区", 0.8, 0.9),
                       *(col(n, ("custom.width", 120)) for n in ("CPU", "内存使用", "根分区")),
                       col("节点", ("custom.width", 110),
                           ("links", [{"title": "节点详情", "url": "/d/sf-node?var-node=${__value.raw}&${__url_time_range}"}])),
                       col("CPU 核", ("custom.width", 60)), col("内存", ("unit", "bytes"), ("decimals", 1), ("custom.width", 80)),
                       col("公网入", ("unit", "bps"), ("custom.width", 100)), col("公网出", ("unit", "bps"), ("custom.width", 100)),
                       col("TCP 连接", ("custom.width", 80)), col("已运行", ("unit", "suffix: 天"), ("decimals", 0))],
            desc="CPU 使用率 = user / system / softirq 等忙碌时间（不含 idle / iowait / steal）÷ 核数；公网入 / 出是物理网卡（eth* / ens*）近 5 分钟的平均速率。点节点名进入「节点详情」。",
            h=6, sort_by=("节点", False)),
        ts("CPU 使用率", [tgt(f'sum by (nodename) (rate(node_cpu_seconds_total{{{NE}, mode!~"idle|iowait|steal"}}[$__rate_interval]){JOIN}) / count by (nodename) (node_cpu_seconds_total{{{NE}, mode="idle"}}{JOIN})', "{{nodename}}")],
           unit="percentunit", w=8, h=10, maxv=1, legend_calcs=("mean", "max"), th=steps((GREEN, None), (RED, 0.85))),
        ts("内存使用率", [tgt(f'1 - max by (nodename) ((node_memory_MemAvailable_bytes{{{NE}}} / node_memory_MemTotal_bytes{{{NE}}}){JOIN})', "{{nodename}}")],
           unit="percentunit", w=8, h=10, maxv=1, legend_calcs=("mean", "max"), th=steps((GREEN, None), (RED, 0.85))),
        ts("负载 / CPU 核数", [tgt(f'max by (nodename) (node_load5{{{NE}}}{JOIN}) / count by (nodename) (node_cpu_seconds_total{{{NE}, mode="idle"}}{JOIN})', "{{nodename}}")],
           "5 分钟平均负载除以核数，持续大于 100% 说明 CPU 或 IO 在排队。", unit="percentunit", w=8, h=10,
           legend_calcs=("mean", "max"), th=steps((GREEN, None), (RED, 1))),
        ts("公网流量", [
            tgt(f'sum by (nodename) (rate(node_network_receive_bytes_total{{{NE}, {NIC}}}[$__rate_interval]){JOIN}) * 8', "{{nodename}} 入", "A"),
            tgt(f'sum by (nodename) (rate(node_network_transmit_bytes_total{{{NE}, {NIC}}}[$__rate_interval]){JOIN}) * 8', "{{nodename}} 出", "B")],
           "物理网卡（eth* / ens*）的收发速率，上半部分是入站，下半部分是出站。k8s-01 同时是转发节点，转发流量也算在这里；k8s-04 是边缘入口。",
           unit="bps", w=24, h=9, minv=None, overrides=[negative_y(".* 出$")], placement="right"),

        row("工作负载（$namespace）"),
        table("Pod", [
            tgt('max by (pod, node) (kube_pod_info{namespace="$namespace"})', ref="A", instant=True, fmt="table"),
            tgt('max by (pod) (kube_pod_status_ready{namespace="$namespace", condition="true"})', ref="B", instant=True, fmt="table"),
            tgt('sum by (pod) (kube_pod_container_status_restarts_total{namespace="$namespace"})', ref="C", instant=True, fmt="table"),
            tgt('(time() - max by (pod) (kube_pod_start_time{namespace="$namespace"})) / 86400', ref="D", instant=True, fmt="table"),
            tgt('sum by (pod) (rate(container_cpu_usage_seconds_total{namespace="$namespace", container!=""}[5m]))', ref="E", instant=True, fmt="table"),
            tgt('sum by (pod) (container_memory_working_set_bytes{namespace="$namespace", container!=""})', ref="F", instant=True, fmt="table"),
            tgt('sum by (pod) (kube_pod_container_resource_limits{namespace="$namespace", resource="memory"})', ref="G", instant=True, fmt="table"),
        ], rename={"pod": "Pod", "node": "节点", "Value #B": "就绪", "Value #C": "重启", "Value #D": "已运行",
                   "Value #E": "CPU（核）", "Value #F": "内存", "Value #G": "内存上限"},
            order=["pod", "node", "Value #B", "Value #C", "Value #D", "Value #E", "Value #F", "Value #G"],
            exclude=["Value #A"],
            overrides=[col("Pod", ("custom.width", 280)), col("节点", ("custom.width", 120)),
                       col("就绪", ("custom.width", 60), ("custom.cellOptions", {"type": "color-text"}),
                           ("mappings", [vmap({1: ("是", GREEN), 0: ("否", RED)})])),
                       col("重启", ("custom.width", 60), ("custom.cellOptions", {"type": "color-text"}), ("thresholds", steps((GREEN, None), (ORANGE, 1)))),
                       col("已运行", ("unit", "suffix: 天"), ("decimals", 1), ("custom.width", 90)),
                       col("CPU（核）", ("decimals", 3), ("custom.width", 90)),
                       col("内存", ("unit", "bytes"), ("decimals", 1), ("custom.width", 100)), col("内存上限", ("unit", "bytes"), ("decimals", 0))],
            desc="命名空间在顶部的「命名空间」变量里切换。重启是累计次数。", h=6, sort_by=("Pod", False)),
        ts("CPU（核）", [tgt('sum by (pod) (rate(container_cpu_usage_seconds_total{namespace="$namespace", container!=""}[$__rate_interval]))', "{{pod}}")],
           unit="none", w=8, h=10, decimals=3, legend_calcs=("mean", "max")),
        ts("内存（working set）", [tgt('sum by (pod) (container_memory_working_set_bytes{namespace="$namespace", container!=""})', "{{pod}}")],
           unit="bytes", w=8, h=10, legend_calcs=("mean", "max")),
        ts("网络", [
            tgt('sum by (pod) (rate(container_network_receive_bytes_total{namespace="$namespace"}[$__rate_interval])) * 8', "{{pod}} 入", "A"),
            tgt('sum by (pod) (rate(container_network_transmit_bytes_total{namespace="$namespace"}[$__rate_interval])) * 8', "{{pod}} 出", "B")],
           "Pod 网卡收发速率，下半部分是出站。", unit="bps", w=8, h=10, minv=None, overrides=[negative_y(".* 出$")],
           legend_calcs=("mean", "max")),
    ]
    ns_var = var_query("namespace", "命名空间", 'label_values(kube_namespace_status_phase{phase="Active"}, namespace)',
                       current="stander-forward")
    return dashboard("sf-overview", "总览",
                     "集群和 stander-forward 生产服务的总体状态：告警、公网入口、MySQL、etcd、节点资源、工作负载。",
                     p, [ns_var])


# ---------------------------------------------------------------- 节点详情
def node_detail():
    I = 'instance="$instance"'
    S = f'{NE}, {I}'
    cores = f'count(node_cpu_seconds_total{{{S}, mode="idle"}})'
    p = [
        stat("已运行", f'(time() - node_boot_time_seconds{{{S}}}) / 86400', unit="suffix: 天", decimals=0, color_mode="value", w=3),
        stat("核数", cores, color_mode="value", w=3, th=steps((BLUE, None))),
        stat("内存", f'node_memory_MemTotal_bytes{{{S}}}', unit="bytes", decimals=1, color_mode="value", w=3,
             th=steps((BLUE, None))),
        stat("CPU", f'sum(rate(node_cpu_seconds_total{{{S}, mode!~"idle|iowait|steal"}}[$__rate_interval])) / {cores}',
             unit="percentunit", decimals=1, graph=True, w=3, color_mode="value",
             th=steps((GREEN, None), (ORANGE, 0.7), (RED, 0.85))),
        stat("内存使用", f'1 - node_memory_MemAvailable_bytes{{{S}}} / node_memory_MemTotal_bytes{{{S}}}',
             unit="percentunit", decimals=1, graph=True, w=3, color_mode="value",
             th=steps((GREEN, None), (ORANGE, 0.7), (RED, 0.85))),
        stat("根分区", f'1 - node_filesystem_avail_bytes{{{S}, mountpoint="/"}} / node_filesystem_size_bytes{{{S}, mountpoint="/"}}',
             unit="percentunit", decimals=1, w=3, color_mode="value", th=steps((GREEN, None), (ORANGE, 0.8), (RED, 0.9))),
        stat("steal", f'sum(rate(node_cpu_seconds_total{{{S}, mode="steal"}}[$__rate_interval])) / {cores}',
             "被宿主机（VPS 母机）占用的 CPU 时间比例。持续偏高说明母机超卖，跟本机负载无关。部分 VPS（如 k8s-01）的 steal 统计偏高，只看趋势。",
             unit="percentunit", decimals=1, graph=True, w=3, color_mode="value",
             th=steps((GREEN, None), (ORANGE, 0.05), (RED, 0.15))),
        stat("连接表", f'node_nf_conntrack_entries{{{S}}} / node_nf_conntrack_entries_limit{{{S}}}',
             "连接跟踪表使用率。打满后新连接会被内核丢弃（dmesg: nf_conntrack: table full）。",
             unit="percentunit", decimals=1, graph=True, w=3, color_mode="value",
             th=steps((GREEN, None), (ORANGE, 0.6), (RED, 0.8))),

        row("CPU / 负载"),
        ts("CPU（按模式）", [tgt(f'sum by (mode) (rate(node_cpu_seconds_total{{{S}, mode!="idle"}}[$__rate_interval])) / scalar({cores})', "{{mode}}")],
           "占全部核的比例，堆叠显示。softirq 高通常是网络收发包多（转发节点常见）；iowait 高看下方磁盘；steal 高是母机超卖。",
           unit="percentunit", stack=True, fill=40, h=10),
        ts("负载", [tgt(f'node_load1{{{S}}}', "1m", "A"), tgt(f'node_load5{{{S}}}', "5m", "B"),
                   tgt(f'node_load15{{{S}}}', "15m", "C"), tgt(cores, "CPU 核数", "D")],
           overrides=[{"matcher": {"id": "byName", "options": "CPU 核数"},
                       "properties": [{"id": "custom.lineStyle", "value": {"fill": "dash", "dash": [10, 10]}},
                                      {"id": "custom.fillOpacity", "value": 0}, {"id": "color", "value": {"mode": "fixed", "fixedColor": "red"}}]}], h=10),
        ts("资源压力（PSI）", [
            tgt(f'rate(node_pressure_cpu_waiting_seconds_total{{{S}}}[$__rate_interval])', "CPU", "A"),
            tgt(f'rate(node_pressure_memory_waiting_seconds_total{{{S}}}[$__rate_interval])', "内存", "B"),
            tgt(f'rate(node_pressure_io_waiting_seconds_total{{{S}}}[$__rate_interval])', "IO", "C")],
           "有任务因为抢不到 CPU / 内存 / IO 而等待的时间比例（Linux PSI，some）。比负载更直接反映「卡」。",
           unit="percentunit", h=10),
        ts("内存", [
            tgt(f'node_memory_MemTotal_bytes{{{S}}} - node_memory_MemAvailable_bytes{{{S}}}', "已用", "A"),
            tgt(f'node_memory_Cached_bytes{{{S}}} + node_memory_Buffers_bytes{{{S}}}', "缓存 / 缓冲", "B"),
            tgt(f'node_memory_MemAvailable_bytes{{{S}}}', "可用", "C"),
            tgt(f'node_memory_SwapTotal_bytes{{{S}}} - node_memory_SwapFree_bytes{{{S}}}', "swap 已用", "D")],
           "「可用」包含可回收的缓存，判断内存是否紧张看它。", unit="bytes", h=10),

        row("网络"),
        ts("网卡流量", [
            tgt(f'rate(node_network_receive_bytes_total{{{S}, {VIRT_NIC}}}[$__rate_interval]) * 8', "{{device}} 入", "A"),
            tgt(f'rate(node_network_transmit_bytes_total{{{S}, {VIRT_NIC}}}[$__rate_interval]) * 8', "{{device}} 出", "B")],
           "eth* / ens* 是公网网卡，wg0 是节点间 WireGuard 内网。下半部分是出站。", unit="bps", minv=None, h=10,
           overrides=[negative_y(".* 出$")]),
        ts("包速率", [
            tgt(f'rate(node_network_receive_packets_total{{{S}, {VIRT_NIC}}}[$__rate_interval])', "{{device}} 入", "A"),
            tgt(f'rate(node_network_transmit_packets_total{{{S}, {VIRT_NIC}}}[$__rate_interval])', "{{device}} 出", "B")],
           "每秒收发包数，下半部分是出站。", unit="pps", minv=None, h=10, overrides=[negative_y(".* 出$")]),
        ts("TCP 连接", [
            tgt(f'node_netstat_Tcp_CurrEstab{{{S}}}', "ESTABLISHED", "A"),
            tgt(f'node_sockstat_TCP_tw{{{S}}}', "TIME_WAIT", "B"),
            tgt(f'node_sockstat_TCP_inuse{{{S}}}', "使用中的 socket", "C")], w=8),
        ts("conntrack", [
            tgt(f'node_nf_conntrack_entries{{{S}}}', "已用", "A"),
            tgt(f'node_nf_conntrack_entries_limit{{{S}}}', "上限", "B")],
           "内核连接跟踪表条目数和上限（nf_conntrack_max），对数坐标。", w=8, minv=None, scaleDistribution={"type": "log", "log": 10}),
        ts("丢包 / 错误 / 重传", [
            tgt(f'rate(node_network_receive_drop_total{{{S}, {VIRT_NIC}}}[$__rate_interval]) + rate(node_network_transmit_drop_total{{{S}, {VIRT_NIC}}}[$__rate_interval])', "{{device}} 丢包", "A"),
            tgt(f'rate(node_network_receive_errs_total{{{S}, {VIRT_NIC}}}[$__rate_interval]) + rate(node_network_transmit_errs_total{{{S}, {VIRT_NIC}}}[$__rate_interval])', "{{device}} 错误", "B"),
            tgt(f'rate(node_netstat_Tcp_RetransSegs{{{S}}}[$__rate_interval])', "TCP 重传段", "C"),
            tgt(f'rate(node_netstat_TcpExt_ListenDrops{{{S}}}[$__rate_interval])', "listen 队列溢出", "D")],
           "每秒次数。重传持续升高通常是链路质量问题；listen 队列溢出说明服务来不及 accept。", unit="short", w=8, sort_calc="max"),

        row("磁盘"),
        ts("文件系统使用率", [tgt(f'1 - node_filesystem_avail_bytes{{{S}, fstype=~"ext4|xfs|btrfs"}} / node_filesystem_size_bytes{{{S}, fstype=~"ext4|xfs|btrfs"}}', "{{mountpoint}}")],
           unit="percentunit", w=8, maxv=1, legend_calcs=("lastNotNull",), th=steps((GREEN, None), (RED, 0.9))),
        ts("磁盘吞吐", [
            tgt(f'rate(node_disk_read_bytes_total{{{S}, device=~"(sd|vd|xvd|nvme).*"}}[$__rate_interval])', "{{device}} 读", "A"),
            tgt(f'rate(node_disk_written_bytes_total{{{S}, device=~"(sd|vd|xvd|nvme).*"}}[$__rate_interval])', "{{device}} 写", "B")],
           "下半部分是写。", unit="Bps", w=8, minv=None, overrides=[negative_y(".* 写$")], legend_calcs=("mean", "max")),
        ts("磁盘繁忙度", [tgt(f'rate(node_disk_io_time_seconds_total{{{S}, device=~"(sd|vd|xvd|nvme).*"}}[$__rate_interval])', "{{device}}")],
           "磁盘处于 IO 中的时间比例，接近 100% 说明磁盘是瓶颈。", unit="percentunit", w=8, maxv=1, legend_calcs=("mean", "max")),

        row("其它"),
        ts("文件描述符", [
            tgt(f'node_filefd_allocated{{{S}}}', "已分配", "A")], "整机已分配的文件描述符数（上限 fs.file-max 很大，这里只看趋势）。", w=12),
        ts("时钟偏移", [tgt(f'node_timex_offset_seconds{{{S}}}', "偏移")],
           "本机时钟与 NTP 的偏差。etcd、证书校验、JWT 都依赖时钟。", unit="s", w=12, minv=-0.05, axisSoftMax=0.05),
    ]
    variables = [
        var_query("node", "节点", f'label_values(node_uname_info{{{NE}}}, nodename)', current="k8s-01"),
        var_query("instance", "instance", f'label_values(node_uname_info{{{NE}, nodename="$node"}}, instance)', hide=2),
    ]
    return dashboard("sf-node", "节点详情",
                     "单个节点的 CPU、内存、网络、磁盘细节（node-exporter）。转发节点重点看网卡流量、softirq、conntrack 和 TCP 重传。",
                     p, variables, time_from="now-3h")


# ---------------------------------------------------------------- 公网拨测
def probes():
    BB = 'job="blackbox"'
    p = [
        stat("当前状态", "", "每分钟从 k8s-01 以外的节点经公网探测一次。sf-admin-api-blocked 的「正常」表示管理接口被网关拦下了。",
             w=24, h=7, th=steps((RED, None), (GREEN, 1)),
             mappings=[vmap({1: ("正常", GREEN), 0: ("失败", RED)})], text_mode="value_and_name", orientation="horizontal",
             targets=[tgt(f'probe_success{{{BB}}}', "{{probe}} · {{instance}}", instant=True)]),
        table("可用率", [
            tgt(f'avg_over_time(probe_success{{{BB}}}[1h])', ref="A", instant=True, fmt="table"),
            tgt(f'avg_over_time(probe_success{{{BB}}}[1d])', ref="B", instant=True, fmt="table"),
            tgt(f'avg_over_time(probe_success{{{BB}}}[7d])', ref="C", instant=True, fmt="table"),
            tgt(f'probe_http_status_code{{{BB}}}', ref="D", instant=True, fmt="table"),
            tgt(f'avg_over_time(probe_duration_seconds{{{BB}}}[1h])', ref="E", instant=True, fmt="table"),
            tgt(f'(probe_ssl_earliest_cert_expiry{{{BB}}} - time()) / 86400', ref="F", instant=True, fmt="table"),
        ], rename={"probe": "拨测", "instance": "目标", "Value #A": "1 小时", "Value #B": "1 天", "Value #C": "7 天",
                   "Value #D": "状态码", "Value #E": "平均耗时（1h）", "Value #F": "证书剩余（天）"},
            order=["probe", "instance", "Value #A", "Value #B", "Value #C", "Value #D", "Value #E", "Value #F"],
            exclude=["job", "container", "endpoint", "namespace", "pod", "service", "__name__"],
            overrides=[col("拨测", ("custom.width", 180)), col("目标", ("custom.width", 360)), col("状态码", ("custom.width", 70)),
                       *(col(n, ("unit", "percentunit"), ("decimals", 2), ("custom.cellOptions", {"type": "color-text"}), ("custom.width", 80),
                             ("thresholds", steps((RED, None), (ORANGE, 0.99), (GREEN, 0.999))))
                         for n in ("1 小时", "1 天", "7 天")),
                       col("平均耗时（1h）", ("unit", "s"), ("decimals", 2), ("custom.width", 120)),
                       col("证书剩余（天）", ("decimals", 0), ("custom.cellOptions", {"type": "color-text"}),
                           ("thresholds", steps((RED, None), (ORANGE, 7), (GREEN, 14))))],
            desc="7 天可用率在数据不足 7 天时按已有数据计算。管理接口拨测期望状态码是 403。", h=6, sort_by=("拨测", False)),
        {"type": "state-timeline", "title": "拨测结果", "description": "", "datasource": DS, "w": 24, "h": 6,
         "targets": [tgt(f'probe_success{{{BB}}}', "{{probe}} · {{instance}}")],
         "fieldConfig": {"defaults": {"color": {"mode": "thresholds"}, "thresholds": steps((RED, None), (GREEN, 1)),
                                      "mappings": [vmap({1: ("正常", GREEN), 0: ("失败", RED)})],
                                      "custom": {"fillOpacity": 80, "lineWidth": 0}},
                         "overrides": []},
         "options": {"showValue": "never", "mergeValues": True, "rowHeight": 0.8, "alignValue": "left",
                     "legend": {"showLegend": False, "displayMode": "list", "placement": "bottom"},
                     "tooltip": {"mode": "single", "sort": "none"}}},
        ts("总耗时", [tgt(f'probe_duration_seconds{{{BB}}}', "{{probe}} · {{instance}}")],
           "一次探测的总耗时（含 DNS、建连、TLS、等待响应）。", unit="s", legend_calcs=("mean", "max"), h=10),
        ts("HTTP 各阶段耗时（$target）", [tgt(f'probe_http_duration_seconds{{{BB}, instance="$target"}}', "{{phase}}")],
           "resolve = DNS，connect = TCP 建连，tls = TLS 握手，processing = 等首字节（服务端处理），transfer = 传输响应体。在顶部「目标」变量里切换。",
           unit="s", stack=True, fill=40, legend_calcs=("mean", "max"), h=10),
        ts("HTTP 状态码", [tgt(f'probe_http_status_code{{{BB}}}', "{{probe}} · {{instance}}")],
           "0 表示没拿到响应（超时 / 连不上）。", unit="none", legend_calcs=("lastNotNull",), h=10),
        ts("证书剩余天数", [tgt(f'(probe_ssl_earliest_cert_expiry{{{BB}}} - time()) / 86400', "{{instance}}")],
           "acme.sh 续期成功后会跳回约 90 天；低于 14 天告警。", unit="none", decimals=0, legend_calcs=("lastNotNull",), h=10,
           th=steps((GREEN, None), (RED, 14))),
    ]
    variables = [var_query("target", "目标", f'label_values(probe_http_duration_seconds{{{BB}}}, instance)',
                           current="https://sf.byte.gs/")]
    return dashboard("sf-probes", "公网拨测",
                     "blackbox-exporter 经公网拨测 sf.byte.gs：控制台、agent 入口、管理接口必须被拦截、证书到期。配置见 deploy/monitoring/blackbox/。",
                     p, variables, time_from="now-24h")


def main():
    out = Path(sys.argv[1]) if len(sys.argv) > 1 else Path(__file__).resolve().parent
    for name, d in (("overview.json", overview()), ("node.json", node_detail()), ("probes.json", probes())):
        (out / name).write_text(json.dumps(d, ensure_ascii=False, indent=2) + "\n")
        print(out / name)


if __name__ == "__main__":
    main()
