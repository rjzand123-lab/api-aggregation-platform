/* ============================================================
   额度包明细渲染（共享）· relay-credit-pkg-list.js
   ------------------------------------------------------------
   为什么要有这个文件（2026-12-14）：
     额度包在四处出现——主表账号格悬停、积分列、点「明细」的账号块、
     编辑弹窗的账号行。原先每处各写一遍拼串逻辑，于是同一份数据三四种样子：
     有的是「名字 剩 X；名字 剩 Y」一行分号串（WB 二十多个包挤成一大坨），
     有的直接把 end_time 原样吐出来（带毫秒/时区），有的干脆只有个数字。

     管理员真正要判断的只有一件事：**哪个包快到期了、还剩多少**。
     所以这里统一定成「一个包一个 chip」，并按到期时间升序排——先到期先烧。

   口径（三处保持一致，改这里就全改）：
     · 显示开关与「隐藏已用完」来自渠道级偏好 credits_pkg_show / _hide_used
       （见 source-modal-credit-pkg.js），由调用方传 prefs 进来
     · 剩余 <= 0 的包标 usedUp，视觉上压暗并写明「已用完」
     · 到期时间只保留到「日」：额度包以天为单位过期，秒级精度是噪音

   依赖：App.esc（common.js）。不依赖任何页面模块，列表页与弹窗共用。
   ============================================================ */
'use strict';

