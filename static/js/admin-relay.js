/* ============================================================
   管理后台 · 反代渠道（admin/relay.html）- 数据与交互
   ① 已配置的反代渠道：新增/编辑（SourceModal）/启停/删除/测试
   ② 协议自检：单条探测与「探测全部」（缓存 5 分钟）
   依赖：common.js、api.js、admin-common.js、source-modal-*.js、admin-relay-render.js、admin-relay-accounts.js
   ============================================================ */
'use strict';

(async () => {
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');
  let sources = [];         // 反代渠道（具体源）
  let items = [];           // 协议自检行
  let network = { overseas: false, checked_at: 0 };
  const probing = {};       // 单条探测中的协议 id
  let busy = false;         // 「探测全部」串行期间为 true
  let progress = '';
  let probeOpen = false;    // 折叠面板展开状态，重渲染后保持

  function render() {
    view.innerHTML = RelayProbeRender.banner(network) +
      '<div class="view-head"><div><h2 style="margin:0;">反代渠道</h2>' +
      '<p class="hint" style="margin:3px 0 0;">借道官方客户端的反代账号：积分自动刷新并默认展示，签到每天在设定窗口内随机时刻执行。</p></div>' +
      '<button type="button" class="btn primary" id="relay-add">＋ 新增反代渠道</button></div>' +
      RelayRender.sourcesCard(sources) +
      RelayProbeRender.probeCard(items, probing, progress, busy);
    bind();
  }

  function bind() {
    const det = view.querySelector('details');
    if (det) {
      det.open = probeOpen;
      det.addEventListener('toggle', () => { probeOpen = det.open; });
    }
    document.getElementById('relay-add').addEventListener('click', () => openModal(null));
    const probeAllBtn = document.getElementById('probe-all');
    if (probeAllBtn) probeAllBtn.addEventListener('click', probeAll);
    view.querySelectorAll('[data-probe]').forEach(btn => {
      btn.addEventListener('click', () => probeOne(btn.dataset.probe));
    });
    view.querySelectorAll('.relay-status').forEach(b => {
      b.addEventListener('click', () => toggleSource(b.dataset.id));
    });
    view.querySelectorAll('[data-act]').forEach(btn => {
      btn.addEventListener('click', () => {
        const act = btn.dataset.act, id = btn.dataset.id;
        if (act === 'edit') editSource(id);
        else if (act === 'test') testSource(id);
        else if (act === 'health') SourceHealth.open(id);
        else if (act === 'refresh-all') RelayRefresh.open(id);
        else if (act === 'delete') deleteSource(id);
      });
    });
    view.querySelectorAll('.cell-fold').forEach(td => td.addEventListener('click', () => {
      td.classList.toggle('fold-open');
    }));
    // 明细行展开：默认 display:none，点主行切换。
    // 2026-11-26：入口从「只有模型数按钮」扩到账号列 / 积分列 / 模型数列
    // 三格（都带 data-ex），整格可点——管理员的直觉是「点账号看账号明细」。
    // closest('tr') 对 td/button 都成立，故选择器无需区分。
    view.querySelectorAll('[data-ex]').forEach(cell => cell.addEventListener('click', () => {
      const det = cell.closest('tr').nextElementSibling;
      if (det && det.hasAttribute('data-detail')) {
        det.style.display = det.style.display === 'none' ? '' : 'none';
      }
    }));
  }

  async function refresh() {
    const [d, s] = await Promise.all([
      Api.call('/api/admin.php?route=relay_status'),
      Api.call('/api/admin.php?route=relay_sources'),
    ]);
    items = Array.isArray(d.items) ? d.items : [];
    network = d.network || network;
    sources = Array.isArray(s.items) ? s.items : [];
  }

  async function load() {
    view.innerHTML = '<div class="loading">加载中…</div>';
    try {
      await refresh();
      render();
    } catch (e) {
      AdminCommon.apiErr(e);
    }
  }

  function openModal(src) {
    // 反代渠道专用弹窗（与普通接口源弹窗完全独立，见 source-modal-relayentry.js）
    SourceModalRelayEntry.open({ src, onSaved: () => load() });
  }

  /** 编辑需要完整源记录（含解密后的密钥与模型标签），沿用 sources 路由取单条 */
  async function editSource(id) {
    try {
      const d = await Api.call('/api/admin.php?route=sources');
      const src = (d.sources || []).find(x => String(x.id) === String(id));
      if (!src) { App.flash('该源不存在，可能已被删除', true); return load(); }
      openModal(src);
    } catch (e) { App.flash(e.message, true); }
  }

  function testSource(id) {
    Api.call('/api/admin.php?route=source_test', { method: 'POST', body: { id }, csrf: true })
      .then(d => {
        let msg = d.message || '连接正常';
        if (d.model) msg += '（模型 ' + d.model + ' · ' + (d.ms ?? 0) + 'ms）';
        App.flash(msg);
      })
      .catch(e => App.flash(e.message, true));
  }

  function toggleSource(id) {
    // 后端 source_toggle 按传入 status 写库，缺字段时 boolToIntVal 返回 0（永远停用），
    // 必须由前端按当前值取反后显式下发
    const cur = sources.find(s => String(s.id) === String(id)) || {};
    const next = +cur.status ? 0 : 1;
    Api.call('/api/admin.php?route=source_toggle', { method: 'POST', body: { id, status: next }, csrf: true })
      .then(() => { App.flash('已切换'); load(); })
      .catch(e => App.flash(e.message, true));
  }

  function deleteSource(id) {
    App.confirmDialog('确认删除该反代渠道？（其全部密钥一并删除，此操作不可恢复）', () => {
      Api.call('/api/admin.php?route=source_delete', { method: 'POST', body: { id }, csrf: true })
        .then(() => { App.flash('已删除'); load(); })
        .catch(e => App.flash(e.message, true));
    });
  }

  const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));

  async function probeOne(id) {
    if (!id || probing[id]) return;
    probeOpen = true;
    probing[id] = true;
    render();
    try {
      const r = await Api.call('/api/admin.php?route=relay_probe', {
        method: 'POST', body: { id: id }, csrf: true
      });
      items = items.map(it => it.id === id
        ? Object.assign({}, it, { probe: { state: r.state, http: r.http, ms: r.ms, checked_at: r.checked_at } })
        : it);
    } catch (e) {
      App.flash(e.message, true);
    }
    delete probing[id];
    render();
  }

  async function probeAll() {
    if (busy || !items.length) return;
    busy = true;
    probeOpen = true;
    let done = 0;
    for (const it of items) {
      progress = '正在探测 ' + (done + 1) + '/' + items.length + '：' + it.name + '（每条间隔 300ms）…';
      render();
      await probeOne(it.id);
      done++;
      progress = '已完成 ' + done + '/' + items.length + '，结果缓存 5 分钟。';
      render();
      if (done < items.length) await sleep(300);
    }
    try {
      await refresh(); // 重新取数，顺带刷新顶部「境外端点」判定
    } catch (e) { /* 保留本轮探测结果 */ }
    busy = false;
    progress = '全部探测完成（' + done + '/' + items.length + '），结果缓存 5 分钟。';
    render();
  }

  // 账号明细行的「保存签到窗口 / 刷新积分」用事件委托（重绘不丢事件）
  if (typeof RelayAccounts !== 'undefined') {
    RelayAccounts.bind(view, load);
  } else {
    console.error('[admin-relay] RelayAccounts 未加载，账号签到设置不可用；检查 admin-relay-accounts*.js');
  }

  load();
})();
