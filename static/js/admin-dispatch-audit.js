/* 管理端·调度与会话 /「调度审计」区块：过滤表单、查询 dispatch_audit_list 并展示结果表。 */
'use strict';

window.DispatchAudit = (() => {
  const R = window.DispatchRender;
  const T = App.esc;
  const STRATEGIES = [
    ['weighted', 'weighted（加权随机）'], ['round_robin', 'round_robin（轮询）'],
    ['least_concurrency', 'least_concurrency（最小并发）'], ['lowest_latency', 'lowest_latency（最低延迟）'],
    ['success_rate', 'success_rate（成功率优先）'], ['cost', 'cost（成本最低）'],
  ];
  const FIELDS = [
    ['request_id', '请求 ID', 'text'],
    ['strategy', '调度策略', 'select'],
    ['session_id', '会话 ID', 'text'],
    ['public_model', '公共模型', 'text'],
    ['channel_id', '渠道 ID', 'number'],
    ['account_id', '账号 ID', 'number'],
    ['client_key_id', '密钥 ID', 'number'],
    ['from', '开始时间', 'datetime-local'],
    ['to', '结束时间', 'datetime-local'],
    ['limit', '返回条数（≤200）', 'number'],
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
    box.innerHTML = '<div class="hint" style="margin:0 0 8px;">共 ' + T(total) + ' 条调度决策（按编号倒序）</div>'
      + R.table(items, '没有匹配的调度决策');
  }

  function mount(host) {
    const opts = [['', '全部']].concat(STRATEGIES);
    const fields = FIELDS.map(f => R.field('ad-', f[0], f[1], f[2], f[2] === 'select' ? opts : null, f[1])).join('');
    host.innerHTML = '<div class="card">'
      + '<div class="mo-h3">调度审计</div>'
      + '<p class="mo-desc">记录每次请求为什么被分到某个渠道/账号：包含候选明细（各候选得分与权重）和排除原因。'
      + '可按请求 ID、会话、模型、渠道、时间等条件组合查询；留空表示不限。</p>'
      + '<form id="ad-form" class="mo-filter">' + fields
      + '<button class="btn" type="submit">查询</button></form>'
      + '<div id="ad-result" style="margin-top:4px;"></div></div>';
    document.getElementById('ad-form').addEventListener('submit', ev => { ev.preventDefault(); load(); });
  }

  return { mount };
})();
