/* ============================================================
   管理后台 · 用户（admin/users.html）

   2026-11-23 按需求重构（第 4 条）：
     原布局把「用户列表」与「前台注册」两个容器上下堆叠在 #app-view / #register-view，
     两边都是整页高度，用户一多就要滚整页，注册卡与列表互相挤占。
     现在改为**上下两个固定区域**：
       ① 顶部：用户列表（固定高度，内部滚动）——主操作区，永远在视野里
       ② 底部：前台注册（固定高度，内部滚动）——低频配置，占小面积
     窄屏（手机端）自动改成上下两块等分，各自内部滚动，页面本身不横向溢出。

   新增能力（同一需求）：
     - 用户批量操作：勾选后批量封禁 / 启用 / 删除
     - 表格在窄屏下横向滚动（复用 table-scroll.js 的容器约定）

   等级文案与可勾档位统一取自公共组件 KeyTiers。
   ============================================================ */
'use strict';

(async () => {
  // 失败时由 AdminCommon.requireLogin 负责在 #app-view 渲染可读提示
  // （早期这里是静默 return，页面永远停在「加载中…」，看不出任何原因）
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');
  const T = App.esc;
  const { apiErr } = AdminCommon;
  const fmt = n => (n || 0).toLocaleString();
  const LEVELS = KeyTiers.LEVELS;

  // 当前列表数据（批量操作后需要按 id 回查用户名做确认文案）
  let users = [];

  // 等级下拉选项：文案由 KeyTiers.LEVELS 生成，不硬编码；value 即 0..4
  function levelOptions(level) {
    return LEVELS.map((name, i) =>
      `<option value="${i}"${+level === i ? ' selected' : ''}>${T(name)}</option>`).join('');
  }

  // 等级对应可勾档位提示，例如「可勾档位：免费+中等」
  function levelHint(level) {
    return '可勾档位：' + KeyTiers.describe(KeyTiers.allowedMask(level));
  }

  /**
   * 页面骨架：两个固定区域。
   *
   * 用 class 而不是内联样式控制高度，是为了让窄屏媒体查询能整体改写
   * （内联样式优先级高于媒体查询，改了也没用——这是上一版窄屏适配失败的成因）。
   */
  function shell() {
    return `
      <div class="split-page">
        <section class="split-pane split-pane-main">
          <div class="view-head">
            <h2>用户列表</h2>
            <div class="row-actions">
              <button class="btn ghost" id="user-batch-ban" disabled>批量封禁</button>
              <button class="btn danger" id="user-batch-del" disabled>批量删除</button>
              <button class="btn primary" id="user-add">＋ 新建用户</button>
            </div>
          </div>
          <p class="hint" id="user-sel-count" style="margin:0 0 8px;">勾选左侧复选框可批量操作</p>
          <div class="pane-scroll">
            <div class="table-scroll">
              <table>
                <thead>
                  <tr>
                    <th style="width:34px;"><input type="checkbox" id="user-check-all" title="全选本页"></th>
                    <th>ID</th><th>用户名</th><th>等级</th><th>密钥数</th><th>接入源</th><th>状态</th><th>操作</th>
                  </tr>
                </thead>
                <tbody id="user-rows"></tbody>
              </table>
            </div>
          </div>
        </section>

        <section class="split-pane split-pane-side">
          <div class="pane-scroll" id="register-view">
            <div class="loading">加载中…</div>
          </div>
        </section>
      </div>`;
  }

  async function loadUsers() {
    view.innerHTML = shell();
    let d;
    try { d = await Api.call('/api/admin.php?route=users'); } catch (e) { return apiErr(e); }
    users = d.users || [];
    renderRows(users);
    bindBatch();
    document.getElementById('user-add').addEventListener('click', openCreateUser);
    // 前台注册区由 admin-register.js 独立渲染（它读 #register-view）
    if (typeof AdminRegister !== 'undefined') AdminRegister.render();
  }

  // 单行 HTML：等级下拉的 title 给出该等级可勾档位
  function rowHtml(u) {
    const lv = +u.level;
    return `
      <tr>
        <td><input type="checkbox" class="user-check" data-id="${+u.id}"></td>
        <td>${+u.id}</td>
        <td><b>${T(u.username)}</b></td>
        <td>
          <select class="level-sel" data-id="${+u.id}" title="${T(levelHint(lv))}" style="width:auto;padding:6px 10px;">
            ${levelOptions(lv)}
          </select>
        </td>
        <td>${fmt(u.key_n)}</td>
        <td>${+u.source_n ? '<button class="btn sm ghost" data-act="sources" data-id="' + u.id + '">' + fmt(u.source_n) + ' 个源</button>' : '<span class="muted">—</span>'}</td>
        <td>${+u.enabled ? '<span class="badge on">启用</span>' : '<span class="badge off">停用</span>'}</td>
        <td><div class="row-actions">
          <button class="btn sm ghost" data-act="sources" data-id="${u.id}">${+u.source_n ? '查看API源' : '接入源'}</button>
          <button class="btn sm ghost" data-act="toggle" data-id="${u.id}">${+u.enabled ? '停用' : '启用'}</button>
          <button class="btn sm ghost" data-act="reset" data-id="${u.id}">重置密码</button>
        </div></td>
      </tr>`;
  }

  // 渲染行并绑定事件：等级变更走 user_set_level，成功后刷新列表
  function renderRows(list) {
    const tbody = document.getElementById('user-rows');
    tbody.innerHTML = list.map(rowHtml).join('');
    const byId = {};
    list.forEach(u => { byId[u.id] = u; });
    tbody.querySelectorAll('.level-sel').forEach(sel => sel.addEventListener('change', () => {
      Api.call('/api/admin.php?route=user_set_level', { method: 'POST', body: { id: sel.dataset.id, level: +sel.value }, csrf: true })
        .then(() => { App.flash('已更新等级'); loadUsers(); }).catch(apiErr);
    }));
    tbody.querySelectorAll('[data-act]').forEach(btn => btn.addEventListener('click', () => onRowAction(btn.dataset.act, btn.dataset.id, byId[btn.dataset.id])));
  }

  /**
   * 批量选择与批量操作。
   *
   * 用事件委托绑在 tbody 上（行会被整体重绘，逐行绑会失效）。
   */
  function bindBatch() {
    const tbody = document.getElementById('user-rows');
    const banBtn = document.getElementById('user-batch-ban');
    const delBtn = document.getElementById('user-batch-del');
    const countEl = document.getElementById('user-sel-count');
    const checkAll = document.getElementById('user-check-all');

    const selected = () =>
      Array.from(document.querySelectorAll('.user-check:checked')).map(c => +c.dataset.id);

    const sync = () => {
      const n = selected().length;
      if (countEl) countEl.textContent = n ? '已选 ' + n + ' 个用户' : '勾选左侧复选框可批量操作';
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

    /**
     * 执行批量操作。
     *
     * 确认文案带上用户名（最多列 5 个）而不是只报数量：
     * 删除是不可恢复的，管理员必须能在确认框里核对自己选的是谁。
     */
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

  // 行内操作分发：接入源 / 启停 / 重置密码
  function onRowAction(act, id, u) {
    if (act === 'sources') { openUserSources(id); return; }
    if (act === 'toggle') {
      // 后端 user_toggle 按传入 enabled 写库，缺字段时 boolToIntVal 返回 0（永远停用），
      // 必须按当前状态取反后显式下发，否则「启用」按钮永远点不动
      const next = (u && +u.enabled) ? 0 : 1;
      Api.call('/api/admin.php?route=user_toggle', { method: 'POST', body: { id, enabled: next }, csrf: true })
        .then(() => { App.flash('已切换'); loadUsers(); }).catch(apiErr);
      return;
    }
    openResetPass(id);
  }

  function openResetPass(id) {
    const close = App.modal(`
      <div class="modal" style="max-width:380px;">
        <button class="modal-close" data-close>×</button>
        <h3>重置密码</h3>
        <form id="rp-form">
          <label>新密码（8-72位，须含字母和数字）</label>
          <input type="password" name="password" required>
          <div class="modal-actions">
            <button type="button" class="btn ghost" data-close>取消</button>
            <button type="submit" class="btn primary">重置</button>
          </div>
        </form>
      </div>`);
    document.getElementById('rp-form').addEventListener('submit', async e => {
      e.preventDefault();
      try {
        await Api.call('/api/admin.php?route=user_reset_pass', { method: 'POST', body: { id, password: e.target.password.value }, csrf: true });
        close(); App.flash('密码已重置');
      } catch (err) { apiErr(err); }
    });
  }

  // 新建用户弹窗：等级默认初级（0），文案同样取自 KeyTiers.LEVELS
  function openCreateUser() {
    const close = App.modal(`
      <div class="modal" style="max-width:420px;">
        <button class="modal-close" data-close>×</button>
        <h3>新建用户</h3>
        <form id="user-form">
          <label>用户名（3-50位字母数字下划线）</label>
          <input type="text" name="username" required>
          <label>密码（8-72位，须含字母和数字）</label>
          <input type="password" name="password" required>
          <label>等级</label>
          <select name="level" title="等级决定该用户可勾选的密钥档位">
            ${levelOptions(0)}
          </select>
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
        await Api.call('/api/admin.php?route=user_create', { method: 'POST', body: { username: f.username.value.trim(), password: f.password.value, level: +f.level.value }, csrf: true });
        close(); App.flash('已创建'); loadUsers();
      } catch (err) { apiErr(err); }
    });
  }

  // 查看某用户接入的 API 源：只展示接口配置（名称/URL/分类/模型/密钥备注），绝不暴露上游密钥明文
  async function openUserSources(uid) {
    let d;
    try { d = await Api.call('/api/admin.php?route=user_sources&user_id=' + uid); } catch (e) { return apiErr(e); }
    const srcs = d.sources || [];
    if (!srcs.length) { App.flash('该用户未接入任何 API 源'); return; }
    App.modal(`
      <div class="modal modal-wide">
        <button class="modal-close" data-close>×</button>
        <h3>用户接入的 API 源（${srcs.length} 个）</h3>
        <p class="modal-sub">上游密钥仅展示备注名，明文不可见</p>
        <div class="table-scroll">
          <table>
            <tr><th>名称</th><th>分类</th><th>上游URL</th><th>密钥备注</th><th>模型</th><th>状态</th></tr>
            ${srcs.map(s => {
              const models = (() => { try { return JSON.parse(s.models || '[]'); } catch (e) { return []; } })();
              const vis = App.arr(s.vision_models).length;
              const keyNotes = (s.keys || []).map(k => (k.enabled ? '<span class="badge on">启用</span> ' : '<span class="badge off">停用</span> ') + T(k.note || '未命名')).join('<br>') || '<span class="muted">—</span>';
              return `
              <tr>
                <td><b>${T(s.name)}</b></td>
                <td>${T((App.TIERS || ['', '免费', '中等', '高级'])[+s.tier] ?? +s.tier)}</td>
                <td class="mono muted" style="max-width:220px;word-break:break-all;">${T(s.base_url)}</td>
                <td>${keyNotes}</td>
                <td class="mono" style="font-size:11.5px;">${T(models.slice(0, 5).join(', '))}${models.length > 5 ? '…' : ''}${vis ? ' <span class="badge sm mid">🖼 ' + vis + '</span>' : ''}</td>
                <td>${+s.status ? '<span class="badge on">启用</span>' : '<span class="badge off">停用</span>'}</td>
              </tr>`;
            }).join('')}
          </table>
        </div>
      </div>`);
  }

  loadUsers();
})();
