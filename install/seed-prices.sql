-- =============================================
-- 费率规则初始化数据（官方定价参考）
-- 单位：元/千token
-- 匹配优先级：源+精确模型 > 源+* > 全站+精确模型 > 全站+*
-- =============================================

-- 清空现有数据
TRUNCATE TABLE price_rules;

-- =============================================
-- 1. 智谱 GLM (免费源) - 参考官方定价
-- =============================================
INSERT INTO price_rules (source_id, model, input_price, output_price, cached_price, enabled, remark) VALUES
-- glm-4.7-flash: 官方免费，参考同类付费模型 glm-4-plus 定价
((SELECT id FROM api_sources WHERE name = '智谱GLM(免费)' LIMIT 1), 'glm-4.7-flash', 0.001, 0.002, 0.0005, 1, '免费模型，参考 glm-4-plus 定价'),
((SELECT id FROM api_sources WHERE name = '智谱GLM(免费)' LIMIT 1), 'glm-4-flash-250414', 0.001, 0.002, 0.0005, 1, '免费模型，参考 glm-4-plus 定价'),
-- glm-4v-flash: 多模态模型
((SELECT id FROM api_sources WHERE name = '智谱GLM(免费)' LIMIT 1), 'glm-4.6v-flash', 0.002, 0.004, 0.001, 1, '免费多模态模型，参考 glm-4v 定价'),
((SELECT id FROM api_sources WHERE name = '智谱GLM(免费)' LIMIT 1), 'glm-4v-flash', 0.002, 0.004, 0.001, 1, '免费多模态模型，参考 glm-4v 定价');

-- =============================================
-- 2. NVIDIA NIM (免费源) - 参考官方定价
-- =============================================
INSERT INTO price_rules (source_id, model, input_price, output_price, cached_price, enabled, remark) VALUES
-- llama-3.3-70b-instruct: 官方免费额度内，参考 Llama 3 系列定价
((SELECT id FROM api_sources WHERE name = 'NVIDIA NIM' LIMIT 1), 'nvidia/llama-3.3-70b-instruct', 0.0008, 0.0016, 0.0004, 1, '免费模型，参考 Llama 3 70B 定价');

-- =============================================
-- 3. Agents (待补) - 预留全站默认费率
-- =============================================
-- 暂无具体模型，使用通配符

-- =============================================
-- 4. DeepSeek (付费源) - 官方定价
-- =============================================
INSERT INTO price_rules (source_id, model, input_price, output_price, cached_price, enabled, remark) VALUES
-- deepseek-v4-flash: 官方价格 input=1元/百万tokens, output=2元/百万tokens
((SELECT id FROM api_sources WHERE name = 'DeepSeek' LIMIT 1), 'deepseek-v4-flash', 0.001, 0.002, 0.0001, 1, 'DeepSeek 官方价：输入1元/百万，输出2元/百万，缓存0.1元/百万'),
-- deepseek-v4-pro: 官方价格 input=2元/百万tokens, output=8元/百万tokens
((SELECT id FROM api_sources WHERE name = 'DeepSeek' LIMIT 1), 'deepseek-v4-pro', 0.002, 0.008, 0.0002, 1, 'DeepSeek 官方价：输入2元/百万，输出8元/百万，缓存0.2元/百万');

-- =============================================
-- 5. 小米MiMo (付费源) - 参考官方定价
-- =============================================
INSERT INTO price_rules (source_id, model, input_price, output_price, cached_price, enabled, remark) VALUES
-- MiMo-V2.5-Pro: 参考价格
((SELECT id FROM api_sources WHERE name = '小米MiMo' LIMIT 1), 'MiMo-V2.5-Pro', 0.002, 0.006, 0.001, 1, '小米 MiMo Pro 参考价格'),
-- MiMo-V2.5-Pro-UltraSpeed: 高速版，略贵
((SELECT id FROM api_sources WHERE name = '小米MiMo' LIMIT 1), 'MiMo-V2.5-Pro-UltraSpeed', 0.003, 0.009, 0.0015, 1, '小米 MiMo UltraSpeed 参考价格');

-- =============================================
-- 6. 全站默认费率（兜底规则，未配置具体源的模型使用）
-- =============================================
INSERT INTO price_rules (source_id, model, input_price, output_price, cached_price, enabled, remark) VALUES
-- 全站通配符：适用于所有未单独配置费率的模型
(NULL, '*', 0.001, 0.002, 0.0005, 1, '全站默认费率：适用于未单独配置的模型');
