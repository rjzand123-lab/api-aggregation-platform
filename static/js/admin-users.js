/* ============================================================
   管理后台 · 用户（users.html）—— 用户 + 财务单页（流程编排）

   2026-11-23 需求（第 3、4 条）：
     第 3 条「用户和财务能不能融合」→ **彻底合并**：
       原 billing.html（用户钱包）整页并入本页，侧边栏「财务」菜单项已删除。
       本页顶部多一行「资金概览」（在册余额合计 / 用户数 / 赠送余额合计），
       列表多两列（余额、赠送+有效期），每行「设置」弹窗里可充值/看流水/设封顶。
     第 4 条「用户等级放进操作列，操作列除删除全部塞进设置」→
       操作列只剩两个按钮：**设置**、**删除**；
       等级、启停、重置密码、查看API源、充值/流水/封顶全部收进设置弹窗。

   布局：上下两块固定区域，各自内部滚动（① 用户列表 ② 前台注册）；
   窄屏两块等分，页面本身不横向溢出。表头吸顶见 admin-users-render.js 的说明。

   职责边界（file-organization 的 200 行纪律）：
     · 渲染       → admin-users-render.js（纯 HTML 片段）
     · 设置弹窗   → admin-user-settings.js
     · 财务弹窗   → admin-user-billing.js（充值/流水/封顶，原 admin-billing-dialogs.js）
     · 接入源弹窗 → admin-user-sources.js
     · 批量操作   → admin-users-batch.js（2026-11-25 从本文件拆出）
     · 新建用户   → admin-users-create.js（2026-11-25 从本文件拆出）
     · 本文件     → 取数、行内事件绑定、模块装配
   ============================================================ */
'use strict';

(async () => {
  // 失败时由 AdminCommon.requireLogin 负责在 #app-view 渲染可读提示
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');
  const { apiErr } = AdminCommon;

  // 当前列表数据（批量操作的确认文案、设置弹窗都要按 id 回查整行）。
  // 用对象包一层而不是裸数组：批量模块按引用持有同一份状态，
  // 重载列表后它看到的自然是最新数据，不需要重新 init。
  const state = { users: [] };

  async function loadUsers() {
    view.innerHTML = AdminUsersRender.shell();
    let d;
    try { d = await Api.call('/api/admin.php?route=users'); } catch (e) { return apiErr(e); }
    state.users = d.users || [];
    renderStats();
    renderRows();
    AdminUsersBatch.bind({ state, reload: loadUsers, apiErr });
    document.getElementById('user-add')
      .addEventListener('click', () => AdminUsersCreate.open({ reload: loadUsers, apiErr }));
    // 前台注册区由 admin-register.js 独立渲染（它读 #register-view）
    if (typeof AdminRegister !== 'undefined') AdminRegister.render();
  }

  /** 资金概览 / 「已选 N 个」共用一个位置：未勾选看资金，勾选后看选中数 */
  function renderStats() {
    const el = document.getElementById('user-sel-count');
    if (el) el.innerHTML = AdminUsersRender.statsHtml(state.users);
  }

  /** 渲染行并用事件委托绑操作（行会整体重绘，逐行绑会失效） */
  function renderRows() {
    const tbody = document.getElementById('user-rows');
    tbody.innerHTML = state.users.map(AdminUsersRender.row).join('');
    tbody.addEventListener('click', e => {
      const btn = e.target.closest('[data-act]');
      if (!btn) return;
      e.preventDefault();
      const u = state.users.find(x => +x.id === +btn.dataset.id);
      if (u) onRowAction(btn.dataset.act, u);
    });
  }

  /**
   * 行内操作分发。
   *   sources  → 只读弹窗（源数是独立列，点数字直接用）
   *   settings → 设置弹窗（等级/启停/重置密码/资金/API源）
   *   delete   → 确认后删除单个用户
   */
  function onRowAction(act, u) {
    if (act === 'sources') { AdminUserSources.open(u.id, apiErr); return; }
    if (act === 'settings') {
      AdminUserSettings.open(u, { onChanged: loadUsers, apiErr });
      return;
    }
    if (act === 'delete') {
      App.confirmDialog('确认删除用户「' + u.username + '」？该操作不可恢复，其全部密钥与接入源会一并删除。', () => {
        Api.call('/api/admin.php?route=user_batch', {
          method: 'POST', body: { action: 'delete', ids: [+u.id] }, csrf: true,
        }).then(r => {
          App.flash('已删除（' + (r.affected || 1) + ' 项）');
          loadUsers();
        }).catch(apiErr);
      });
    }
  }

  // 财务弹窗需要「操作成功后重载列表」——合并后由本页直接注入上下文
  if (typeof AdminUserBilling !== 'undefined') AdminUserBilling.init({ reload: loadUsers, apiErr });

  loadUsers();
})();
