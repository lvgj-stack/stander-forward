"""Alertmanager webhook 转发器：告警 → 飞书群机器人卡片；Watchdog 心跳 → healthchecks.io。

只用标准库，由 python:3.13-alpine 直接运行（见 alert-feishu.yaml）。配置全部来自环境变量（Secret alert-feishu，可缺省）：
  FEISHU_WEBHOOK  飞书自定义机器人地址 https://open.feishu.cn/open-apis/bot/v2/hook/...，未设置时只记日志
  FEISHU_SECRET   机器人开启「签名校验」时的密钥，未开启留空
  HEARTBEAT_URL   healthchecks.io 的 ping 地址，未设置时心跳只丢弃
  GRAFANA_URL     Grafana 地址（如 https://grafana.byte.gs），设置后卡片带「查看告警 / 静默 / 总览」按钮
接口：POST /feishu（告警）、POST /heartbeat（Watchdog）、GET /healthz。
发送失败返回 500，由 Alertmanager 负责重试。

本地自测：FEISHU_WEBHOOK=http://127.0.0.1:9999/hook python3 alert-feishu.py 8080
"""

import base64
import hashlib
import hmac
import json
import os
import sys
import time
import urllib.parse
import urllib.request
from datetime import datetime, timedelta, timezone
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

FEISHU_WEBHOOK = os.environ.get("FEISHU_WEBHOOK", "").strip()
FEISHU_SECRET = os.environ.get("FEISHU_SECRET", "").strip()
HEARTBEAT_URL = os.environ.get("HEARTBEAT_URL", "").strip()
GRAFANA_URL = os.environ.get("GRAFANA_URL", "").strip().rstrip("/")
# Grafana 里集群 Alertmanager 数据源的名称（kube-prometheus-stack 自动创建）；Grafana 告警页的 alertmanager 参数要填名称不是 uid
GRAFANA_AM = "Alertmanager"

CST = timezone(timedelta(hours=8))
MAX_ALERTS = 10  # 一张卡片最多列出的告警数，其余只显示数量
LOCATION_LABELS = ("namespace", "pod", "container", "deployment", "statefulset", "node", "instance", "job")


def log(*args):
    print(time.strftime("%Y-%m-%dT%H:%M:%S"), *args, flush=True)


def fmt_time(value):
    """Alertmanager 的时间是 RFC3339 UTC（可能带纳秒），转成北京时间，精确到秒。"""
    try:
        t = datetime.strptime(value[:19], "%Y-%m-%dT%H:%M:%S").replace(tzinfo=timezone.utc)
    except ValueError:
        return value
    return t.astimezone(CST).strftime("%m-%d %H:%M:%S")


def build_card(payload):
    alerts = payload.get("alerts") or []
    common = payload.get("commonLabels") or {}
    firing = payload.get("status") == "firing"
    if not firing:
        color, tag = "green", "已恢复"
    elif common.get("severity") == "critical":
        color, tag = "red", "严重"
    else:
        color, tag = "orange", "告警"

    title = f"[{tag}] {common.get('alertname', '多条告警')}"
    if common.get("namespace"):
        title += f" · {common['namespace']}"
    if len(alerts) > 1:
        title += f"（{len(alerts)} 条）"

    elements = []
    for alert in alerts[:MAX_ALERTS]:
        labels = alert.get("labels") or {}
        ann = alert.get("annotations") or {}
        summary = ann.get("summary") or ann.get("description") or labels.get("alertname", "")
        resolved = alert.get("status") == "resolved"
        lines = [f"**{summary}**" + ("（已恢复）" if resolved and firing else "")]
        if ann.get("summary") and ann.get("description"):
            lines.append(ann["description"])
        where = " ".join(f"{k}={labels[k]}" for k in LOCATION_LABELS if labels.get(k))
        if where:
            lines.append(f"<font color='grey'>{where}</font>")
        when = fmt_time(alert.get("startsAt", ""))
        if resolved:
            when += " → " + fmt_time(alert.get("endsAt", ""))
        lines.append(f"<font color='grey'>{when}</font>")
        if ann.get("runbook_url"):  # 自带规则都有英文处理手册
            lines.append(f"[处理手册]({ann['runbook_url']})")
        elements.append({"tag": "markdown", "content": "\n".join(lines)})
        elements.append({"tag": "hr"})
    if len(alerts) > MAX_ALERTS:
        elements.append({"tag": "markdown", "content": f"另有 {len(alerts) - MAX_ALERTS} 条未列出"})
    elif elements:
        elements.pop()  # 去掉最后一条分隔线
    if GRAFANA_URL:
        elements.append(buttons(common, firing))

    return {
        "msg_type": "interactive",
        "card": {
            "config": {"wide_screen_mode": True},
            "header": {"template": color, "title": {"tag": "plain_text", "content": title}},
            "elements": elements,
        },
    }


