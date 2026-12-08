# 每个回源 location 都 include 这一份。nginx 的 proxy_set_header 只要在 location 里出现一次，
# 就不再继承外层的设置，所以统一放这里，避免某个 location 漏掉长连接或客户端 IP。
proxy_http_version 1.1;
proxy_set_header Connection        $connection_upgrade;   # 普通请求为空 → 上游长连接可复用；WebSocket 为 upgrade
proxy_set_header Upgrade           $http_upgrade;
proxy_set_header Host              $host;
proxy_set_header X-Real-IP         $remote_addr;
# 用 $remote_addr 覆盖而不是追加：客户端自带的 X-Forwarded-For 不可信（控制面 ClientIP 取第一个值）
proxy_set_header X-Forwarded-For   $remote_addr;
proxy_set_header X-Forwarded-Proto $scheme;
