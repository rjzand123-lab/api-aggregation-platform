#!/usr/bin/env node
// 给 dsh 装一个「会话编号请求头」小插件，让网关能识别同一段对话。
//
// 为什么需要它：网关的会话粘性靠 X-Session-Id 这类请求头认出「同一段对话」，
// 认不出来就只能退回内容指纹；而 dsh 默认不发这个头。
//
// 设计约束：
//   - 幂等：重复执行不会重复插入配置，也不会覆盖已有内容
//   - 只动两处：新建插件文件、在 profile 的 patch 里加一条 insert
//   - 不联网、不装依赖（node 是 dsh 自身的运行前提，一定存在）
//   - 失败即退出且不写半截配置
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'

const PROFILE = process.env.DSH_PROFILE || 'web'
const HOME = process.env.DSH_HOME || path.join(os.homedir(), '.dsh')
const PLUGIN_DIR = path.join(HOME, 'plugins', 'aiapi-session-header')
const PATCH = path.join(HOME, 'profiles', PROFILE, 'cordis.patch.yml')
const ENTRY_ID = 'aiapi-session-header'

const PLUGIN_SRC = `// 仅为 aiapi 线路补充 X-Session-Id，供网关做会话粘性。
// 不读取消息正文，也不把编号发送给其他服务商。
const SAFE_ID = /^[A-Za-z0-9._:-]{1,160}$/;

export function apply(ctx) {
  ctx.on('llm-pi-ai/request-headers', (request, headers, next) => {
    const out = next();
    try {
      if (request?.provider !== 'aiapi') return out;
      const sid = request.sessionId == null ? '' : String(request.sessionId);
      if (sid && SAFE_ID.test(sid) && out && typeof out.set === 'function') {
        out.set('x-session-id', sid);
      }
    } catch {
      // 请求头增强失败不得阻断模型调用。
    }
    return out;
  });
}
`

function fail(msg) {
  console.error('安装失败：' + msg)
  process.exit(1)
}

if (!fs.existsSync(path.dirname(PATCH))) {
  fail('找不到 profile 目录 ' + path.dirname(PATCH) + '（用 DSH_PROFILE=名字 指定）')
}

fs.mkdirSync(PLUGIN_DIR, { recursive: true })
fs.writeFileSync(path.join(PLUGIN_DIR, 'index.mjs'), PLUGIN_SRC, { mode: 0o600 })
fs.writeFileSync(
  path.join(PLUGIN_DIR, 'package.json'),
  JSON.stringify({ name: 'dsh-aiapi-session-header', version: '1.0.0', private: true, type: 'module', main: 'index.mjs' }, null, 2) + '\n',
  { mode: 0o600 },
)

const pluginPath = path.join(PLUGIN_DIR, 'index.mjs')
let yml = fs.existsSync(PATCH) ? fs.readFileSync(PATCH, 'utf8') : '[]'
if (yml.includes(ENTRY_ID)) {
  console.log('配置里已有 ' + ENTRY_ID + '，跳过（插件文件已更新）')
} else {
  const entry = '- insert:\n    - id: ' + ENTRY_ID + '\n      name: "' + pluginPath + '"\n'
  if (yml.trim() === '[]' || yml.trim() === '') {
    yml = entry
  } else {
    if (!yml.endsWith('\n')) yml += '\n'
    yml += entry
  }
  fs.writeFileSync(PATCH, yml)
  console.log('已写入配置：' + PATCH)
}
console.log('插件位置：' + pluginPath)
console.log('下一步：重启 dsh，之后同一段对话会固定带上会话编号。')