def grafana_link(path, **params):
    """params 的值是列表时生成重复参数（Grafana 静默页的 matcher=k%3Dv 可以有多个）。"""
    query = urllib.parse.urlencode(params, doseq=True, quote_via=urllib.parse.quote)
    return f"{GRAFANA_URL}{path}?{query}"


def buttons(common, firing):
    """卡片底部按钮。静默按 Alertmanager 的分组键（alertname + namespace）预填，默认 2 小时，可在页面上改。"""
    def button(text, url, kind="default"):
        return {"tag": "button", "text": {"tag": "plain_text", "content": text}, "type": kind, "url": url}

    actions = [button("查看告警", grafana_link("/alerting/groups", alertmanager=GRAFANA_AM))]
    if firing:
        matchers = [f"{k}={common[k]}" for k in ("alertname", "namespace") if common.get(k)]
        actions.append(button("静默", grafana_link("/alerting/silence/new", alertmanager=GRAFANA_AM, matcher=matchers)))
    actions.append(button("总览", f"{GRAFANA_URL}/d/sf-overview"))
    return {"tag": "action", "actions": actions}


def sign_body(body, secret, ts=None):
    """飞书签名校验：key = "{timestamp}\\n{secret}"，对空消息做 HmacSHA256 再 base64。"""
    ts = ts or str(int(time.time()))
    key = f"{ts}\n{secret}".encode()
    sign = base64.b64encode(hmac.new(key, b"", hashlib.sha256).digest()).decode()
    return {"timestamp": ts, "sign": sign, **body}


def post_json(url, body):
    req = urllib.request.Request(
        url, data=json.dumps(body).encode(), headers={"Content-Type": "application/json"}
    )
    with urllib.request.urlopen(req, timeout=10) as resp:
        return json.loads(resp.read() or b"{}")


def send_feishu(payload):
    alerts = payload.get("alerts") or []
    name = (payload.get("commonLabels") or {}).get("alertname", "-")
    if not FEISHU_WEBHOOK:
        log("skip feishu (FEISHU_WEBHOOK 未配置):", payload.get("status"), name, len(alerts))
        return
    body = build_card(payload)
    if FEISHU_SECRET:
        body = sign_body(body, FEISHU_SECRET)
    result = post_json(FEISHU_WEBHOOK, body)
    # 成功：{"code":0,...}；失败时 HTTP 也可能是 200，要看 code
    if result.get("code", 0) != 0:
        raise RuntimeError(f"feishu error: {result}")
    log("sent feishu:", payload.get("status"), name, len(alerts))


def send_heartbeat():
    if not HEARTBEAT_URL:
        return
    with urllib.request.urlopen(HEARTBEAT_URL, timeout=10) as resp:
        resp.read()


class Handler(BaseHTTPRequestHandler):
    def reply(self, code, text):
        data = text.encode()
        self.send_response(code)
        self.send_header("Content-Type", "text/plain; charset=utf-8")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def do_GET(self):
        if self.path == "/healthz":
            return self.reply(200, "ok")
        self.reply(404, "not found")

    def do_POST(self):
        if self.path not in ("/feishu", "/heartbeat"):
            return self.reply(404, "not found")
        length = int(self.headers.get("Content-Length") or 0)
        try:
            payload = json.loads(self.rfile.read(length) or b"{}")
        except ValueError:
            return self.reply(400, "bad json")
        try:
            if self.path == "/feishu":
                send_feishu(payload)
            else:
                send_heartbeat()
        except Exception as e:  # noqa: BLE001 —— 任何失败都交给 Alertmanager 重试
            log("error", self.path, repr(e))
            return self.reply(500, str(e))
        self.reply(200, "ok")

    def log_message(self, *args):  # 关掉默认的逐条访问日志
        pass


def main():
    port = int(sys.argv[1]) if len(sys.argv) > 1 else 8080
    log(
        f"alert-feishu listening on :{port}",
        f"feishu={'on' if FEISHU_WEBHOOK else 'off'}",
        f"sign={'on' if FEISHU_SECRET else 'off'}",
        f"heartbeat={'on' if HEARTBEAT_URL else 'off'}",
        f"grafana={GRAFANA_URL or 'off'}",
    )
    ThreadingHTTPServer(("", port), Handler).serve_forever()


if __name__ == "__main__":
    main()
