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
     · 本文件     → 取数、事件绑定、批量操作、新建用户
   ============================================================ */
'use strict';

(async () => {
  // 失败时由 AdminCommon.requireLogin 负责在 #app-view 渲染可读提示
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');
  const T = App.esc;
  const { apiErr } = AdminCommon;

  // 当前列表数据（批量操作的确认文案、设置弹窗都要按 id 回查整行）
  let users = [];

  async function loadUsers() {
    view.innerHTML = AdminUsersRender.shell();
    let d;
    try { d = await Api.call('/api/admin.php?route=users'); } catch (e) { return apiErr(e); }
    users = d.users || [];
    renderStats();
    renderRows();
    bindBatch();
    document.getElementById('user-add').addEventListener('click', openCreateUser);
    // 前台注册区由 admin-register.js 独立渲染（它读 #register-view）
    if (typeof AdminRegister !== 'undefined') AdminRegister.render();
  }

  /** 资金概览 / 「已选 N 个」共用一个位置：未勾选看资金，勾选后看选中数 */
  function renderStats() {
    const el = document.getElementById('user-sel-count');
    if (el) el.innerHTML = AdminUsersRender.statsHtml(users);
  }

  /** 渲染行并用事件委托绑操作（行会整体重绘，逐行绑会失效） */
  function renderRows() {
    const tbody = document.getElementById('user-rows');
    tbody.innerHTML = users.map(AdminUsersRender.row).join('');
    tbody.addEventListener('click', e => {
      const btn = e.target.closest('[data-act]');
      if (!btn) return;
      e.preventDefault();
      const u = users.find(x => +x.id === +btn.dataset.id);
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

  /**
   * 批量选择与批量操作。
   *
   * 用事件委托绑在 tbody 上（行会被整体重绘，逐行绑会失效）。
   * 确认文案带上用户名（最多列 5 个）而不是只报数量：删除不可恢复，
   * 管理员必须能在确认框里核对自己选的是谁。
   */
  function bindBatch() {
    const tbody = document.getElementById('user-rows');
    const banBtn = document.getElementById('user-batch-ban');
    const delBtn = document.getElementById('user-batch-del');
    const checkAll = document.getElementById('user-check-all');

    const selected = () =>
      Array.from(document.querySelectorAll('.user-check:checked')).map(c => +c.dataset.id);

    const sync = () => {
      const n = selected().length;
      const el = document.getElementById('user-sel-count');
      if (el) {
        if (n) el.innerHTML = '已选 <b>' + n + '</b> 个用户';
        else el.innerHTML = AdminUsersRender.statsHtml(users);
      }
      if (banBtn) banBtn.disabled = n === 0;
      if (delBtn) delBtn.disabled = n === 0;
      if (checkAll) {
        const all = document.querySelectorAll('.user-check').length;
        checkAll.checked = all > 0 && n === all;
      }
    };

    if (checkAll) {
      checkAll.addEventListener('change', () => {
        document.querySelectorAll('.user-check').forEach(c => { c.checked = checkAll.checked; });
        sync();
      });
    }
    tbody.addEventListener('change', e => {
      if (e.target.classList && e.target.classList.contains('user-check')) sync();
    });

    const run = (action, label) => {
      const ids = selected();
      if (!ids.length) return;
      const names = ids.slice(0, 5)
        .map(id => (users.find(u => +u.id === id) || {}).username || ('#' + id))
        .join('、');
      const more = ids.length > 5 ? ' 等 ' + ids.length + ' 个' : '';
      const tip = action === 'delete'
        ? '确认删除 ' + names + more + '？该操作不可恢复，其全部密钥与接入源会一并删除。'
        : '确认' + label + ' ' + names + more + '？' + (action === 'ban' ? '封禁后其密钥立即失效。' : '');
      App.confirmDialog(tip, () => {
        Api.call('/api/admin.php?route=user_batch', {
          method: 'POST', body: { action, ids }, csrf: true,
        }).then(r => {
          App.flash(label + '成功（' + (r.affected || ids.length) + ' 项）');
          loadUsers();
        }).catch(apiErr);
      });
    };

    if (banBtn) banBtn.addEventListener('click', () => run('ban', '封禁'));
    if (delBtn) delBtn.addEventListener('click', () => run('delete', '删除'));
    sync();
  }

  /** 新建用户弹窗：等级默认初级（0），文案取自 KeyTiers.LEVELS，不硬编码 */
  function openCreateUser() {
    const close = App.modal(`
      <div class="modal" style="max-width:420px;">
        <button class="modal-close" data-close>×</button>
        <h3>新建用户</h3>
        <form id="user-form">
          <div class="ff">
            <input type="text" name="username" placeholder=" " required>
            <label>用户名</label>
          </div>
          <p class="ff-hint">3-50 位，仅限字母、数字、下划线</p>
          <div class="ff">
            <input type="password" name="password" placeholder=" " required>
            <label>密码</label>
          </div>
          <p class="ff-hint">8-72 位，须同时包含字母和数字</p>
          <div class="ff">
            <select name="level" title="等级决定该用户可勾选的密钥档位">
              ${KeyTiers.LEVELS.map((name, i) => `<option value="${i}">${T(name)}</option>`).join('')}
            </select>
            <label>等级</label>
          </div>
          <div class="modal-actions">
            <button type="button" class="btn ghost" data-close>取消</button>
            <button type="submit" class="btn primary">创建</button>
          </div>
        </form>
      </div>`);
    document.getElementById('user-form').addEventListener('submit', async e => {
      e.preventDefault();
      const f = e.target;
      try {
        await Api.call('/api/admin.php?route=user_create', {
          method: 'POST',
          body: { username: f.username.value.trim(), password: f.password.value, level: +f.level.value },
          csrf: true,
        });
        close(); App.flash('已创建'); loadUsers();
      } catch (err) { apiErr(err); }
    });
  }

  // 财务弹窗需要「操作成功后重载列表」——合并后由本页直接注入上下文
  if (typeof AdminUserBilling !== 'undefined') AdminUserBilling.init({ reload: loadUsers, apiErr });

  loadUsers();
})();
