#!/usr/bin/env node
// 给 dsh 装一个「会话编号请求头」小插件，让网关能识别同一段对话。
//
// 为什么需要它：网关的会话粘性靠 X-Session-Id 这类请求头认出「同一段对话」，
// 认不出来就只能退回内容指纹；而 dsh 默认不发这个头。
//
// 跨平台：Windows / macOS / Linux 都用 Node 运行，不依赖 bash、curl 或管理员权限。
//
// 设计约束：
//   - 幂等：重复执行不会重复插入配置，也不会覆盖已有内容
//   - 只动两处：新建插件文件、在 profile 的 patch 里加一条 insert
//   - 不联网、不装依赖（node 是 dsh 自身的运行前提，一定存在）
//   - 失败即退出且不写半截配置
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { pathToFileURL } from 'node:url'

const HOME = path.resolve(process.env.DSH_HOME || path.join(os.homedir(), '.dsh'))
// 命令行版通常是 web；桌面版可能是 desktop。没有显式指定时，
// 只有 desktop 目录就自动用它，两个都有时维持原来的 web 默认。
function defaultProfile() {
  if (process.env.DSH_PROFILE) return process.env.DSH_PROFILE
  const web = path.join(HOME, 'profiles', 'web')
  const desktop = path.join(HOME, 'profiles', 'desktop')
  if (!fs.existsSync(web) && fs.existsSync(desktop)) return 'desktop'
  return 'web'
}
const PROFILE = defaultProfile()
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

// 插件 name 最终交给 ESM 解析。绝对路径在 POSIX 上可以直接用，但 Windows
// 的 C:/... 可能被当成包名（scheme 为 c:），因此统一转成 file:// URL。
// 这里显式识别 Windows 盘符/UNC，而不是依赖当前系统的 path 实现：
// 同一份脚本在三端行为一致，也能在 Linux 上测试 Windows 输入。
export function portableConfigPath(p) {
  const raw = String(p)
  const win = /^[A-Za-z]:[\\/]/.test(raw) || raw.startsWith('\\\\')
  if (win) {
    const normalized = raw.replaceAll('\\', '/')
    if (/^[A-Za-z]:\//.test(normalized)) return JSON.stringify('file:///' + normalized)
    return JSON.stringify('file:' + normalized) // \\server\share → file://server/share
  }
  return JSON.stringify(pathToFileURL(path.resolve(raw)).href)
}

function fail(msg) {
  console.error('安装失败：' + msg)
  process.exit(1)
}

function main() {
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
    const entry = '- insert:\n    - id: ' + ENTRY_ID + '\n      name: ' + portableConfigPath(pluginPath) + '\n'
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
}

// 允许测试导入 portableConfigPath 而不触发安装；直接执行时才进入 main。
const invokedDirectly = process.argv[1] &&
  import.meta.url === pathToFileURL(path.resolve(process.argv[1])).href
if (invokedDirectly) main()
