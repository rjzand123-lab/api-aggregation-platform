/* ============================================================
   管理后台 · 费率规则（admin/prices.html）— 分组渲染
   职责：把 price_list 的平铺规则按价格折叠成「价格表」，每组：
           · 表头行显示这组的单价（输入/输出/缓存 + 峰谷）
           · 模型折叠成一行可展开的标签，点「管理模型」进入勾选弹窗
   为什么折叠：同价模型可能有几十个，平铺成几十行没人看得下去，
   也没法「改一个价、整组生效」。
   依赖：admin-prices-groups.js（PriceGroups.build）、common.js（App.esc）
   ============================================================ */
'use strict';

window.PriceRender = (() => {
  const T = App.esc;

  /** 单价展示：元/百万 token，极小值保留有效小数 */
  function price(n) {
    const v = +n || 0;
    if (v === 0) return '0';
    if (v < 0.01) return v.toFixed(4);
    if (v < 1) return v.toFixed(3);
    if (v < 100) return v.toFixed(2).replace(/\.?0+$/, '');
    return v.toFixed(2);
  }

  /** 峰谷价一栏：三项都为 null 视为不分峰谷 */
  function offpeak(g) {
    if (g.input_price_offpeak === null && g.output_price_offpeak === null && g.cached_price_offpeak === null) {
      return '<span class="muted" title="该组不分峰谷，全天同价">不分峰谷</span>';
    }
    return '<span class="mono">' + price(g.input_price_offpeak) + ' / ' +
      price(g.output_price_offpeak) + ' / ' + price(g.cached_price_offpeak) + '</span>';
  }

  /** 价格摘要（只用作副标题/下拉补充信息，**不再当组名**） */
  function summary(g) {
    return '入 ' + price(g.input_price) + ' / 出 ' + price(g.output_price) +
      ' / 缓 ' + price(g.cached_price);
  }

  /**
   * 组名：用户给这个价格表起的名字，没有名字时退回一句可读的兜底。
   *
   * 为什么必须能命名（2026-11-22 用户反馈）：
   *   原来直接用「入 1 / 出 2 / 缓 0.1」当标题——两个价格完全相同的组
   *   名字就一模一样，用户根本分不清哪个对应哪个；弹窗标题
   *   「管理「入 1 / 出 2 / 缓 0.1」的模型」更是没法看。
   *   名字存在 remark 列（同组各行同一值），不新增表结构。
   */
  /** 名字最大长度：超过就不当成"名字"（老数据 remark 是整句说明） */
  const NAME_MAX = 24;

  function groupName(g) {
    const n = (g && g.name ? String(g.name).trim() : '');
    if (n && n.length <= NAME_MAX) return n;
    // 没命名时兜底必须**能把两个同范围、不同价的组区分开**，
    // 否则两个「未命名（全站）」还是一模一样，等于没解决问题。
    // 所以带上价格摘要作为标识。
    if (g) {
      return '未命名 · ' + summary(g);
    }
    return '未命名';
  }

  /**
   * 原始备注（老数据里 remark 存的是整句说明）。
   * 当它短到能当名字时不重复显示；长说明则作为副标题保留，
   * 信息不丢，但不会污染标题。
   */
  function groupNote(g) {
    const n = (g && g.name ? String(g.name).trim() : '');
    if (!n || n.length <= NAME_MAX) return '';
    return n;
  }

  /** 模型标签：组内模型可能很多，默认只显示前 N 个，其余折叠 */
  function modelTags(g, expanded) {
    const LIMIT = 8;
    const list = g.models;
    const show = expanded ? list : list.slice(0, LIMIT);
    const tags = show.map(m => {
      const isWild = m.model === '*';
      const label = isWild ? '＊（全部模型）' : m.model;
      const cls = isWild ? 'badge sm mid' : 'badge sm on';
      const title = isWild ? '通配规则：该范围内所有未单独配价的模型都按此价' : m.model;
      return '<span class="' + cls + ' pg-model" title="' + T(title) + '">' + T(label) + '</span>';
    }).join(' ');
    const more = (!expanded && list.length > LIMIT)
      ? ' <span class="pg-more" data-group="' + T(g.key) + '">＋' + (list.length - LIMIT) + ' 个</span>'
      : '';
    return tags + more;
  }

  /** 单组卡片：表头（价格）+ 模型区 */
  function groupCard(g, opts) {
    const expanded = !!(opts && opts.expanded);
    const srcLabel = g.source_id === null
      ? '<span class="badge on">全站默认</span>'
      : '<span class="badge mid">' + T(g.source_name || ('源#' + g.source_id)) + '</span>';
    const stateBadge = g.enabled
      ? '<span class="badge on">启用</span>'
      : '<span class="badge off">停用</span>';
    return `
      <div class="pg-card" data-key="${T(g.key)}">
        <div class="pg-head">
          <div class="pg-title">
            <div class="pg-name${g.name ? '' : ' pg-name-empty'}" title="价格表名称（点「改名」可修改）">${T(groupName(g))}</div>
            <div class="pg-scope">${srcLabel}${stateBadge}</div>
          </div>
          <div class="pg-price">
            <span class="pg-p"><b>${price(g.input_price)}</b><small>输入</small></span>
            <span class="pg-p"><b>${price(g.output_price)}</b><small>输出</small></span>
            <span class="pg-p"><b>${price(g.cached_price)}</b><small>缓存</small></span>
            <span class="pg-p pg-p-off"><b>${offpeak(g)}</b><small>空闲时段(入/出/缓)</small></span>
          </div>
          <div class="pg-actions">
            <span class="pg-count" title="本价格组包含的模型数">${g.models.length} 个模型</span>
            <button class="btn sm ghost" data-act="rename" data-key="${T(g.key)}">改名</button>
            <button class="btn sm ghost" data-act="manage" data-key="${T(g.key)}">管理模型</button>
            <button class="btn sm ghost" data-act="edit" data-key="${T(g.key)}">改价格</button>
            <button class="btn sm danger" data-act="delgroup" data-key="${T(g.key)}">删除整组</button>
          </div>
        </div>
        <div class="pg-models">${modelTags(g, expanded)}</div>
        ${groupNote(g) ? `<div class="pg-remark">${T(groupNote(g))}</div>` : ''}
      </div>`;
  }

  /** 整页：欠费拦截卡 + 价格组列表 */
  function page(groups, opts) {
    const expanded = (opts && opts.expandedKeys) || {};
    const totalModels = groups.reduce((s, g) => s + g.models.length, 0);
    return `
      <div class="card">
        <h3 style="margin:0 0 8px;">欠费拦截</h3>
        <p class="hint" style="margin:0 0 10px;">关闭时只记账不拦截（升级后默认，避免存量密钥因余额为 0 被拒）；开启后余额不足返回 402，密钥触顶返回 403。</p>
        <button class="btn ${opts.enforce ? 'danger' : 'ghost'}" id="enforce-btn">${opts.enforce ? '● 拦截已开启，点击关闭' : '○ 拦截已关闭，点击开启'}</button>
      </div>
      <div class="card">
        <div class="pg-toolbar">
          <span class="muted">共 ${groups.length} 个价格组 · ${totalModels} 条模型规则</span>
          <span class="hint" style="margin:0;">同价模型已折叠成一组；改价格即整组生效</span>
        </div>
        ${groups.length ? groups.map(g => groupCard(g, { expanded: !!expanded[g.key] })).join('')
          : '<p class="empty">还没有费率规则，所有调用都不计费</p>'}
      </div>`;
  }

  return { price, offpeak, summary, groupName, groupNote, groupCard, page, modelTags };
})();
