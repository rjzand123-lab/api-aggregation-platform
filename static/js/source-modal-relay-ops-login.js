/* ============================================================
   API聚合网站 · 反代操作区「WorkBuddy 登录」
   ------------------------------------------------------------
   本文件从 source-modal-relay-ops.js 拆出，原文件超 200 行硬上限。
   拆法（片段模块 + 主模块编排）：
     本文件        登录：拿授权链接并轮询（含过期/失败处理）
     -probe.js     获取模型列表 / 实测思考档位
     -automation.js 自动化设置（积分刷新间隔 / 签到模式）
     主文件        RelayOps.create 编排（对外接口不变）

   注意：轮询定时器由主模块持有（stopPoll 需跨模块可用），
   本文件通过 deps.stopPoll 回调使用。
   依赖：App.flash
   ============================================================ */
'use strict';

const RelayOpsLogin = (() => {

  /**
   * 登录：拿授权链接并开始轮询
   *
   * @param {object} d
   * @param {Function} d.call         (route, body) => Promise
   * @param {Function} d.setCredential(json, tip) 写入凭据并提示
   * @param {Function} d.stopPoll     停掉上一个轮询
   * @param {Function} d.startPoll    (fn, ms) => 启动轮询并托管定时器
   */
  async function login(d) {
    d.stopPoll();
    const region = document.getElementById('relay-region').value;
    const btn = document.getElementById('relay-login');
    const box = document.getElementById('relay-login-box');
    const tip = document.getElementById('relay-login-tip');
    btn.disabled = true; btn.textContent = '发起中…';
    try {
      const r = await d.call('wb_login_start', { region });
      box.style.display = 'block';
      const a = document.getElementById('relay-authurl');
      a.href = r.authUrl; a.textContent = '点击打开授权链接 →';
      tip.textContent = '等待授权中…（最长 15 分钟）';
      btn.textContent = '等待授权…';
      let left = Math.max(1, Math.floor((r.ttl || 900) / 2));
      d.startPoll(async () => {
        if (left-- <= 0) { d.stopPoll(); tip.textContent = '授权码已过期，请重新点「登录获取凭据」'; resetBtn(); return; }
        try {
          const p = await d.call('wb_login_poll', { state: r.state, region });
          if (p.status === 'ready') {
            d.stopPoll(); resetBtn();
            tip.textContent = '登录成功' + (p.nickname ? '：' + p.nickname : '');
            d.setCredential(p.credential, '已登录' + (p.nickname ? '（' + p.nickname + '）' : '') + '，凭据会自动续期');
            box.style.display = 'none';
          }
        } catch (e) { /* 单次轮询失败不终止，等下一轮 */ }
      }, 2000);
    } catch (err) {
      tip.textContent = '发起失败：' + err.message;
      box.style.display = 'block';
      resetBtn();
    }
  }

  const resetBtn = () => {
    const btn = document.getElementById('relay-login');
    if (btn) { btn.disabled = false; btn.textContent = '登录获取凭据'; }
  };

  return { login, resetBtn };
})();
