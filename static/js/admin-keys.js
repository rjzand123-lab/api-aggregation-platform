/* ============================================================
   管理后台 · 客户端密钥（admin/keys.html）控制层
   职责：数据加载、行内事件绑定、批量操作。
   列表 HTML 由 admin-keys-render.js 生成，档位复选由 key-tiers.js 提供
   （多档位 + 反代 key_type=6）。

   2026-11-25 拆分（原文件 330 行 > 200 行硬上限）：
     · 设置弹窗（含各开关）→ admin-keys-settings.js
     · 新建弹窗 + 创建结果 → admin-keys-create.js
     · 改类型弹窗         → admin-keys-type.js
     · 本文件             → 取数、行内事件、批量操作、共享状态
   ============================================================ */
'use strict';

(async () => {
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');
  const { apiErr } = AdminCommon;
  let keyIndex = {};  // id → 密钥对象（改类型弹窗回显档位用）
  let levelOf = {};   // user_id → level（决定可勾档位范围）
  let contribOf = {}; // user_id → 0/1（贡献者标记，决定「专享」是否只读已勾）

  // 拉取密钥列表 + 用户等级，渲染外壳与行，再绑定事件
  async function loadKeys() {
    view.innerHTML = '<div class="loading">加载中…</div>';
    let d;
    try { d = await Api.call('/api/admin.php?route=keys'); } catch (e) { return apiErr(e); }
    const users = await Api.call('/api/admin.php?route=users').catch(() => ({ users: [] }));
    const list = users.users || [];
    keyIndex = {}; levelOf = {}; contribOf = {};
    // 后端列表回的是整数掩码 key_tiers，列表渲染与改类型弹窗都用 tiers 数组，这里统一补齐
    list.forEach(u => {
      levelOf[u.id] = +u.level || 0;
      contribOf[u.id] = +u.is_contributor === 1 ? 1 : 0;
    });
    (d.keys || []).forEach(k => {
      // tiers 必须含专享（4）——它不在 key_tiers 里，由贡献者身份派生，
      // 否则列表「类型」列与改档位弹窗都看不到专享。
      // 归属优先用后端逐行下发的 owner_contributor（超级密钥为 0）。
      const ownerMap = k.user_id === null || k.user_id === undefined ? {} : { [k.user_id]: +k.owner_contributor === 1 ? 1 : 0 };
      k.tiers = AdminKeysRender.withExclusive(k, ownerMap);
      keyIndex[k.id] = k;
    });
    view.innerHTML = AdminKeysRender.shell();
    const tbody = document.getElementById('key-rows');
    tbody.innerHTML = AdminKeysRender.rows(d.keys);
    bindRowActions(tbody);
    bindBatch(tbody);
    document.getElementById('key-add').addEventListener('click', () =>
      AdminKeysCreate.open({ users: list, reload: loadKeys, apiErr }));
    // 供独立弹窗模块（如 admin-keys-compat.js）保存后刷新列表用
    window.AdminKeysReload = loadKeys;
  }

  // 行内操作：设置（弹窗）/ 删除
  //
  // 2026-11-23（第 5 条）：除删除外的行内操作全部并入「设置」弹窗。
  // 弹窗内的开关仍走各自的切换接口，语义与原来一致：
  // 切换类接口（key_toggle / key_ds_toggle / key_rep_toggle / key_prefer_toggle）
  // 后端按传入的目标值写库，不是「读现值再取反」（boolToIntVal 缺字段返回 0），
  // 所以前端必须显式下发目标值，否则点一次只会把开关置 0（永远关）。
  function bindRowActions(tbody) {
    tbody.querySelectorAll('[data-act]').forEach(btn => btn.addEventListener('click', () => {
      const act = btn.dataset.act, id = +btn.dataset.id;
      if (act === 'settings') {
        AdminKeysSettings.open(id, {
          getKey: () => keyIndex[id] || {},
          reload: loadKeys,
          apiErr,
          openType: () => AdminKeysType.open(id, { getKey: () => keyIndex[id] || {}, levelOf: () => levelOf, reload: loadKeys, apiErr }),
        });
        return;
      }
      if (act === 'delete') {
        App.confirmDialog('确认删除该密钥？', () => {
          Api.call('/api/admin.php?route=key_delete', { method: 'POST', body: { id }, csrf: true })
            .then(() => { App.flash('已删除'); loadKeys(); }).catch(apiErr);
        });
      }
    }));
  }

  // 批量选择与批量操作（作废=停用 / 删除）
  function bindBatch(tbody) {
    const countSel = () => document.querySelectorAll('.key-check:checked').length;
    const updBatch = () => {
      const n = countSel();
      const all = document.querySelectorAll('.key-check');
      document.getElementById('key-sel-count').textContent = '已选 ' + n + ' 项';
      document.getElementById('key-batch-disable').disabled = n === 0;
      document.getElementById('key-batch-delete').disabled = n === 0;
      const ca = document.getElementById('key-check-all');
      if (ca) ca.checked = all.length > 0 && n === all.length;
    };
    document.getElementById('key-check-all').addEventListener('change', e => {
      document.querySelectorAll('.key-check').forEach(c => { c.checked = e.target.checked; });
      updBatch();
    });
    tbody.addEventListener('change', e => { if (e.target.classList.contains('key-check')) updBatch(); });
    const batchAct = (action, label, tip) => {
      const ids = Array.from(document.querySelectorAll('.key-check:checked')).map(c => +c.dataset.id);
      if (!ids.length) return;
      const go = () => Api.call('/api/admin.php?route=key_batch', { method: 'POST', body: { action, ids }, csrf: true })
        .then(() => { App.flash(label + '成功（' + ids.length + ' 项）'); loadKeys(); }).catch(apiErr);
      App.confirmDialog(tip, go);
    };
    document.getElementById('key-batch-disable').addEventListener('click', () =>
      batchAct('disable', '已作废', '确认作废选中的密钥？（停用后客户端立即失效，可重新启用）'));
    document.getElementById('key-batch-delete').addEventListener('click', () =>
      batchAct('delete', '已删除', '确认删除选中的密钥？此操作不可恢复！'));
  }

  loadKeys();
})();
