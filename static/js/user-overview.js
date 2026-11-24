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

  // 今日 token 三路拆解（2026-11-24 需求）：
  //   命中   = 输入里被缓存命中的部分（单价低）
  //   未命中 = 输入里实际计费的部分（单价高）
  //   输出   = completion
  // 三者互不重叠：hit + uncached = 输入，out 独立。
  // 「总 Token」= 输入 + 输出 = hit + uncached + out，与 me.today_tokens 同口径。
  //
  // 为什么要拆开展示：只给一个「总 token」看不出成本结构——同样 100 万 token，
  // 全是未命中 vs 八成命中，费用能差一个数量级。
  const hitTok = +me.today_cached || 0;
  const uncachedTok = +me.today_uncached || 0;
  const inTok = hitTok + uncachedTok;
  // 输出 token：优先用后端显式字段，缺失时用「总量 - 输入」兜底
  // （老版本后端只回 today_tokens，不兜底会把输出显示成 0）
  const outTok = me.today_completion != null
    ? (+me.today_completion || 0)
    : Math.max(0, (+me.today_tokens || 0) - inTok);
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
      ${/* 总 Token 卡片只显示总数（2026-11-24）：分项已挪到右侧命中率卡片， */
        /* 这里再重复一遍「输入/输出」就与那张卡片内容重叠，属于冗余。 */ ''}
      ${kpi('teal', ICO.tok, '今日总 Token', MiniChart.num(me.today_tokens), '今日累计消耗')}
      ${selfUse ? '' : kpi('', ICO.wallet, '今日消费', money(me.today_spent), '按实际扣费统计')}
      ${/* 命中率卡片：大字命中率，下面三项 token 明细。 */
        /* 卡片宽度有限，用「命中 / 未命中 / 输出」三个短标签； */
        /* 命中与未命中本身就是输入的两部分，加「输入·」前缀是重复信息。 */
        /* 每项包一个 span，靠 .dx-kpi-f 的 flex-wrap 自动换行而不是溢出。 */ ''}
      ${kpi(hr >= 75 ? 'ok' : hr >= 40 ? '' : 'bad', ICO.cache, '缓存命中率', hr + '%',
        `<span>命中 <b>${MiniChart.num(hitTok)}</b></span>` +
        `<span>未命中 <b>${MiniChart.num(uncachedTok)}</b></span>` +
        `<span>输出 <b>${MiniChart.num(outTok)}</b></span>`)}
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
        <div class="dx-card-h"><div class="dx-card-t">今日 Token 构成 <span class="dx-card-s">输入命中 / 未命中 / 输出</span></div></div>
        <div class="dx-ring">
          <div class="dx-ring-wrap" id="dx-ring"></div>
          <div class="dx-ring-side">
            <div class="dx-sub"><span>输入·命中</span><b class="ok">${MiniChart.num(hitTok)}</b></div>
            <div class="dx-sub"><span>输入·未命中</span><b class="bad">${MiniChart.num(uncachedTok)}</b></div>
            <div class="dx-sub"><span>输出</span><b class="teal">${MiniChart.num(outTok)}</b></div>
            <div class="dx-sub"><span>合计</span><b>${MiniChart.num(hitTok + uncachedTok + outTok)}</b></div>
          </div>
        </div>
      </section>
    </div>
    ${extraCard(me.extra)}
    ${/* 余额预警（第7条）：只在「能算出天数且余额偏低」时提示， */
      /* 余额充足时不必占版面——天天挂着一条绿色提示反而变成噪音。 */ ''}
    ${balanceWarn(me)}
    ${/* 第7条新增两块：模型用量排行 + 最近调用明细。 */
      /* 都先占位，数据由 route=overview 回来后填充（失败时各自显示空态）。 */ ''}
    <div class="dx-grid even" style="margin-top:14px;">
      <section class="dx-card">
        <div class="dx-card-h"><div class="dx-card-t">我最常用的模型 <span class="dx-card-s">近 7 天 · 按 Token 排序</span></div></div>
        <div id="dx-my-models"></div>
      </section>
      <section class="dx-card">
        <div class="dx-card-h"><div class="dx-card-t">最近调用 <span class="dx-card-s">最新 8 条</span></div></div>
        <div id="dx-recent"></div>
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

  /**
   * 余额预警条（2026-11-24 第7条）。
   *
   * 只在「算得出预计可用天数」且天数偏少时显示：
   *   - days_left < 0  → 近 7 天没消费过，无法预估，不显示（新用户不该被催充值）
   *   - days_left >= 14 → 余额充足，不打扰
   *   - 0 < days_left < 14 → 提示还能用几天
   *   - days_left <= 0  → 余额已不足以支撑当前日均消费，红色告警
   *
   * 自用模式不显示：自用场景没有「余额不足」这回事（后端余额恒为 0，
   * 显示出来只会莫名其妙）。
   */
  function balanceWarn(m) {
    if (selfUse) return '';
    const left = +m.days_left;
    if (!isFinite(left) || left < 0) return '';
    if (left >= 14) return '';
    const urgent = left <= 3;
    const txt = left <= 0
      ? '余额已不足以支撑你近 7 天的日均消费（日均 <b>' + money(m.avg_spent_7d) + '</b>），请及时充值以免调用中断。'
      : '按近 7 天日均消费 <b>' + money(m.avg_spent_7d) + '</b> 计算，余额预计还能用 <b>' +
        (left >= 1 ? left.toFixed(0) + ' 天' : '不到 1 天') + '</b>。';
    return `<div class="notice ${urgent ? 'err' : ''}" style="margin-top:14px;">
      ${urgent ? '⚠️' : '💡'} ${txt}
      <a href="/user/wallet.html" style="margin-left:6px;">去充值 →</a></div>`;
  }

  /**
   * 额外额度卡片（2026-11-24）。
   *
   * 只在「确实有额度」时渲染：没有额度却显示一个空卡片，等于告诉用户
   * 「这里本来有个东西」（自用模式同理——后端返回 exists=false 时不渲染）。
   *
   * 状态文案与百分比全部来自后端，前端不自己判过期/用尽，避免与后端口径漂移。
   */
  function extraCard(ex) {
    if (!ex || !ex.exists) return '';
    const pct = Math.max(0, Math.min(100, +ex.percent || 0));
    const st = ex.status;
    const cls = st === 'active' ? 'on' : 'off';
    const color = pct >= 90 ? '#e0685f' : pct >= 70 ? '#f0b45b' : '#4fd69a';
    const remain = +ex.token_remain < 0
      ? '<b>不限量</b>'
      : '<b>' + MiniChart.num(ex.token_remain) + '</b> tokens';
    return `
      <details class="dx-card dx-guide" style="margin-top:14px;">
        <summary>额外额度 · ${T(ex.tier_names)}档
          <span class="badge ${cls}" style="margin-left:8px;">${T(ex.status_name)}</span>
          <span class="dx-caret">▸</span></summary>
        <div class="dx-guide-body">
          <p>管理员为你开放了 <b>${T(ex.tier_names)}</b> 档模型的调用权限，可用额度：${remain}
            ${ex.expire_at ? '　到期时间：<b>' + T(ex.expire_at) + '</b>' : '　<b>永不过期</b>'}
            ${ex.deduct_name ? '　计费方式：<b>' + T(ex.deduct_name) + '</b>' : ''}</p>
          ${ex.unlimited ? '' : `
          <div style="margin:8px 0 4px;height:8px;border-radius:4px;background:rgba(255,255,255,.08);overflow:hidden;">
            <div style="height:100%;width:${pct}%;border-radius:4px;background:${color};"></div>
          </div>
          <p style="margin:0 0 8px;font-size:13px;opacity:.8;">已用 ${MiniChart.num(ex.token_used)} / ${MiniChart.num(ex.token_limit)}（${pct}%）</p>`}
          <p style="margin:0;">额度用完后会自动回到你原等级（${T(me.level_name)}）可用的模型范围，不影响你已创建的密钥。</p>
        </div>
      </details>`;
  }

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
  let ovData = null;
  try {
    const ov = await Api.call('/api/user.php?route=overview');
    ovData = ov;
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

  /* ---- 第7条两块新内容：先渲染，再画趋势图 ---- */
  /* 顺序有讲究：趋势图失败时下面有 return，若把这两块放在后面， */
  /* 一次图表接口异常会把「最近调用」也一起吞掉——它们的数据来源不同， */
  /* 不应该互相牵连。 */
  renderModelRank(ovData);
  renderRecent(ovData);

  if (!days.length) {
    chartEl.innerHTML = '<p class="mc-empty">趋势数据加载失败，请刷新重试</p>';
    return;
  }

  /* ---- 我最常用的模型（第7条） ---- */
  //
  // 用横向条形（MiniChart.hbars）而不是环形：用户要看的是「哪个最费」，
  // 条形按长度排序一眼可读，环形在 6 项时角度差异很难比。
  // 按 Token 排序而非次数：次数多但都是短请求的模型并不消耗额度。
  function renderModelRank(ov) {
    const el = document.getElementById('dx-my-models');
    if (!el) return;
    const list = Array.isArray(ov && ov.model_rank) ? ov.model_rank : [];
    if (!list.length) {
      el.innerHTML = '<p class="empty">近 7 天还没有模型调用记录</p>';
      return;
    }
    try {
      MiniChart.hbars({
        el,
        items: list.map(m => ({
          // 模型名来自请求参数（用户可自定义），属不可信内容，必须转义
          label: T(m.model),
          value: +m.tok || 0,
          sub: fmt(m.n) + ' 次',
          color: MiniChart.cssv('--teal', '#62c7d6'),
        })),
        fmt: MiniChart.num,
        emptyText: '近 7 天还没有模型调用记录',
      });
    } catch (e) {
      el.innerHTML = '<p class="empty">模型排行渲染失败</p>';
    }
  }

  /* ---- 最近调用（第7条） ---- */
  //
  // 只读展示，不做任何操作入口：用户想管理密钥去密钥页，想看完整日志去
  // 对应页面。这里的作用是「概览页一眼看到我刚才那次调用成不成、花了多少」。
  function renderRecent(ov) {
    const el = document.getElementById('dx-recent');
    if (!el) return;
    const list = Array.isArray(ov && ov.recent) ? ov.recent : [];
    if (!list.length) {
      el.innerHTML = '<p class="empty">还没有调用记录</p>';
      return;
    }
    el.innerHTML = '<div class="dx-rows">' + list.map(r => {
      // 时间只显示「时:分」，同一天内足够辨识；跨天记录在概览页不常见，
      // 真要精确到日期请去日志页。
      const tm = String(r.time || '').replace('T', ' ').slice(11, 16) || '—';
      return '<div class="dx-row">' +
        '<span class="dx-row-n">' + (r.ok ? '✓' : '✕') + '</span>' +
        '<span class="dx-row-l" title="' + T(r.model) + '">' + T(r.model || '未知模型') + '</span>' +
        '<span class="dx-row-v">' + MiniChart.num(r.tokens) + ' tok · ' + fmt(r.ms) + 'ms · ' + T(tm) + '</span>' +
      '</div>';
    }).join('') + '</div>';
  }

  // Token 维度只画一条线（2026-11-24 需求）。
  //
  // 原先画了四条（总 Token + 命中/未命中/输出三条拆线），图上线条互相压盖，
  // 反而看不出「我每天用了多少」这个主要问题。用户的诉求是：一条线画出去，
  // 在图里说明清楚它是什么就够了；拆解明细放在上方命中率卡片里呈现。
  //
  // 口径：总 = 输入（命中+未命中）+ 输出，= 后端 tokens 字段。
  const dims = {
    tok: {
      yFmt: MiniChart.num,
      series: [
        { name: '总 Token', color: MiniChart.cssv('--teal', '#62c7d6'), values: days.map(x => x.tok) },
      ],
      // 图内说明（2026-11-24）：单线图必须自己讲清这条线是什么，
      // 否则用户只看到一条波动曲线，不知道它代表总量还是某一项。
      note: '这条线是每天的总 Token = 输入（命中＋未命中）＋ 输出',
    },
    cost: {
      yFmt: v => '¥' + (+v).toFixed(2),
      series: [{ name: '消费金额', color: MiniChart.cssv('--amber', '#f0b45b'), values: days.map(x => x.cost) }],
      note: '这条线是每天的消费金额（按实际扣费统计）',
    },
    req: {
      yFmt: MiniChart.num,
      series: [{ name: '请求数', color: MiniChart.cssv('--ok', '#4fd69a'), values: days.map(x => x.req) }],
      note: '这条线是每天的请求次数',
    },
  };
  let dim = 'tok';
  function draw(emptyText) {
    try {
      const cfg = dims[dim];
      MiniChart.area({ el: chartEl, labels: days.map(x => x.label), series: cfg.series, yFmt: cfg.yFmt, height: 224, emptyText });
      legendEl.innerHTML = cfg.series
        .map(s => `<span class="dx-lg"><i style="background:${s.color}"></i>${s.name}</span>`).join('') +
        (cfg.note ? `<span class="dx-lg" style="opacity:.72;font-size:12px">${cfg.note}</span>` : '');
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
