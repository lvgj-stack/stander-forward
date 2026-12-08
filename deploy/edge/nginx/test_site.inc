# 测试环境控制台（命名空间 stander-forward-test）。页面上加「测试环境」标记，避免和生产混淆；
# sub_filter 需要未压缩的上游响应，所以不向上游要 gzip（本机再压缩）。
location / {
    include /etc/nginx/conf.d/proxy_headers.inc;
    proxy_set_header Accept-Encoding "";
    proxy_pass http://sf_test_web;
    proxy_read_timeout 60s;
    sub_filter_once on;
    sub_filter "</body>" "<div style=\"position:fixed;left:50%;top:0;transform:translateX(-50%);z-index:99999;background:#f59e0b;color:#fff;font:600 12px/1 system-ui;padding:5px 14px;border-radius:0 0 8px 8px;pointer-events:none;letter-spacing:.1em\">测试环境</div></body>";
}

location /api/stream/ {
    include /etc/nginx/conf.d/proxy_headers.inc;
    proxy_pass http://sf_test_web;
    proxy_buffering off;
    proxy_read_timeout 15m;
}
