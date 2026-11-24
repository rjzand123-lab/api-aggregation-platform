/* 个人中心 · 密钥管理 — 弹窗（创建密钥、模型列表）
 * 2026-11-10 版：密钥类型下拉改为「模型档位」多选复选框，复用 KeyTiers 公共组件；
 * 反代密钥（key_type=6）改为独立勾选框，与公共档位互斥。
 */
'use strict';
{
  /** 创建密钥表单 HTML（档位复选框由 KeyTiers.render 填充） */
  function createFormHtml(me) {
    const esc = App.esc;
    return `
      <div class="modal" style="max-width:460px;">
        <button class="modal-close" data-close>×</button>
        <h3>创建密钥</h3>
        <p class="modal-sub">密钥由系统自动生成，创建时只展示一次，之后无法找回。</p>
        <form id="create-form">
          <div class="row">
            <div class="ff">
              <input type="text" name="name" placeholder=" " required>
              <label>备注名</label>
            </div>
            <div class="ff">
              <input type="number" name="daily_limit" value="0" min="0" placeholder=" ">
              <label>每日请求上限（0=不限）</label>
            </div>
          </div>
          <label>模型档位</label>
          <div id="key-tier-checks"></div>
          <p class="modal-sub" style="margin:-2px 0 10px;">可勾选多个模型档位（受账号等级限制），当前等级：${esc(KeyTiers.levelName(me.level))}</p>
          ${me.can_relay ? '<label><input type="checkbox" id="key-relay"> 反代渠道（可与上面档位同时生效；只勾反代=纯反代密钥）</label>' : ''}
          <div class="ff">
            <select name="prefer">
              <option value="chat">聊天/通用（默认排序：免费优先→速度快优先）</option>
              <option value="coding">编程倾向（模型按编程参考分从高到低）</option>
            </select>
            <label>使用倾向（影响模型列表排序）</label>
          </div>
          <label><input type="checkbox" name="ds_opt" value="1"> 启用 DeepSeek 优化（自动注入 thinking + temperature=0.1）</label>
          <label><input type="checkbox" name="rep_detect" value="1"> 启用复读熔断（检测到模型复读死循环时强制截断，防止烧额度；默认关=原样透传）</label>
          <div class="modal-actions">
            <button type="button" class="btn ghost" data-close>取消</button>
            <button type="submit" class="btn primary">创建</button>
          </div>
        </form>
      </div>`;
  }

  /** 创建成功弹窗：仅展示一次密钥并支持复制 */
  function showNewKey(keyValue) {
    App.modal(
      '<div class="modal" style="max-width:520px;">' +
      '<button class="modal-close" data-close>×</button>' +
      '<h3>密钥已创建</h3>' +
      '<p class="modal-sub">请立即复制保存，关闭后无法再次查看。</p>' +
      '<div class="keygen-row"><code class="mono" id="newkey-once" style="flex:1;padding:9px 12px;word-break:break-all;">' + App.esc(keyValue) + '</code>' +
      '<button class="btn ghost" id="newkey-copy">复制</button></div>' +
      '<div class="modal-actions"><button class="btn primary" data-close>我知道了</button></div>' +
      '</div>'
    );
    document.getElementById('newkey-copy').addEventListener('click', () => App.copyText(keyValue));
  }

  /** 提交创建：反代传 key_type=6 且不传 tiers；普通密钥传 tiers 数组 */
  async function submitCreate(f, tierBox, close, loadKeys) {
    const relay = f.querySelector('#key-relay');
    const isRelay = !!(relay && relay.checked);
    const tiers = KeyTiers.read(tierBox);
    if (!isRelay && !tiers.length) { App.flash('请至少勾选一个模型档位', true); return; }
    const body = {
      name: f.name.value.trim(),
      daily_limit: +f.daily_limit.value,
      ds_opt: f.ds_opt && f.ds_opt.checked ? 1 : 0,
      rep_detect: f.rep_detect && f.rep_detect.checked ? 1 : 0,
      prefer: f.prefer ? f.prefer.value : 'chat',
    };
    // 反代与档位并存：反代决定能否走反代源，key_tiers 掩码决定能走哪些公共档位（纯反代时为空）
    // 后端只认整数掩码 key_tiers，不认 tiers 数组，这里必须转换后再发
    if (isRelay) body.key_type = 6;
    if (tiers.length || !isRelay) body.key_tiers = KeyTiers.maskOf(tiers);
    try {
      const r = await Api.call('/api/user.php?route=key_create', { method: 'POST', body, csrf: true });
      close();
      // 后端创建接口的明文字段名是 key（apiOK{"key": plain}），不是 key_value
      showNewKey(r.key || '');
      App.flash('已创建');
      loadKeys();
    } catch (err) { /* Api 已提示 */ }
  }

  /**
   * 可勾档位：优先用后端下发的 tier_mask（等级 ∪ 有效额外额度），
   * 没有该字段时回落到纯等级掩码（兼容旧后端/缓存）。
   *
   * 为什么不能只用 KeyTiers.allowedMask(level)：那只是等级口径，
   * 用户持有额外额度时后端会放行更高档位，前端不显示勾选框就等于
   * 「有权限但界面看不到」，功能不可用。
   */
  function allowedMaskOf(me) {
    return (+me.tier_mask > 0) ? (+me.tier_mask) : KeyTiers.allowedMask(me.level);
  }

  function openCreate() {
    const { me, loadKeys } = window.UserKeysCtx;
    const allowed = allowedMaskOf(me);
    const close = App.modal(createFormHtml(me));
    const tierBox = document.getElementById('key-tier-checks');
    KeyTiers.render(tierBox, allowed, []);
    document.getElementById('create-form').addEventListener('submit', e => {
      e.preventDefault();
      submitCreate(e.target, tierBox, close, loadKeys);
    });
  }

  /** 修改已有密钥的模型档位：复用 KeyTiers，保存走 key_tiers_update；权限由后端二次校验 */
  function openTiers(key) {
    const { me, loadKeys } = window.UserKeysCtx;
    const allowed = allowedMaskOf(me);
    const picked = Array.isArray(key.tiers) ? key.tiers : [];
    const extra = picked.filter(t => +t >= 3); // 历史付费档不在复选表里，保存时保留
    const close = App.modal(`
      <div class="modal" style="max-width:460px;">
        <button class="modal-close" data-close>×</button>
        <h3>修改密钥档位</h3>
        <p class="modal-sub">只改档位，密钥值不变，AI 工具无需重新配置。不能超出你的等级（${App.esc(KeyTiers.levelName(me.level))}）。</p>
        <form id="tiers-form">
          <label>模型档位（可多选）</label>
          <div id="tiers-box"></div>
          ${me.can_relay ? '<label class="tier-check" style="margin-top:2px;"><input type="checkbox" id="tiers-relay"> 反代渠道（可与档位并存）</label>' : ''}
          ${extra.length ? '<p class="modal-sub">该密钥含历史授权的付费档，保存时会保留。</p>' : ''}
          <div class="modal-actions">
            <button type="button" class="btn ghost" data-close>取消</button>
            <button type="submit" class="btn primary">保存</button>
          </div>
        </form>
      </div>`);
    const box = document.getElementById('tiers-box');
    KeyTiers.render(box, allowed, picked.length ? picked : [-1]);
    const relayEl = document.getElementById('tiers-relay');
    if (relayEl) relayEl.checked = +key.key_type === 6;
    document.getElementById('tiers-form').addEventListener('submit', async e => {
      e.preventDefault();
      // 去重：特权用户勾了付费档时，extra 里也有 3，避免重复下发
      const tiers = [...new Set(KeyTiers.read(box).concat(extra))];
      const relay = relayEl ? (relayEl.checked ? 1 : 0) : (+key.key_type === 6 ? 1 : 0);
      if (!tiers.length && !relay) { App.flash('请至少选择一个模型档位', true); return; }
      try {
        // 后端读 id + key_tiers 掩码，并显式读 key_type 决定反代标记：
        //   勾选反代 → 传 6；取消勾选 → 传按掩码推导的普通类型。
        // （此前后端不读 key_type，取消反代永远不生效）
        await Api.call('/api/user.php?route=key_tiers_update', {
          method: 'POST',
          body: {
            id: key.id,
            key_tiers: KeyTiers.maskOf(tiers),
            key_type: relay ? 6 : KeyTiers.keyTypeOf(KeyTiers.maskOf(tiers)),
          },
          csrf: true,
        });
        close(); App.flash('已更新密钥设置'); loadKeys();
      } catch (err) { /* Api 已提示 */ }
    });
  }

  /** 密钥设置：把封顶/档位/DS/熔断/用途/启停收进一个弹窗，行内只留「设置 + 删除」 */
  function openSettings(key) {
    const { loadKeys, money } = window.UserKeysCtx;
    // 切换类接口按「传入的目标值」写库，字段缺失时后端当 0 处理，必须显式传目标值
    const act = async (route, value, label) => {
      const body = { id: key.id };
      if (route === 'key_toggle') body.enabled = value;
      else body.value = value;
      try {
        await Api.call('/api/user.php?route=' + route, { method: 'POST', body, csrf: true });
        App.flash(label); loadKeys();
      } catch (e) { /* Api 已提示 */ }
    };
    const close = App.modal(`
      <div class="modal" style="max-width:480px;">
        <button class="modal-close" data-close>×</button>
        <h3>密钥设置 · ${App.esc(key.name || '')}</h3>
        <p class="key-settings-note">当前已消费 ${money(key.quota_used)} 元 · ${key.enabled ? '启用中' : '已停用'}${+key.key_type === 6 ? ' · 反代渠道' : ''}</p>
        <div class="key-settings-grid">
          <button class="btn ghost" data-set="tiers">改档位 / 反代</button>
          <button class="btn ghost" data-set="quota">消费封顶</button>
          <button class="btn ghost" data-set="ds">${key.ds_opt ? '关闭' : '开启'} DeepSeek 优化</button>
          <button class="btn ghost" data-set="rep">${key.rep_detect ? '关闭' : '开启'} 复读熔断</button>
          <button class="btn ghost" data-set="prefer">改为${key.prefer === 'coding' ? '聊天' : '编程'}倾向</button>
          <button class="btn ghost" data-set="compat" title="上游不支持某参数时怎么办：仅转换 / 转换+保底 / 原样透传">字段兼容</button>
          <button class="btn ghost" data-set="toggle">${key.enabled ? '停用' : '启用'}密钥</button>
        </div>
        <div class="modal-actions">
          <button type="button" class="btn ghost" data-close>关闭</button>
        </div>
      </div>`);
    document.querySelectorAll('[data-set]').forEach(btn => btn.addEventListener('click', async () => {
      const what = btn.dataset.set;
      close();
      if (what === 'tiers') { openTiers(key); return; }
      if (what === 'quota') { openQuota(key); return; }
      if (what === 'ds') { await act('key_ds_toggle', key.ds_opt ? 0 : 1, '已切换 DeepSeek 优化'); return; }
      if (what === 'rep') { await act('key_rep_toggle', key.rep_detect ? 0 : 1, '已切换复读熔断'); return; }
      if (what === 'prefer') { await act('key_prefer_toggle', key.prefer === 'coding' ? 'chat' : 'coding', '已切换用途'); return; }
      if (what === 'compat') { window.UserKeyCompat.open(key); return; }
      await act('key_toggle', key.enabled ? 0 : 1, '已切换状态');
    }));
  }

  async function openModels() {
    const { T, keyTypeText } = window.UserKeysCtx;
    let d;
    try { d = await Api.call('/api/user.php?route=keys', {}, true); } catch (e) { return; }
    const keys = (d.keys || []).filter(k => k.enabled);
    // 后端回的是整数掩码 key_tiers，keyTypeText 依赖 tiers 数组，这里补齐
    keys.forEach(k => { k.tiers = KeyTiers.listOf(k.key_tiers); });
    if (!keys.length) { App.flash('请先创建并启用密钥', true); return; }
    let allModels = [];
    const close = App.modal(`
      <div class="modal" style="max-width:560px;">
        <button class="modal-close" data-close>×</button>
        <h3>可用模型列表</h3>
        <p class="modal-sub">AI 工具不支持自动获取模型时，可手动填入以下模型 ID。</p>
        <label>选择密钥</label>
        <select id="models-key">
          ${keys.map(k => `<option value="${k.id}">${T(k.name)}（${keyTypeText(k)}）</option>`).join('')}
        </select>
        <div id="models-list" style="margin-top:12px;"></div>
        <div class="modal-actions">
          <button type="button" class="btn ghost" id="models-copy">复制全部模型 ID</button>
          <button type="button" class="btn ghost" data-close>关闭</button>
        </div>
      </div>`);
    const sel = document.getElementById('models-key');
    const out = document.getElementById('models-list');
    async function load() {
      out.innerHTML = '<div class="loading">加载中…</div>';
      let r;
      try { r = await Api.call('/api/user.php?route=models&key_id=' + sel.value, {}, true); } catch (e) { out.innerHTML = '<p class="empty">' + T(e.message) + '</p>'; return; }
      const rows = r.models || [];
      allModels = rows.map(m => m.id);
      // models 接口只返回 models 数组，不带密钥信息，标题里的密钥名从本地列表取
      const picked = keys.find(k => String(k.id) === String(sel.value));
      out.innerHTML = '<p class="modal-sub">共 ' + allModels.length + ' 个模型（密钥：' + T(picked ? picked.name : '') + ' · ' + (picked ? keyTypeText(picked) : '') + '）</p>' +
        '<div style="max-height:260px;overflow:auto;border:1px solid var(--line);border-radius:8px;">' +
        rows.map(m => '<div style="padding:6px 10px;border-bottom:1px solid var(--line);font-family:monospace;">' + T(m.id) +
          (Array.isArray(m.effort) && m.effort.length ? ' <span class="badge sm mid" title="该模型支持的思考档位">思考 ' + T(m.effort.join('/')) + '</span>' : '') +
          '</div>').join('') +
        '</div>';
    }
    sel.addEventListener('change', load);
    document.getElementById('models-copy').addEventListener('click', () => {
      if (!allModels.length) return;
      App.copyText(allModels.join('\n'));
      App.flash('已复制 ' + allModels.length + ' 个模型 ID');
    });
    load();
  }

  function openQuota(key) {
    const { T, money, loadKeys } = window.UserKeysCtx;
    const close = App.modal(`
      <div class="modal" style="max-width:420px;">
        <button class="modal-close" data-close>×</button>
        <h3>消费封顶 · ${T(key.name)}</h3>
        <p class="modal-sub">该密钥已累计消费 <b>${money(key.quota_used)}</b> 元；封顶指单密钥累计消费上限，0=不限，扣费仍从本人余额走。</p>
        <label>封顶金额（元，0=不限）</label>
        <input type="number" step="0.01" min="0" id="quota-input" value="${key.quota_limit}" style="padding:8px 12px;width:100%;">
        <div class="modal-actions">
          <button type="button" class="btn ghost" data-close>取消</button>
          <button type="button" class="btn primary" id="quota-save">保存</button>
        </div>
      </div>`);
    document.getElementById('quota-save').addEventListener('click', async () => {
      const v = +document.getElementById('quota-input').value;
      try {
        await Api.call('/api/user.php?route=key_quota', {
          method: 'POST', csrf: true, body: { id: key.id, quota_limit: v },
        });
        App.flash('已更新封顶');
        close();
        loadKeys();
      } catch (e) { App.flash(e.message || '保存失败', true); }
    });
  }

  window.UserKeysDialogs = { openCreate, openModels, openQuota, openTiers, openSettings };
}