window.RelayPkgList = (() => {
  const T = (typeof App !== 'undefined' && App.esc) ? App.esc : (s => String(s == null ? '' : s));

  /** 数字收敛：去掉浮点毛刺，保留至多两位小数（100.0000001 → 100） */
  function num(v) {
    if (v === null || v === undefined || v === '') return null;
    const n = Number(v);
    if (!Number.isFinite(n)) return null;
    return String(Math.round(n * 100) / 100);
  }

  /** 包是否已用完：剩余 <= 0。remain 缺失时按「未知」处理，不当成用完 */
  function isUsedUp(p) {
    const n = Number((p || {}).remain);
    return Number.isFinite(n) && n <= 0;
  }

  /** 到期时间 → 「12-31」（当年内）或「2027-01-14」（跨年必需）；额度包按天过期，秒无意义 */
  function endText(v) {
    const s = String(v == null ? '' : v).trim();
    if (!s) return '';
    const m = s.match(/^(\d{4})-(\d{2})-(\d{2})/);
    if (!m) return s; // 兼容上游改用别的格式时原样显示，不吞信息
    const now = new Date();
    const sameYear = Number(m[1]) === now.getFullYear();
    return sameYear ? m[2] + '-' + m[3] : m[1] + '-' + m[2] + '-' + m[3];
  }

  /** 单个包的文案片段：名称 / 剩余（含总额）/ 到期 */
  function parts(p) {
    const name = String((p || {}).name || '额度包');
    const left = num(p.remain);
    const cap = num(p.capacity);
    // 「剩 97.25 / 100」比「剩 97.25」信息量大：看得出这个包本来多大，
    // 剩余数字才有参照。只有容量与剩余相等时不重复（「剩 100 / 100」是废话）。
    let leftTxt;
    if (left === null) leftTxt = '剩 ?';
    else if (cap !== null && Number(cap) > Number(p.remain)) leftTxt = '剩 ' + left + ' / ' + cap;
    else leftTxt = '剩 ' + left;
    return { name, leftTxt, end: endText(p.end_time), used: isUsedUp(p) };
  }

  /** 逐条渲染成 chip 列表；opts: { limit（超出折叠「另有 N 个」）, empty（无包占位）} */
  function html(list, opts) {
    const o = opts || {};
    const pkgs = Array.isArray(list) ? list.filter(Boolean) : [];
    if (!pkgs.length) return o.empty ? '<span class="muted">无额度包明细</span>' : '';
    // 按到期时间升序：先到期的排在前面，这正是「接下来该烧哪个」的顺序。
    // 没写到期时间的排最后（它们不会过期，不构成紧迫性）。
    const sorted = pkgs.slice().sort((a, b) => {
      const ea = String(a.end_time || '');
      const eb = String(b.end_time || '');
      if (!ea) return 1;
      if (!eb) return -1;
      return ea < eb ? -1 : (ea > eb ? 1 : 0);
    });
    const cap = Number(o.limit) > 0 ? Number(o.limit) : sorted.length;
    const shown = sorted.slice(0, cap);
    const rest = sorted.length - shown.length;
    const chips = shown.map(p => {
      const f = parts(p);
      // 已用完用 data-used 标记而不是内联 style：颜色归 CSS 管，深浅主题各一套
      return '<span class="rpk' + (f.used ? ' is-used' : '') + '"'
        + (p.inactive ? ' data-inactive="1" title="该额度包尚未生效"' : '')
        + '>'
        + '<b class="rpk-name">' + T(f.name) + '</b>'
        + '<i class="rpk-left">' + T(f.leftTxt) + '</i>'
        + (f.end ? '<em class="rpk-end" title="到期时间">' + T(f.end) + ' 到期</em>' : '')
        + '</span>';
    }).join('');
    return chips + (rest > 0 ? '<span class="rpk-more" title="还有 ' + rest + ' 个包，展开明细可见">另有 ' + rest + ' 个</span>' : '');
  }

  /** 纯文本版（悬停 title 用）；同样按到期排序、只留到日，保证与明细顺序一致 */
  function text(list, opts) {
    const o = opts || {};
    const pkgs = Array.isArray(list) ? list.filter(Boolean) : [];
    if (!pkgs.length) return '';
    const sorted = pkgs.slice().sort((a, b) => {
      const ea = String(a.end_time || '');
      const eb = String(b.end_time || '');
      if (!ea) return 1;
      if (!eb) return -1;
      return ea < eb ? -1 : (ea > eb ? 1 : 0);
    });
    const cap = Number(o.limit) > 0 ? Number(o.limit) : sorted.length;
    const lines = sorted.slice(0, cap).map(p => {
      const f = parts(p);
      return f.name + ' ' + f.leftTxt + (f.end ? '（' + f.end + ' 到期）' : '');
    });
    const rest = sorted.length - lines.length;
    if (rest > 0) lines.push('另有 ' + rest + ' 个');
    return lines.join('；');
  }

  /** 汇总用：未用完的包个数（「还剩几个包可用」） */
  function activeCount(list) {
    return (Array.isArray(list) ? list : []).filter(p => p && !isUsedUp(p)).length;
  }

  /** 到期时间 → 本地时间戳（毫秒）；只认 YYYY-MM-DD 开头，无法解析返回 null */
  function endMs(v) {
    const s = String(v == null ? '' : v).trim();
    const m = s.match(/^(\d{4})-(\d{2})-(\d{2})(?:[ T](\d{2}):(\d{2})(?::(\d{2}))?)?/);
    if (!m) return null;
    const d = new Date(Number(m[1]), Number(m[2]) - 1, Number(m[3]),
      Number(m[4] || 0), Number(m[5] || 0), Number(m[6] || 0));
    return isNaN(d.getTime()) ? null : d.getTime();
  }

  /** 距到期还有几天（向上取整；已过期或无法解析返回 null） */
  function daysLeft(p, nowMs) {
    const end = endMs((p || {}).end_time);
    if (end === null) return null;
    const now = nowMs === undefined ? Date.now() : Number(nowMs);
    const ms = end - now;
    return ms < 0 ? null : Math.ceil(ms / 86400000);
  }

  /** 未来 days 天内到期、且还没用完的包（已过期/已用完/未生效不算） */
  function expiring(list, days, nowMs) {
    const limit = Number(days) > 0 ? Number(days) : 7;
    const now = nowMs === undefined ? Date.now() : Number(nowMs);
    const upper = now + limit * 86400000;
    const out = (Array.isArray(list) ? list : []).filter(p => {
      if (!p || p.inactive || isUsedUp(p)) return false;
      const end = endMs(p.end_time);
      return end !== null && end >= now && end <= upper;
    });
    return out.sort((a, b) => (endMs(a.end_time) || 0) - (endMs(b.end_time) || 0));
  }

  return { html, text, parts, endText, isUsedUp, activeCount, num, endMs, daysLeft, expiring };
})();
