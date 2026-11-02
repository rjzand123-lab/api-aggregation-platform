/* ============================================================
   API聚合网站 · API源弹窗「反代接口」操作区（积分/签到/模型/档位）
   从 source-modal-relay.js 抽出（该文件曾超 200 行规则）。
   这些操作都围绕「一次上游调用」，与登录流程（拿凭据）职责不同，故分开。
   依赖：window.RelayOps.create(ctx)，ctx 由 relay 面板注入
   ============================================================ */
'use strict';

const RelayOps = (() => {

  /**
   * @param {object} c
   * @param {Function} c.call        (route, body) => Promise
   * @param {Function} c.currentCred () => string
   * @param {object}   c.ctx         面板上下文（onModels / firstEnabledModel）
   */
  function create(c) {
    // 解构出宿面板提供的三个依赖，下面的函数体沿用这些名字，保持可读
    const { call, currentCred, ctx, setCredential } = c;

    // 登录轮询定时器随操作区生命周期管理（切走 Tab 时由 detach 调 stopPoll 停掉）
    let timer = null;
    const stopPoll = () => { if (timer) { clearInterval(timer); timer = null; } };

    /** 需要凭据的操作（积分/签到/档位）统一前置检查 */
    const needCred = () => {
      const c = currentCred();
      if (!c) { App.flash('请先登录获取凭据，或手动粘贴凭据 JSON', true); return null; }
      return c;
    };

  /** 登录：拿授权链接并开始轮询 */
  async function login() {
    stopPoll();
    const region = document.getElementById('relay-region').value;
    const btn = document.getElementById('relay-login');
    const box = document.getElementById('relay-login-box');
    const tip = document.getElementById('relay-login-tip');
    btn.disabled = true; btn.textContent = '发起中…';
    try {
      const r = await call('wb_login_start', { region });
      box.style.display = 'block';
      const a = document.getElementById('relay-authurl');
      a.href = r.authUrl; a.textContent = '点击打开授权链接 →';
      tip.textContent = '等待授权中…（最长 15 分钟）';
      btn.textContent = '等待授权…';
      let left = Math.max(1, Math.floor((r.ttl || 900) / 2));
      timer = setInterval(async () => {
        if (left-- <= 0) { stopPoll(); tip.textContent = '授权码已过期，请重新点「登录获取凭据」'; resetBtn(); return; }
        try {
          const p = await call('wb_login_poll', { state: r.state, region });
          if (p.status === 'ready') {
            stopPoll(); resetBtn();
            tip.textContent = '登录成功' + (p.nickname ? '：' + p.nickname : '');
            setCredential(p.credential, '已登录' + (p.nickname ? '（' + p.nickname + '）' : '') + '，凭据会自动续期');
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


    /** 查积分 */
    async function credits() {
      const c = needCred(); if (!c) return;
      const tip = document.getElementById('relay-bill-tip');
      tip.style.display = 'block'; tip.textContent = '查询中…';
      try {
        const r = await call('wb_credits', { credential: c });
        const lines = (r.accounts || []).map(a =>
          `　${a.packageName}：剩 ${a.remain}${a.size ? ' / 共 ' + a.size : ''}`).join('\n');
        tip.textContent = '剩余积分 ' + r.total + (lines ? '\n' + lines : '');
      } catch (e) { tip.textContent = '查询失败：' + e.message; }
    }

    /** 签到（先查状态，能签就签） */
    async function checkin() {
      const c = needCred(); if (!c) return;
      const tip = document.getElementById('relay-bill-tip');
      tip.style.display = 'block'; tip.textContent = '查询签到状态…';
      try {
        const s = await call('wb_checkin', { credential: c });
        tip.textContent = s.message || '';
        if (!s.supported || s.claimed_today) return;
        tip.textContent += '，正在签到…';
        const r = await call('wb_checkin', { credential: c, action: 'claim' });
        tip.textContent = r.message || '签到完成';
      } catch (e) { tip.textContent = '签到失败：' + e.message; }
    }

    /** 从 API 获取模型（带倍率/视觉/工具能力），交给主面板渲染 */
    async function fetchModels() {
      const c = needCred(); if (!c) return;
      const tip = document.getElementById('relay-probe-tip');
      tip.style.display = 'block'; tip.textContent = '获取模型中…';
      try {
        const r = await call('wb_fetch_models', { credential: c });
        if (ctx.onModels) ctx.onModels(r.models || [], r.url || '');
        tip.textContent = '已获取 ' + (r.models || []).length + ' 个模型；倍率已在下方列表显示（越低越便宜）';
      } catch (e) { tip.textContent = '获取失败：' + e.message; }
    }

    /** 实测某模型支持的思考档位 */
    async function probe() {
      const c = needCred(); if (!c) return;
      const tip = document.getElementById('relay-probe-tip');
      const model = ctx.firstEnabledModel ? ctx.firstEnabledModel() : '';
      if (!model) { App.flash('请先在下方模型列表中勾选至少一个模型', true); return; }
      tip.style.display = 'block'; tip.textContent = '正在实测「' + model + '」的思考档位（会消耗少量积分）…';
      try {
        const r = await call('wb_probe_effort', { credential: c, model });
        let msg;
        if (r.validation === 'validating') {
          msg = r.efforts && r.efforts.length
            ? '「' + model + '」支持档位：' + r.efforts.join(' / ') + '（实测 ' + r.requests + ' 次请求）'
            : '「' + model + '」实测不支持任何档位';
        } else if (r.validation === 'non-validating') {
          msg = '「' + model + '」不校验思考档位——传什么都会被接受，因此档位对该模型无意义';
        } else {
          msg = '无法判定（' + (r.reason || '上游响应异常') + '）';
        }
        tip.textContent = msg;
      } catch (e) { tip.textContent = '实测失败：' + e.message; }
    }

    return { login, stopPoll, credits, checkin, fetchModels, probe };
  }

  return { create };
})();
