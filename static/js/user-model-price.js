/* ============================================================
   用户端 · 「模型价格」页（/user/model-price.html）

   需求（2026-11-27）：「移除文档中心的模型定价，然后模型定价在用户后台
   登录之后显示，根据其账号等级显示。显示的定价是启用了的模型」。

   为什么价格挪到登录后：
     跨档倍率（1.3/1.6/2.0）意味着同一个模型对不同等级用户是不同的钱。
     公开页只能给一个「原价」，用户还得自己乘——那是最容易被当成乱收费
     的做法。登录后能拿到等级，就能直接给出**他这一档实际要付的钱**。

   数据全部来自 /api/user?route=model_prices（后端按等级算好倍率），
   前端**不做任何乘法**：倍率规则只在后端 crosstier.go 一处维护，
   前端再算一遍必然漂移，且一旦算错就是「页面价与账单不一致」。

   界面要解释清楚「为什么这个数是这个数」，所以每个模型同时给出：
     实际单价（大字） / 原价 × 倍率（小字说明）

   依赖：common.js、api.js、user-common.js
   ============================================================ */
'use strict';

(async function () {
  const T = App.esc;
  const view = document.getElementById('app-view');

  let me = null;
  try {
    me = await UserCommon.getMe();
  } catch (e) {
    return; // 401 已由 api.js 跳转登录
  }
  UserCommon.bindLogout();
  const topUser = document.getElementById('top-user');
  if (topUser) topUser.textContent = me.nickname || me.username || '';

  let d = null;
  try {
    d = await Api.call('/api/user?route=model_prices', { method: 'GET' });
  } catch (e) {
    view.innerHTML = '<div class="card"><p class="hint">' +
      T(e && e.message ? e.message : '加载失败，请刷新重试') + '</p></div>';
    return;
  }

  const items = (d && d.items) || [];
  const factors = (d && d.factors) || [];
  const levelName = (d && d.level_name) || '—';
  const level = +((d && d.level) || 0);

  /* ---------- 价格格式化（与文档中心同口径：元/每百万 token） ---------- */
  function fmt(v) {
    if (v === null || v === undefined) return '—';
    const n = +v;
    if (n === 0) return '免费';
    if (n < 0.0001) return n.toFixed(6);
    if (n < 0.01) return n.toFixed(4);
    if (n < 1) return n.toFixed(3).replace(/\.?0+$/, '');
    if (n < 100) return n.toFixed(2).replace(/\.?0+$/, '');
    return n.toFixed(2);
  }

  /* ---------- 倍率表：解释「为什么我的价比原价高」 ---------- */
  const factorRows = factors.map(f => `
    <tr>
      <td>${+f.span === 0 ? '本档及以下' : '跨 ' + +f.span + ' 档'}</td>
      <td class="num"><b>${T(f.label)}</b></td>
      <td class="muted">${+f.span === 0
        ? '调用等级自带档位的模型，按原价计费'
        : '调用高出自己 ' + +f.span + ' 档的模型，按原价 × ' + (+f.factor) + ' 计费'}</td>
    </tr>`).join('');

  const factorCard = `
    <div class="card" style="padding:18px 20px;margin-bottom:16px;">
      <h2 style="margin:0 0 6px;">你的等级与跨档倍率</h2>
      <p class="hint" style="margin:0 0 14px;">
        当前等级：<b>${T(levelName)}</b>。
        任何等级都能调用任意档位的模型；<b>高出自己等级的档位按倍率加价</b>，
        与自己的档位平级或更低则按原价。反代渠道等同最高档。
      </p>
      <div class="table-scroll">
        <table>
          <thead><tr><th style="width:130px;">跨档情况</th><th class="num" style="width:100px;">倍率</th><th>说明</th></tr></thead>
          <tbody>${factorRows || '<tr><td colspan="3" class="empty">未取到倍率表</td></tr>'}</tbody>
        </table>
      </div>
    </div>`;

  /* ---------- 价格单元格：分时段两行（上高峰 / 下空闲） ---------- */
  function priceCell(peak, off, hasOffpeak) {
    if (!hasOffpeak) return '<td class="num">' + fmt(peak) + '</td>';
    const isFree = +off === 0;
    return '<td class="num">' +
      '<span class="p-hi">' + fmt(peak) + '</span>' +
      '<span class="p-lo' + (isFree ? ' free' : '') + '">' + fmt(off) + '</span>' +
      '</td>';
  }

  /* ---------- 模型行：实际价 + 「原价 × 倍率」说明 ---------- */
  function rowHtml(it) {
    const peak = it.peak || {};
    const off = it.offpeak || {};
    const base = it.base || {};
    const factor = +it.factor || 1;
    const hasOff = !!it.has_offpeak;

    // 倍率说明：只在真的跨档时显示，避免每行都挂一句无意义的 ×1
    const factorTag = factor > 1
      ? `<span class="badge mid sm" title="原价 × ${factor}">×${factor}</span>`
      : '';
    // 原价对照：让用户能自己核对「原价 × 倍率 = 我看到的价」
    const baseNote = factor > 1
      ? `<div class="mp-base">原价 ${fmt(base.input)} / ${fmt(base.cached)} / ${fmt(base.output)}</div>`
      : '';

    return `
      <tr>
        <td>
          <span class="doc-model-name">${T(it.model)}</span>
          <span class="badge mid sm">${T(it.tier_name || '')}</span>
          ${factorTag}
          ${baseNote}
        </td>
        ${priceCell(peak.input, off.input, hasOff)}
        ${priceCell(peak.cached, off.cached, hasOff)}
        ${priceCell(peak.output, off.output, hasOff)}
      </tr>`;
  }

  const rows = items.length
    ? items.map(rowHtml).join('')
    : '<tr><td colspan="4" class="empty">当前没有可售且已定价的模型</td></tr>';

  view.innerHTML = `
    <div class="view-head">
      <h2>模型价格</h2>
      <div style="display:flex;gap:8px;align-items:center;flex-wrap:wrap;">
        <span class="muted">共 ${items.length} 个模型 · 单价单位「元 / 每百万 token」</span>
      </div>
    </div>

    ${factorCard}

    <div class="card" style="padding:18px 20px;">
      <h2 style="margin:0 0 6px;">价格表</h2>
      <p class="hint" style="margin:0 0 14px;">
        表中单价<b>已按你的等级算好</b>，就是你实际要付的钱。
        每个单价分两行时：上为<b>高峰价</b>，下为<b>空闲价</b>；
        只有一个数表示该模型全天同价。
        高峰为北京时间工作日 9:00–12:00、14:00–18:00，其余时段与周末、法定节假日按空闲价。
      </p>
      <div class="table-scroll">
        <table>
          <thead>
            <tr>
              <th>模型</th>
              <th class="num">输入 · 未命中</th>
              <th class="num">输入 · 缓存命中</th>
              <th class="num">输出</th>
            </tr>
          </thead>
          <tbody>${rows}</tbody>
        </table>
      </div>
      <p class="hint" style="margin:14px 0 0;">
        只列出<b>既已定价、又确实可调用</b>的模型。
        同名模型若同时挂在多个档位，这里按<b>最高档</b>报价，保证页面价不低于实付价。
        用量可在「钱包」逐日查看，计费规则见
        <a class="inline" href="/user/docs.html#billing">计费说明</a>。
      </p>
    </div>`;

  void level;
})();
