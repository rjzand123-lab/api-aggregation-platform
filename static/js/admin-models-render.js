/* ============================================================
   管理后台 · 模型管理（admin/models.html）— 渲染层
   职责：模型表格行 / 渠道明细行 / 价格与标签单元格 / 空状态 / 翻页器
   依赖：common.js（App.esc / App.TIERS）；被 admin-models-20261109-3.js 调用
   说明：本文件只负责「拼 HTML 字符串」，所有动态文本一律经 App.esc 转义
   ============================================================ */
'use strict';

window.ModelsRender = (() => {
  const T = App.esc;
  const price = n => (+n || 0).toFixed(4);
  const tierName = t => (App.TIERS || [])[+t] || '';
  // 反代协议展示名（与 common/relay.php 的 relay_protocols() 同步）；
  // 未登记协议一律按普通渠道处理，与后端 relay_is_relay_protocol() 语义一致。
  const RELAY = { workbuddy: 'WorkBuddy' };
  const isRelay = p => Object.prototype.hasOwnProperty.call(RELAY, String(p || ''));

  /** 价格：专属价 → 源级价(×N) → 全站默认价 → 未定价，逐级降级显示 */
  function priceCell(it) {
    const p = it.price;
    if (p) {
      const cached = +p.cached_price > 0 ? ' · 缓 ¥' + price(p.cached_price) : '';
      return '<span class="mono">入 ¥' + price(p.input_price) + ' · 出 ¥' + price(p.output_price) + cached + '</span>';
    }
    const n = +it.source_price_count || 0;
    if (n > 0) {
      return '<span class="badge mid sm" title="该模型配置了 ' + n +
        ' 条源级专属价，实际按最终命中的 API 源计价">源级价 ×' + n + '</span>';
    }
    const d = it.price_default;
    if (d) {
      return '<span class="muted" title="未配专属价，按全站默认价计费">默认 ¥' + price(d.input_price) +
        ' / ¥' + price(d.output_price) + '</span>';
    }
    return '<span class="muted">未定价</span>';
  }

  /** 倍率：暂无倍率显示灰「—」；多源时取最小值，title 说明来源渠道数 */
  function multCell(it) {
    const m = it.multiplier;
    if (m === null || m === undefined || m === '') {
      return '<span class="muted" title="暂无倍率（在弹窗里点「获取模型列表（含倍率）」后保存可得）">—</span>';
    }
    const n = +it.multiplier_sources || 0;
    const tip = n > 1 ? '来自 ' + n + ' 个渠道的最小值' : '当前渠道倍率';
    return '<span class="mono" title="' + T(tip) + '">×' + T(+m) + '</span>';
  }

  /** 标签徽章：免费 / 编程参考分 / 自定义 tags（最多 4 个，超出以 +N 收口） */
  function tagsCell(it) {
    const out = [];
    if (+it.is_free) out.push('<span class="badge ok sm">免费</span>');
    if (+it.coding_ref > 0) {
      out.push('<span class="badge mid sm" title="编程能力参考分（0-100）">编程 ' + (+it.coding_ref) + '</span>');
    }
    // tags 兼容两种后端形态：数组，或逗号分隔字符串
    const raw = Array.isArray(it.tags) ? it.tags : (it.tags ? String(it.tags).split(',') : []);
    const list = raw.map(t => String(t).trim()).filter(Boolean);
    list.slice(0, 4).forEach(t => out.push('<span class="badge off sm">' + T(t) + '</span>'));
    if (list.length > 4) out.push('<span class="badge off sm">+' + (list.length - 4) + '</span>');
    return out.join(' ') || '<span class="muted">—</span>';
  }

  /** 状态开关（ui-components 规范：开=绿、关=灰；data-tg 存模型名供主文件提交） */
  function statusCell(it) {
    const on = +it.status ? 1 : 0;
    return '<label class="sw"><input type="checkbox" data-tg="' + T(it.model_name) + '"' + (on ? ' checked' : '') +
      '><span class="sw-track"><span class="sw-knob"></span></span>' +
      '<span class="sw-label">' + (on ? '可见' : '隐藏') + '</span></label>';
  }

  /** 渠道数：有渠道显示「启用/总数」可点开明细；无渠道显示警示徽章 */
  function chCell(it) {
    const total = +it.channel_count || 0;
    if (!total) return '<span class="badge warn sm">无渠道</span>';
    return '<button type="button" class="btn sm ghost" data-ch="1" title="点击展开渠道明细">' +
      (+it.enabled_channel_count || 0) + '/' + total + '</button>';
  }

  /** 渠道明细行：默认收起，紧跟主行，主行「渠道数」按钮切换显隐 */
  function channelRow(it) {
    const chs = Array.isArray(it.channels) ? it.channels : [];
    // 反代渠道：amber(warn) 徽章 + 「反代｜」前缀，与普通渠道一眼区分（沿用现有 badge 类）
    const body = chs.length
      ? chs.map(c => {
          const relay = isRelay(c.protocol);
          const cls = +c.enabled ? (relay ? 'warn' : 'on') : 'off';
          return '<span class="badge ' + cls + ' sm" title="' +
            (+c.enabled ? '启用' : '停用') + ' · ' + T(tierName(c.tier)) +
            (relay ? ' · 反代渠道 ' + T(RELAY[c.protocol] || c.protocol) : '') + '">' +
            (relay ? '反代｜' : '') + T(c.name) + '</span>';
        }).join(' ')
      : '<span class="muted">该模型未绑定任何 API 源渠道</span>';
    return '<tr style="display:none;"><td colspan="9" style="padding:8px 14px;">' +
      '<span class="hint" style="display:inline;margin-right:8px;">渠道明细：</span>' + body + '</td></tr>';
  }

  /** 主行：data-model 供编辑/开关定位；模型名等宽字体，点击打开编辑弹窗 */
  function row(it) {
    return '<tr data-model="' + T(it.model_name) + '">' +
      '<td><a href="#" class="mono link" data-edit="1" title="点击编辑">' + T(it.model_name) + '</a></td>' +
      '<td>' + (it.vendor ? T(it.vendor) : '<span class="muted">—</span>') + '</td>' +
      '<td>' + chCell(it) + '</td>' +
      '<td>' + priceCell(it) + '</td>' +
      '<td>' + multCell(it) + '</td>' +
      '<td>' + tagsCell(it) + '</td>' +
      '<td>' + (+it.req30 || 0).toLocaleString() + '</td>' +
      '<td>' + statusCell(it) + '</td>' +
      '<td><div class="row-actions"><button type="button" class="btn sm ghost" data-edit="1">编辑</button></div></td>' +
      '</tr>' + channelRow(it);
  }

  /** 空状态：有筛选条件 → 无匹配；全库为空 → 引导去 API源页勾选模型 */
  function empty(hasFilter) {
    if (hasFilter) return '<tr><td colspan="9" class="empty">没有符合条件的模型</td></tr>';
    return '<tr><td colspan="9" class="empty">还没有模型，去 API源页添加并在「从API获取模型列表」里勾选<br>' +
      '<a class="btn sm ghost" href="sources.html" style="margin-top:10px;">前往 API源</a></td></tr>';
  }

  /** 翻页器：沿用项目 .pager 规范（首页/上一页 + 页码 + 下一页，当前页加粗不可点） */
  function pager(page, pages) {
    if (!pages || pages <= 1) return '';
    const nums = [];
    for (let i = 1; i <= pages; i++) {
      // 只保留首尾与当前页 ±2，其余折叠为省略号
      if (i === 1 || i === pages || Math.abs(i - page) <= 2) nums.push(i);
      else if (nums[nums.length - 1] !== '…') nums.push('…');
    }
    const link = i => i === page
      ? '<b style="color:var(--amber);" aria-current="page">' + i + '</b>'
      : '<a href="#" data-pg="' + i + '">' + i + '</a>';
    return '第 ' + page + ' / ' + pages + ' 页' +
      (page > 1 ? ' <a href="#" data-pg="1">‹ 首页</a> <a href="#" data-pg="' + (page - 1) + '">上一页</a>' : '') +
      ' ' + nums.map(i => i === '…' ? '<span>…</span>' : link(i)).join(' ') +
      (page < pages ? ' <a href="#" data-pg="' + (page + 1) + '">下一页 ›</a>' : '');
  }

  /**
   * 前端「渠道类型」筛选：
   *   normal = 含普通渠道（至少一个非反代渠道）
   *   relay  = 仅反代渠道（有渠道且全部为反代渠道）
   * 空 type 原样返回；协议缺失按普通渠道处理。
   */
  function filterChannels(items, type) {
    if (!type) return items;
    return items.filter(it => {
      const chs = Array.isArray(it.channels) ? it.channels : [];
      const hasNormal = chs.some(c => !isRelay(c.protocol));
      return type === 'normal' ? hasNormal : (chs.length > 0 && !hasNormal);
    });
  }

  return { row, empty, pager, isRelay, filterChannels };
})();
