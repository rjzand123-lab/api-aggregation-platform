/* ============================================================
   管理后台 · API源 · 协议自检面板（admin-sources-probe.js）

   2026-12-07 渠道合并时从反代渠道页迁来。需求方选择：「折叠面板放在
   API源 页底部，默认收起，不干扰主表」。

   职责：拉 relay_status（协议自检行 + 网络状态）→ 渲染折叠面板 →
        单条探测 / 探测全部。数据与渲染细节全部复用反代渠道页的既有模块：
          RelayProbeRender（banner / probeCard，纯渲染）
          Api.call（route=relay_probe / relay_status）
        本文件只负责「挂到哪、什么时候重新拉」，不重写渲染。

   为什么单独成文件：admin-sources.js 已经 200 行左右，再塞探测逻辑
   （缓存、串行探测、进度文案）必然超 240 死线；而探测与「列表渲染」
   是两件完全不相干的事，拆开正好。

   依赖：App.esc、api.js、admin-common.js、admin-relay-probe-render.js
   ============================================================ */
'use strict';

const AdminSourcesProbe = (() => {
  const PROBE_GAP_MS = 300; // 每条探测之间的间隔，避免连续打上游被风控

  let items = [];
  let network = { overseas: false, checked_at: 0 };
  let probing = {};
  let busy = false;
  let progress = '';
  let probeOpen = false; // 折叠状态在重渲染后保持

  const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));

  /**
   * 挂载到指定容器
   * @param {Element} slot   容器（页面底部占位）
   * @param {Function} reload 探测后需要刷新源列表时的回调
   */
  function mount(slot, reload) {
    if (!slot || typeof RelayProbeRender === 'undefined') return;
    // 先占位再拉数据：网络慢时面板不会凭空晚一步出现
    slot.innerHTML = '<div class="loading">协议自检加载中…</div>';
    refresh().then(() => render(slot, reload)).catch(() => {
      // 自检失败不该影响主列表：只把这块降级成一行说明
      slot.innerHTML = '<div class="card"><p class="hint">协议自检数据加载失败，主列表不受影响。</p></div>';
    });
  }

  async function refresh() {
    const d = await Api.call('/api/admin.php?route=relay_status');
    items = Array.isArray(d.items) ? d.items : [];
    network = d.network || network;
  }

  function render(slot, reload) {
    slot.innerHTML = RelayProbeRender.banner(network)
      + RelayProbeRender.probeCard(items, probing, progress, busy);
    const det = slot.querySelector('details');
    if (det) {
      det.open = probeOpen;
      det.addEventListener('toggle', () => { probeOpen = det.open; });
    }
    const all = slot.querySelector('#probe-all');
    if (all) all.addEventListener('click', () => probeAll(slot, reload));
    slot.querySelectorAll('[data-probe]').forEach(btn => {
      btn.addEventListener('click', () => probeOne(btn.dataset.probe, slot, reload));
    });
  }

  async function probeOne(id, slot, reload) {
    if (!id || probing[id]) return;
    probeOpen = true;
    probing[id] = true;
    render(slot, reload);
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
    render(slot, reload);
  }

  async function probeAll(slot, reload) {
    if (busy || !items.length) return;
    busy = true;
    probeOpen = true;
    let done = 0;
    for (const it of items) {
      progress = '正在探测 ' + (done + 1) + '/' + items.length + '：' + it.name + '（每条间隔 ' + PROBE_GAP_MS + 'ms）…';
      render(slot, reload);
      await probeOne(it.id, slot, reload);
      done++;
      progress = '已完成 ' + done + '/' + items.length + '，结果缓存 5 分钟。';
      render(slot, reload);
      if (done < items.length) await sleep(PROBE_GAP_MS);
    }
    try {
      await refresh(); // 重新取数，顺带刷新顶部「境外端点」判定
    } catch (e) { /* 保留本轮探测结果 */ }
    busy = false;
    progress = '全部探测完成（' + done + '/' + items.length + '），结果缓存 5 分钟。';
    render(slot, reload);
  }

  return { mount };
})();
