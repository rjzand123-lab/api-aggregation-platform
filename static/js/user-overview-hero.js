/* ============================================================
   个人中心 · 概览 / 页面骨架（hero + KPI 卡 + 图表容器 + 快速指引）
   ------------------------------------------------------------
   本文件从 user-overview.js 拆出（原文件 414 行 > 200 行硬上限）。
   拆分结果（加载顺序即下列顺序）：
     user-overview-cards.js   余额预警条 + 额外额度卡片
     user-overview-hero.js    页面骨架 HTML 与 KPI 小工具（本文件）
     user-overview-panels.js  模型用量排行 + 最近调用明细
     user-overview-chart.js   近 7 天趋势图（维度切换 + 主题重绘）
     user-overview.js         入口：取数、组装、绑定
   依赖：common.js（App.esc / App.KEY_TYPES）、chart.js（MiniChart）
   ============================================================ */
'use strict';

window.OverviewHero = (function () {

  /** 千分位数字 */
  const fmt = n => (+n || 0).toLocaleString();
  /** 金额（4 位小数，与后端扣费精度一致） */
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

  /**
   * 生成整页骨架 HTML。
   * @param {object} c 上下文（由 user-overview.js 组装）
   *   {me, selfUse, T, hr, hitTok, uncachedTok, outTok, locked, lockReason, greet, apiBase, apiRoot}
   */
  function html(c) {
    const { me, selfUse, T, hr, hitTok, uncachedTok, outTok, unreportedTok, unreportedMiss, reportedPrompt, reportedHr, locked, lockReason, greet, apiBase, apiRoot } = c;
    // 有「不上报缓存」的输入时，主数字用可统计范围的命中率：
    // 总命中率会把这部分一律当未命中，数字失真（实测 50% vs 98%）。
    // 总口径仍保留在脚注里，两个数都能对账。
    const hasUnreported = +unreportedTok > 0;
    // 有可统计输入时才计算「剔除后命中率」；如果今天所有输入都来自
    // 不上报缓存的渠道，分母为 0，必须显示「无法统计」而不是 0%。
    const canReport = hasUnreported && +reportedPrompt > 0;
    const shownHr = canReport ? reportedHr : hr;
    const hrLabel = hasUnreported ? (canReport ? '缓存命中率 · 可统计部分' : '缓存命中率 · 暂无数据') : '缓存命中率';
    const hrValue = canReport ? shownHr + '%' : (hasUnreported ? '—' : shownHr + '%');
    const hrCls = !canReport && hasUnreported ? '' : (shownHr >= 75 ? 'ok' : shownHr >= 40 ? '' : 'bad');
    return `
    <div class="dx-hero">
      <div class="dx-hero-main">
        <div class="dx-hero-t">${T(me.username)}${selfUse ? '' : `<span class="badge ${locked ? 'warn' : 'ok'}">${T(me.level_name)}</span>`}</div>
        <div class="dx-hero-s">${greet}，这里是你的 API 使用概览</div>
        ${loginLine(me, T)}
      </div>
      <div class="dx-hero-side">
        ${selfUse ? '' : `<span class="dx-chip">余额 <b>${money(me.balance)}</b></span>
        <span class="dx-chip">今日消费 <b>${money(me.today_spent)}</b></span>`}
      </div>
    </div>
    ${loginWarn(me, T)}
    <div class="dx-kpis">
      ${kpi('', ICO.key, '我的密钥', fmt(me.keys), '可在「密钥」页管理')}
      ${kpi('teal', ICO.bolt, '今日请求', fmt(me.used_today), '网关已处理次数')}
      ${/* 总 Token 卡片只显示总数（2026-11-24）：分项已挪到右侧命中率卡片， */
        /* 这里再重复一遍「输入/输出」就与那张卡片内容重叠，属于冗余。 */ ''}
      ${/* 一个口径就够（2026-12-07 定稿）：额度就是输入+输出总数，
           缓存命中不打折，所以这个数可以直接与额度包剩余量对账。
           曾经这里还挂一个「计费 token」脚注，那是旧口径下的 5-6 倍差
           造成的「额度 1000 万却用了 2700 万」假象，已合并。 */ ''}
      ${kpi('teal', ICO.tok, '今日总 Token', MiniChart.num(me.today_tokens),
        '输入+输出 · 与额度同一口径')}
      ${selfUse ? '' : kpi('', ICO.wallet, '今日消费', money(me.today_spent), '按实际扣费统计')}
      ${/* 命中率卡片：大字命中率，下面三项 token 明细。 */
        /* 卡片宽度有限，用「命中 / 未命中 / 输出」三个短标签； */
        /* 命中与未命中本身就是输入的两部分，加「输入·」前缀是重复信息。 */
        /* 每项包一个 span，靠 .dx-kpi-f 的 flex-wrap 自动换行而不是溢出。 */ ''}
      ${kpi(hrCls, ICO.cache, hrLabel, hrValue,
        `<span>命中 <b>${MiniChart.num(hitTok)}</b></span>` +
        `<span>未命中 <b>${MiniChart.num(uncachedTok)}</b></span>` +
        `<span>输出 <b>${MiniChart.num(outTok)}</b></span>`)}
    </div>
    ${hasUnreported ? `
    <p class="dx-cache-note" style="margin:-4px 0 14px;font-size:var(--fs-1,12px);color:var(--ink-faint);line-height:1.7">
      ${canReport
        ? `未命中中有 <b>${MiniChart.num(unreportedMiss)}</b> 输入 Token 来自不提供缓存明细的接入方式，
           无法判断是否真的命中；剔除这部分后，可统计渠道的命中率为 <b>${reportedHr}%</b>
           （按 ${MiniChart.num(reportedPrompt)} 输入 Token 计算）。
           全部输入合在一起的原始口径为 <b>${hr}%</b>，该数值会把这部分一律算作未命中。`
        : `今日输入全部来自不提供缓存明细的接入方式（共 <b>${MiniChart.num(unreportedTok)}</b> Token），
           因此无法计算真实缓存命中率；上方的「未命中」只是统计口径，不代表这些请求真的没有命中缓存。`}
      以上均不影响额度扣减：输入与输出仍按实际 Token 全额计入。
    </p>` : ''}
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
    ${OverviewCards.extraCard(me.extra, c)}
    ${/* 余额预警（第7条）：只在「能算出天数且余额偏低」时提示， */
      /* 余额充足时不必占版面——天天挂着一条绿色提示反而变成噪音。 */ ''}
    ${OverviewCards.balanceWarn(me, c)}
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
        ? '该账号的 API 权限已暂停，暂时无法调用。'
          + (lockReason ? '原因：' + T(lockReason) + '。' : '')
          + '如认为是误判，请在「工单」中提交申诉，管理员核实后恢复。'
        : `✅ 可创建 <b>${T(me.key_tier_name || '初级')}</b> 及以下档位的密钥；调用更高档位的模型会按跨档倍率加价，买对应档位的额度包可解锁。`}
    </div>
    ${guide(T, apiBase, apiRoot)}
  `;
  }

  /**
   * 登录来源行（2026-12-11）
   *
   * 放在用户名下面而不是单独一块卡片：它是一句「事实陈述」，不是可操作
   * 内容，占一整块卡片会把 KPI 挤下去。格式刻意写成「本次 / 上次」两段，
   * 因为**只有对比才有意义**——单独一个 IP 用户无从判断是否异常。
   *
   * 老后端没有这些字段时整行不渲染（返回空串），不会出现「登录 IP：」后面
   * 跟着空白这种半截状态。
   */
  function loginLine(me, T) {
    if (!me.last_login_ip) return '';
    const at = me.last_login_at ? ' · ' + T(String(me.last_login_at).slice(0, 19)) : '';
    const prev = me.prev_login_ip
      ? `（上次 <span class="mono">${T(me.prev_login_ip)}</span>）`
      : '';
    return `<div class="dx-hero-s" style="margin-top:4px;font-size:var(--fs-1,12px)">` +
      `登录 IP：<span class="mono">${T(me.last_login_ip)}</span>${prev}${at}</div>`;
  }

  /**
   * 异地登录提醒（2026-12-11）
   *
   * 判据由后端下发（me.login_ip_changed），前端不自己比较两个 IP：
   * 判空口径（首次登录不提示）只应该有一处实现。
   *
   * 用 notice err 而不是静默展示：这条提示的全部价值就是「让他注意到」。
   * 文案给出可执行的下一步（改密码），否则用户看完只会焦虑。
   */
  function loginWarn(me, T) {
    if (!me.login_ip_changed) return '';
    return `<div class="notice err" style="margin-top:14px;">
      <b>这次登录换了一个网段。</b>
      本次 <span class="mono">${T(me.last_login_ip)}</span>，上次 <span class="mono">${T(me.prev_login_ip)}</span>。
      同一个网段内换地址（比如家里宽带重连、手机切基站）不算换地方，不会提示；
      这条提示只在跨网段登录时出现。如果这次不是你，请立即修改密码并检查密钥是否泄露。
    </div>`;
  }

  /** 快速指引折叠区（接入地址与复制按钮） */
  function guide(T, apiBase, apiRoot) {
    return `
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
        <p>额度包接口（本站扩展）：<code id="qb-quota">${T(apiBase)}/user/quota</code><button type="button" class="btn sm ghost" id="qb-quota-copy">复制</button>，Bearer 密钥 GET 即返回额外额度：合计剩余 token、共几份、每份的档位与到期时间。只读，可反复轮询。</p>
      </div>
    </details>`;
  }

  return { fmt, money, html };
})();
