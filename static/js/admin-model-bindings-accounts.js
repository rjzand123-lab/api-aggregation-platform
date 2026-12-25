/* 管理端·模型绑定·账号授权视图：按渠道查询账号行并展开 grants（accounts_bindings_list） */
'use strict';

window.ModelBindingsAccounts = (() => {
  const T = App.esc;
  let rows = [];
  let channelId = '';

  const numOrDash = v => (v === null || v === undefined || v === '') ? '—' : T(v);

  function html() {
    return `
      <div class="card mo-sec">
        <div class="mo-h3">账号授权视图</div>
        <p class="mo-desc">按渠道查看账号（密钥记录）及其「上游模型 → 公共模型」授权。账号密钥只显示标识，不含明文；
        点行尾「展开」查看该账号授权了哪些公共模型。</p>
        <form id="mb-acc-filter" class="mo-filter">
          <div class="mo-f" style="flex:0 1 180px;"><label>渠道 ID</label>
            <input type="number" id="mb-acc-channel" min="0" step="1" value="${T(channelId)}" placeholder="留空查全部"></div>
          <button class="btn" type="submit">查询</button>
          <button class="btn ghost" type="button" id="mb-acc-reset">重置</button>
        </form>
        <table>
          <thead><tr><th>账号编号</th><th>渠道 ID</th><th>渠道名</th><th>备注</th><th>状态</th><th>账号标识</th>
            <th>权重</th><th>最大并发</th><th>RPM 上限</th><th>TPM 上限</th><th>过期时间</th><th>状态原因</th><th>操作</th></tr></thead>
          <tbody id="mb-acc-rows"></tbody>
        </table>
      </div>`;
  }

  function fill() {
    const box = document.getElementById('mb-acc-rows');
    if (!box) return;
    if (!rows.length) { box.innerHTML = '<tr><td colspan="13" class="empty">暂无账号</td></tr>'; return; }
    box.innerHTML = rows.map((a, i) => {
      const grants = Array.isArray(a.grants) ? a.grants : [];
      const gHtml = grants.length ? grants.map(g =>
        '<div><span class="mono">' + T(g.upstream_model || '') + '</span> → '
        + (Array.isArray(g.public_models) && g.public_models.length
          ? g.public_models.map(m => '<span class="badge on sm">' + T(m) + '</span>').join(' ')
          : '<span class="hint">（未指定公共模型）</span>') + '</div>'
      ).join('') : '<span class="hint">无授权</span>';
      return '<tr><td>' + (+a.key_id) + '</td><td>' + (+a.channel_id) + '</td>'
        + '<td>' + T(a.channel_name || '—') + '</td><td>' + T(a.note || '—') + '</td>'
        + '<td>' + (a.enabled ? '<span class="badge ok sm">启用</span>' : '<span class="badge off sm">停用</span>') + '</td>'
        + '<td class="mono">' + T(a.account_key || '—') + '</td>'
        + '<td>' + numOrDash(a.weight) + '</td><td>' + numOrDash(a.max_concurrency) + '</td>'
        + '<td>' + numOrDash(a.rpm_limit) + '</td><td>' + numOrDash(a.tpm_limit) + '</td>'
        + '<td class="mono">' + T(a.expires_at || '—') + '</td><td>' + T(a.status_reason || '—') + '</td>'
        + '<td><button class="btn sm ghost" data-acc-toggle="' + i + '">展开</button></td></tr>'
        + '<tr data-acc-grants="' + i + '" style="display:none;"><td colspan="13"><b>授权明细（上游模型 → 公共模型）：</b> ' + gHtml + '</td></tr>';
    }).join('');
  }

  async function load() {
    const box = document.getElementById('mb-acc-rows');
    if (!box) return;
    box.innerHTML = '<tr><td colspan="13" class="loading">加载中…</td></tr>';
    const cid = Math.max(0, parseInt(channelId, 10) || 0);
    let d;
    try {
      d = await Api.call('/api/admin?route=accounts_bindings_list' + (cid > 0 ? '&channel_id=' + cid : ''), {}, true);
    } catch (e) {
      box.innerHTML = '<tr><td colspan="13" class="empty">加载失败：' + T(e.message) + '</td></tr>';
      return;
    }
    rows = d.accounts || [];
    fill();
  }

  function bind(root) {
    root.querySelector('#mb-acc-filter').addEventListener('submit', ev => {
      ev.preventDefault();
      channelId = root.querySelector('#mb-acc-channel').value.trim();
      load();
    });
    root.querySelector('#mb-acc-reset').addEventListener('click', () => {
      channelId = '';
      root.querySelector('#mb-acc-channel').value = '';
      load();
    });
    root.querySelector('#mb-acc-rows').addEventListener('click', ev => {
      const btn = ev.target.closest('[data-acc-toggle]');
      if (!btn) return;
      const det = root.querySelector('[data-acc-grants="' + btn.dataset.accToggle + '"]');
      if (!det) return;
      const open = det.style.display !== 'none';
      det.style.display = open ? 'none' : '';
      btn.textContent = open ? '展开' : '收起';
    });
  }

  return { html, bind, load };
})();
