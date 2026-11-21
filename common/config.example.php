<?php
/**
 * 集中配置文件 —— 示例模板
 *
 * 用法：复制本文件为同目录下的 config.php，再填入真实值。
 *   cp common/config.example.php common/config.php
 *
 * 为什么单独留一份示例：真实 config.php 含数据库密码与 OAuth client_secret，
 * 已列入 .gitignore 不入库（GitHub push protection 会拒绝含 client_secret 的提交）。
 * 仓库只保留本模板，部署者按需填写。
 */
return array (
  'db' =>
  array (
    'host' => 'localhost',
    'port' => 3306,
    'name' => 'your_database_name',
    'user' => 'your_database_user',
    'pass' => 'your_database_password',
    'charset' => 'utf8mb4',
  ),
  'limits' =>
  array (
    'source_minute' => 60,
  ),
  'proxy' =>
  array (
    'type' => 'http',
    'host' => '',
    'port' => 0,
    'user' => '',
    'pass' => '',
  ),
  'redis' =>
  array (
    'host' => '127.0.0.1',
    'port' => 6379,
    // Redis 键前缀：主站与备份站必须不同，否则共享缓存会互相污染
    //（典型事故：备份站把 sources_enabled 写成自己的源列表，主站读到后模型路由 400）。
    // 做备份网站时改这里的 prefix（如 aiapi-backup:）即可隔离，无需动代码。
    'prefix' => 'aiapi:',
  ),
  // Gemini CLI 反代渠道的 OAuth client（Google 桌面客户端）。
  // 缺省时该渠道不可用，不影响其他渠道。
  'gemini_cli' =>
  array (
    'client_id' => 'your_google_oauth_client_id',
    'client_secret' => 'your_google_oauth_client_secret',
  ),
  'timezone' => 'Asia/Shanghai',
  'version' => '1.2.0',
  'debug' => false,
);
