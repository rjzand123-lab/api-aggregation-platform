#!/usr/bin/env node
// 给 dsh 装一个「会话编号请求头」小插件，让网关能识别同一段对话。
//
// 自动识别：在 dsh 的 profiles 里查找 baseURL 指向本站的线路与 profile，
// 把对应的 provider 名写进插件；找不到时退回 aiapi 并明确提示。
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
const ENTRY_ID = 'aiapi-session-header'
const PLUGIN_DIR = path.join(HOME, 'plugins', ENTRY_ID)

function argValue(name) {
  const i = process.argv.indexOf(name)
  return i >= 0 && i + 1 < process.argv.length ? process.argv[i + 1] : ''
}

function hostOf(url) {
  try { return new URL(String(url)).host.toLowerCase() } catch { return '' }
}

// 解析配置文本里 providers 字典下的线路：返回 [{ id, baseURL }]
function parseProvidersFromText(text) {
  const out = []
  const lines = String(text || '').split(/\r?\n/)
  let providersIndent = -1
  let providerKeyIndent = -1
  let current = null
  for (const line of lines) {
    const trimmed = line.trim()
    if (!trimmed || trimmed.startsWith('#')) continue
    const indent = line.match(/^(\s*)/)[1].length
    if (/^providers:\s*$/.test(trimmed)) {
      providersIndent = indent
      providerKeyIndent = -1
      current = null
      continue
    }
    if (providersIndent >= 0 && indent <= providersIndent) {
      providersIndent = -1
      providerKeyIndent = -1
      current = null
      continue
    }
    if (providersIndent < 0) continue
    const m = trimmed.match(/^([A-Za-z0-9._-]+):\s*(.*)$/)
    if (!m) continue
    if (providerKeyIndent < 0) providerKeyIndent = indent
    if (indent === providerKeyIndent && m[2] === '') {
      current = { id: m[1], baseURL: '' }
      out.push(current)
      continue
    }
    if (current && m[1] === 'baseURL' && m[2] !== '') {
      current.baseURL = m[2].trim().replace(/^['"]|['"]$/g, '')
    }
  }
  return out
}

function readText(p) {
  try { return fs.readFileSync(p, 'utf8') } catch { return '' }
}

function listProfiles() {
  const dir = path.join(HOME, 'profiles')
  try {
    return fs.readdirSync(dir, { withFileTypes: true })
      .filter((e) => e.isDirectory())
      .map((e) => e.name)
      .filter((name) => fs.existsSync(path.join(dir, name, 'cordis.patch.yml')) || fs.existsSync(path.join(dir, name, 'cordis.yml')))
  } catch {
    return []
  }
}

function providersOfProfile(profile) {
  const dir = path.join(HOME, 'profiles', profile)
  const merged = new Map()
  for (const f of ['cordis.yml', 'cordis.patch.yml']) {
    for (const p of parseProvidersFromText(readText(path.join(dir, f)))) {
      if (!merged.has(p.id) || p.baseURL) merged.set(p.id, p)
    }
  }
  return [...merged.values()]
}

// 命令行版通常是 web；桌面版可能是 desktop。没有显式指定时，
// 只有 desktop 目录就自动用它，两个都有时维持原来的 web 默认。
function defaultProfile() {
  if (process.env.DSH_PROFILE) return process.env.DSH_PROFILE
  const web = path.join(HOME, 'profiles', 'web')
  const desktop = path.join(HOME, 'profiles', 'desktop')
  if (!fs.existsSync(web) && fs.existsSync(desktop)) return 'desktop'
  return 'web'
}

// 插件 name 最终交给 ESM 解析。绝对路径在 POSIX 上可以直接用，但 Windows
// 的 C:/... 可能被当成包名（scheme 为 c:），因此统一转成 file:// URL。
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

export function pluginSource(providers, siteHost) {
  return `// 仅为本站线路补充 X-Session-Id，供网关做会话粘性。
// 不读取消息正文，也不把编号发送给其他服务商。
const SAFE_ID = /^[A-Za-z0-9._:-]{1,160}$/;
const PROVIDERS = ${JSON.stringify(providers || [])};
const SITE_HOST = ${JSON.stringify(siteHost || '')};

function isSiteRoute(request) {
  if (SITE_HOST) {
    try {
      return new URL(String(request && request.baseURL)).host.toLowerCase() === SITE_HOST;
    } catch {
      return false;
    }
  }
  return PROVIDERS.includes(request && request.provider);
}

export function apply(ctx) {
  ctx.on('llm-pi-ai/request-headers', (request, headers, next) => {
    const out = next();
    try {
      if (!isSiteRoute(request)) return out;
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
}

function fail(msg) {
  console.error('安装失败：' + msg)
  process.exit(1)
}

function main() {
  const siteArg = argValue('--site') || process.env.DSH_SITE || ''
  const siteHost = hostOf(siteArg)
  const explicitProfile = argValue('--profile')
  const envProfile = process.env.DSH_PROFILE || ''
  const allProfiles = listProfiles()
  if (!allProfiles.length) {
    fail('找不到任何 profile 目录（' + path.join(HOME, 'profiles') + '）。可用 --profile=名字 指定，或确认 dsh 已至少启动过一次。')
  }

  const matched = allProfiles.filter((p) =>
    siteHost && providersOfProfile(p).some((x) => hostOf(x.baseURL) === siteHost))
  let targets
  if (explicitProfile) targets = [explicitProfile]
  else if (matched.length) targets = matched
  else if (envProfile) targets = [envProfile]
  else targets = [defaultProfile()]

  for (const profile of targets) {
    const patch = path.join(HOME, 'profiles', profile, 'cordis.patch.yml')
    if (!fs.existsSync(path.dirname(patch))) {
      fail('找不到 profile 目录 ' + path.dirname(patch) + '（用 DSH_PROFILE=名字 指定）')
    }
    const providers = providersOfProfile(profile)
    const siteProviders = siteHost ? providers.filter((x) => hostOf(x.baseURL) === siteHost).map((x) => x.id) : []
    const providerIds = siteProviders.length ? siteProviders : ['aiapi']
    const pluginDir = path.join(HOME, 'plugins', ENTRY_ID)
    fs.mkdirSync(pluginDir, { recursive: true })
    const pluginPath = path.join(pluginDir, 'index.mjs')
    fs.writeFileSync(pluginPath, pluginSource(providerIds, siteProviders.length ? siteHost : ''), { mode: 0o600 })
    fs.writeFileSync(
      path.join(pluginDir, 'package.json'),
      JSON.stringify({ name: 'dsh-aiapi-session-header', version: '1.0.0', private: true, type: 'module', main: 'index.mjs' }, null, 2) + '\n',
      { mode: 0o600 },
    )

    let yml = fs.existsSync(patch) ? fs.readFileSync(patch, 'utf8') : '[]'
    if (yml.includes(ENTRY_ID)) {
      console.log('配置里已有 ' + ENTRY_ID + '，跳过（插件文件已更新）')
    } else {
      const entry = '- insert:\n    - id: ' + ENTRY_ID + '\n      name: ' + portableConfigPath(pluginPath) + '\n'
      if (yml.trim() === '[]' || yml.trim() === '') yml = entry
      else {
        if (!yml.endsWith('\n')) yml += '\n'
        yml += entry
      }
      fs.writeFileSync(patch, yml)
      console.log('已写入配置：' + patch)
    }
    console.log('插件位置：' + pluginPath)
    if (siteProviders.length) {
      console.log('已生效：profile "' + profile + '" 的线路 ' + siteProviders.map((x) => '"' + x + '"').join('、') + ' 已绑定本站（' + siteHost + '）。')
    } else if (siteHost) {
      console.log('注意：profile "' + profile + '" 的配置里没有找到指向本站（' + siteHost + '）的线路；已按 provider=aiapi 安装。')
      console.log('若仍无效：确认线路的 baseURL 是本站地址，或用 --profile 指定实际使用的 profile。')
    } else {
      console.log('已安装：profile "' + profile + '"（未指定 --site，按 provider=aiapi 匹配）。')
    }
  }
  console.log('下一步：重启 dsh，之后同一段对话会固定带上会话编号。')
}

// 允许测试导入而不触发安装；直接执行时才进入 main。
const invokedDirectly = process.argv[1] &&
  import.meta.url === pathToFileURL(path.resolve(process.argv[1])).href
if (invokedDirectly) main()
