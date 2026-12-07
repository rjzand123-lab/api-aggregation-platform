/* ============================================================
   管理后台 · 用户 ·「绑定的上游账号」弹窗（admin-user-binding.js）
   职责：列出某用户贡献/绑定到本站的上游密钥，支持解除与手工绑定。

   需求（2026-11-27）：「专享需要在对应用户的那个位置去设置密钥绑定，
   或者说账号绑定」——原先 source_key_owners 只能由贡献审核自动写入，
   管理员既看不到、也无法修正。

   后端：
     GET  /api/admin.php?route=user_bindings&user_id=N
          → { items:[{id, source_id, source_name, base_url, tier_name,
                      key_note, key_enabled, reward_plan, active,
                      created_at, revoked_at, revoke_reason}] }
     POST /api/admin.php?route=user_binding_del { id, reason }
     POST /api/admin.php?route=user_binding_add
          { user_id, source_id, source_key_id, reward_plan }

   安全：接口只返回掩码/元信息，本文件**永远拿不到密钥值**。
   依赖：common.js（App.esc / App.flash / App.modal）、api.js、admin-common.js
   ============================================================ */
'use strict';

const AdminUserBinding = (() => {
  const T = App.esc;

  /** 回报方案文案（与后端 RewardPlanA/B 对应） */
  const planText = p => (+p === 1 ? 'B · 大额额度包' : 'A · 免费调用+小额包');

  /** 单行 HTML */
  function rowHtml(it) {
    const badge = it.active
      ? '<span class="badge ok">生效中</span>'
      : '<span class="badge off">已解除</span>';
    const delBtn = it.active
      ? `<button class="btn sm ghost" data-bind-del="${it.id}">解除</button>`
      : '<span class="muted">—</span>';
    return `
      <tr>
        <td class="mono">${it.source_id}</td>
        <td><b>${T(it.source_name || ('源 #' + it.source_id))}</b>
          <span class="badge mid sm">${T(it.tier_name || '')}</span></td>
        <td class="mono muted" style="max-width:200px;word-break:break-all;">${T(it.base_url || '')}</td>
        <td>${T(it.key_note || '—')}${+it.key_enabled ? '' : ' <span class="badge err sm">已停用</span>'}</td>
        <td>${T(planText(it.reward_plan))}</td>
        <td>${badge}</td>
        <td class="muted">${T(it.created_at || '')}${
          it.revoke_reason ? '<br><span style="font-size:var(--fs-1, 11px);">' + T(it.revoke_reason) + '</span>' : ''}</td>
        <td>${delBtn}</td>
      </tr>`;
  }

  /** 弹窗骨架 */
  function shell(u, items) {
    const rows = (items && items.length)
      ? items.map(rowHtml).join('')
      : '<tr><td colspan="8" class="empty">该用户还没有绑定任何上游账号</td></tr>';
    const activeN = (items || []).filter(x => x.active).length;
    return `
      <div class="modal" style="max-width:920px;">
        <button class="modal-close" data-close>×</button>
        <h3>绑定的上游账号 · ${T(u.username)}</h3>
        <p class="modal-sub">
          生效中 ${activeN} 个。生效的绑定意味着：该用户调用这些账号时不扣额度包 token，
          只按模型价 ×0.1 收平台服务费（见贡献者体系）。解除后立即失效。
        </p>

        <div class="table-scroll">
          <table>
            <tr><th>源</th><th>名称</th><th>上游地址</th><th>账号备注</th>
                <th>回报方案</th><th>状态</th><th>绑定时间</th><th>操作</th></tr>
            <tbody>${rows}</tbody>
          </table>
        </div>

        <div style="margin-top:16px;padding-top:14px;border-top:1px solid var(--line);">
          <label style="margin-top:0;">手工绑定
            <span class="fld-tip">用于补绑历史上未走贡献流程的账号</span></label>
          <div style="display:flex;gap:10px;flex-wrap:wrap;align-items:flex-end;">
            <div class="ff" style="flex:0 1 140px;">
              <input type="number" id="bind-source-id" min="1" placeholder=" ">
              <label>源 ID</label>
            </div>
            <div class="ff" style="flex:0 1 160px;">
              <input type="number" id="bind-key-id" min="1" placeholder=" ">
              <label>密钥 ID</label>
            </div>
            <div class="ff" style="flex:0 1 200px;">
              <select id="bind-plan">
                <option value="0">A · 免费调用+小额包</option>
                <option value="1">B · 大额额度包</option>
              </select>
              <label>回报方案</label>
            </div>
            <button type="button" class="btn primary sm" id="bind-add">绑定</button>
          </div>
          <p class="hint" style="margin:8px 0 0;">
            源 ID 与密钥 ID 可在「API 源 → 编辑」里看到。密钥必须属于该源，
            且一把密钥只能归属一个用户。
          </p>
        </div>

        <div class="modal-actions">
          <button type="button" class="btn ghost" data-close>关闭</button>
        </div>
      </div>`;
  }

  /**
   * 打开弹窗
   * @param {object} u 用户行（需含 id / username）
   */
  async function open(u) {
    let items = [];
    try {
      const d = await Api.call('/api/admin.php?route=user_bindings&user_id=' + (+u.id), {}, true);
      items = (d && d.items) || [];
    } catch (e) {
      AdminCommon.apiErr(e);
      return;
    }
    const close = App.modal(shell(u, items));
    const root = close.root;

    /** 重新拉取并整表重绘（解除/绑定后调用） */
    const reload = async () => {
      try {
        const d = await Api.call('/api/admin.php?route=user_bindings&user_id=' + (+u.id), {}, true);
        items = (d && d.items) || [];
      } catch (e) { AdminCommon.apiErr(e); return; }
      // 就地替换内容，避免重开弹窗导致滚动位置丢失
      const box = root.querySelector('.modal-body') || root;
      const html = shell(u, items);
      const tmp = document.createElement('div');
      tmp.innerHTML = html;
      const fresh = tmp.querySelector('.modal-body') || tmp.firstElementChild;
      if (fresh) { box.innerHTML = fresh.innerHTML; bind(); }
    };

    function bind() {
      // 解除绑定
      root.querySelectorAll('[data-bind-del]').forEach(btn =>
        btn.addEventListener('click', async () => {
          const id = btn.getAttribute('data-bind-del');
          if (!confirm('解除这条绑定？该用户将不再享受「调自己账号只收 0.1 平台费」的权益。')) return;
          btn.disabled = true;
          try {
            await Api.call('/api/admin.php?route=user_binding_del', {
              method: 'POST', body: { id: +id, reason: '管理员手工解除' }, csrf: true,
            });
            App.flash('已解除');
            await reload();
          } catch (e) {
            btn.disabled = false;
            AdminCommon.apiErr(e);
          }
        }));

      // 手工绑定
      const addBtn = root.querySelector('#bind-add');
      if (addBtn) addBtn.addEventListener('click', async () => {
        const sid = parseInt(String(root.querySelector('#bind-source-id').value).trim(), 10);
        const kid = parseInt(String(root.querySelector('#bind-key-id').value).trim(), 10);
        if (!Number.isFinite(sid) || sid <= 0 || !Number.isFinite(kid) || kid <= 0) {
          App.flash('请填写有效的源 ID 与密钥 ID', true);
          return;
        }
        addBtn.disabled = true;
        try {
          await Api.call('/api/admin.php?route=user_binding_add', {
            method: 'POST',
            body: {
              user_id: +u.id,
              source_id: sid,
              source_key_id: kid,
              reward_plan: +root.querySelector('#bind-plan').value,
            },
            csrf: true,
          });
          App.flash('已绑定');
          await reload();
        } catch (e) {
          addBtn.disabled = false;
          AdminCommon.apiErr(e);
        }
      });
    }

    bind();
  }

  return { open };
})();
