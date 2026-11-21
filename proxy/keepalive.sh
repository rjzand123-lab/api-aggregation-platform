#!/bin/bash
# mihomo 管理脚本（cron 每分钟调用）
# 集成到项目目录，重装后重新添加 cron 即可
# 通过标记文件控制：
#   stop.flag   存在 → 停止 mihomo
#   update.flag 存在 → 重新生成配置并重启
#   无标记      → 保活（未运行则启动）
cd "$(dirname "$0")"

# PHP CLI：优先宝塔 PHP 8.3（含 pdo_mysql/redis/curl），回退系统 php
PHP_BIN=/www/server/php/83/bin/php
[ -x "$PHP_BIN" ] || PHP_BIN=php

is_running() {
    (echo > /dev/tcp/127.0.0.1/7890) 2>/dev/null
}

# 停止标记：停止 mihomo
if [ -f stop.flag ]; then
    if is_running; then
        pkill -f "mihomo -d" 2>/dev/null
        sleep 1
    fi
    rm -f stop.flag
    exit 0
fi

# 更新标记：重新生成配置并重启
if [ -f update.flag ]; then
    if is_running; then
        pkill -f "mihomo -d" 2>/dev/null
        sleep 1
    fi
    # 从 settings 表读取订阅链接（通过 PHP 脚本）
    SUB_URL=$($PHP_BIN gen-config-from-db.php 2>/dev/null)
    if [ -n "$SUB_URL" ]; then
        if $PHP_BIN gen-config.php "$SUB_URL" > /dev/null 2>&1; then
            # 记录订阅更新时间（unix 时间戳），供后台 proxy_get 展示
            date +%s > sub_updated.txt
        fi
    fi
    rm -f update.flag
fi

# 保活：未运行则启动
if ! is_running; then
    if [ -f config.yaml ]; then
        # 关键：3>&- 关闭继承自 cron flock 的锁 fd（fd 3）。
        # 否则 mihomo 会永久持有 /tmp/mihomo_keepalive.lock，
        # 之后每分钟 cron 的 flock -xn 都拿不到锁，保活永久失效。
        nohup ./mihomo -d . -f config.yaml > mihomo.log 2>&1 3>&- &
        echo "$!" > mihomo.pid
    fi
fi

# 编程参考数据自动标注：已由 Go 服务（aiapigo 的 scheduler）接管，此处停用。
# 原因：两套实现各写各的日期标记，会各自判定「今天没跑」→ 每天重复抓取两次。
# Go 侧标记在 /www/wwwroot/AIAPIGO/runtime/coding-ref.last，与本站点目录无关。
# 如需回滚到 PHP 侧执行，把下面 5 行取消注释、并停掉 Go 服务的 scheduler。
# REF_MARK=/www/wwwroot/aiapi.yiqit.top/runtime/coding-ref.last
# REF_TODAY=$(date +%Y-%m-%d)
# if [ "$(cat "$REF_MARK" 2>/dev/null)" != "$REF_TODAY" ]; then
#     $PHP_BIN /www/wwwroot/aiapi.yiqit.top/scripts/fetch-coding-ref.php >> /www/wwwroot/aiapi.yiqit.top/runtime/coding-ref.log 2>&1
#     echo "$REF_TODAY" > "$REF_MARK"
# fi
