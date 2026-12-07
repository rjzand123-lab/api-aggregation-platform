/* ============================================================
   管理后台 · 贡献审核的渲染工具
   职责：把贡献申请列表、源评级列表渲染成表格 HTML。
   依赖：common.js（App.esc）
   使用：yqapi/contrib.html → admin-contrib-page.js
   安全：这里只渲染后端给的 key_mask（掩码），不接触任何明文密钥。
   ============================================================ */
'use strict';

const AdminContrib = (() => {
  const T = App.esc;

  /** 状态徽标 */
  function statusBadge(st, auto) {
    const map = {
      0: ['warn', '待审核'],
      1: ['ok', '已通过'],
      2: ['off', '已拒绝'],
    };
    const [cls, name] = map[+st] || ['off', '未知'];
    // 自动审核通过（程序实测通过）：单独标记，便于管理员区分责任来源
    const tag = (auto && +st === 1) ? ' <span class="badge mid sm">自动</span>' : '';
    return `<span class="badge ${cls}">${T(name)}</span>${tag}`;
  }

  /** 回报方案文案（需求：A=免费调用+小额包 / B=大额包） */
  function planText(p) {
    return +p === 1 ? 'B · 大额额度包' : 'A · 免费调用+小额包';
  }

  /** 贡献申请表格 */
  function contribTable(items, statusFilter) {
    const opts = [
      ['0', '待审核'],
      ['1', '已通过'],
      ['2', '已拒绝'],
      ['all', '全部'],
    ].map(([v, t]) => `<option value="${v}"${statusFilter === v ? ' selected' : ''}>${t}</option>`).join('');

    const rows = (items && items.length)
      ? items.map(it => {
        const acts = +it.status === 0
          ? `<button class="btn sm primary" data-cact="approve" data-id="${it.id}">通过</button>
             <button class="btn sm ghost" data-cact="reject" data-id="${it.id}" style="margin-left:6px;">拒绝</button>`
          : '<span class="muted">已处理</span>';
        return `
          <tr>
            <td class="mono">${it.id}</td>
            <td>${T(it.username || ('#' + it.user_id))}</td>
            <td class="mono" style="max-width:260px;word-break:break-all;">${T(it.base_url)}</td>
            <td>${T(it.protocol)}</td>
            <td class="mono">${T(it.key_mask)}</td>
            <td>${T(planText(it.reward_plan))}</td>
            <td>${+it.match_source_id > 0 ? '已有源 #' + it.match_source_id : '<span class="muted">新源</span>'}</td>
            <td>${statusBadge(it.status, it.auto)}</td>
            <td class="muted" style="max-width:200px;">${T(it.review_note || '—')}</td>
            <td class="muted">${T(it.created_at || '')}</td>
            <td>${acts}</td>
          </tr>`;
      }).join('')
      : '<tr><td colspan="11" class="empty">暂无贡献申请</td></tr>';

    return `
      <div class="card" style="margin-bottom:16px;">
        <div class="card-h"><div class="card-t">贡献申请</div></div>
        <p class="muted" style="font-size:var(--fs-1, 12px);line-height:1.7;margin-bottom:12px;">
          列表只显示密钥掩码。点「通过」时程序才解密并写入上游密钥表——这是自动建源的必然要求。
          只接受免费/限量渠道，按量付费渠道不可通过。
        </p>
        <div style="display:flex;gap:10px;align-items:flex-end;flex-wrap:wrap;margin-bottom:12px;">
          <div style="min-width:150px;"><label>状态筛选</label>
            <select id="ct-status">${opts}</select>
          </div>
        </div>
        <table>
          <tr><th>ID</th><th>用户</th><th>上游地址</th><th>协议</th><th>密钥</th><th>回报</th><th>匹配源</th><th>状态</th><th>备注</th><th>提交时间</th><th>操作</th></tr>
          <tbody>${rows}</tbody>
        </table>
      </div>`;
  }

  /** 源评级表格（2026-11-27 改为一键批量保存，见下方注释） */
  function ratingTable(items, levels) {
    const lvOpts = (lv) => (levels || ['S', 'A', 'B', 'C', 'D']).map(v =>
      `<option value="${v}"${String(lv) === v ? ' selected' : ''}>${v}</option>`).join('');

    const rows = (items && items.length)
      ? items.map(it => `
          <tr>
            <td class="mono">${it.source_id}</td>
            <td><b>${T(it.name || ('源 #' + it.source_id))}</b></td>
            <td class="mono muted" style="max-width:240px;word-break:break-all;">${T(it.base_url || '')}</td>
            <td><select id="rt-${it.source_id}" data-rt="${it.source_id}">${lvOpts(it.rating || 'C')}</select></td>
            <td><input type="text" id="rtn-${it.source_id}" data-rtn="${it.source_id}"
                  value="${T(it.note || '')}" placeholder="如：限流宽松、速度快" style="width:100%;"></td>
          </tr>`).join('')
      : '<tr><td colspan="5" class="empty">还没有源</td></tr>';

    // 为什么去掉每行的「保存」按钮（2026-11-27 需求）：
    // 管理员改 20 个源的评级要点 20 次，每次保存都会重拉列表 + 整表重渲染，
    // 改到第 10 个时滚动位置和焦点全丢。现在全表共用一个「保存全部改动」，
    // 只有真正改动过的行才提交（由 admin-contrib-page.js 比对原始值）。
    return `
      <div class="card">
        <div class="card-h"><div class="card-t">源评级（决定贡献礼包档位）</div></div>
        <p class="muted" style="font-size:var(--fs-1, 12px);line-height:1.7;margin-bottom:12px;">
          S 最高、D 最低。评级越高，贡献者获得的额度包越多（S×2.0 / A×1.5 / B×1.2 / C×1.0 / D×0.6）。
          建议按上游的速度与限流宽松度评定。
        </p>
        <div style="display:flex;gap:10px;align-items:center;flex-wrap:wrap;margin-bottom:12px;">
          <button class="btn primary" type="button" id="rt-save-all">保存全部改动</button>
          <span class="hint" id="rt-dirty-tip" style="font-size:var(--fs-1, 12px);">改动会累计，改完点一次保存即可</span>
        </div>
        <table>
          <tr><th>源 ID</th><th>名称</th><th>上游地址</th><th>评级</th><th>说明</th></tr>
          <tbody>${rows}</tbody>
        </table>
      </div>`;
  }

  return { contribTable, ratingTable, statusBadge, planText };
})();