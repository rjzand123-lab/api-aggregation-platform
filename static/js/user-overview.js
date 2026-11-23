/* ============================================================
   个人中心 · 概览（user/index.html）
   数据：/api/user.php?route=me（今日汇总）+ route=overview（近 7 天趋势）
   图表：MiniChart，维度用按钮切换（Token / 消费 / 请求数）
   ============================================================ */
'use strict';

(async () => {
  let me;
  try { me = await UserCommon.getMe(); } catch (e) {
    // 明确失败态：避免一直停在「加载中…」
    const box = document.getElementById('app-view');
    box.innerHTML = '<div class="dx-card"><div class="dx-card-t">概览加载失败</div>' +
      '<p class="muted" style="margin:10px 0 14px;word-break:break-all">' + App.esc(e && e.message ? e.message : e) + '</p>' +
      '<button class="btn ghost" id="dx-retry">重试</button></div>';
    document.getElementById('dx-retry').addEventListener('click', () => location.reload());
    return;
  }
  UserCommon.bindLogout();

  /**
   * 自用模式：隐藏一切「钱/等级」相关展示（2026-11-23）。
   *
   * 自用场景下余额、消费、等级都没有意义，留着等于告诉使用者
   * 「这站原本是对外运营的」。这里在渲染前先取一次站点形态，
   * 之后整页按「自用」分支渲染（不渲染对应 DOM，而不是 CSS 隐藏）。
   *
   * 取失败按公开站渲染：这只是展示层，真正拦截在服务端。
   */
  let selfUse = false;
  try {
    const mr = await fetch('/api/public.php?route=mode', { credentials: 'same-origin' });
    const md = await mr.json();
    selfUse = !!(md && md.data && md.data.self_use);
  } catch (e) { selfUse = false; }

  document.getElementById('top-user').textContent = me.username;
  const view = document.getElementById('app-view');
  const T = App.esc;
  const apiBase = location.protocol + '//' + location.host + '/v1';
  const apiRoot = location.protocol + '//' + location.host;
  const fmt = n => (+n || 0).toLocaleString();
  const money = n => '¥' + (+(n || 0)).toFixed(4);

  const ICO = {
    key: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="8.5" cy="11.5" r="4"/><path d="M12 15.5L19 22M15.5 18.5l2-2"/></svg>',
    bolt: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M13 2L4 14h7l-1 8 9-12h-7l1-8z"/></svg>',
    tok: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="4" y="10" width="4" height="10" rx="1"/><rect x="10" y="6" width="4" height="14" rx="1"/><rect x="16" y="2" width="4" height="18" rx="1"/></svg>',
    wallet: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="6" width="18" height="13" rx="2.5"/><path d="M3 10.5h18"/><path d="M16 13.5h2"/></svg>',
    cache: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M21 12a9 9 0 11-3.2-6.9"/><path d="M21 4v5h-5"/></svg>',
  };
  const kpi = (cls, ico, label, value, foot) =>
    `<div class="dx-kpi ${cls}"><div class="dx-kpi-top"><span class="dx-kpi-l">${label}</span><span class="dx-kpi-ico">${ico}</span></div>` +
    `<div class="dx-kpi-v">${value}</div><div class="dx-kpi-f">${foot}</div></div>`;

  const locked = me.level < 2;
  const hr = +me.today_hit_rate || 0;
  const hrColor = hr >= 75 ? MiniChart.cssv('--ok', '#4fd69a') : hr >= 40 ? MiniChart.cssv('--amber', '#f0b45b') : MiniChart.cssv('--red', '#e0685f');
  const hour = new Date().getHours();
  const greet = hour < 6 ? '夜深了' : hour < 12 ? '上午好' : hour < 18 ? '下午好' : '晚上好';

  view.innerHTML = `
    <div class="dx-hero">
      <div class="dx-hero-main">
        <div class="dx-hero-t">${T(me.username)}${selfUse ? '' : `<span class="badge ${locked ? 'warn' : 'ok'}">${T(me.level_name)}</span>`}</div>
        <div class="dx-hero-s">${greet}，这里是你的 API 使用概览</div>
      </div>
      <div class="dx-hero-side">
        ${selfUse ? '' : `<span class="dx-chip">余额 <b>${money(me.balance)}</b></span>
        <span class="dx-chip">今日消费 <b>${money(me.today_spent)}</b></span>`}
      </div>
    </div>
    <div class="dx-kpis">
      ${kpi('', ICO.key, '我的密钥', fmt(me.keys), '可在「密钥」页管理')}
      ${kpi('teal', ICO.bolt, '今日请求', fmt(me.used_today), '网关已处理次数')}
      ${kpi('teal', ICO.tok, '今日 Token', MiniChart.num(me.today_tokens), `输入 ${MiniChart.num((+me.today_cached || 0) + (+me.today_uncached || 0))}`)}
      ${selfUse ? '' : kpi('', ICO.wallet, '今日消费', money(me.today_spent), '按实际扣费统计')}
      ${kpi(hr >= 75 ? 'ok' : hr >= 40 ? '' : 'bad', ICO.cache, '缓存命中率', hr + '%', `命中 ${MiniChart.num(me.today_cached)} / 输入 ${MiniChart.num((+me.today_cached || 0) + (+me.today_uncached || 0))}`)}
    </div>
    <div class="dx-grid">
      <section class="dx-card">
        <div class="dx-card-h">
          <div class="dx-card-t">近 7 天用量 <span class="dx-card-s">悬停查看每日明细</span></div>
          <div class="dx-tabs" id="dx-tabs">
            <button type="button" class="dx-tab active" data-dim="tok">Token</button>
            <button type="button" class="dx-tab" data-dim="cost">消费</button>
            <button type="button" class="dx-tab" data-dim="req">请求数</button>
          </div>
        </div>
        <div class="dx-chart" id="dx-chart"></div>
        <div class="dx-legend" id="dx-legend"></div>
      </section>
      <section class="dx-card">
        <div class="dx-card-h"><div class="dx-card-t">今日缓存命中率</div></div>
        <div class="dx-ring">
          <div class="dx-ring-wrap" id="dx-ring"></div>
          <div class="dx-ring-side">
            <div class="dx-sub"><span>命中 Token</span><b class="ok">${MiniChart.num(me.today_cached)}</b></div>
            <div class="dx-sub"><span>未命中 Token</span><b class="bad">${MiniChart.num(me.today_uncached)}</b></div>
            <div class="dx-sub"><span>输入合计</span><b>${MiniChart.num((+me.today_cached || 0) + (+me.today_uncached || 0))}</b></div>
          </div>
        </div>
      </section>
    </div>
    <div class="notice ${locked ? 'err' : 'ok'}">
      ${locked
        ? '⚠️ 当前等级 <b>' + T(me.level_name) + '</b>：只能创建 ' + App.KEY_TYPES.slice(0, me.level + 1).join(' / ') + ' 密钥。更高类型需管理员提升等级。'
        : '✅ 最高等级：可创建 免费 / 中等 / 高级 / 通用 密钥；「通用」密钥可调用免费/中等/高级档位模型。'}
    </div>
    <details class="dx-card dx-guide">
      <summary>快速指引 <span class="dx-caret">▸</span></summary>
      <div class="dx-guide-body">
        <p>调用 AI 就是调用接口：工具里填一个 <code>Base URL</code> + 一个密钥，模型名必须带档位前缀（如 <code>free/glm-4.7-flash</code>），可用清单看 <code>/v1/models</code>。<a href="/user/guide.html">完整接入指南 →</a></p>
        <p><b>情况一：工具自带「接口类型/协议」选项</b>（Cherry Studio、OpenWebUI 等多数组件都有）→ 在选项里选对协议，再填对应地址：</p>
        <p>· 选 <b>OpenAI 兼容</b> → Base URL 填 <code id="qb-api">${T(apiBase)}</code><button type="button" class="btn sm ghost" id="qb-copy">复制</button>，密钥放 <code>Authorization: Bearer</code> 头。</p>
        <p>· 选 <b>Anthropic</b> → Base URL 填 <code id="qb-root">${T(apiRoot)}</code><button type="button" class="btn sm ghost" id="qb-root-copy">复制</button>（<b>不带 <code>/v1</code></b>），密钥放 <code>x-api-key</code> 头。</p>
        <p><b>情况二：工具没有协议选项</b>，只有一个地址框且不会自动拼路径 → 填<b>完整接口地址</b>（含具体接口路径整串）：</p>
        <p>· OpenAI 格式填 <code id="qb-chat">${T(apiBase)}/chat/completions</code><button type="button" class="btn sm ghost" id="qb-chat-copy">复制</button>，密钥放 <code>Authorization: Bearer</code> 头。</p>
        <p>· Anthropic 格式填 <code id="qb-msg">${T(apiBase)}/messages</code><button type="button" class="btn sm ghost" id="qb-msg-copy">复制</button>，密钥放 <code>x-api-key</code> 头。</p>
        <p>余额接口（DeepSeek 兼容）：<code id="qb-bal">${T(apiBase)}/user/balance</code><button type="button" class="btn sm ghost" id="qb-bal-copy">复制</button>，Bearer 密钥 GET 即返回钱包余额，挂件/客户端定时轮询即可。</p>
      </div>
    </details>
  `;

  const copy = (id, text, msg) => document.getElementById(id).addEventListener('click', () => {
    App.copyText(text); if (msg) App.flash(msg);
  });
  copy('qb-copy', apiBase);
  copy('qb-root-copy', apiRoot, '已复制 Anthropic Base URL');
  copy('qb-chat-copy', apiBase + '/chat/completions', '已复制 OpenAI 完整地址');
  copy('qb-msg-copy', apiBase + '/messages', '已复制 Anthropic 完整地址');
  copy('qb-bal-copy', apiBase + '/user/balance', '已复制余额接口');

  /* ---- 命中率环形 ---- */
  MiniChart.donut({
    el: document.getElementById('dx-ring'),
    pct: hr,
    sub: '按今日输入 Token',
    color: hrColor,
  });

  /* ---- 近 7 天趋势（接口失败时只降级图表，不影响其余内容） ---- */
  const chartEl = document.getElementById('dx-chart');
  const legendEl = document.getElementById('dx-legend');
  let days;
  try {
    const ov = await Api.call('/api/user.php?route=overview');
    // 后端契约（route=overview）返回的是 **{days: [{date, requests, tokens, cached, prompt, cost}]}**，
    // 且日期已由后端补齐成连续 7 天（缺失日补零）、格式为 "YYYY-MM-DD"。
    //
    // 这里曾经读 ov.trend 与 r.d / r.tok / r.req —— 三个字段名全都对不上，
    // 于是 map 恒为空、每天都是 0，图表永远显示「近 7 天暂无用量记录」，
    // 而库里其实有数据（实测某天 218 请求 / 2875 万 token / 消费 ¥1.95）。
    // 教训：前后端字段名必须逐字一致，且改后端契约时要把读取方一起改。
    const list = Array.isArray(ov.days) ? ov.days : [];
    const map = {};
    list.forEach(r => { if (r && r.date) map[String(r.date)] = r; });

    // 以后端给的日期为准；后端已补齐 7 天，这里再兜一层：
    // 万一后端某天漏了（或前端拿到的是旧版本的 trend），也按今天往前推 7 天填零。
    days = list.length
      ? list.map(r => ({
          label: (() => {
            const p = String(r.date || '').split('-');
            return p.length === 3 ? (+p[1]) + '/' + (+p[2]) : String(r.date || '');
          })(),
          tok: +r.tokens || 0,
          cost: +r.cost || 0,
          req: +r.requests || 0,
        }))
      : (() => {
          // 降级：后端未返回 days 时按本地日期构造 7 天零值，避免图表直接空白
          const out = [];
          for (let i = 6; i >= 0; i--) {
            const dt = new Date();
            dt.setDate(dt.getDate() - i);
            const k = dt.getFullYear() + '-' + String(dt.getMonth() + 1).padStart(2, '0') + '-' + String(dt.getDate()).padStart(2, '0');
            const r = map[k] || {};
            out.push({ label: (dt.getMonth() + 1) + '/' + dt.getDate(), tok: +r.tokens || 0, cost: +r.cost || 0, req: +r.requests || 0 });
          }
          return out;
        })();
  } catch (e) {
    days = [];
  }
  if (!days.length) {
    chartEl.innerHTML = '<p class="mc-empty">趋势数据加载失败，请刷新重试</p>';
    return;
  }

  const dims = {
    tok: { name: 'Token 用量', color: MiniChart.cssv('--teal', '#62c7d6'), vals: days.map(x => x.tok), yFmt: MiniChart.num },
    cost: { name: '消费金额', color: MiniChart.cssv('--amber', '#f0b45b'), vals: days.map(x => x.cost), yFmt: v => '¥' + (+v).toFixed(2) },
    req: { name: '请求数', color: MiniChart.cssv('--ok', '#4fd69a'), vals: days.map(x => x.req), yFmt: MiniChart.num },
  };
  let dim = 'tok';
  function draw(emptyText) {
    try {
      const cfg = dims[dim];
      MiniChart.area({ el: chartEl, labels: days.map(x => x.label), series: [{ name: cfg.name, color: cfg.color, values: cfg.vals }], yFmt: cfg.yFmt, height: 224, emptyText });
      legendEl.innerHTML = `<span class="dx-lg"><i style="background:${cfg.color}"></i>${cfg.name}</span>`;
    } catch (err) {
      chartEl.innerHTML = '<p class="mc-empty">图表渲染失败：' + err.message + '</p>';
    }
  }
  draw('近 7 天暂无用量记录');
  document.getElementById('dx-tabs').addEventListener('click', ev => {
    const btn = ev.target.closest('.dx-tab');
    if (!btn || btn.dataset.dim === dim) return;
    dim = btn.dataset.dim;
    ev.currentTarget.querySelectorAll('.dx-tab').forEach(b => b.classList.toggle('active', b === btn));
    draw('该维度近 7 天暂无数据');
  });

  // 主题切换后按新变量重绘
  new MutationObserver(() => draw()).observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] });
})();
