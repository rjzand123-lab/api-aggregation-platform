/* ============================================================
   管理后台 · API源 · 行内交互（admin-sources-actions.js）

   2026-12-07 从 admin-sources.js 拆出。拆的理由是**职责**，不是行数凑数：
   主文件负责「什么时候加载、渲染什么」，本文件负责「点了之后调哪个接口」。
   改按钮行为不必读渲染逻辑，改表格结构也不必读接口调用。

   覆盖的动作：
     编辑 / 克隆 / 测试 / 检查（健康度）/ 查余额 / 一键续期 / 删除
     启用停用徽标、折叠明细展开、账号块的签到与刷新积分

   依赖：common.js（App.confirmDialog / App.flash）、api.js、
         admin-common.js（apiErr）、admin-source-health.js、
         admin-relay-refresh.js（WorkBuddy 续期，可选）、
         admin-relay-accounts.js（账号签到交互，可选）、
         source-modal-picker.js（编辑弹窗，可选）
   ============================================================ */
'use strict';

window.AdminSourcesActions = (() => {

  /**
   * 绑定当前渲染出来的所有行内交互
   *
   * @param {Element} view     页面容器（#app-view）
   * @param {Array}   srcs     当前显示的行数据（用于查当前状态）
   * @param {Function} reload  重新拉列表
   */
  function bind(view, srcs, reload) {
    const { apiErr } = AdminCommon;
    const find = id => srcs.find(x => String(x.id) === String(id));

    // 上游URL / 模型列表：默认截断为一行，点击单元格展开/收起
    view.querySelectorAll('.cell-fold').forEach(td => td.addEventListener('click', () => {
      td.classList.toggle('fold-open');
    }));

    // 反代明细行展开：点带 data-ex 的格子（账号/积分/模型格）切换下一行。
    // closest('tr') 对 td/button 都成立，所以选择器不必区分。
    view.querySelectorAll('[data-ex]').forEach(cell => cell.addEventListener('click', () => {
      const det = cell.closest('tr').nextElementSibling;
      if (det && det.hasAttribute('data-detail')) {
        det.style.display = det.style.display === 'none' ? '' : 'none';
      }
    }));

    view.querySelectorAll('[data-act]').forEach(btn => btn.addEventListener('click', () => {
      const act = btn.dataset.act, id = btn.dataset.id;
      const s = find(id);
      if (act === 'edit') openModal(s, reload);
      else if (act === 'test' || act === 'balance') probe(act, id);
      else if (act === 'health') SourceHealth.open(id);
      // WorkBuddy 一键续期（2026-12-07 从反代渠道页迁来）：
      // 逐个账号用 refreshToken 换新 token，接口只返回状态不返回凭据。
      else if (act === 'refresh-all') {
        if (typeof RelayRefresh === 'undefined') { App.flash('续期模块未加载，请刷新页面', true); return; }
        RelayRefresh.open(id);
      }
      else if (act === 'clone') {
        App.confirmDialog('确认克隆该源？副本将停用，名称追加「(副本)」，密钥一并复制。', () => {
          Api.call('/api/admin.php?route=source_clone', { method: 'POST', body: { id }, csrf: true })
            .then(() => { App.flash('已克隆，副本默认停用'); reload(); }).catch(apiErr);
        });
      }
      else if (act === 'delete') {
        App.confirmDialog('确认删除该源？（其全部密钥一并删除，此操作不可恢复）', () => {
          Api.call('/api/admin.php?route=source_delete', { method: 'POST', body: { id }, csrf: true })
            .then(() => { App.flash('已删除'); reload(); }).catch(apiErr);
        });
      }
    }));

    // 状态徽标：点击直接切换启用/停用。
    // 后端按传入 status 写库，缺字段时 boolToIntVal 返回 0（永远停用），
    // 必须显式下发取反后的目标值。
    view.querySelectorAll('.src-status').forEach(b => b.addEventListener('click', () => {
      const cur = find(b.dataset.id) || {};
      const next = +cur.status ? 0 : 1;
      Api.call('/api/admin.php?route=source_toggle', { method: 'POST', body: { id: b.dataset.id, status: next }, csrf: true })
        .then(() => { App.flash('已切换'); reload(); }).catch(apiErr);
    }));

    const addBtn = document.getElementById('src-add');
    if (addBtn) addBtn.addEventListener('click', () => openModal(null, reload));

    // 反代账号块的签到/刷新积分按钮（重绘后重新挂，事件委托在容器上）
    if (typeof RelayAccounts !== 'undefined') RelayAccounts.bind(view, reload);
  }

  /** 测试 / 查余额：两个动作的差别只在路由与提示文案 */
  function probe(act, id) {
    Api.call('/api/admin.php?route=' + (act === 'test' ? 'source_test' : 'balance'), { method: 'POST', body: { id }, csrf: true })
      .then(d => {
        let msg = d.message || '连接正常';
        if (act === 'test' && d.model) msg += '（模型 ' + d.model + ' · ' + (d.ms ?? 0) + 'ms）';
        App.flash(msg);
      })
      .catch(e => App.flash(e.message, true));
  }

  /**
   * 打开统一新增/编辑弹窗
   *
   * src 为 null = 新增（弹窗顶部两个 TAB 可切换）；
   * src 有值 = 编辑（TAB 按该源类型自动选中并锁定，见 source-modal-picker.js）。
   */
  function openModal(src, reload) {
    if (typeof SourceModalPicker !== 'undefined') {
      SourceModalPicker.open({ src, isAdmin: true, onSaved: reload });
      return;
    }
    // 兜底：选择器未加载时按源类型直接开对应弹窗，保证仍能编辑
    if (src && src.is_relay && typeof SourceModalRelayEntry !== 'undefined') {
      SourceModalRelayEntry.open({ src, onSaved: reload });
    } else {
      SourceModalResource.open({ src, isAdmin: true, onSaved: reload });
    }
  }

  return { bind };
})();
