'use strict';
// 豆包 a_bogus 签名服务：无头 Chromium 加载 webmssdk 现场签名，POST /sign → {a_bogus}。
// 启动：node server.js（默认 127.0.0.1:7788）；签到接口要求 URL 带 a_bogus，纯 Node 复现不了。

const http = require('node:http');
const { chromium } = require('playwright-core');

const PORT = Number(process.env.SIGN_PORT || 7788);
const CHROME = process.env.CHROME_PATH || __dirname + '/browsers/chrome-linux64/chrome';
const SDK = 'https://lf-flow-web-cdn.doubao.com/obj/flow-doubao/rc-client-security/c-webmssdk/1.0.0.43/webmssdk.es5.js';
const GLUE = 'https://lf-flow-web-cdn.doubao.com/obj/flow-doubao/rc-client-security/web/glue/1.0.0.65/sdk-glue.js';
const UA = 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/147.0.0.0 Safari/537.36 SamanthaDoubao/2.38.18';

let browser = null;
let page = null;

async function ensurePage() {
  if (page) return page;
  browser = await chromium.launch({
    executablePath: CHROME,
    args: ['--no-sandbox', '--disable-dev-shm-usage', '--disable-gpu'],
  });
  const ctx = await browser.newContext({ userAgent: UA, viewport: { width: 1280, height: 800 } });
  page = await ctx.newPage();
  // 必须是同源页面，SDK 会校验 location.origin
  await page.goto('https://www.doubao.com/chat/', { waitUntil: 'domcontentloaded', timeout: 60000 });
  await page.addScriptTag({ url: SDK });
  await page.addScriptTag({ url: GLUE });
  await page.waitForTimeout(1500);
  const ok = await page.evaluate(() => typeof window.byted_acrawler !== 'undefined');
  if (!ok) throw new Error('byted_acrawler 未就绪');
  await page.evaluate(() => {
    if (window.byted_acrawler && window.byted_acrawler.init) {
      window.byted_acrawler.init({
        aid: 582478,
        isSDK: false,
        region: 'cn',
        enablePathList: ['/alice', '/samantha', '/passport'],
        mode: 513,
      });
    }
  });
  await page.waitForTimeout(500);
  return page;
}

async function sign(url, body) {
  const p = await ensurePage();
  return p.evaluate(({ u, b }) => {
    const ac = window.byted_acrawler;
    if (!ac) throw new Error('无 byted_acrawler');
    const query = u.includes('?') ? u.split('?')[1] : '';
    // 不同版本入口名不同，按可能性依次尝试
    if (typeof ac.sign === 'function') {
      const r = ac.sign({ url: u, data: b || '' });
      if (typeof r === 'string') return r;
      if (r && r['X-Bogus']) return r['X-Bogus'];
    }
    if (typeof ac.frontierSign === 'function') {
      const r = ac.frontierSign({ url: u, body: b || '' });
      if (typeof r === 'string') return r;
      if (r && r['a_bogus']) return r.a_bogus;
    }
    if (typeof ac.generate_abogus === 'function') {
      const r = ac.generate_abogus(query, b || '');
      return Array.isArray(r) ? r[1] : r;
    }
    const keys = Object.keys(ac).join(',');
    throw new Error('找不到签名入口，可用方法: ' + keys);
  }, { u: url, b: body || '' });
}

const server = http.createServer(async (req, res) => {
  if (req.method === 'POST' && req.url === '/sign') {
    let raw = '';
    req.on('data', c => { raw += c; });
    req.on('end', async () => {
      try {
        const { url, body } = JSON.parse(raw || '{}');
        if (!url) throw new Error('缺少 url');
        const sig = await sign(url, body);
        res.writeHead(200, { 'content-type': 'application/json' });
        res.end(JSON.stringify({ a_bogus: sig }));
      } catch (e) {
        res.writeHead(500, { 'content-type': 'application/json' });
        res.end(JSON.stringify({ error: String(e && e.message || e) }));
      }
    });
    return;
  }
  if (req.url === '/health') {
    res.writeHead(200, { 'content-type': 'application/json' });
    res.end(JSON.stringify({ ok: true, page: !!page }));
    return;
  }
  res.writeHead(404);
  res.end();
});

server.listen(PORT, '127.0.0.1', () => {
  console.log('a_bogus 签名服务已启动 http://127.0.0.1:' + PORT);
});

process.on('SIGTERM', async () => { try { await browser.close(); } catch (e) {} process.exit(0); });
