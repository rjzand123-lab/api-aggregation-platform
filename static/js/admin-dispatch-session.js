/* 管理端·调度与会话 /「会话绑定」与「请求日志」区块：条件查询与结果表展示。 */
'use strict';

window.DispatchSession = (() => {
  const R = window.DispatchRender;
  const T = App.esc;
  const BIND_FIELDS = [
    ['session_id', '会话 ID（填了查历史）', 'text'],
    ['client_key_id', '密钥 ID', 'number'],
    ['channel_id', '渠道 ID', 'number'],
    ['is_active', '是否活跃', 'select'],
    ['limit', '条数上限', 'number'],
  ];
  const LOG_FIELDS = [
    ['session_id', '会话 ID', 'text'],
    ['dispatch_decision_id', '调度决策 ID', 'number'],
    ['limit', '条数上限', 'number'],
  ];
  const ACTIVE_OPTS = [['', '全部'], ['1', '活跃'], ['0', '已释放']];

  function resultHtml(d, emptyText, modeText) {
    const items = (d && d.items) || [];
    const total = d && d.total !== undefined ? d.total : items.length;
    const head = '<div class="hint" style="margin:0 0 6px;">'
      + (modeText ? '模式：' + T(modeText) + ' ｜ ' : '') + '共 ' + T(total) + ' 条</div>';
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
    box.innerHTML = resultHtml(d, '没有匹配的会话绑定', d && d.mode === 'history' ? '会话历史' : '按条件列表');
  }

  function mountBindings(host) {
    const fields = BIND_FIELDS.map(f => R.field('sb-', f[0], f[1], f[2], f[2] === 'select' ? ACTIVE_OPTS : null)).join('');
    host.innerHTML = '<div class="card"><h3>会话绑定</h3>'
      + '<form id="sb-form" style="display:flex;gap:10px;align-items:flex-end;flex-wrap:wrap;">'
      + fields + '<button class="btn" type="submit">查询</button></form>'
      + '<div id="sb-result" style="margin-top:10px;"></div></div>';
    document.getElementById('sb-form').addEventListener('submit', ev => { ev.preventDefault(); bindLoad(); });
  }

  async function logLoad() {
    const box = document.getElementById('lg-result');
    const params = R.collect('lg-', ['session_id', 'dispatch_decision_id', 'limit']);
    if (!params.session_id && !params.dispatch_decision_id) {
      App.flash('请填写 session_id 或 dispatch_decision_id', true);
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
    const fields = LOG_FIELDS.map(f => R.field('lg-', f[0], f[1], f[2], null)).join('');
    host.innerHTML = '<div class="card"><h3>请求日志</h3>'
      + '<form id="lg-form" style="display:flex;gap:10px;align-items:flex-end;flex-wrap:wrap;">'
      + fields + '<button class="btn" type="submit">查询</button></form>'
      + '<div id="lg-result" style="margin-top:10px;"></div></div>';
    document.getElementById('lg-form').addEventListener('submit', ev => { ev.preventDefault(); logLoad(); });
  }

  return { mountBindings, mountLogs };
})();
