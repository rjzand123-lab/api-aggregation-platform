<?php
/**
 * 计费与余额（入口文件）
 * 拆分：billing-helpers.php 辅助查询/工具函数 · billing-core.php 余额变动/扣费/入账
 * 数据表：price_rules 费率 · balance_logs 流水 · users.balance/granted_balance 钱包 · client_keys.quota_* 密钥封顶
 * 约定：无匹配费率 = 不扣费（免费源天然为 0，也是漏配价时的安全默认）。
 * 金额单位为「元」，内部统一保留 6 位小数；单价口径为「元 / 每百万 token」（见 BILLING_TOKENS_PER_UNIT）。
 */
declare(strict_types=1);

require_once __DIR__ . '/billing-helpers.php';
require_once __DIR__ . '/billing-core.php';
