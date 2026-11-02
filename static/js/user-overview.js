/* ============================================================
   个人中心 · 概览（user/index.html）
   ============================================================ */
'use strict';

(async () => {
  let me;
  try { me = await UserCommon.getMe(); } catch (e) { return; }
  UserCommon.bindLogout();

  document.getElementById('top-user').textContent = me.username;
  const view = document.getElementById('app-view');
  const T = App.esc;
  const apiBase = location.protocol + '//' + location.host + '/v1';
  const apiRoot = location.protocol + '//' + location.host;
  const fmt = n => (n || 0).toLocaleString();

  /* 统计卡图标（纯线条内联 SVG，与侧边栏同风格） */
  const ICO = {
    key:   '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="8.5" cy="11.5" r="4"/><path d="M12 15.5L19 22M15.5 18.5l2-2"/></svg>',
    bolt:  '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M13 2L4 14h7l-1 8 9-12h-7l1-8z"/></svg>',
    check: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><path d="M4 12.5l5.5 5.5L20 6.5"/></svg>',
    x:     '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><path d="M5 5l14 14M19 5L5 19"/></svg>',
    wallet:'<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="6" width="18" height="13" rx="2.5"/><path d="M3 10.5h18"/><path d="M16 13.5h2"/></svg>',
  };
  const card = (cls, ico, num, label) =>
    '<div class="dash-card ' + cls + '"><div class="dash-ico">' + ico + '</div><div class="dash-num">' + num + '</div><div class="dash-label">' + label + '</div></div>';
  const money = n => '¥' + (+(n || 0)).toFixed(4);

  const locked = me.level < 2;
  const hr = me.today_hit_rate || 0;
  const rateI = hr >= 75
    ? '<i style="width:' + hr + '%"></i>'
    : '<i class="' + (hr >= 40 ? 'mid' : 'low') + '" style="width:' + hr + '%"></i>';
  const hour = new Date().getHours();
  const greet = hour < 6 ? '夜深了' : hour < 12 ? '上午好' : hour < 18 ? '下午好' : '晚上好';

  view.innerHTML = `
    <div class="dash-hero">
      <div>
        <div class="dash-hero-name">${T(me.username)}</div>
        <div class="dash-hero-sub">${greet}，这里是你的 API 使用概览</div>
      </div>
      <span class="badge ${locked ? 'warn' : 'ok'}">等级：${T(me.level_name)}</span>
    </div>
    <div class="dash-grid">
      ${card('', ICO.key, fmt(me.keys), '我的密钥')}
      ${card('teal', ICO.bolt, fmt(me.used_today), '今日请求')}
      ${card('green', ICO.check, fmt(me.today_cached), '今日缓存命中 Token')}
      ${card('red', ICO.x, fmt(me.today_uncached), '今日缓存未命中 Token')}
      ${card('teal', ICO.wallet, money(me.today_spent), '今日消费（元）')}
    </div>
    <div class="card">
      <div class="dash-rate-head">
        <h2>今日输入缓存命中率</h2>
        <span class="dash-rate-num${hr >= 40 ? '' : ' bad'}">${hr}%</span>
      </div>
      ${rateI}
      <div class="dash-rate-foot">
        <span>命中 ${fmt(me.today_cached)} / 输入 ${fmt((me.today_cached || 0) + (me.today_uncached || 0))}</span>
        <span class="mono">按今日请求的输入 Token 计算</span>
      </div>
    </div>
    <div class="notice ${locked ? 'err' : 'ok'}">
      ${locked
        ? '⚠️ 当前等级 <b>' + T(me.level_name) + '</b>：只能创建 ' + App.KEY_TYPES.slice(0, me.level + 1).join(' / ') + ' 密钥。更高类型需管理员提升等级。'
        : '✅ 最高等级：可创建 免费 / 中等 / 高级 / 通用 密钥；「通用」密钥可调用免费/中等/高级档位模型。'}
    </div>
    <div class="card">
      <h2>快速指引<a class="btn sm ghost" href="/user/guide.html">完整接入指南 →</a></h2>
      <p class="muted">调用 AI 就是调用接口：工具里填一个 <code>Base URL</code> + 一个密钥，模型名必须带档位前缀（如 <code>free/glm-4.7-flash</code>），可用清单看 <code>/v1/models</code>。</p>
      <p class="muted"><b>情况一：工具自带「接口类型/协议」选项</b>（Cherry Studio、OpenWebUI 等多数组件都有）→ 在选项里选对协议，再填对应地址：</p>
      <p class="muted">· 选 <b>OpenAI 兼容</b> → Base URL 填 <code id="qb-api">${T(apiBase)}</code><button type="button" class="btn sm ghost" id="qb-copy">复制</button>，密钥放 <code>Authorization: Bearer</code> 头。</p>
      <p class="muted">· 选 <b>Anthropic</b> → Base URL 填 <code id="qb-root">${T(apiRoot)}</code><button type="button" class="btn sm ghost" id="qb-root-copy">复制</button>（<b>不带 <code>/v1</code></b>），密钥放 <code>x-api-key</code> 头。</p>
      <p class="muted"><b>情况二：工具没有协议选项</b>，只有一个地址框且不会自动拼路径 → 填<b>完整接口地址</b>（含具体接口路径整串）：</p>
      <p class="muted">· OpenAI 格式填 <code id="qb-chat">${T(apiBase)}/chat/completions</code><button type="button" class="btn sm ghost" id="qb-chat-copy">复制</button>，密钥放 <code>Authorization: Bearer</code> 头。</p>
      <p class="muted">· Anthropic 格式填 <code id="qb-msg">${T(apiBase)}/messages</code><button type="button" class="btn sm ghost" id="qb-msg-copy">复制</button>，密钥放 <code>x-api-key</code> 头。</p>
      <p class="muted">余额接口（DeepSeek 兼容）：<code id="qb-bal">${T(apiBase)}/user/balance</code><button type="button" class="btn sm ghost" id="qb-bal-copy">复制</button>，Bearer 密钥 GET 即返回钱包余额，挂件/客户端定时轮询即可。</p>
    </div>
  `;
  document.getElementById('qb-copy').addEventListener('click', () => App.copyText(apiBase));
  document.getElementById('qb-root-copy').addEventListener('click', () => { App.copyText(apiRoot); App.flash('已复制 Anthropic Base URL'); });
  document.getElementById('qb-chat-copy').addEventListener('click', () => { App.copyText(apiBase + '/chat/completions'); App.flash('已复制 OpenAI 完整地址'); });
  document.getElementById('qb-msg-copy').addEventListener('click', () => { App.copyText(apiBase + '/messages'); App.flash('已复制 Anthropic 完整地址'); });
  document.getElementById('qb-bal-copy').addEventListener('click', () => { App.copyText(apiBase + '/user/balance'); App.flash('已复制余额接口'); });
})();