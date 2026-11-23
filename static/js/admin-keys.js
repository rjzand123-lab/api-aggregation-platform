/* ============================================================
   管理后台 · 客户端密钥（admin/keys.html）控制层
   职责：数据加载、行内/批量事件绑定、新建与改类型弹窗。
   列表 HTML 由 admin-keys-render-20261110.js 生成，档位复选由
   key-tiers-20261112.js 提供（多档位 + 反代 key_type=6）。
   ============================================================ */
'use strict';

(async () => {
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');
  const T = App.esc;
  const { apiErr } = AdminCommon;
  let keyIndex = {}; // id → 密钥对象（改类型弹窗回显档位用）
  let levelOf = {};  // user_id → level（决定可勾档位范围）

  // 拉取密钥列表 + 用户等级，渲染外壳与行，再绑定事件
  async function loadKeys() {
    view.innerHTML = '<div class="loading">加载中…</div>';
    let d;
    try { d = await Api.call('/api/admin.php?route=keys'); } catch (e) { return apiErr(e); }
    const users = await Api.call('/api/admin.php?route=users').catch(() => ({ users: [] }));
    const list = users.users || [];
    keyIndex = {}; levelOf = {};
    // 后端列表回的是整数掩码 key_tiers，列表渲染与改类型弹窗都用 tiers 数组，这里统一补齐
    (d.keys || []).forEach(k => { k.tiers = KeyTiers.listOf(k.key_tiers); keyIndex[k.id] = k; });
    list.forEach(u => { levelOf[u.id] = +u.level || 0; });
    view.innerHTML = AdminKeysRender.shell();
    const tbody = document.getElementById('key-rows');
    tbody.innerHTML = AdminKeysRender.rows(d.keys);
    bindRowActions(tbody);
    bindBatch(tbody);
    document.getElementById('key-add').addEventListener('click', () => openKeyModal(list));
    // 供独立弹窗模块（如 admin-keys-compat.js）保存后刷新列表用
    window.AdminKeysReload = loadKeys;
  }

  // 行内操作：启停 / DS优化 / 复读熔断 / 用途 / 改类型 / 删除
  //
  // 切换类接口（key_toggle / key_ds_toggle / key_rep_toggle / key_prefer_toggle）
  // 后端语义是「按传入的目标值写库」，不是「读现值再取反」：boolToIntVal(body["enabled"])
  // 在字段缺失时返回 0。所以前端必须显式下发目标值，否则点一次只会把开关置 0（永远关）。
  function bindRowActions(tbody) {
    tbody.querySelectorAll('[data-act]').forEach(btn => btn.addEventListener('click', () => {
      const act = btn.dataset.act, id = +btn.dataset.id;
      if (act === 'type') { openTypeModal(id); return; }
      if (act === 'compat') {
        // 字段兼容策略：独立弹窗（见 admin-keys-compat.js），不走通用切换接口
        const kk = keyIndex[id];
        if (kk && window.AdminKeyCompat) AdminKeyCompat.open(kk);
        return;
      }
      const k = keyIndex[id] || {};
      const body = { id };
      if (act === 'toggle') body.enabled = +k.enabled ? 0 : 1;
      else if (act === 'ds_toggle') body.value = +k.ds_opt ? 0 : 1;
      else if (act === 'rep_toggle') body.value = +k.rep_detect ? 0 : 1;
      else if (act === 'prefer_toggle') body.value = k.prefer === 'coding' ? 'chat' : 'coding';
      const go = () => Api.call('/api/admin.php?route=key_' + act, { method: 'POST', body, csrf: true })
        .then(() => { App.flash(act === 'ds_toggle' ? '已切换 DS 优化' : act === 'rep_toggle' ? '已切换复读熔断' : '已操作'); loadKeys(); }).catch(apiErr);
      act === 'delete' ? App.confirmDialog('确认删除该密钥？', go) : go();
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

  // 新建弹窗：用户下拉（超级密钥 level=4）切换时重算可勾档位
  function openKeyModal(users) {
    const lv = { 0: 4 }; // 超级密钥按特权等级放行三档
    users.forEach(u => { lv[u.id] = +u.level || 0; });
    const close = App.modal(`
      <div class="modal">
        <button class="modal-close" data-close>×</button>
        <h3>新建密钥</h3>
        <div class="modal-sub">可勾档位由所属用户等级决定；不绑定用户=超级密钥（全权限）。</div>
        <form id="key-form">
          <div class="row">
            <div><label>备注名</label><input type="text" name="name" placeholder="如 我的ChatGPTNextWeb" required></div>
            <div><label>每日上限（0=不限）</label><input type="number" name="daily_limit" value="0" min="0"></div>
          </div>
          <label>所属用户</label>
          <select name="user_id">
            <option value="0">— 超级密钥（全权限）—</option>
            ${users.map(u => '<option value="' + u.id + '">' + T(u.username) + '（' + KeyTiers.levelName(u.level) + '）</option>').join('')}
          </select>
          <label>模型档位（可多选）</label>
          <div id="key-tier-box"></div>
          <label id="relay-wrap" style="margin-top:8px;display:none;"><input type="checkbox" name="relay" value="1"> 反代渠道（可与档位同时生效；只勾反代=纯反代密钥，仅特权等级可用）</label>
          <label>使用倾向（影响模型列表排序）</label>
          <select name="prefer">
            <option value="chat">聊天/通用（默认排序：免费优先→速度快优先）</option>
            <option value="coding">编程倾向（模型按编程参考分从高到低）</option>
          </select>
          <label><input type="checkbox" name="ds_opt" value="1"> 启用 DeepSeek 优化（自动注入 thinking + temperature=0.1）</label>
          <label><input type="checkbox" name="rep_detect" value="1"> 启用复读熔断（检测到模型复读死循环时强制截断，防止烧额度；默认关=原样透传）</label>
          <p class="modal-sub" style="margin-top:10px;">密钥由系统自动生成，创建时只展示一次，之后无法找回。</p>
          <div class="modal-actions">
            <button type="button" class="btn ghost" data-close>取消</button>
            <button type="submit" class="btn primary">创建</button>
          </div>
        </form>
      </div>`);
    const form = document.getElementById('key-form');
    const box = document.getElementById('key-tier-box');
    const syncTiers = () => {
      const lvl = lv[+form.user_id.value] ?? 0;
      KeyTiers.render(box, KeyTiers.allowedMask(lvl), []);
      // 反代已并入「特权」等级：非特权用户不显示反代勾选框
      const rw = document.getElementById('relay-wrap');
      if (rw) {
        rw.style.display = lvl >= 4 ? '' : 'none';
        if (lvl < 4) { const r = form.querySelector('[name=relay]'); if (r) r.checked = false; }
      }
    };
    syncTiers();
    form.user_id.addEventListener('change', syncTiers);
    form.addEventListener('submit', e => submitKeyCreate(e, box, close));
  }

  // 提交新建：反代与档位并存（反代发 key_type=6，同时带上 tiers；纯反代可不勾档位）
  async function submitKeyCreate(e, box, close) {
    e.preventDefault();
    const f = e.target;
    const relay = !!(f.relay && f.relay.checked);
    const body = {
      name: f.name.value.trim(),
      user_id: +f.user_id.value,
      daily_limit: +f.daily_limit.value,
      ds_opt: f.ds_opt && f.ds_opt.checked ? 1 : 0,
      rep_detect: f.rep_detect && f.rep_detect.checked ? 1 : 0,
      prefer: f.prefer ? f.prefer.value : 'chat',
    };
    const tiers = KeyTiers.read(box);
    if (relay) body.key_type = 6;
    if (tiers.length || !relay) {
      if (!tiers.length) { App.flash('请至少选择一个模型档位', true); return; }
      // 后端只认整数掩码 key_tiers；不传会被当成 0 而回退成 15（全档位），属越权放大
      body.key_tiers = KeyTiers.maskOf(tiers);
    }
    try {
      const r = await Api.call('/api/admin.php?route=key_create', { method: 'POST', body, csrf: true });
      close();
      showCreatedKey(r);
      App.flash('已创建');
      loadKeys();
    } catch (err) { apiErr(err); }
  }

  // 密钥只在创建时展示一次，之后无法找回
  function showCreatedKey(r) {
    const plain = r.key || ''; // 后端明文字段名是 key（apiOK{"key": plain}）
    App.modal(
      '<div class="modal" style="max-width:520px;">' +
      '<button class="modal-close" data-close>×</button>' +
      '<h3>密钥已创建</h3>' +
      '<p class="modal-sub">请立即复制保存，关闭后无法再次查看。</p>' +
      '<div class="keygen-row"><code class="mono" id="adm-newkey-once" style="flex:1;padding:9px 12px;word-break:break-all;">' + T(plain) + '</code>' +
      '<button class="btn ghost" id="adm-newkey-copy">复制</button></div>' +
      '<div class="modal-actions"><button class="btn primary" data-close>我知道了</button></div>' +
      '</div>'
    );
    document.getElementById('adm-newkey-copy').addEventListener('click', () => App.copyText(plain));
  }

  // 改类型弹窗：按密钥所属用户 level 渲染可勾范围并回显当前 tiers
  function openTypeModal(keyId) {
    const k = keyIndex[keyId] || {};
    const bound = k.user_id !== null && k.user_id !== undefined;
    const level = bound ? (levelOf[k.user_id] ?? 0) : 4;
    const picked = AdminKeysRender.tiersOf(k);
    const close = App.modal(`
      <div class="modal" style="max-width:460px;">
        <button class="modal-close" data-close>×</button>
        <h3>修改密钥类型</h3>
        <p class="modal-sub">只改档位，密钥值不变，工具无需重新配置。</p>
        <form id="type-form">
          <label>模型档位（可多选）</label>
          <div id="key-type-tier-box"></div>
          ${(level >= 4 || +k.key_type === 6) ? '<label class="tier-check" style="margin-top:2px;"><input type="checkbox" id="type-relay"> 反代渠道（可与档位并存）</label>' : ''}
          <div class="modal-actions">
            <button type="button" class="btn ghost" data-close>取消</button>
            <button type="submit" class="btn primary">确定</button>
          </div>
        </form>
      </div>`);
    const box = document.getElementById('key-type-tier-box');
    const relayEl = document.getElementById('type-relay');
    if (relayEl) relayEl.checked = +k.key_type === 6;
    // 空档位（反代/付费）传哨兵 -1，避免组件把“未选中”误解为全选
    KeyTiers.render(box, KeyTiers.allowedMask(level), picked.length ? picked : [-1]);
    // 历史授权里超出当前等级的档位（如旧全权限密钥的付费档）：复选表不展示，保存时原样保留
    const extraTiers = picked.filter(t => t >= 3);
    if (extraTiers.length) {
      const tip = document.createElement('p');
      tip.className = 'modal-sub';
      tip.textContent = '该密钥含历史授权的付费档，保存时会保留、不会自动收回。';
      box.parentNode.insertBefore(tip, box.nextSibling);
    }
    document.getElementById('type-form').addEventListener('submit', async e => {
      e.preventDefault();
      const tiers = KeyTiers.read(box).concat(extraTiers);
      const relay = relayEl ? (relayEl.checked ? 1 : 0) : (+k.key_type === 6 ? 1 : 0);
      if (!tiers.length && !relay) { App.flash('请至少选择一个模型档位', true); return; }
      try {
        await Api.call('/api/admin.php?route=key_type_update', { method: 'POST', body: { id: keyId, key_tiers: KeyTiers.maskOf(tiers), key_type: relay ? 6 : KeyTiers.keyTypeOf(KeyTiers.maskOf(tiers)) }, csrf: true });
        App.flash('已修改');
        close();
        loadKeys();
      } catch (err) { apiErr(err); }
    });
  }
  loadKeys();
})();
