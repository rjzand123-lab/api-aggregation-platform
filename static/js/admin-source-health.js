/* ============================================================
   管理后台 · 渠道检查弹窗（admin/sources.html）
   职责：只读展示源级冷却 + 每个账号的冷却原因/剩余时间。
   依赖：common.js（App.modal/App.esc/App.flash）、api.js、admin-common.js。
   ============================================================ */
'use strict';

const SourceHealth = (() => {
  const T = App.esc;

  const SOURCE_STATE = {
    ok: ['正常', 'on'],
    cooldown: ['冷却中', 'off'],
    all_unavailable: ['全账号不可用', 'off'],
    disabled: ['已停用', 'off'],
  };

  const KEY_STATE = {
    available: ['可用', '#3f9d6b'],
    disabled: ['已停用', '#8a8f98'],
    degraded: ['连续失败降级', '#c98a2e'],
    cooling: ['限流/凭据冷却', '#c98a2e'],
    quota: ['额度/余额耗尽', '#c0564c'],
    credit: ['积分用完', '#c0564c'],
  };

  /** 秒 → 可读时长（只保留最有意义的两级） */
  function fmtSec(sec) {
    sec = Math.max(0, Math.floor(+sec || 0));
    if (!sec) return '—';
    const d = Math.floor(sec / 86400);
    const h = Math.floor((sec % 86400) / 3600);
    const m = Math.floor((sec % 3600) / 60);
    const s = sec % 60;
    if (d) return d + ' 天 ' + h + ' 小时';
    if (h) return h + ' 小时 ' + m + ' 分';
    if (m) return m + ' 分 ' + s + ' 秒';
    return s + ' 秒';
  }

  function sourceState(d) {
    const s = (d.summary && d.summary.state) || 'ok';
    return SOURCE_STATE[s] || [s, 'off'];
  }

  function keyRow(k) {
    const st = KEY_STATE[k.state] || [k.state || '未知', '#8a8f98'];
    const credit = (k.credits_remain === null || k.credits_remain === undefined) ? '—' : k.credits_remain;
    const note = T(k.note || '') || '<span class="muted">未命名</span>';
    const checkin = +k.checkin_enabled ? ' · 自动签到' : '';
    const exp = +k.expires_at_ms > 0 ? new Date(+k.expires_at_ms).toLocaleString() : '未知';
    const refresh = k.has_refresh ? '可续期' : '无 refreshToken';
    const err = T(k.last_error || '—');
    return '<tr>' +
      '<td><b>' + note + '</b><br><span class="muted" style="font-size:var(--fs-1, 12px);">#' + (+k.id || 0) + checkin +
        ' · Token 过期 ' + T(exp) + ' · ' + T(refresh) + '</span></td>' +
      '<td style="color:' + st[1] + ';white-space:nowrap;">' + T(st[0]) + '</td>' +
      '<td style="white-space:nowrap;">' + fmtSec(k.remaining) + '</td>' +
      '<td style="white-space:nowrap;">' + T(k.last_used || '—') + '</td>' +
      '<td>' + (+k.consecutive_fail || 0) + '</td>' +
      '<td>' + T(String(credit)) + '</td>' +
      '<td style="max-width:240px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;">' + err + '</td>' +
      '</tr>';
  }

  function render(d) {
    const summary = d.summary || {};
    const cooldown = d.cooldown || {};
    const [stateText, stateClass] = sourceState(d);
    const rows = (d.keys || []).map(keyRow).join('');

    const bits = [];
    bits.push('<span class="badge ' + (stateClass === 'on' ? 'on' : 'off') + '">' + T(stateText) + '</span>');
    bits.push('<span class="badge">账号 ' + (+summary.available || 0) + '/' + (+summary.total || 0) + ' 可用</span>');
    if (summary.earliest_recovery) {
      bits.push('<span class="badge off">最早恢复 ' + fmtSec(summary.earliest_recovery) + '</span>');
    }
    if (cooldown.active && cooldown.reason) {
      bits.push('<span class="badge off">' + T(cooldown.reason) + '</span>');
    }
    if (cooldown.active && cooldown.until) {
      bits.push('<span class="muted" style="font-size:var(--fs-1, 12px);">解冻于 ' + T(cooldown.until) + '</span>');
    }

    const html = '<div class="modal">' +
      '<h3>渠道检查 · ' + T(d.name || '') + '</h3>' +
      '<p class="modal-sub">源 #' + (+d.id || 0) + ' · ' + T(d.protocol || '—') + '</p>' +
      '<div style="display:flex;gap:8px;flex-wrap:wrap;align-items:center;margin-bottom:12px;">' + bits.join('') + '</div>' +
      '<div style="max-height:52vh;overflow:auto;">' +
        '<table style="width:100%;font-size:var(--fs-1, 12px);margin:0;">' +
          '<thead><tr>' +
            '<th style="text-align:left;">账号</th>' +
            '<th style="text-align:left;">状态</th>' +
            '<th style="text-align:left;">剩余</th>' +
            '<th style="text-align:left;">最近使用</th>' +
            '<th style="text-align:left;">连续失败</th>' +
            '<th style="text-align:left;">积分</th>' +
            '<th style="text-align:left;">最近错误</th>' +
          '</tr></thead>' +
          '<tbody>' + (rows || '<tr><td colspan="7" class="empty">该源没有账号</td></tr>') + '</tbody>' +
        '</table>' +
      '</div>' +
      '<div class="modal-actions"><button class="btn ghost" data-close>关闭</button></div>' +
      '</div>';

    App.modal(html);
  }

  async function open(id) {
    try {
      const d = await Api.call('/api/admin.php?route=source_health&id=' + encodeURIComponent(id));
      render(d);
    } catch (e) {
      App.flash(e.message || '检查失败', true);
    }
  }

  return { open, render, fmtSec };
})();
