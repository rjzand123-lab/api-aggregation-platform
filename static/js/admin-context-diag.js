// 管理端 · 上下文诊断（yqapi/context-diag.html）：估算误差统计与单请求诊断（只读）
'use strict';

(async () => {
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');
  const T = App.esc;
  const $ = sel => view.querySelector(sel);
  const fmt = v => {
    if (v === undefined || v === null || v === '') return '—';
    const n = Number(v);
    if (!isFinite(n)) return String(v);
    return Number.isInteger(n) ? String(n) : n.toFixed(2);
  };
  const pct = v => {
    if (v === undefined || v === null || v === '') return '—';
    const n = Number(v);
    return isFinite(n) ? (n * 100).toFixed(2) + '%' : String(v);
  };
  const json = v => {
    if (v === undefined) return '—';
    const s = JSON.stringify(v, null, 2);
    return s === undefined ? '—' : s;
  };
  const errBox = msg => '<div class="alert err">' + T(msg || '查询失败') + '</div>';

  function renderStats(d) {
    const box = $('#cd-stats');
    if (!box) return;
    if (d && d.error) { box.innerHTML = errBox(d.error); return; }
    const r = d || {};
    const samples = Number(r.samples) || 0;
    let html = '';
    if (!samples) {
      html += '<div class="hint">' + T(r.note || '暂无样本') + '</div>';
    } else {
      html += '<div class="card" style="padding:12px;display:flex;gap:24px;flex-wrap:wrap;">'
        + '<div><b>样本数</b><br>' + samples + '</div>'
        + '<div><b>MAE</b><br>' + T(fmt(r.mae)) + '</div>'
        + '<div><b>平均误差率</b><br>' + T(pct(r.mean_error_rate)) + '</div>'
        + '<div><b>真实合计</b><br>' + T(fmt(r.real_sum)) + '</div>'
        + '<div><b>估算合计</b><br>' + T(fmt(r.est_sum)) + '</div>'
        + '</div>';
    }
    const by = r.by_estimator || {};
    const keys = Object.keys(by);
    if (keys.length) {
      const rows = keys.map(k => {
        const x = by[k] || {};
        return '<tr><td class="mono">' + T(k) + '</td><td>' + (Number(x.samples) || 0) + '</td>'
          + '<td>' + T(fmt(x.mae)) + '</td><td>' + T(pct(x.mean_error_rate)) + '</td>'
          + '<td>' + T(fmt(x.mean_signed_err)) + '</td><td>' + T(fmt(x.real_sum)) + '</td>'
          + '<td>' + T(fmt(x.est_sum)) + '</td></tr>';
      }).join('');
      html += '<table><tr><th>估算器</th><th>样本数</th><th>MAE</th><th>平均误差率</th><th>平均有符号误差</th><th>真实合计</th><th>估算合计</th></tr>' + rows + '</table>';
    }
    box.innerHTML = html;
  }

  async function loadStats() {
    const box = $('#cd-stats');
    if (box) box.innerHTML = '<div class="loading">加载中…</div>';
    let days = parseInt($('#cd-days').value, 10);
    if (!Number.isFinite(days)) days = 7;
    days = Math.min(90, Math.max(1, days));
    $('#cd-days').value = days;
    try {
      const d = await Api.call('/api/admin?route=context_diag_stats&days=' + days, {}, true);
      renderStats(d);
    } catch (e) {
      if (box) box.innerHTML = errBox((e && e.message) || '查询失败');
      AdminCommon.apiErr(e);
    }
  }

  function renderDetail(d) {
    const box = $('#cd-detail');
    if (!box) return;
    if (d && d.error) { box.innerHTML = errBox(d.error); return; }
    const v = d || {};
    const kv = [
      ['model', v.model],
      ['prompt_tokens', v.prompt_tokens],
      ['completion_tokens', v.completion_tokens],
      ['est_prompt_tokens', v.est_prompt_tokens],
      ['est_completion_tokens', v.est_completion_tokens],
      ['est_estimator_id', v.est_estimator_id],
      ['prompt_error', v.prompt_error],
      ['prompt_error_rate', pct(v.prompt_error_rate)],
      ['thinking_downgrade', v.thinking_downgrade],
      ['created_at', v.created_at],
    ];
    const rows = kv.map(([k, val]) => '<tr><th style="width:220px;">' + T(k) + '</th><td>'
      + (val === undefined || val === null || val === '' ? '—' : T(val)) + '</td></tr>').join('');
    const pre = (name, val) => '<div style="margin-top:12px;"><b>' + T(name) + '</b>'
      + '<pre style="white-space:pre-wrap;word-break:break-all;max-height:40vh;overflow:auto;margin:6px 0 0;">'
      + T(json(val)) + '</pre></div>';
    box.innerHTML = '<div class="card" style="padding:12px;"><table>' + rows + '</table></div>'
      + pre('thinking_spec', v.thinking_spec)
      + pre('context_trim', v.context_trim)
      + pre('context_budget', v.context_budget)
      + pre('raw_request', v.raw_request);
  }

  async function loadDetail() {
    const box = $('#cd-detail');
    const rid = ($('#cd-rid').value || '').trim();
    if (!rid) { if (box) box.innerHTML = errBox('请输入 request_id'); return; }
    if (box) box.innerHTML = '<div class="loading">加载中…</div>';
    const raw = $('#cd-raw').checked ? '&include_raw=1' : '';
    try {
      const d = await Api.call('/api/admin?route=context_diag_detail&request_id=' + encodeURIComponent(rid) + raw, {}, true);
      renderDetail(d);
    } catch (e) {
      if (box) box.innerHTML = errBox((e && e.message) || '查询失败');
      AdminCommon.apiErr(e);
    }
  }

  view.innerHTML = `
    <div class="view-head"><h2>上下文诊断</h2>
      <p class="hint" style="margin:4px 0 0;">估算误差统计与单请求诊断（只读）。</p>
    </div>
    <div class="card" style="padding:16px;margin-bottom:16px;">
      <b>估算误差统计</b>
      <div style="display:flex;gap:12px;flex-wrap:wrap;align-items:flex-end;margin-top:12px;">
        <div>
          <label class="hint" for="cd-days" style="display:block;margin-bottom:4px;">统计天数（1~90）</label>
          <input type="number" id="cd-days" min="1" max="90" step="1" value="7"
            style="width:110px;padding:7px 10px;border:1px solid var(--line,#2b3446);border-radius:6px;background:var(--panel,#11161f);color:inherit;">
        </div>
        <button class="btn primary" type="button" id="cd-stats-btn">查询</button>
      </div>
      <div id="cd-stats" style="margin-top:14px;"><div class="loading">加载中…</div></div>
    </div>
    <div class="card" style="padding:16px;">
      <b>单请求诊断</b>
      <div style="display:flex;gap:12px;flex-wrap:wrap;align-items:flex-end;margin-top:12px;">
        <div>
          <label class="hint" for="cd-rid" style="display:block;margin-bottom:4px;">request_id</label>
          <input type="text" id="cd-rid" placeholder="粘贴 request_id"
            style="width:320px;max-width:100%;padding:7px 10px;border:1px solid var(--line,#2b3446);border-radius:6px;background:var(--panel,#11161f);color:inherit;">
        </div>
        <label class="hint" style="display:flex;align-items:center;gap:6px;">
          <input type="checkbox" id="cd-raw">包含脱敏原文（include_raw）
        </label>
        <button class="btn primary" type="button" id="cd-detail-btn">查询</button>
      </div>
      <div id="cd-detail" style="margin-top:14px;"></div>
    </div>`;

  $('#cd-stats-btn').addEventListener('click', loadStats);
  $('#cd-detail-btn').addEventListener('click', loadDetail);
  loadStats();
})();
