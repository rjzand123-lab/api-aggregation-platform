/* 管理端·上下文诊断（嵌入日志页「上下文诊断」标签）：估算误差统计与单请求诊断（只读） */
'use strict';

window.AdminContextDiag = (() => {
  const T = App.esc;
  let root = null;
  let bound = false;
  const $ = sel => (root ? root.querySelector(sel) : null);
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

  function html() {
    return `
      <div id="cd-embed">
        <div class="view-head"><h2>上下文诊断</h2></div>
        <div class="mo-intro">
          <h3>这页是干什么的</h3>
          <p>排查「上下文窗口 / token 估算是否准确」的只读诊断页。系统在转发前会预估输入 tokens 与上下文是否超限，
          这里用真实返回的 tokens 对比估算值，并查看单个请求的思考、裁剪与预算记录。</p>
          <ul>
            <li><b>估算误差统计</b>：看最近若干天估算值与真实值的偏差。误差率长期偏高，说明估算器需要调参。</li>
            <li><b>单请求诊断</b>：粘贴一个请求 ID，查看该次请求的估算/真实 tokens、思考档位、上下文裁剪和预算明细。</li>
            <li>本页只读，不会修改任何数据；脱敏原文需要手动勾选才会返回。</li>
          </ul>
        </div>
        <div class="card">
          <div class="mo-h3">估算误差统计</div>
          <p class="mo-desc">按最近 N 天统计（1~90 天）。只有真实输入 tokens 与估算值同时大于 0 的请求才计入样本。</p>
          <div class="mo-filter">
            <div class="mo-f" style="flex:0 1 160px;">
              <label for="cd-days">统计天数（1~90）</label>
              <input type="number" id="cd-days" min="1" max="90" step="1" value="7">
            </div>
            <button class="btn primary" type="button" id="cd-stats-btn">查询</button>
          </div>
          <div id="cd-stats"><div class="loading">加载中…</div></div>
        </div>
        <div class="card">
          <div class="mo-h3">单请求诊断</div>
          <p class="mo-desc">请求 ID 可在「请求日志」或调度审计页面找到；勾选「包含脱敏原文」会额外返回脱敏后的请求体，数据量较大。</p>
          <div class="mo-filter">
            <div class="mo-f" style="flex:1 1 320px;">
              <label for="cd-rid">请求 ID（request_id）</label>
              <input type="text" id="cd-rid" placeholder="粘贴请求日志里的 request_id">
            </div>
            <div class="mo-f" style="flex:0 0 auto;justify-content:flex-end;">
              <label for="cd-raw" style="display:flex;align-items:center;gap:6px;min-height:36px;">
                <input type="checkbox" id="cd-raw"> 包含脱敏原文
              </label>
            </div>
            <button class="btn primary" type="button" id="cd-detail-btn">查询</button>
          </div>
          <div id="cd-detail"></div>
        </div>
      </div>`;
  }

  function statCard(num, label, note) {
    return '<div class="mo-stat"><div class="mo-stat-num">' + T(num) + '</div>'
      + '<div class="mo-stat-lbl">' + T(label) + '</div>'
      + (note ? '<div class="mo-stat-note">' + T(note) + '</div>' : '') + '</div>';
  }

  function renderStats(d) {
    const box = $('#cd-stats');
    if (!box) return;
    if (d && d.error) { box.innerHTML = errBox(d.error); return; }
    const r = d || {};
    const samples = Number(r.samples) || 0;
    let html = '';
    if (!samples) {
      html += '<div class="empty">' + T(r.note || '所选天数内暂无可用样本') + '</div>';
    } else {
      html += '<div class="mo-stats">'
        + statCard(samples, '样本数', '估算值与真实值都大于 0 的请求数')
        + statCard(fmt(r.mae), '平均绝对误差 MAE（tokens）', '估算输入 tokens 与真实值之差的平均绝对值')
        + statCard(pct(r.mean_error_rate), '平均误差率', '平均绝对误差 ÷ 真实输入合计')
        + statCard(fmt(r.real_sum), '真实合计（tokens）', '上游返回的真实输入 tokens 合计')
        + statCard(fmt(r.est_sum), '估算合计（tokens）', '系统预估的输入 tokens 合计')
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
      html += '<div class="mo-sec"><div class="mo-h3">按估算器拆分</div>'
        + '<p class="mo-desc">「估算器」是负责预估 tokens 的算法标识，按它分组可以看出哪种估算更准。</p>'
        + '<table><thead><tr><th>估算器</th><th>样本数</th><th>平均绝对误差 MAE</th>'
        + '<th>平均误差率</th><th>平均有符号误差</th><th>真实合计</th><th>估算合计</th></tr></thead>'
        + '<tbody>' + rows + '</tbody></table></div>';
    }
    box.innerHTML = html;
  }

  async function loadStats() {
    const box = $('#cd-stats');
    const daysEl = $('#cd-days');
    if (!daysEl) return;
    if (box) box.innerHTML = '<div class="loading">加载中…</div>';
    let days = parseInt(daysEl.value, 10);
    if (!Number.isFinite(days)) days = 7;
    days = Math.min(90, Math.max(1, days));
    daysEl.value = days;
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
      ['模型', v.model],
      ['真实输入 tokens（prompt_tokens）', v.prompt_tokens],
      ['真实输出 tokens（completion_tokens）', v.completion_tokens],
      ['估算输入 tokens（est_prompt_tokens）', v.est_prompt_tokens],
      ['估算输出 tokens（est_completion_tokens）', v.est_completion_tokens],
      ['估算器标识（est_estimator_id）', v.est_estimator_id],
      ['误差（估算 − 真实）', v.prompt_error],
      ['误差率', pct(v.prompt_error_rate)],
      ['是否触发思考降档（thinking_downgrade）', v.thinking_downgrade],
      ['请求时间', v.created_at],
    ];
    const rows = kv.map(([k, val]) => '<tr><th style="width:240px;">' + T(k) + '</th><td>'
      + (val === undefined || val === null || val === '' ? '—' : T(val)) + '</td></tr>').join('');
    const pre = (name, val) => '<div class="mo-block"><b>' + T(name) + '</b>'
      + '<pre class="mo-pre">' + T(json(val)) + '</pre></div>';
    box.innerHTML = '<div class="card" style="padding:16px;margin-top:14px;"><table>' + rows + '</table></div>'
      + pre('思考规格（thinking_spec）：本次请求的思考档位与预算', v.thinking_spec)
      + pre('上下文裁剪（context_trim）：是否有消息被裁掉', v.context_trim)
      + pre('上下文预算（context_budget）：窗口与 token 配额', v.context_budget)
      + pre('脱敏原文（raw_request）：勾选「包含脱敏原文」时才有', v.raw_request);
  }

  async function loadDetail() {
    const box = $('#cd-detail');
    const ridEl = $('#cd-rid');
    const rid = (ridEl ? ridEl.value : '').trim();
    if (!rid) { if (box) box.innerHTML = errBox('请先填写请求 ID（request_id）'); return; }
    if (box) box.innerHTML = '<div class="loading">加载中…</div>';
    const rawEl = $('#cd-raw');
    const raw = rawEl && rawEl.checked ? '&include_raw=1' : '';
    try {
      const d = await Api.call('/api/admin?route=context_diag_detail&request_id=' + encodeURIComponent(rid) + raw, {}, true);
      renderDetail(d);
    } catch (e) {
      if (box) box.innerHTML = errBox((e && e.message) || '查询失败');
      AdminCommon.apiErr(e);
    }
  }

  function mount(host) {
    if (!host) return;
    const embed = host.querySelector('#cd-embed');
    if (!embed) return;
    root = embed;
    if (!bound) {
      bound = true;
      const sb = embed.querySelector('#cd-stats-btn');
      const db = embed.querySelector('#cd-detail-btn');
      if (sb) sb.addEventListener('click', loadStats);
      if (db) db.addEventListener('click', loadDetail);
    }
    loadStats();
  }

  return { html, mount };
})();
