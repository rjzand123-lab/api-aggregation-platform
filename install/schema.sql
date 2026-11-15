-- =============================================
-- API聚合网站 数据库结构
-- 由安装系统执行；所有表使用 InnoDB + utf8mb4
-- =============================================
-- 用户表：前台账号，level=0 普通 / 1 中等 / 2 最高；用户能创建的密钥类型 ≤ 等级
CREATE TABLE IF NOT EXISTS users (
    id INT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
    username VARCHAR(50) NOT NULL COMMENT '登录名',
    pass_hash VARCHAR(255) NOT NULL COMMENT '密码哈希',
    level TINYINT NOT NULL DEFAULT 0 COMMENT '0=普通 1=中等 2=最高',
    balance DECIMAL(12,6) NOT NULL DEFAULT 0 COMMENT '账户余额(元)',
    granted_balance DECIMAL(12,6) NOT NULL DEFAULT 0 COMMENT '余额中赠送部分(元)，扣费优先扣它',
    granted_expire_at DATETIME NULL COMMENT '赠送余额过期时间，NULL=永不过期',
    allow_paid TINYINT NOT NULL DEFAULT 0 COMMENT '已弃用(保留列)，原付费开关，1.2.0 起以密钥类型为准',
    enabled TINYINT NOT NULL DEFAULT 1 COMMENT '0=禁用 1=启用',
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE KEY uk_username (username)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='用户';

-- 管理员表：凭据迁库（认证唯一来源；config.php admin 段不再用于认证）
CREATE TABLE IF NOT EXISTS admins (
    id INT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
    username VARCHAR(50) NOT NULL COMMENT '登录名',
    pass_hash VARCHAR(255) NOT NULL COMMENT '密码哈希（Argon2id）',
    enabled TINYINT NOT NULL DEFAULT 1 COMMENT '0=禁用 1=启用',
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE KEY uk_username (username)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='管理员';

-- API源配置表：每个上游服务一个源（智谱/DeepSeek/NVIDIA/…）；user_id 非空=用户自接源，NULL=后台全局源
-- 上游密钥不再存在本表，每个源可配多个密钥，见 source_keys 表
CREATE TABLE IF NOT EXISTS api_sources (
    id INT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
    user_id INT UNSIGNED NULL COMMENT '所属用户ID，NULL=后台全局源',
    name VARCHAR(100) NOT NULL COMMENT 'API源名称',
    base_url VARCHAR(500) NOT NULL COMMENT '上游完整请求URL(含路径)',
    protocol VARCHAR(16) NOT NULL DEFAULT 'openai' COMMENT '上游协议:openai/anthropic',
    balance_url VARCHAR(500) NOT NULL DEFAULT '' COMMENT '余额查询URL（GET+Bearer，如DeepSeek /user/balance），空=不支持',
    tier TINYINT NOT NULL DEFAULT 0 COMMENT '模型分类：0=免费模型 1=中等模型 2=高级模型，密钥类型须严格对应',
    models TEXT COMMENT '支持的模型列表，JSON数组；["*"] 表示透传任意模型',
    vision_models TEXT COMMENT '多模态(图片)模型列表，JSON数组；models 中支持图片输入的模型名',
    model_map TEXT COMMENT '模型映射，JSON对象 {客户端模型: 上游模型}',
    extra_headers TEXT COMMENT '附加请求头，JSON对象 {Header: 值}',
    use_proxy TINYINT NOT NULL DEFAULT 0 COMMENT '走代理开关:0=直连 1=经代理转发',
    rate_limit_codes VARCHAR(64) NOT NULL DEFAULT '' COMMENT '限流HTTP状态码，逗号分隔（如429,503）；空=默认仅429',
    context_budget_chars INT NOT NULL DEFAULT 18000 COMMENT '发上游前消息字符预算（0=不裁剪）',
    context_mode TINYINT NULL COMMENT '上下文模式覆盖：NULL跟随全局 0透明 1平衡 2保护',
    token_chars_ratio DECIMAL(6,3) NULL COMMENT '字符/token 校准系数（L1 估算用），NULL=按字符构成估算',
    cooldown_until DATETIME NULL COMMENT '源冷却到期时间（NULL=正常可选用）',
    cooldown_reason VARCHAR(120) NOT NULL DEFAULT '' COMMENT '最近一次源冷却原因（限流/凭据失效/上游故障）',
    priority INT NOT NULL DEFAULT 100 COMMENT '优先级，越小越先被使用',
    status TINYINT NOT NULL DEFAULT 1 COMMENT '0=禁用 1=启用',
    request_count INT NOT NULL DEFAULT 0 COMMENT '累计请求数',
    success_count INT NOT NULL DEFAULT 0 COMMENT '累计成功数',
    fail_count INT NOT NULL DEFAULT 0 COMMENT '累计失败数',
    last_used DATETIME NULL COMMENT '最后使用时间',
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    INDEX idx_status_priority (status, priority, id),
    INDEX idx_user (user_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='API源';

-- 上游密钥表：一个源可配多个密钥（顺序主备，请求用第一个启用密钥，失败自动切换下一个）
CREATE TABLE IF NOT EXISTS source_keys (
    id INT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
    source_id INT UNSIGNED NOT NULL COMMENT '所属API源ID',
    note VARCHAR(100) NOT NULL DEFAULT '' COMMENT '密钥备注（如 主账号/备用）',
    key_value TEXT NOT NULL COMMENT '上游API密钥/凭据，AES-256-GCM 密文（v2: 前缀）；WorkBuddy 渠道存凭据 JSON',
    enabled TINYINT NOT NULL DEFAULT 1 COMMENT '0=停用 1=启用',
    request_count INT NOT NULL DEFAULT 0 COMMENT '累计请求数',
    success_count INT NOT NULL DEFAULT 0 COMMENT '累计成功数',
    fail_count INT NOT NULL DEFAULT 0 COMMENT '累计失败数',
    consecutive_fail INT NOT NULL DEFAULT 0 COMMENT '连续失败次数，成功一次清零',
    last_used DATETIME NULL COMMENT '最后使用时间',
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    INDEX idx_source (source_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='API源的上游密钥';

-- 客户端密钥表：调用聚合接口时用的密钥；key_type 严格对应模型分类，NULL=全权限超级密钥
CREATE TABLE IF NOT EXISTS client_keys (
    id INT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
    user_id INT UNSIGNED NULL COMMENT '所属用户ID',
    name VARCHAR(100) NOT NULL COMMENT '密钥备注名',
    key_value VARCHAR(100) NOT NULL COMMENT '密钥(Bearer值)，SHA-256 哈希（h:前缀），不存明文',
    key_type TINYINT NULL COMMENT '密钥类型：0=免费 1=中等 2=高级 3=通用 4=付费 5=全权限，NULL=超级密钥(全权限)',
    key_tiers TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '可调用档位掩码：免费1 中等2 高级4 付费8（多选）',
    ds_opt TINYINT NOT NULL DEFAULT 0 COMMENT 'DeepSeek优化开关:0=关 1=开',
    rep_detect TINYINT NOT NULL DEFAULT 0 COMMENT '复读熔断开关:0=关 1=开（检测到模型复读死循环时强制截断输出）',
    enabled TINYINT NOT NULL DEFAULT 1 COMMENT '0=禁用 1=启用',
    daily_limit INT NOT NULL DEFAULT 0 COMMENT '每日请求上限，0=不限',
    quota_limit DECIMAL(12,6) NOT NULL DEFAULT 0 COMMENT '本密钥累计消费封顶(元)，0=不限',
    quota_used DECIMAL(12,6) NOT NULL DEFAULT 0 COMMENT '本密钥累计已消费(元)',
    request_count INT NOT NULL DEFAULT 0 COMMENT '累计请求数',
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE KEY uk_key_value (key_value),
    INDEX idx_user (user_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='客户端密钥';

-- 请求日志表
CREATE TABLE IF NOT EXISTS request_logs (
    id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
    client_key_id INT UNSIGNED NULL COMMENT '客户端密钥ID',
    source_id INT UNSIGNED NULL COMMENT '最终使用的API源ID',
    source_key_id INT UNSIGNED NULL COMMENT '实际使用的上游密钥ID（source_keys.id）',
    model VARCHAR(100) NOT NULL DEFAULT '' COMMENT '请求模型',
    stream TINYINT NOT NULL DEFAULT 0 COMMENT '是否流式',
    status TINYINT NOT NULL DEFAULT 0 COMMENT '0=失败 1=成功',
    status_code INT NOT NULL DEFAULT 0 COMMENT '上游HTTP状态码',
    response_ms INT NOT NULL DEFAULT 0 COMMENT '响应耗时(毫秒)',
    ttft_ms INT NOT NULL DEFAULT -1 COMMENT '首字节延迟TTFT(毫秒)；-1=非流式/未捕获',
    prompt_chars INT NOT NULL DEFAULT 0 COMMENT '提示词字符数',
    error_message VARCHAR(500) NOT NULL DEFAULT '' COMMENT '错误信息',
    prompt_tokens INT NOT NULL DEFAULT 0 COMMENT '输入token',
    completion_tokens INT NOT NULL DEFAULT 0 COMMENT '输出token',
    cached_tokens INT NOT NULL DEFAULT 0 COMMENT '命中缓存token',
    cost DECIMAL(12,6) NOT NULL DEFAULT 0 COMMENT '本次消费(元)，0=未计费',
    request_body MEDIUMTEXT NULL COMMENT '请求体完整JSON（调试用）；有 payload_path 时此列不存正文',
    upstream_error MEDIUMTEXT NULL COMMENT '上游返回的原始错误体(JSON/文本)',
    payload_path VARCHAR(120) NULL COMMENT '载荷文件相对路径（runtime/logs/payload/，空=老数据或落盘降级）',
    requested_at DATETIME NULL COMMENT '发送上游请求时间（秒级，历史字段；毫秒级看 sent_at）',
    recv_at DATETIME(3) NULL COMMENT '网站接收请求时间（毫秒级，PHP-FPM 入口）',
    sent_at DATETIME(3) NULL COMMENT '发送上游请求时间（毫秒级）',
    resp_at DATETIME(3) NULL COMMENT '上游返回完成时间（毫秒级）',
    upstream_model VARCHAR(100) NULL COMMENT '实际上游模型名（model_map 映射后）',
    messages_count INT NOT NULL DEFAULT 0 COMMENT '请求消息条数',
    tools_count INT NOT NULL DEFAULT 0 COMMENT '工具定义个数',
    tool_calls_count INT NOT NULL DEFAULT 0 COMMENT '响应中的工具调用个数',
    prompt_chars_sent INT NOT NULL DEFAULT 0 COMMENT '裁剪后实际发送的消息字符数',
    trim_applied TINYINT NOT NULL DEFAULT 0 COMMENT '本次请求是否发生上下文裁剪',
    trimmed_messages_count INT NOT NULL DEFAULT 0 COMMENT '被裁掉的消息条数',
    attempt_count INT NOT NULL DEFAULT 0 COMMENT '实际打了几次上游',
    finish_reason VARCHAR(32) NULL COMMENT '结束原因（stop/length/tool_calls…）',
    protocol_in VARCHAR(16) NULL COMMENT '客户端协议 chat/responses/anthropic',
    protocol_out VARCHAR(16) NULL COMMENT '实际发往上游的协议/渠道',
    model_identity_changed TINYINT NOT NULL DEFAULT 0 COMMENT '本次是否改变了模型身份',
    identity_change_reason VARCHAR(64) NULL COMMENT '身份改变原因',
    parameter_profile VARCHAR(191) NULL COMMENT '参数档案摘要（think/maxtok/tools…）',
    reasoning_content_stripped INT NOT NULL DEFAULT 0 COMMENT '被剥掉 reasoning_content 的消息数',
    protocol_findings VARCHAR(191) NULL COMMENT '协议结构校验摘要（逗号分隔规则名）',
    response_state VARCHAR(32) NULL COMMENT '响应状态 ok/empty_no_content/upstream_error_envelope/parse_failed/client_write_failed/upstream_http_error/transport_error',
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    INDEX idx_created (created_at),
    INDEX idx_client (client_key_id),
    INDEX idx_source (source_id),
    INDEX idx_status (status)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='请求日志';

-- 载荷分段正文表（载荷落盘失败降级且单段超 2MB 时才用；分段而非截断，拼回=原文）
CREATE TABLE IF NOT EXISTS request_payload_parts (
    id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
    log_id INT UNSIGNED NOT NULL COMMENT 'request_logs.id',
    kind VARCHAR(8) NOT NULL COMMENT 'request=请求体 error=上游错误体',
    seq INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '分段序号（从0开始，按序拼接）',
    chunk MEDIUMTEXT NOT NULL COMMENT '该段正文（UTF-8 安全切分，拼回=原文）',
    UNIQUE KEY uk_log_kind_seq (log_id, kind, seq),
    KEY idx_log (log_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='载荷分段正文（落盘失败降级且超单列上限时使用，永不截断）';

-- 全站累计 Token 统计表（独立于请求日志：清空 request_logs 不影响累计；BIGINT 无上限）
CREATE TABLE IF NOT EXISTS usage_totals (
    id TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '固定单行',
    total_tokens BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '历史累计token（成功请求 输入+输出+缓存命中）',
    updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    PRIMARY KEY (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='全站累计token（清空日志不影响）';

-- 限流计数器表（通用：按 作用域+时间段 计数）
CREATE TABLE IF NOT EXISTS rate_counters (
    ckey VARCHAR(50) NOT NULL COMMENT '计数键，如 client:1 / source:2',
    period VARCHAR(20) NOT NULL COMMENT '时间段，如 2026-08-13 或 2026-08-13 10:35',
    count INT NOT NULL DEFAULT 0,
    PRIMARY KEY (ckey, period)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='限流计数';

-- 全局配置表（key-value：代理地址等后台可管理的配置）
CREATE TABLE IF NOT EXISTS settings (
    skey VARCHAR(64) NOT NULL PRIMARY KEY,
    svalue TEXT NULL,
    updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='全局配置(key-value)';

-- 前台注册审计表（记录自助注册用户名与来源IP，仅注册开关启用时写入）
CREATE TABLE IF NOT EXISTS user_registrations (
    id INT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
    user_id INT UNSIGNED NULL COMMENT 'users.id',
    username VARCHAR(50) NOT NULL COMMENT '注册用户名',
    ip VARCHAR(45) NOT NULL DEFAULT '' COMMENT '注册来源IP',
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    INDEX idx_created (created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='前台注册审计';

-- 每日签到表：user_id+check_date 唯一约束，天然防并发重复签到
CREATE TABLE IF NOT EXISTS user_checkins (
    id INT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
    user_id INT UNSIGNED NOT NULL COMMENT 'users.id',
    check_date DATE NOT NULL COMMENT '签到日（本地时区）',
    amount DECIMAL(10,6) NOT NULL DEFAULT 0 COMMENT '签到入账金额(元)',
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE KEY uk_user_date (user_id, check_date)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='每日签到记录';

-- 计费费率表：按 token 单价（元/每百万token）。匹配优先级：源+精确模型 > 源+* > 全站+精确模型 > 全站+*；无匹配=不计费
CREATE TABLE IF NOT EXISTS price_rules (
    id INT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
    source_id INT UNSIGNED NULL COMMENT '所属API源ID，NULL=全站默认',
    model VARCHAR(100) NOT NULL DEFAULT '*' COMMENT '模型名(不含档位前缀)，*=该范围内任意模型',
    input_price DECIMAL(12,6) NOT NULL DEFAULT 0 COMMENT '输入单价 元/每百万token(不含命中缓存)',
    output_price DECIMAL(12,6) NOT NULL DEFAULT 0 COMMENT '输出单价 元/每百万token',
    cached_price DECIMAL(12,6) NOT NULL DEFAULT 0 COMMENT '命中缓存输入单价 元/每百万token',
    input_price_offpeak DECIMAL(12,6) NULL COMMENT '空闲时段输入单价 元/每百万token（NULL=不分峰谷）',
    output_price_offpeak DECIMAL(12,6) NULL COMMENT '空闲时段输出单价 元/每百万token（NULL=不分峰谷）',
    cached_price_offpeak DECIMAL(12,6) NULL COMMENT '空闲时段缓存命中单价 元/每百万token（NULL=不分峰谷）',
    enabled TINYINT NOT NULL DEFAULT 1 COMMENT '0=停用 1=启用',
    remark VARCHAR(100) NOT NULL DEFAULT '',
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    INDEX idx_source_model (source_id, model)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='计费费率规则';

-- 余额流水表：每一次入账/扣减都留痕（充值/赠送/消费/卡密兑换/后台调整）
CREATE TABLE IF NOT EXISTS balance_logs (
    id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
    user_id INT UNSIGNED NOT NULL COMMENT '所属用户ID',
    client_key_id INT UNSIGNED NULL COMMENT '触发消费的密钥ID',
    type VARCHAR(16) NOT NULL COMMENT 'recharge=充值 grant=赠送 consume=消费 redeem=卡密兑换 adjust=后台调整',
    amount DECIMAL(12,6) NOT NULL COMMENT '变动金额(元)，入账为正、扣减为负',
    balance_after DECIMAL(12,6) NOT NULL COMMENT '变动后总余额(元)',
    grant_part DECIMAL(12,6) NOT NULL DEFAULT 0 COMMENT '入账=本次计入赠送的部分；扣减=本次扣掉的赠送额',
    model VARCHAR(100) NOT NULL DEFAULT '',
    source_id INT UNSIGNED NULL,
    prompt_tokens INT NOT NULL DEFAULT 0,
    completion_tokens INT NOT NULL DEFAULT 0,
    cached_tokens INT NOT NULL DEFAULT 0,
    request_log_id BIGINT UNSIGNED NULL COMMENT '关联的 request_logs.id',
    remark VARCHAR(200) NOT NULL DEFAULT '',
    operator VARCHAR(50) NOT NULL DEFAULT '' COMMENT '操作者：管理员名/system/redeem',
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    INDEX idx_user_created (user_id, created_at),
    INDEX idx_type (type)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='余额流水';

-- 充值卡密表：明文存储（管理员需可反复查看分发），兑换用条件更新防双花
CREATE TABLE IF NOT EXISTS redeem_codes (
    id INT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
    code VARCHAR(32) NOT NULL COMMENT '卡密明文（需可反复查看分发，故不哈希）',
    amount DECIMAL(10,2) NOT NULL COMMENT '面额(元)',
    kind TINYINT NOT NULL DEFAULT 0 COMMENT '0=计入充值 1=计入赠送',
    batch_no VARCHAR(32) NOT NULL DEFAULT '' COMMENT '生成批次号',
    status TINYINT NOT NULL DEFAULT 0 COMMENT '0=未用 1=已用 2=作废',
    created_by VARCHAR(50) NOT NULL DEFAULT '' COMMENT '生成者',
    used_by INT UNSIGNED NULL COMMENT '兑换用户ID',
    used_at DATETIME NULL,
    used_ip VARCHAR(45) NOT NULL DEFAULT '',
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE KEY uk_code (code),
    INDEX idx_status_batch (status, batch_no)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='充值卡密';

-- 模型级标签：源×模型维度（model_meta）；倍率仅反代源有值，NULL=上游未提供
CREATE TABLE IF NOT EXISTS model_meta (
    id INT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
    source_id INT UNSIGNED NOT NULL COMMENT 'api_sources.id',
    model_id VARCHAR(191) NOT NULL COMMENT '模型ID（源内名称）',
    speed_ms INT NOT NULL DEFAULT 0 COMMENT '实测最快延迟(毫秒)，0=未测',
    is_free TINYINT NOT NULL DEFAULT 0 COMMENT '免费:0=付费 1=免费',
    vision TINYINT NOT NULL DEFAULT 0 COMMENT '多模态(图片):0=否 1=是',
    coding TINYINT NOT NULL DEFAULT 0 COMMENT '编程能力强:0=否 1=是',
    coding_ref SMALLINT NOT NULL DEFAULT 0 COMMENT '编程参考分0-100：公开信号打分或人工权威分，0=未标注',
    coding_ref_note VARCHAR(191) NOT NULL DEFAULT '' COMMENT '参考分来源标注（厂商报告/榜单名+日期）',
    coding_ref_at DATETIME NULL COMMENT '参考分数据采集/更新时间',
    coding_manual TINYINT NOT NULL DEFAULT 0 COMMENT '人工覆盖标记:1=人工填写过参考分（脚本不再覆盖）',
    multiplier DECIMAL(10,4) NULL COMMENT '反代积分倍率（越低越便宜；NULL=上游未提供）',
    chat TINYINT NOT NULL DEFAULT 1 COMMENT '适合聊天:0=否 1=是',
    effort_json TEXT NULL COMMENT '思考档位声明JSON（options/by_function/default）；空=回退静态映射',
    thinking_mode TINYINT NOT NULL DEFAULT 0 COMMENT 'thinking注入覆盖：0跟随源 1注入 2不注入',
    context_window INT NULL COMMENT '模型上下文窗口(token)，NULL=未知',
    max_output_tokens INT NULL COMMENT '最大输出token，NULL=未知',
    supports_tools TINYINT NULL COMMENT '是否支持工具调用：NULL未知 0否 1是',
    supports_parallel_tools TINYINT NULL COMMENT '是否支持并行工具调用：NULL未知 0否 1是',
    supports_reasoning TINYINT NULL COMMENT '是否支持思考参数：NULL未知 0否 1是',
    context_mode TINYINT NULL COMMENT '上下文模式覆盖：NULL跟随源 0透明 1平衡 2保护',
    input_budget_tokens INT NULL COMMENT '覆盖计算出的输入预算(token)',
    speed_at DATETIME NULL COMMENT '最近一次测速时间',
    updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    UNIQUE KEY uk_source_model (source_id, model_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='模型级标签(速度/免费/能力)，/v1/models 展示与路由排序用';

-- 模型目录（全局一等对象）：一行一个裸模型名（不带档位前缀），由 migrate 第 31 步建表并回填
CREATE TABLE IF NOT EXISTS model_catalog (
  id INT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
  model_name VARCHAR(191) NOT NULL COMMENT '对外模型ID（唯一，不带档位前缀）',
  upstream_name VARCHAR(191) NOT NULL DEFAULT '' COMMENT '默认上游模型名，空=同model_name',
  vendor VARCHAR(64) NOT NULL DEFAULT '',
  context_len INT UNSIGNED NOT NULL DEFAULT 0,
  capabilities TEXT NULL COMMENT 'JSON: {"vision":true,...}',
  tags VARCHAR(255) NOT NULL DEFAULT '',
  status TINYINT NOT NULL DEFAULT 1 COMMENT '1=对用户可见 0=隐藏',
  coding_ref SMALLINT NOT NULL DEFAULT 0,
  coding_manual TINYINT NOT NULL DEFAULT 0,
  is_free TINYINT NOT NULL DEFAULT 0,
  sort INT NOT NULL DEFAULT 100,
  created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  UNIQUE KEY uk_model_name (model_name),
  KEY idx_status (status)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='模型目录（全局一等对象）';

-- 模型ID别名（兼容层）：旧对外 ID（free/xxx、免费/xxx、族前缀/xxx）→ 裸模型名
CREATE TABLE IF NOT EXISTS model_aliases (
  alias VARCHAR(191) NOT NULL PRIMARY KEY COMMENT '旧对外ID，如 free/gpt-4o',
  model_name VARCHAR(191) NOT NULL,
  KEY idx_model (model_name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='模型ID别名（兼容层）';

-- 模型×渠道可用索引（路由用）：由 migrate 第 33 步建表并回填，可从 api_sources 全量重建
CREATE TABLE IF NOT EXISTS abilities (
  model_name VARCHAR(191) NOT NULL,
  channel_id INT UNSIGNED NOT NULL,
  enabled TINYINT NOT NULL DEFAULT 1,
  priority INT NOT NULL DEFAULT 100,
  weight INT NOT NULL DEFAULT 0,
  updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (model_name, channel_id),
  KEY idx_lookup (model_name, enabled, priority)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='模型×渠道可用索引（路由用，可从 api_sources 全量重建）';

-- =============================================
-- 示例API源（安装时写入，密钥留空，安装后在后台填写）
-- 接入参数以各家官网 2026-08 为准；模型名大小写以官网模型卡片为准
-- =============================================
INSERT INTO api_sources (name, base_url, balance_url, tier, models, vision_models, priority, status) VALUES
('智谱GLM(免费)', 'https://open.bigmodel.cn/api/paas/v4/chat/completions', '', 0, '["glm-4.7-flash","glm-4-flash-250414","glm-4.6v-flash","glm-4v-flash"]', '["glm-4.6v-flash","glm-4v-flash"]', 10, 1),
('NVIDIA NIM', 'https://integrate.api.nvidia.com/v1/chat/completions', '', 0, '["nvidia/llama-3.3-70b-instruct"]', '[]', 20, 1),
('Agents(待补)', 'https://api.agents.com/v1/chat/completions', '', 0, '["*"]', '[]', 30, 1),
('DeepSeek', 'https://api.deepseek.com/v1/chat/completions', 'https://api.deepseek.com/user/balance', 2, '["deepseek-v4-flash","deepseek-v4-pro"]', '[]', 40, 1),
('小米MiMo', 'https://api.mimo.mi.com/v1/chat/completions', '', 1, '["MiMo-V2.5-Pro","MiMo-V2.5-Pro-UltraSpeed"]', '[]', 50, 1);
