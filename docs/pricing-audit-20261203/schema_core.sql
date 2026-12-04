/*!40103 SET @OLD_TIME_ZONE=@@TIME_ZONE */;
/*!40103 SET TIME_ZONE='+00:00' */;
/*!40014 SET @OLD_UNIQUE_CHECKS=@@UNIQUE_CHECKS, UNIQUE_CHECKS=0 */;
/*!40014 SET @OLD_FOREIGN_KEY_CHECKS=@@FOREIGN_KEY_CHECKS, FOREIGN_KEY_CHECKS=0 */;
/*!40101 SET @OLD_SQL_MODE=@@SQL_MODE, SQL_MODE='NO_AUTO_VALUE_ON_ZERO' */;
/*!40111 SET @OLD_SQL_NOTES=@@SQL_NOTES, SQL_NOTES=0 */;
DROP TABLE IF EXISTS `products`;
/*!40101 SET @saved_cs_client     = @@character_set_client */;
/*!40101 SET character_set_client = utf8 */;
CREATE TABLE `products` (
  `id` int(10) unsigned NOT NULL AUTO_INCREMENT,
  `name` varchar(100) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '商品名(如「高级月卡」)',
  `kind` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT 'quota' COMMENT 'tier=档位包 quota=额度包 topup=充值；决定付款后怎么发货',
  `price_fen` int(11) NOT NULL DEFAULT '0' COMMENT '售价(分)；与支付平台全程整数分，不出现浮点',
  `tier_mask` tinyint(4) NOT NULL DEFAULT '0' COMMENT '解锁的档位掩码(topup 为 0)',
  `token_limit` bigint(20) NOT NULL DEFAULT '0' COMMENT '额度包给的 token 量(0=不限)',
  `expire_days` int(11) NOT NULL DEFAULT '0' COMMENT '有效期天数(0=永久)',
  `stock` int(11) NOT NULL DEFAULT '0' COMMENT '剩余库存；扣减靠 UPDATE ... WHERE stock > 0 的行锁，绝不先查后改',
  `sold` int(11) NOT NULL DEFAULT '0' COMMENT '当前被未支付订单占用的份数(下单+1 超时归还-1)',
  `enabled` tinyint(4) NOT NULL DEFAULT '1' COMMENT '上架开关(0=下架，用户端不可见)',
  `sort` int(11) NOT NULL DEFAULT '0' COMMENT '排序(大的排前面)',
  `remark` varchar(200) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '后台备注(不对用户展示)',
  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  `updated_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (`id`),
  KEY `idx_enabled_sort` (`enabled`,`sort`)
) ENGINE=InnoDB AUTO_INCREMENT=445 DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='可购买的虚拟商品(库存靠行锁扣减，不靠应用层判断)';
/*!40101 SET character_set_client = @saved_cs_client */;
DROP TABLE IF EXISTS `pay_orders`;
/*!40101 SET @saved_cs_client     = @@character_set_client */;
/*!40101 SET character_set_client = utf8 */;
CREATE TABLE `pay_orders` (
  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  `out_trade_no` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '我方订单号(幂等键，唯一)',
  `order_no` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '支付平台单号(下单成功后回填)',
  `user_id` int(10) unsigned NOT NULL DEFAULT '0' COMMENT 'users.id：入账对象',
  `amount` int(11) NOT NULL DEFAULT '0' COMMENT '金额(分)，与平台交互全程用整数分',
  `subject` varchar(200) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '订单标题',
  `product_id` varchar(64) COLLATE utf8mb4_unicode_ci DEFAULT NULL COMMENT '买了什么(预留：后续额度包等虚拟商品)',
  `status` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT 'CREATED' COMMENT 'CREATED/PAYING/PAID/CLOSED/REFUNDED/FAILED；只有 PAID 代表钱到账',
  `pay_url` varchar(500) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '二维码内容串(前端自行渲染成二维码)',
  `expire_at` datetime DEFAULT NULL COMMENT '平台给的过期时间，超时后不可再支付',
  `paid_at` datetime DEFAULT NULL COMMENT '入账时间(以我方标记 PAID 的时刻为准)',
  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  `updated_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  `deliver_state` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '',
  `pay_amount` int(11) NOT NULL DEFAULT '0' COMMENT '平台回报的实付金额(分)=订单金额+附加费；0=未回报，按 amount 处理',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_out_trade_no` (`out_trade_no`),
  KEY `idx_user` (`user_id`),
  KEY `idx_status` (`status`)
) ENGINE=InnoDB AUTO_INCREMENT=192 DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='在线支付订单(幂等键=out_trade_no)';
/*!40101 SET character_set_client = @saved_cs_client */;
DROP TABLE IF EXISTS `user_extra_grant_batches`;
/*!40101 SET @saved_cs_client     = @@character_set_client */;
/*!40101 SET character_set_client = utf8 */;
CREATE TABLE `user_extra_grant_batches` (
  `id` int(10) unsigned NOT NULL AUTO_INCREMENT,
  `user_id` int(10) unsigned NOT NULL COMMENT 'users.id',
  `tier_mask` tinyint(3) unsigned NOT NULL DEFAULT '0' COMMENT '本批开放的档位掩码：免费1 中等2 高级4 付费8 反代16',
  `token_limit` bigint(20) NOT NULL DEFAULT '0' COMMENT '本批token额度，0=不限量',
  `token_used` bigint(20) NOT NULL DEFAULT '0' COMMENT '本批已用token(原子自增)',
  `deduct_mode` tinyint(4) NOT NULL DEFAULT '2' COMMENT '扣费模式：0=不扣余额 1=照常扣费 2=半价扣费',
  `expire_at` datetime DEFAULT NULL COMMENT '本批到期时间，NULL=永不过期',
  `enabled` tinyint(4) NOT NULL DEFAULT '1' COMMENT '总开关：0=停用(立即失效) 1=启用',
  `remark` varchar(200) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '备注(便于区分哪批是哪次赠送)',
  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  `updated_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  `kind` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT 'gift' COMMENT 'gift=赠送(限速不提升) paid=付费(限速按包内档位)',
  PRIMARY KEY (`id`),
  KEY `idx_user` (`user_id`),
  KEY `idx_user_expire` (`user_id`,`expire_at`)
) ENGINE=InnoDB AUTO_INCREMENT=86 DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='用户额外额度批次(每批独立到期)';
/*!40101 SET character_set_client = @saved_cs_client */;
DROP TABLE IF EXISTS `user_grant_batches`;
/*!40101 SET @saved_cs_client     = @@character_set_client */;
/*!40101 SET character_set_client = utf8 */;
CREATE TABLE `user_grant_batches` (
  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  `user_id` int(10) unsigned NOT NULL,
  `amount` decimal(12,6) NOT NULL DEFAULT '0.000000' COMMENT '本批赠送金额',
  `remain` decimal(12,6) NOT NULL DEFAULT '0.000000' COMMENT '本批剩余(扣费按FIFO扣减)',
  `source` varchar(32) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '来源:redeem/grant/checkin',
  `remark` varchar(200) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '',
  `created_at` datetime NOT NULL,
  `expire_at` datetime DEFAULT NULL COMMENT 'NULL=永不过期',
  PRIMARY KEY (`id`),
  KEY `idx_user_expire` (`user_id`,`expire_at`)
) ENGINE=InnoDB AUTO_INCREMENT=13 DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='赠送额度批次(按金额加权过期)';
/*!40101 SET character_set_client = @saved_cs_client */;
DROP TABLE IF EXISTS `client_keys`;
/*!40101 SET @saved_cs_client     = @@character_set_client */;
/*!40101 SET character_set_client = utf8 */;
CREATE TABLE `client_keys` (
  `id` int(10) unsigned NOT NULL AUTO_INCREMENT,
  `user_id` int(10) unsigned DEFAULT NULL,
  `name` varchar(100) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '密钥备注名',
  `key_value` varchar(100) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '密钥(SHA-256哈希)',
  `key_type` tinyint(4) DEFAULT NULL,
  `key_tiers` tinyint(3) unsigned NOT NULL DEFAULT '1' COMMENT '可调用档位掩码：免费1 中等2 高级4 付费8',
  `ds_opt` tinyint(4) NOT NULL DEFAULT '0' COMMENT 'DeepSeek优化开关:0=关 1=开',
  `rep_detect` tinyint(4) NOT NULL DEFAULT '0' COMMENT '复读熔断开关:0=关 1=开（检测到模型复读死循环时强制截断输出）',
  `prefer` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT 'chat' COMMENT '密钥用途:chat=聊天(默认排序) coding=编程倾向(模型按参考分降序)',
  `enabled` tinyint(4) NOT NULL DEFAULT '1' COMMENT '0=禁用 1=启用',
  `daily_limit` int(11) NOT NULL DEFAULT '0' COMMENT '每日请求上限，0=不限',
  `quota_limit` decimal(12,6) NOT NULL DEFAULT '0.000000' COMMENT '本密钥累计消费封顶(元)，0=不限',
  `quota_used` decimal(12,6) NOT NULL DEFAULT '0.000000' COMMENT '本密钥累计已消费(元)',
  `request_count` int(11) NOT NULL DEFAULT '0' COMMENT '累计请求数',
  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  `compat_json` text COLLATE utf8mb4_unicode_ci COMMENT '字段兼容策略JSON：{"mode":"strict|convert|drop","fields":{"thinking":"drop"}}；空=strict（原样发送）',
  `tier_locked` tinyint(4) NOT NULL DEFAULT '0' COMMENT '1=该密钥显式锁定档位(key_tiers 生效) 0=跟随用户等级+额外额度',
  `trim_accept` tinyint(4) NOT NULL DEFAULT '-1' COMMENT '超长处置：-1=跟随全局 0=拒绝(报错) 1=接受(裁剪放行)',
  `rpm_limit` int(11) NOT NULL DEFAULT '0' COMMENT '每分钟请求上限，0=按用户等级默认值，-1=不限',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_key_value` (`key_value`),
  KEY `idx_user` (`user_id`)
) ENGINE=InnoDB AUTO_INCREMENT=266 DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='客户端密钥';
/*!40101 SET character_set_client = @saved_cs_client */;
DROP TABLE IF EXISTS `users`;
/*!40101 SET @saved_cs_client     = @@character_set_client */;
/*!40101 SET character_set_client = utf8 */;
CREATE TABLE `users` (
  `id` int(10) unsigned NOT NULL AUTO_INCREMENT,
  `username` varchar(50) COLLATE utf8mb4_unicode_ci NOT NULL,
  `pass_hash` varchar(255) COLLATE utf8mb4_unicode_ci NOT NULL,
  `level` tinyint(4) NOT NULL DEFAULT '0',
  `relay_enabled` tinyint(4) NOT NULL DEFAULT '0' COMMENT '是否允许创建反代类型密钥（0=否，1=是，管理员逐用户启用）',
  `balance` decimal(12,6) NOT NULL DEFAULT '0.000000' COMMENT '账户余额(元)',
  `granted_balance` decimal(12,6) NOT NULL DEFAULT '0.000000' COMMENT '余额中赠送部分(元)，扣费优先扣它',
  `granted_expire_at` datetime DEFAULT NULL COMMENT '赠送余额过期时间，NULL=永不过期',
  `allow_paid` tinyint(4) NOT NULL DEFAULT '0',
  `enabled` tinyint(4) NOT NULL DEFAULT '1',
  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  `relay_protocols` varchar(255) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '允许创建的反代协议白名单(逗号分隔，空=未授权任何渠道)',
  `is_contributor` tinyint(4) NOT NULL DEFAULT '0' COMMENT '1=贡献者（贡献了上游渠道，享自有账号免费调用等权益），与等级正交',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_username` (`username`)
) ENGINE=InnoDB AUTO_INCREMENT=234 DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
/*!40101 SET character_set_client = @saved_cs_client */;
DROP TABLE IF EXISTS `price_rules`;
/*!40101 SET @saved_cs_client     = @@character_set_client */;
/*!40101 SET character_set_client = utf8 */;
CREATE TABLE `price_rules` (
  `id` int(10) unsigned NOT NULL AUTO_INCREMENT,
  `source_id` int(10) unsigned DEFAULT NULL COMMENT '所属API源ID，NULL=全站默认',
  `model` varchar(100) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '*' COMMENT '模型名(不含档位前缀)，*=该范围内任意模型',
  `input_price` decimal(12,6) NOT NULL DEFAULT '0.000000' COMMENT '输入单价 元/千token(不含命中缓存)',
  `input_price_offpeak` decimal(12,6) DEFAULT NULL COMMENT '空闲时段输入单价 元/千token（NULL=不分峰谷）',
  `output_price` decimal(12,6) NOT NULL DEFAULT '0.000000' COMMENT '输出单价 元/千token',
  `output_price_offpeak` decimal(12,6) DEFAULT NULL COMMENT '空闲时段输出单价 元/千token（NULL=不分峰谷）',
  `cached_price` decimal(12,6) NOT NULL DEFAULT '0.000000' COMMENT '命中缓存输入单价 元/千token',
  `cached_price_offpeak` decimal(12,6) DEFAULT NULL COMMENT '空闲时段缓存命中单价 元/千token（NULL=不分峰谷）',
  `enabled` tinyint(4) NOT NULL DEFAULT '1' COMMENT '0=停用 1=启用',
  `remark` varchar(100) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '',
  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  `updated_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (`id`),
  KEY `idx_source_model` (`source_id`,`model`)
) ENGINE=InnoDB AUTO_INCREMENT=561 DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='计费费率规则';
/*!40101 SET character_set_client = @saved_cs_client */;
DROP TABLE IF EXISTS `usage_daily`;
/*!40101 SET @saved_cs_client     = @@character_set_client */;
/*!40101 SET character_set_client = utf8 */;
CREATE TABLE `usage_daily` (
  `day` date NOT NULL COMMENT '统计日（站点时区）',
  `user_id` int(10) unsigned NOT NULL DEFAULT '0' COMMENT 'users.id；0=未绑定用户（超级密钥）',
  `source_id` int(10) unsigned NOT NULL DEFAULT '0' COMMENT 'api_sources.id；0=未命中源(如鉴权失败)',
  `ok_n` int(11) NOT NULL DEFAULT '0' COMMENT '成功请求数',
  `fail_n` int(11) NOT NULL DEFAULT '0' COMMENT '失败请求数',
  `prompt_tokens` bigint(20) NOT NULL DEFAULT '0' COMMENT '输入token(仅成功请求)',
  `completion_tokens` bigint(20) NOT NULL DEFAULT '0' COMMENT '输出token(仅成功请求)',
  `cached_tokens` bigint(20) NOT NULL DEFAULT '0' COMMENT '缓存命中token(仅成功请求)',
  `ms_sum` bigint(20) NOT NULL DEFAULT '0' COMMENT '成功请求响应耗时合计(毫秒)，用于算平均',
  `ms_n` int(11) NOT NULL DEFAULT '0' COMMENT '计入耗时平均的成功请求数(response_ms>0)',
  `updated_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (`day`,`user_id`,`source_id`),
  KEY `idx_user_day` (`user_id`,`day`),
  KEY `idx_source_day` (`source_id`,`day`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='日用量汇总(日期×用户×源，清空明细不受影响)';
/*!40101 SET character_set_client = @saved_cs_client */;
DROP TABLE IF EXISTS `usage_daily_model`;
/*!40101 SET @saved_cs_client     = @@character_set_client */;
/*!40101 SET character_set_client = utf8 */;
CREATE TABLE `usage_daily_model` (
  `day` date NOT NULL COMMENT '统计日（站点时区）',
  `user_id` int(10) unsigned NOT NULL DEFAULT '0' COMMENT 'users.id；0=未绑定用户',
  `model` varchar(100) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '请求模型',
  `n` int(11) NOT NULL DEFAULT '0' COMMENT '成功请求数',
  `updated_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  `prompt_tokens` bigint(20) NOT NULL DEFAULT '0' COMMENT '输入token合计(仅成功请求)',
  `completion_tokens` bigint(20) NOT NULL DEFAULT '0' COMMENT '输出token合计(仅成功请求)',
  `cached_tokens` bigint(20) NOT NULL DEFAULT '0' COMMENT '缓存命中token合计(仅成功请求)',
  PRIMARY KEY (`day`,`user_id`,`model`),
  KEY `idx_day_n` (`day`,`n`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='日模型用量汇总(日期×用户×模型)';
/*!40101 SET character_set_client = @saved_cs_client */;
DROP TABLE IF EXISTS `request_logs`;
/*!40101 SET @saved_cs_client     = @@character_set_client */;
/*!40101 SET character_set_client = utf8 */;
CREATE TABLE `request_logs` (
  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  `client_key_id` int(10) unsigned DEFAULT NULL COMMENT '客户端密钥ID',
  `source_id` int(10) unsigned DEFAULT NULL COMMENT '最终使用的API源ID',
  `source_key_id` int(10) unsigned DEFAULT NULL COMMENT '实际使用的上游密钥ID',
  `source_key_note` varchar(100) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '实际使用的上游密钥备注',
  `model` varchar(100) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '请求模型',
  `stream` tinyint(4) NOT NULL DEFAULT '0' COMMENT '是否流式',
  `status` tinyint(4) NOT NULL DEFAULT '0' COMMENT '0=失败 1=成功',
  `status_code` int(11) NOT NULL DEFAULT '0' COMMENT '上游HTTP状态码',
  `response_ms` int(11) NOT NULL DEFAULT '0' COMMENT '响应耗时(毫秒)',
  `ttft_ms` int(11) NOT NULL DEFAULT '-1' COMMENT '首字节延迟TTFT(毫秒)；-1=非流式/未捕获',
  `prompt_chars` int(11) NOT NULL DEFAULT '0' COMMENT '提示词字符数',
  `error_message` varchar(500) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '错误信息',
  `cached_tokens` int(11) NOT NULL DEFAULT '0',
  `cost` decimal(12,6) NOT NULL DEFAULT '0.000000' COMMENT '本次消费(元)，0=未计费',
  `request_body` mediumtext COLLATE utf8mb4_unicode_ci COMMENT '请求体完整JSON（调试用）',
  `upstream_error` mediumtext COLLATE utf8mb4_unicode_ci COMMENT '上游返回的原始错误体(JSON/文本)',
  `payload_path` varchar(120) COLLATE utf8mb4_unicode_ci DEFAULT NULL COMMENT '载荷文件相对路径（runtime/logs/payload/，空=老数据或落盘降级）',
  `requested_at` datetime DEFAULT NULL COMMENT '客户端请求发起时间',
  `recv_at` datetime(3) DEFAULT NULL COMMENT '网站接收请求时间（毫秒级）',
  `sent_at` datetime(3) DEFAULT NULL COMMENT '发送上游请求时间（毫秒级）',
  `resp_at` datetime(3) DEFAULT NULL COMMENT '上游返回完成时间（毫秒级）',
  `completion_tokens` int(11) NOT NULL DEFAULT '0',
  `prompt_tokens` int(11) NOT NULL DEFAULT '0',
  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  `upstream_model` varchar(100) COLLATE utf8mb4_unicode_ci DEFAULT NULL COMMENT '实际上游模型名（model_map 映射后）',
  `messages_count` int(11) NOT NULL DEFAULT '0' COMMENT '请求消息条数',
  `tools_count` int(11) NOT NULL DEFAULT '0' COMMENT '工具定义个数',
  `tool_calls_count` int(11) NOT NULL DEFAULT '0' COMMENT '响应中的工具调用个数',
  `prompt_chars_sent` int(11) NOT NULL DEFAULT '0' COMMENT '裁剪后实际发送的消息字符数',
  `trim_applied` tinyint(4) NOT NULL DEFAULT '0' COMMENT '本次请求是否发生上下文裁剪',
  `trimmed_messages_count` int(11) NOT NULL DEFAULT '0' COMMENT '被裁掉的消息条数',
  `attempt_count` int(11) NOT NULL DEFAULT '0' COMMENT '实际打了几次上游',
  `finish_reason` varchar(32) COLLATE utf8mb4_unicode_ci DEFAULT NULL COMMENT '结束原因（stop/length/tool_calls…）',
  `protocol_in` varchar(16) COLLATE utf8mb4_unicode_ci DEFAULT NULL COMMENT '客户端协议 chat/responses/anthropic',
  `protocol_out` varchar(16) COLLATE utf8mb4_unicode_ci DEFAULT NULL COMMENT '实际发往上游的协议/渠道',
  `model_identity_changed` tinyint(4) NOT NULL DEFAULT '0' COMMENT '本次是否改变了模型身份',
  `identity_change_reason` varchar(64) COLLATE utf8mb4_unicode_ci DEFAULT NULL COMMENT '身份改变原因',
  `parameter_profile` varchar(191) COLLATE utf8mb4_unicode_ci DEFAULT NULL COMMENT '参数档案摘要（think/maxtok/tools…）',
  `reasoning_content_stripped` int(11) NOT NULL DEFAULT '0' COMMENT '被剥掉 reasoning_content 的消息数',
  `protocol_findings` varchar(191) COLLATE utf8mb4_unicode_ci DEFAULT NULL COMMENT '协议结构校验摘要（逗号分隔规则名）',
  `response_state` varchar(32) COLLATE utf8mb4_unicode_ci DEFAULT NULL COMMENT '响应状态：ok/empty_no_content/upstream_error_envelope/parse_failed/client_write_failed/upstream_http_error/transport_error',
  `error_source` varchar(16) COLLATE utf8mb4_unicode_ci DEFAULT NULL COMMENT '错误来源：upstream上游/ platform本站/ network网络或客户端断开/ NULL未判定',
  `is_admin_test` tinyint(4) NOT NULL DEFAULT '0' COMMENT '1=管理端单行可用性测试（不属于任何客户端密钥、不扣用户钱包）',
  PRIMARY KEY (`id`),
  KEY `idx_created` (`created_at`),
  KEY `idx_client` (`client_key_id`),
  KEY `idx_source` (`source_id`),
  KEY `idx_status` (`status`)
) ENGINE=InnoDB AUTO_INCREMENT=84277 DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='请求日志';
/*!40101 SET character_set_client = @saved_cs_client */;
DROP TABLE IF EXISTS `balance_logs`;
/*!40101 SET @saved_cs_client     = @@character_set_client */;
/*!40101 SET character_set_client = utf8 */;
CREATE TABLE `balance_logs` (
  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  `user_id` int(10) unsigned NOT NULL COMMENT '所属用户ID',
  `client_key_id` int(10) unsigned DEFAULT NULL COMMENT '触发消费的密钥ID',
  `type` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT 'recharge=充值 grant=赠送 consume=消费 redeem=卡密兑换 adjust=后台调整',
  `amount` decimal(12,6) NOT NULL COMMENT '变动金额(元)，入账为正、扣减为负',
  `balance_after` decimal(12,6) NOT NULL COMMENT '变动后总余额(元)',
  `grant_part` decimal(12,6) NOT NULL DEFAULT '0.000000' COMMENT '入账=本次计入赠送的部分；扣减=本次扣掉的赠送额',
  `model` varchar(100) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '',
  `source_id` int(10) unsigned DEFAULT NULL,
  `prompt_tokens` int(11) NOT NULL DEFAULT '0',
  `completion_tokens` int(11) NOT NULL DEFAULT '0',
  `cached_tokens` int(11) NOT NULL DEFAULT '0',
  `request_log_id` bigint(20) unsigned DEFAULT NULL COMMENT '关联的 request_logs.id',
  `remark` varchar(200) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '',
  `operator` varchar(50) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '操作者：管理员名/system/redeem',
  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (`id`),
  KEY `idx_user_created` (`user_id`,`created_at`),
  KEY `idx_type` (`type`),
  KEY `idx_user_type_created` (`user_id`,`type`,`created_at`)
) ENGINE=InnoDB AUTO_INCREMENT=62568 DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='余额流水';
/*!40101 SET character_set_client = @saved_cs_client */;
DROP TABLE IF EXISTS `rate_counters`;
/*!40101 SET @saved_cs_client     = @@character_set_client */;
/*!40101 SET character_set_client = utf8 */;
CREATE TABLE `rate_counters` (
  `ckey` varchar(50) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '计数键，如 client:1 / source:2',
  `period` varchar(20) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '时间段，如 2026-08-13 或 2026-08-13 10:35',
  `count` int(11) NOT NULL DEFAULT '0',
  PRIMARY KEY (`ckey`,`period`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='限流计数';
/*!40101 SET character_set_client = @saved_cs_client */;
/*!40103 SET TIME_ZONE=@OLD_TIME_ZONE */;

/*!40101 SET SQL_MODE=@OLD_SQL_MODE */;
/*!40014 SET FOREIGN_KEY_CHECKS=@OLD_FOREIGN_KEY_CHECKS */;
/*!40014 SET UNIQUE_CHECKS=@OLD_UNIQUE_CHECKS */;
/*!40111 SET SQL_NOTES=@OLD_SQL_NOTES */;

