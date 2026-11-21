/* ============================================================
   API聚合网站 · API源弹窗「反代接口」操作区（积分/模型/档位）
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


    /**
     * 查积分：渲染成卡片（大数字 + 进度条 + 套餐明细）。
     *
     * 为什么不再拼一行字符串：原来拼的是
     *   `　${a.packageName}：剩 ${a.remain}${a.size ? ' / 共 ' + a.size : ''}`
     * 而后端返回的键是 name（不是 packageName），字段名对不上时模板里
     * 会拼出 undefined，再叠加数字就成了「1500100100」这种无分隔乱码。
     * 卡片化后每个值都有独立标签，缺值显式显示「—」，不会再糊成一串。
     */
    async function credits() {
      const c = needCred(); if (!c) return;
      const tip = document.getElementById('relay-bill-tip');
      const card = document.getElementById('relay-credits-card');
      tip.className = 'relay-tip';
      tip.style.display = 'block'; tip.textContent = '查询中…';
      if (card) card.style.display = 'none';
      try {
        const r = await call('wb_credits', { credential: c });
        const total = Number(r.total || 0);
        const accounts = r.accounts || [];
        tip.style.display = 'none';
        if (card) { card.innerHTML = creditsCardHtml(total, accounts); card.style.display = 'block'; }
      } catch (e) {
        tip.className = 'relay-tip is-err';
        tip.textContent = '查询失败：' + e.message;
      }
    }

    /** 积分卡片：总额 + 各套餐明细 */
    function creditsCardHtml(total, accounts) {
      const num = v => (v === undefined || v === null || v === '' || Number.isNaN(Number(v)))
        ? '—' : Number(v);
      const rows = accounts.map(a => {
        const remain = num(a.remain);
        const cap = num(a.capacity);
        const pct = (typeof remain === 'number' && typeof cap === 'number' && cap > 0)
          ? Math.max(0, Math.min(100, Math.round(remain / cap * 100))) : 0;
        return `
          <div class="rc-row">
            <div class="rc-row-h">
              <span class="rc-name">${esc(a.name || '套餐')}</span>
              <span class="rc-nums"><b>${remain}</b><i>/ ${cap === '—' ? '—' : cap}</i></span>
            </div>
            <div class="rc-bar"><span style="width:${pct}%"></span></div>
            <div class="rc-meta">
              <span>本期已用 ${num(a.used)}</span>
              ${a.end_time ? `<span>到期 ${esc(a.end_time)}</span>` : ''}
            </div>
          </div>`;
      }).join('');
      const body = rows || '<p class="hint" style="margin:0;">该账号当前没有可读的套餐记录</p>';
      return `
        <div class="rc-total">
          <span class="rc-total-label">剩余积分</span>
          <span class="rc-total-value">${num(total)}</span>
        </div>
        ${body}`;
    }

    /** 极简转义：套餐名来自上游，不能当 HTML 直接插进模板 */
    function esc(s) {
      return String(s).replace(/[&<>"']/g, ch => ({
        '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;',
      })[ch]);
    }

    /** 从 API 获取模型（带倍率/视觉/工具能力），交给主面板渲染 */
    async function fetchModels() {
      const c = needCred(); if (!c) return;
      const tip = document.getElementById('relay-probe-tip');
      tip.className = 'relay-tip';
      tip.style.display = 'block'; tip.textContent = '获取模型中…';
      try {
        const r = await call('wb_fetch_models', { credential: c });
        if (ctx.onModels) ctx.onModels(r.models || [], r.url || '');
        const n = (r.models || []).length;
        if (n === 0) {
          tip.className = 'relay-tip is-warn';
          tip.textContent = '上游未返回任何模型' + (r.url ? '（请求地址：' + r.url + '）' : '');
        } else {
          tip.className = 'relay-tip is-ok';
          tip.textContent = '已从 ' + (r.url || '上游') + ' 获取 ' + n
            + ' 个模型；倍率已在下方列表显示（越低越便宜）';
        }
      } catch (e) {
        tip.className = 'relay-tip is-err';
        tip.textContent = '获取失败：' + e.message;
      }
    }

    /** 实测某模型支持的思考档位 */
    async function probe() {
      const c = needCred(); if (!c) return;
      const tip = document.getElementById('relay-effort-tip');
      const model = ctx.firstEnabledModel ? ctx.firstEnabledModel() : '';
      if (!model) { App.flash('请先在下方模型列表中勾选至少一个模型', true); return; }
      tip.className = 'relay-tip';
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
          tip.className = 'relay-tip is-warn';
        }
        tip.textContent = msg;
      } catch (e) {
        tip.className = 'relay-tip is-err';
        tip.textContent = '实测失败：' + e.message;
      }
    }

    return { login, stopPoll, credits, fetchModels, probe };
  }

  return { create };
})();
