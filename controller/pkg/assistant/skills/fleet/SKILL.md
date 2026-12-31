---
name: fleet
scope: fleet
tools: [nodes, drops, network_review, traffic_review]
initial: [nodes, drops]
---
巡检可见范围。先定位节点上报异常，再解释下降超过 50% 的规则。区分缺样本、零基线和暂停。按影响给出逐项只读复核及修复建议，不申请写入。
