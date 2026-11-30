// 全局会话绑定的 Lua 脚本（2026-11-30 整改 · 第二部分）
//
// 脚本与调用侧分开存放，原因有二：
//   - Lua 源码里的字符串与 Go 的原始字符串字面量容易互相干扰，
//     单独成文件便于核对脚本语义。
//   - 三个脚本的注释较长，混在调用代码里会让文件超 240 行死线。
//
// 脚本的并发语义与调用约定见 sessionroute_cas.go 的头部注释。
package app

// sessionRouteCreateScript 仅当键不存在时创建绑定
//
// KEYS[1] = 绑定键
// ARGV[1] = 绑定 JSON
// ARGV[2] = TTL 秒
// 返回 1 = 创建成功；0 = 键已存在（本次不覆盖）
const sessionRouteCreateScript = `
if redis.call('EXISTS', KEYS[1]) == 1 then
  return 0
end
redis.call('SETEX', KEYS[1], ARGV[2], ARGV[1])
return 1
`

// sessionRouteRefreshScript 只续 TTL，不改内容
//
// KEYS[1] = 绑定键
// ARGV[1] = TTL 秒
// ARGV[2] = 期望 source_id
// ARGV[3] = 期望 key_id
// 返回 1 = 续期成功；0 = 键不存在或组合已变（不续期）
//
// 为什么要校验组合：若绑定已被迁移到别的账号，
// 本次请求的成功不应该给「已失效的旧组合」续命。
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
redis.call('EXPIRE', KEYS[1], ARGV[1])
return 1
`

// sessionRouteCASScript 校验 generation + 组合后替换
//
// KEYS[1] = 绑定键
// ARGV[1] = 新绑定 JSON
// ARGV[2] = TTL 秒
// ARGV[3] = 期望 generation（'-1' 表示键必须不存在）
// ARGV[4] = 期望 source_id（'0' 表示不校验）
// ARGV[5] = 期望 key_id（'0' 表示不校验）
// 返回 1 = 替换成功；0 = 校验失败（旧请求不得覆盖新绑定）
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
