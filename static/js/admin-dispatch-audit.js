/* 管理端·调度与会话 /「调度审计」区块：过滤表单、查询 dispatch_audit_list 并展示结果表。 */
'use strict';

window.DispatchAudit = (() => {
  const R = window.DispatchRender;
  const T = App.esc;
  const STRATEGIES = ['weighted', 'round_robin', 'least_concurrency', 'lowest_latency', 'success_rate', 'cost'];
  const FIELDS = [
    ['request_id', '请求 ID', 'text'],
    ['strategy', '策略', 'select'],
    ['session_id', '会话 ID', 'text'],
    ['public_model', '公开模型', 'text'],
    ['channel_id', '渠道 ID', 'number'],
    ['account_id', '账号 ID', 'number'],
    ['client_key_id', '密钥 ID', 'number'],
    ['from', '开始时间', 'datetime-local'],
    ['to', '结束时间', 'datetime-local'],
    ['limit', '条数上限', 'number'],
  ];
  const NAMES = FIELDS.map(f => f[0]);

  async function load() {
    const box = document.getElementById('ad-result');
    box.innerHTML = '<div class="loading">加载中…</div>';
    let d;
    try { d = await Api.call(R.url('dispatch_audit_list', R.collect('ad-', NAMES)), {}, true); }
    catch (e) {
      box.innerHTML = '<div class="empty">加载失败：' + T(e.message) + '</div>';
      AdminCommon.apiErr(e);
      return;
    }
    const items = (d && d.items) || [];
    const total = d && d.total !== undefined ? d.total : items.length;
    box.innerHTML = '<div class="hint" style="margin:0 0 6px;">共 ' + T(total) + ' 条</div>'
      + R.table(items, '没有匹配的调度决策');
  }

  function mount(host) {
    const opts = [['', '全部']].concat(STRATEGIES.map(s => [s, s]));
    const fields = FIELDS.map(f => R.field('ad-', f[0], f[1], f[2], f[2] === 'select' ? opts : null)).join('');
    host.innerHTML = '<div class="card"><h3>调度审计</h3>'
      + '<form id="ad-form" style="display:flex;gap:10px;align-items:flex-end;flex-wrap:wrap;">'
      + fields + '<button class="btn" type="submit">查询</button></form>'
      + '<div id="ad-result" style="margin-top:10px;"></div></div>';
    document.getElementById('ad-form').addEventListener('submit', ev => { ev.preventDefault(); load(); });
  }

  return { mount };
})();
