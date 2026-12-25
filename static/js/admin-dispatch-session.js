/* 管理端·调度与会话 /「会话绑定」与「请求日志」区块：条件查询与结果表展示。 */
'use strict';

window.DispatchSession = (() => {
  const R = window.DispatchRender;
  const T = App.esc;
  const BIND_FIELDS = [
    ['session_id', '会话 ID（填了查该会话全部历史）', 'text'],
    ['client_key_id', '密钥 ID', 'number'],
    ['channel_id', '渠道 ID', 'number'],
    ['is_active', '是否活跃', 'select'],
    ['limit', '返回条数（≤200）', 'number'],
  ];
  const LOG_FIELDS = [
    ['session_id', '会话 ID', 'text'],
    ['dispatch_decision_id', '调度决策 ID', 'number'],
    ['limit', '返回条数（≤200）', 'number'],
  ];
  const ACTIVE_OPTS = [['', '全部'], ['1', '活跃'], ['0', '已释放']];

  function resultHtml(d, emptyText, modeText) {
    const items = (d && d.items) || [];
    const total = d && d.total !== undefined ? d.total : items.length;
    const head = '<div class="hint" style="margin:0 0 8px;">'
      + (modeText ? '查询方式：' + T(modeText) + ' ｜ ' : '') + '共 ' + T(total) + ' 条</div>';
    return head + R.table(items, emptyText);
  }

  function bindParams() {
    const sid = R.val('sb-session_id');
    if (sid) return { session_id: sid };
    return R.collect('sb-', ['client_key_id', 'channel_id', 'is_active', 'limit']);
  }

  async function bindLoad() {
    const box = document.getElementById('sb-result');
    box.innerHTML = '<div class="loading">加载中…</div>';
    let d;
    try { d = await Api.call(R.url('dispatch_session_bindings', bindParams()), {}, true); }
    catch (e) {
      box.innerHTML = '<div class="empty">加载失败：' + T(e.message) + '</div>';
      AdminCommon.apiErr(e);
      return;
    }
    box.innerHTML = resultHtml(d, '没有匹配的会话绑定', d && d.mode === 'history' ? '该会话全部历史' : '按条件列表');
  }

  function mountBindings(host) {
    const fields = BIND_FIELDS.map(f => R.field('sb-', f[0], f[1], f[2], f[2] === 'select' ? ACTIVE_OPTS : null, f[1])).join('');
    host.innerHTML = '<div class="card">'
      + '<div class="mo-h3">会话绑定</div>'
      + '<p class="mo-desc">同一会话为了上下文连续，首次选中某个渠道后会尽量固定走同一渠道/账号，这里记录的就是这份绑定。'
      + '填<b>会话 ID</b> 查该会话的全部历史（含已释放与迁移记录）；不填则按密钥/渠道/活跃状态筛选当前绑定。</p>'
      + '<form id="sb-form" class="mo-filter">' + fields
      + '<button class="btn" type="submit">查询</button></form>'
      + '<div id="sb-result" style="margin-top:4px;"></div></div>';
    document.getElementById('sb-form').addEventListener('submit', ev => { ev.preventDefault(); bindLoad(); });
  }

  async function logLoad() {
    const box = document.getElementById('lg-result');
    const params = R.collect('lg-', ['session_id', 'dispatch_decision_id', 'limit']);
    if (!params.session_id && !params.dispatch_decision_id) {
      App.flash('请填写会话 ID 或调度决策 ID（两者至少填一个）', true);
      return;
    }
    box.innerHTML = '<div class="loading">加载中…</div>';
    let d;
    try { d = await Api.call(R.url('dispatch_logs', params), {}, true); }
    catch (e) {
      box.innerHTML = '<div class="empty">加载失败：' + T(e.message) + '</div>';
      AdminCommon.apiErr(e);
      return;
    }
    box.innerHTML = resultHtml(d, '没有匹配的请求日志', '');
  }

  function mountLogs(host) {
    const fields = LOG_FIELDS.map(f => R.field('lg-', f[0], f[1], f[2], null, f[1])).join('');
    host.innerHTML = '<div class="card">'
      + '<div class="mo-h3">请求日志</div>'
      + '<p class="mo-desc">按<b>会话 ID</b> 或<b>调度决策 ID</b> 查对应的请求记录（模型、状态码、耗时、首字耗时、输入/输出 tokens 等）。'
      + '两者至少填一个。</p>'
      + '<form id="lg-form" class="mo-filter">' + fields
      + '<button class="btn" type="submit">查询</button></form>'
      + '<div id="lg-result" style="margin-top:4px;"></div></div>';
    document.getElementById('lg-form').addEventListener('submit', ev => { ev.preventDefault(); logLoad(); });
  }

  return { mountBindings, mountLogs };
})();
