/* ============================================================
   管理后台 · 反代渠道自检（admin/relay.html）- 数据与交互
   ============================================================ */
'use strict';

(async () => {
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');
  let items = [];
  let network = { overseas: false, checked_at: 0 };
  const probing = {};       // 单条探测中的 id
  let busy = false;         // 「探测全部」串行期间为 true
  let progress = '';

  function render() {
    view.innerHTML = RelayRender.banner(network) +
      '<div class="view-head"><h2>反代渠道自检</h2>' +
      '<button type="button" class="btn primary" id="probe-all"' + (busy ? ' disabled' : '') + '>' +
      (busy ? '探测中…' : '探测全部') + '</button></div>' +
      RelayRender.table(items, probing, progress, busy);
    document.getElementById('probe-all').addEventListener('click', probeAll);
    view.querySelectorAll('[data-probe]').forEach(btn => {
      btn.addEventListener('click', () => probeOne(btn.dataset.probe));
    });
  }

  async function refresh() {
    const d = await Api.call('/api/admin.php?route=relay_status');
    items = Array.isArray(d.items) ? d.items : [];
    network = d.network || network;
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

  const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));

  async function probeOne(id) {
    if (!id || probing[id]) return;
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

  load();
})();
