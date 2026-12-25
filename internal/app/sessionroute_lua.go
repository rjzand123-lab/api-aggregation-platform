// 全局会话绑定的 Lua 脚本（2026-11-30 整改 · 第二部分）
// 单独存放避免 Lua 字符串与 Go 原始字符串互相干扰；并发语义见 sessionroute_cas.go 头部注释。
// 详细决策记录已移入知识库与提交说明。
package app

// sessionRouteCreateScript 仅当键不存在时创建绑定
//
// KEYS[1] = 绑定键
// ARGV[1] = 绑定 JSON
// 详细决策记录已移入知识库与提交说明。
const sessionRouteCreateScript = `
if redis.call('EXISTS', KEYS[1]) == 1 then
  return 0
end
redis.call('SETEX', KEYS[1], ARGV[2], ARGV[1])
return 1
`

// sessionRouteRefreshScript 校验组合后原子推进水位并续 TTL
//
// KEYS[1] = 绑定键
// ARGV[1] = TTL 秒
// 详细决策记录已移入知识库与提交说明。
const sessionRouteRefreshScript = `
local v = redis.call('GET', KEYS[1])
if not v then
  return 0
end
local ok, b = pcall(cjson.decode, v)
if not ok or type(b) ~= 'table' then
  return 0
end
if tostring(b['source_id']) ~= ARGV[2] or tostring(b['key_id']) ~= ARGV[3] then
  return 0
end

local function asNumber(x)
  local n = tonumber(x)
  if n == nil then
    return 0
  end
  return n
end

local changed = false
local newMC = asNumber(ARGV[4])
if newMC > asNumber(b['message_count']) then
  b['message_count'] = newMC
  changed = true
end
local newSuccess = asNumber(ARGV[5])
if newSuccess > asNumber(b['last_success_at']) then
  b['last_success_at'] = newSuccess
  changed = true
end
if ARGV[6] ~= '' and b['last_model'] ~= ARGV[6] then
  b['last_model'] = ARGV[6]
  changed = true
end
local newExp = asNumber(ARGV[7])
if newExp > asNumber(b['expires_at']) then
  b['expires_at'] = newExp
  changed = true
end

if changed then
  -- SET 会清除 TTL，随后 EXPIRE 恢复；都在脚本内执行，外部看不到中间态。
  redis.call('SET', KEYS[1], cjson.encode(b))
end
redis.call('EXPIRE', KEYS[1], ARGV[1])
return 1
`

// sessionRouteCASScript 校验 generation + 组合后替换
//
// KEYS[1] = 绑定键
// ARGV[1] = 新绑定 JSON
// 详细决策记录已移入知识库与提交说明。
const sessionRouteCASScript = `
local v = redis.call('GET', KEYS[1])
local wantGen = ARGV[3]
if wantGen == '-1' then
  if v then
    return 0
  end
  redis.call('SETEX', KEYS[1], ARGV[2], ARGV[1])
  return 1
end
if not v then
  return 0
end
local ok, b = pcall(cjson.decode, v)
if not ok or type(b) ~= 'table' then
  return 0
end
if tostring(b['generation']) ~= wantGen then
  return 0
end
if ARGV[4] ~= '0' and tostring(b['source_id']) ~= ARGV[4] then
  return 0
end
if ARGV[5] ~= '0' and tostring(b['key_id']) ~= ARGV[5] then
  return 0
end
redis.call('SETEX', KEYS[1], ARGV[2], ARGV[1])
return 1
`
