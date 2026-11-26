/* ============================================================
   管理后台 · 贡献审核（yqapi/contrib.html）
   职责：审核用户贡献的上游渠道（通过/拒绝）、维护源的 S/A/B/C/D 评级。
   依赖：common.js、api.js、admin-common.js、admin-contrib.js（渲染工具）
   安全：列表接口只返回密钥掩码，本文件**永远拿不到明文密钥**。
   ============================================================ */
'use strict';

(async () => {
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');
  const { apiErr } = AdminCommon;

  let contribItems = [];
  let ratingItems = [];
  let ratingLevels = ['S', 'A', 'B', 'C', 'D'];
  let statusFilter = '0'; // 默认只看待审核

  async function loadAll() {
    const q = statusFilter === 'all' ? '' : '?status=' + encodeURIComponent(statusFilter);
    try {
      const c = await Api.call('/api/admin.php?route=contrib_list' + q, {}, true);
      contribItems = c.items || [];
    } catch (e) { contribItems = []; }
    try {
      const r = await Api.call('/api/admin.php?route=source_rating_list', {}, true);
      ratingItems = r.items || [];
      if (Array.isArray(r.levels) && r.levels.length) ratingLevels = r.levels;
    } catch (e) { ratingItems = []; }
  }

  function render() {
    view.innerHTML = `
      <div class="view-head">
        <h2>贡献审核</h2>
        <div style="display:flex;gap:8px;align-items:center;flex-wrap:wrap;">
          <span class="muted">待审 ${contribItems.filter(i => +i.status === 0).length} 条</span>
        </div>
      </div>
      ${AdminContrib.contribTable(contribItems, statusFilter)}
      ${AdminContrib.ratingTable(ratingItems, ratingLevels)}
    `;
    bind();
  }

  function bind() {
    const sel = document.getElementById('ct-status');
    if (sel) sel.addEventListener('change', async () => {
      statusFilter = sel.value;
      await loadAll();
      render();
    });

    // 审核动作：通过 / 拒绝
    view.querySelectorAll('[data-cact]').forEach(btn => btn.addEventListener('click', async () => {
      const id = btn.dataset.id;
      const act = btn.dataset.cact;
      if (act === 'approve') {
        App.confirmDialog('确认通过该贡献？系统会解密密钥并自动建源/绑定，随即生效。', async () => {
          try {
            const d = await Api.call('/api/admin.php?route=contrib_approve', {
              method: 'POST', body: { id }, csrf: true,
            });
            App.flash(d.message || '已通过');
            await loadAll(); render();
          } catch (e) { apiErr(e); }
        });
        return;
      }
      // 拒绝
      const reason = prompt('拒绝原因（会展示给用户）', '不符合接受条件');
      if (reason === null) return;
      try {
        await Api.call('/api/admin.php?route=contrib_reject', {
          method: 'POST', body: { id, reason }, csrf: true,
        });
        App.flash('已拒绝');
        await loadAll(); render();
      } catch (e) { apiErr(e); }
    }));

    // 评级保存
    view.querySelectorAll('[data-rating-save]').forEach(btn => btn.addEventListener('click', async () => {
      const sid = btn.dataset.ratingSave;
      const selEl = document.getElementById('rt-' + sid);
      const noteEl = document.getElementById('rtn-' + sid);
      try {
        await Api.call('/api/admin.php?route=source_rating_set', {
          method: 'POST',
          body: { source_id: sid, rating: selEl ? selEl.value : 'C', note: noteEl ? noteEl.value : '' },
          csrf: true,
        });
        App.flash('已保存');
        await loadAll(); render();
      } catch (e) { apiErr(e); }
    }));
  }

  await loadAll();
  render();
})();