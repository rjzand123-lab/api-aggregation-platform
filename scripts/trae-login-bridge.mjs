#!/usr/bin/env node
/**
 * trae-login-bridge.mjs —— Trae 扫码登录的本机中转（在**你自己的电脑**上运行）
 *
 * 为什么需要它：
 *
 *   Trae 授权页只接受 `http://127.0.0.1:<port>/authorize` 作为回调地址
 *   （客户端源码里写死，且有 i18n 文案 "回调地址不合法，仅允许本地地址"）。
 *   服务器部署无法直接接收这个回调，所以扫码登录在纯服务端方案里走不通。
 *
 *   本脚本在你本机起一个只监听 127.0.0.1 的极小 HTTP 服务，充当那个回调：
 *
 *     ┌──────────┐   1. 点扫码，拿授权链接    ┌──────────────┐
 *     │ 管理后台  │ ─────────────────────────▶ │  服务器       │
 *     └──────────┘                            └──────┬───────┘
 *                                                    │ 2. 生成 state+verifier 存 Redis
 *                                                    ▼
 *     ┌──────────┐   3. 浏览器打开授权页      ┌──────────────┐
 *     │ 浏览器    │ ◀───────────────────────── │  www.trae.cn │
 *     └────┬─────┘   4. 授权成功跳回本机      └──────────────┘
 *          ▼
 *     ┌────────────────┐  5. 把 AuthCode POST 给服务器
 *     │ 本脚本(本机)    │ ──────────────────────────────▶ 服务器用存着的 verifier 换 token
 *     └────────────────┘
 *
 * 用法：
 *
 *   node trae-login-bridge.mjs --server https://api.yiqion.cn
 *
 *   然后在后台点「扫码登录」，把弹窗里显示的**本地回调端口**填到脚本参数
 *   （默认 34567，与后台默认值一致，一般不用改）。
 *
 * 安全：
 *   · 只监听 127.0.0.1，局域网/公网都连不进来
 *   · 不保存任何 token；AuthCode 转手就丢
 *   · 服务器侧仍会用一次性 state 校验来源
 *
 * 依赖：仅 Node 内置模块（http / https / url）。Node 18+。
 */

import http from 'node:http';
import https from 'node:https';
import { URL } from 'node:url';

// ── 参数解析 ────────────────────────────────────────────────────────────────
function argOf(name, def) {
  const i = process.argv.indexOf('--' + name);
  if (i < 0 || i + 1 >= process.argv.length) return def;
  return process.argv[i + 1];
}

const SERVER = (argOf('server', '') || '').replace(/\/+$/, '');
const PORT = Number(argOf('port', '34567'));

if (!SERVER) {
  console.error('缺少 --server，例如：');
  console.error('  node trae-login-bridge.mjs --server https://api.yiqion.cn');
  process.exit(1);
}
if (!Number.isFinite(PORT) || PORT < 1024 || PORT > 65535) {
  console.error('--port 必须是 1024-65535 之间的端口');
  process.exit(1);
}

// ── 把回调参数转给服务器 ────────────────────────────────────────────────────
//
// 服务器侧入口：/api/admin.php?route=trae_login_bridge
// 该接口不要求登录态（本机脚本没有后台会话），安全性由一次性 state 保证。
function relayToServer(query) {
  return new Promise((resolve, reject) => {
    const target = new URL(SERVER + '/api/admin.php?route=trae_login_bridge');
    const payload = JSON.stringify({ raw_query: query });
    const isHttps = target.protocol === 'https:';
    const lib = isHttps ? https : http;
    const req = lib.request(
      {
        hostname: target.hostname,
        port: target.port || (isHttps ? 443 : 80),
        path: target.pathname + target.search,
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          'Content-Length': Buffer.byteLength(payload),
        },
        timeout: 20000,
      },
      res => {
        let body = '';
        res.on('data', c => (body += c));
        res.on('end', () => resolve({ status: res.statusCode, body }));
      }
    );
    req.on('timeout', () => req.destroy(new Error('连接服务器超时')));
    req.on('error', reject);
    req.write(payload);
    req.end();
  });
}

// ── 极简结果页 ──────────────────────────────────────────────────────────────
function page(ok, msg) {
  const color = ok ? '#4fd69a' : '#e0685f';
  const icon = ok ? '✓' : '✕';
  const title = ok ? '授权成功' : '授权失败';
  return `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>${title}</title>
<style>
  body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;
    background:#0f1115;color:#e6e8eb;font:15px/1.6 -apple-system,"Segoe UI",sans-serif}
  .box{max-width:420px;padding:32px 28px;text-align:center;border-radius:14px;
    background:rgba(255,255,255,.05);border:1px solid rgba(255,255,255,.10)}
  .icon{font-size:42px;line-height:1;color:${color};margin-bottom:14px}
  h1{font-size:18px;margin:0 0 10px;font-weight:600}
  p{margin:0;color:#9aa3ad;font-size:13.5px;word-break:break-all}
</style></head><body>
<div class="box"><div class="icon">${icon}</div><h1>${title}</h1>
<p>${msg}</p><p style="margin-top:16px">可以关闭本页，回到管理后台查看结果。</p></div>
</body></html>`;
}

// ── 本地服务 ────────────────────────────────────────────────────────────────
const server = http.createServer(async (req, res) => {
  const u = new URL(req.url, `http://127.0.0.1:${PORT}`);

  // 只处理 /authorize（与官方客户端一致）
  if (u.pathname !== '/authorize') {
    res.writeHead(404, { 'Content-Type': 'text/plain; charset=utf-8' });
    res.end('仅支持 /authorize');
    return;
  }

  const query = u.search.replace(/^\?/, '');
  console.log('\n收到授权回调，正在转交服务器…');
  console.log('  参数长度:', query.length);

  try {
    const r = await relayToServer(query);
    let parsed = {};
    try { parsed = JSON.parse(r.body); } catch { /* 非 JSON */ }
    const ok = r.status === 200 && parsed.ok === true;
    const msg = ok
      ? '凭据已交给服务器，请回到管理后台点「轮询结果」或等待自动填入。'
      : (parsed.error || `服务器返回 HTTP ${r.status}`);
    console.log(ok ? '  ✓ 服务器已接受' : '  ✕ 服务器拒绝：' + msg);
    res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' });
    res.end(page(ok, msg));
  } catch (e) {
    console.error('  ✕ 转交失败：', e.message);
    res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' });
    res.end(page(false, '无法连接服务器：' + e.message));
  }
});

server.listen(PORT, '127.0.0.1', () => {
  console.log('Trae 登录中转已启动');
  console.log('  监听：http://127.0.0.1:' + PORT + '/authorize');
  console.log('  服务器：' + SERVER);
  console.log('');
  console.log('现在回到管理后台，点「扫码登录 Trae」。');
  console.log('保持本窗口开着，授权完成后会自动转交。按 Ctrl+C 退出。');
});

server.on('error', e => {
  if (e.code === 'EADDRINUSE') {
    console.error(`端口 ${PORT} 已被占用。换一个：--port 34568（同时后台也要填同一个端口）`);
  } else {
    console.error('启动失败：', e.message);
  }
  process.exit(1);
});
