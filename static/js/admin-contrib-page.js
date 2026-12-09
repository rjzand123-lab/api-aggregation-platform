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

  // 评级原始值快照：用于「只提交改动过的行」。
  // 键 = source_id，值 = { rating, note }。
  // 每次 loadAll 后重建；保存成功后再重建一次，避免把旧值当改动。
  let ratingOrig = {};

  async function loadAll() {
    // 追加参数必须用 '&'，不能再用 '?'：URL 里出现第二个 '?' 时，
    // 它后面的内容会整体变成 route 的值 → 后端收到
    // "contrib_list?status=0"，在路由表里查不到，回「未知接口: contrib_list?status=0」。
    // 2026-12-09 实际就是这个现象：页面一片空，F12 里一条 404。
    const q = statusFilter === 'all' ? '' : '&status=' + encodeURIComponent(statusFilter);
    try {
      const c = await Api.call('/api/admin.php?route=contrib_list' + q, {}, true);
      contribItems = c.items || [];
    } catch (e) { contribItems = []; }
    try {
      const r = await Api.call('/api/admin.php?route=source_rating_list', {}, true);
      ratingItems = r.items || [];
      if (Array.isArray(r.levels) && r.levels.length) ratingLevels = r.levels;
    } catch (e) { ratingItems = []; }
    ratingOrig = {};
    ratingItems.forEach(it => {
      ratingOrig[it.source_id] = {
        rating: String(it.rating || 'C'),
        note: String(it.note || ''),
      };
    });
  }

  /** 收集当前所有改动行（与 ratingOrig 逐项比对） */
  function collectRatingChanges() {
    const out = [];
    view.querySelectorAll('[data-rt]').forEach(sel => {
      const sid = sel.getAttribute('data-rt');
      const noteEl = view.querySelector('[data-rtn="' + sid + '"]');
      const cur = {
        rating: sel.value,
        note: noteEl ? noteEl.value : '',
      };
      const orig = ratingOrig[sid] || { rating: 'C', note: '' };
      if (cur.rating !== orig.rating || cur.note !== orig.note) {
        out.push({ source_id: +sid, rating: cur.rating, note: cur.note });
      }
    });
    return out;
  }

  /** 改动计数实时提示（让「一键保存」前能确认改了几条） */
  function refreshDirtyTip() {
    const tip = view.querySelector('#rt-dirty-tip');
    if (!tip) return;
    const n = collectRatingChanges().length;
    tip.textContent = n > 0
      ? '已改动 ' + n + ' 条，点右侧按钮一次保存'
      : '改动会累计，改完点一次保存即可';
    tip.style.color = n > 0 ? 'var(--ink)' : '';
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

  /**
   * 有未保存的评级改动时先确认，再执行会重载列表的动作。
   *
   * 为什么必须拦：审核通过/拒绝、切换状态筛选都会 loadAll + render，
   * 整表重建会把未保存的评级改动**静默丢掉**（管理员以为已改，实际没存）。
   * @returns {boolean} 是否继续
   */
  function confirmDiscardRatingChanges() {
    const n = collectRatingChanges().length;
    if (!n) return true;
    return confirm('评级有 ' + n + ' 条改动尚未保存，继续操作会丢弃这些改动。是否继续？');
  }

  function bind() {
    refreshDirtyTip();
    const sel = document.getElementById('ct-status');
    if (sel) sel.addEventListener('change', async () => {
      if (!confirmDiscardRatingChanges()) {
        sel.value = statusFilter;   // 选择框拨回原值
        return;
      }
      statusFilter = sel.value;
      await loadAll();
      render();
    });

    // 审核动作：通过 / 拒绝
    view.querySelectorAll('[data-cact]').forEach(btn => btn.addEventListener('click', async () => {
      const id = btn.dataset.id;
      const act = btn.dataset.cact;
      // 审核动作结束后会 loadAll + render，会丢掉未保存的评级改动
      if (!confirmDiscardRatingChanges()) return;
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

    // 评级保存（一键批量，2026-11-27）：
    // 只提交与 ratingOrig 有差异的行，避免把未改动的行也重写一遍
    // （重写会刷掉 updated_by/时间，留下无法解释的「谁改过」痕迹）。
    const saveAllBtn = document.getElementById('rt-save-all');
    if (saveAllBtn) saveAllBtn.addEventListener('click', async () => {
      const items = collectRatingChanges();
      if (!items.length) { App.flash('没有改动需要保存'); return; }
      saveAllBtn.disabled = true;
      try {
        const d = await Api.call('/api/admin.php?route=source_rating_set_bulk', {
          method: 'POST', body: { items }, csrf: true,
        });
        App.flash('已保存 ' + ((d && d.saved) || items.length) + ' 条评级');
        await loadAll(); render();
      } catch (e) {
        saveAllBtn.disabled = false;
        apiErr(e);
      }
    });

    // 任一评级/说明改动都刷新「已改动 N 条」提示
    view.querySelectorAll('[data-rt]').forEach(el =>
      el.addEventListener('change', refreshDirtyTip));
    view.querySelectorAll('[data-rtn]').forEach(el =>
      el.addEventListener('input', refreshDirtyTip));
  }

  await loadAll();
  render();
})();