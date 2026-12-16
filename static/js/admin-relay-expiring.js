/* 反代渠道 · 7 天内到期额度包提醒（来源：管理端 API源列表的 accounts[].credits.packages）。 */
'use strict';

window.RelayExpiring = (() => {
  const T = App.esc;
  const DAYS = 7;

  /** 汇总某个源在 days 天内到期且未用完的额度包（带账号名） */
  function forSource(src, days, nowMs) {
    const limit = Number(days) > 0 ? Number(days) : DAYS;
    const now = nowMs === undefined ? Date.now() : Number(nowMs);
    const list = Array.isArray(src && src.accounts) ? src.accounts : [];
    const out = [];
    list.forEach(a => {
      const pkgs = (a && a.credits && a.credits.packages) || [];
      if (!Array.isArray(pkgs) || !pkgs.length) return;
      const hit = (window.RelayPkgList && RelayPkgList.expiring)
        ? RelayPkgList.expiring(pkgs, limit, now)
        : pkgs.filter(p => {
          const end = new Date(String(p.end_time || '').replace(' ', 'T')).getTime();
          const left = Number(p.remain);
          return Number.isFinite(end) && end >= now && end <= now + limit * 86400000
            && !(Number.isFinite(left) && left <= 0);
        });
      hit.forEach(p => out.push({ account: a, pkg: p }));
    });
    out.sort((x, y) => String(x.pkg.end_time || '').localeCompare(String(y.pkg.end_time || '')));
    return out;
  }

  function countForSource(src, days, nowMs) {
    return forSource(src, days, nowMs).length;
  }

  function allForSources(srcs, days, nowMs) {
    const out = [];
    (srcs || []).forEach(src => {
      forSource(src, days, nowMs).forEach(hit => out.push({ src, account: hit.account, pkg: hit.pkg }));
    });
    return out;
  }

  /** 明细弹窗：列出每条「渠道 / 账号 / 额度包 / 剩余 / 到期」 */
  function openModal(rows, title) {
    const list = Array.isArray(rows) ? rows : [];
    const T = App.esc;
    const fmtNum = v => {
      const n = Number(v);
      return Number.isFinite(n) ? String(Math.round(n * 100) / 100) : '?';
    };
    const accName = a => {
      if (typeof RelayAccName !== 'undefined' && RelayAccName.display) return RelayAccName.display(a);
      return String((a && a.account) || (a && a.account_key) || '—');
    };
    const pkgRow = r => {
      const p = r.pkg || {};
      const end = String(p.end_time || '');
      const dl = (window.RelayPkgList && RelayPkgList.daysLeft) ? RelayPkgList.daysLeft(p) : null;
      const left = fmtNum(p.remain);
      const cap = fmtNum(p.capacity);
      const remain = cap !== '?' && Number(p.capacity) > Number(p.remain) ? left + ' / ' + cap : left;
      return '<tr>'
        + '<td>' + T((r.src && r.src.name) || '—') + '</td>'
        + '<td>' + T(accName(r.account)) + '</td>'
        + '<td>' + T(String(p.name || '额度包')) + '</td>'
        + '<td class="mono">' + T(remain) + '</td>'
        + '<td class="mono">' + T(end) + '</td>'
        + '<td>' + (dl === null ? '—' : (dl <= 1 ? '24 小时内' : dl + ' 天后')) + '</td>'
        + '</tr>';
    };
    const html = '<div class="modal modal-wide"><h3>' + T(title || ('7 天内到期的额度包（' + list.length + ' 个）')) + '</h3>'
      + '<p class="modal-sub">只列出还没用完、尚未过期且 7 天内到期的额度包，按到期时间从近到远排列。</p>'
      + (list.length
        ? '<div style="overflow:auto;max-height:60vh;"><table><thead><tr><th>渠道</th><th>账号</th><th>额度包</th><th>剩余</th><th>到期时间</th><th>剩余天数</th></tr></thead><tbody>'
          + list.map(pkgRow).join('') + '</tbody></table></div>'
        : '<p class="empty">7 天内没有到期的额度包</p>')
      + '<div class="modal-actions"><button class="btn ghost" data-close>关闭</button></div></div>';
    if (typeof App !== 'undefined' && App.modal) App.modal(html);
  }

  return { forSource, countForSource, allForSources, openModal, DAYS };
})();
