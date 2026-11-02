/* 个人中心 · 密钥管理 — 弹窗（创建密钥、模型列表） */
'use strict';
{
  function openCreate() {
    const { me, T, typeBadge, loadKeys } = window.UserKeysCtx;
    const close = App.modal(`
      <div class="modal" style="max-width:460px;">
        <button class="modal-close" data-close>×</button>
        <h3>创建密钥</h3>
        <p class="modal-sub">密钥由系统自动生成，创建时只展示一次，之后无法找回。</p>
        <form id="create-form">
          <div class="row">
            <div><label>备注名</label><input type="text" name="name" placeholder="如 我的ChatGPTNextWeb" required></div>
            <div><label>每日请求上限（0=不限）</label><input type="number" name="daily_limit" value="0" min="0"></div>
          </div>
          <label>密钥类型（等级限制可选范围）</label>
          <select name="key_type" id="key-type-select"></select>
          <label>使用倾向（影响模型列表排序）</label>
          <select name="prefer">
            <option value="chat">聊天/通用（默认排序：免费优先→速度快优先）</option>
            <option value="coding">编程倾向（模型按编程参考分从高到低）</option>
          </select>
          <label><input type="checkbox" name="ds_opt" value="1"> 启用 DeepSeek 优化（自动注入 thinking + temperature=0.1）</label>
          <label><input type="checkbox" name="rep_detect" value="1"> 启用复读熔断（检测到模型复读死循环时强制截断，防止烧额度；默认关=原样透传）</label>
          <div class="modal-actions">
            <button type="button" class="btn ghost" data-close>取消</button>
            <button type="submit" class="btn primary">创建</button>
          </div>
        </form>
      </div>`);
    const sel = document.getElementById('key-type-select');
    const maxT = me.level >= 2 ? 3 : me.level;
    for (let t = 0; t <= maxT; t++) {
      const opt = document.createElement('option');
      opt.value = t;
      opt.textContent = t === 3 ? '通用（免费+中等+高级模型）' : App.KEY_TYPES[t] + '（' + App.TIERS[t] + '模型）';
      sel.appendChild(opt);
    }
    // 反代类型（6）：仅管理员在用户页开启 relay_enabled 后出现。
    // 反代密钥只能调用反代渠道（不会返回垃圾模型），普通源对它完全不可见。
    if (me.relay_enabled) {
      const opt = document.createElement('option');
      opt.value = 6;
      opt.textContent = '反代（仅反代渠道，模型更全更稳）';
      sel.appendChild(opt);
    }
    document.getElementById('create-form').addEventListener('submit', async e => {
      e.preventDefault();
      const f = e.target;
      try {
        const r = await Api.call('/api/user.php?route=key_create', {
          method: 'POST',
          body: { name: f.name.value.trim(), key_type: +f.key_type.value, daily_limit: +f.daily_limit.value, ds_opt: f.ds_opt ? (f.ds_opt.checked ? 1 : 0) : 0, rep_detect: f.rep_detect ? (f.rep_detect.checked ? 1 : 0) : 0, prefer: f.prefer ? f.prefer.value : 'chat' },
          csrf: true,
        });
        close();
        App.modal(
          '<div class="modal" style="max-width:520px;">' +
          '<button class="modal-close" data-close>×</button>' +
          '<h3>密钥已创建</h3>' +
          '<p class="modal-sub">请立即复制保存，关闭后无法再次查看。</p>' +
          '<div class="keygen-row"><code class="mono" id="newkey-once" style="flex:1;padding:9px 12px;word-break:break-all;">' + App.esc(r.key_value || '') + '</code>' +
          '<button class="btn ghost" id="newkey-copy">复制</button></div>' +
          '<div class="modal-actions"><button class="btn primary" data-close>我知道了</button></div>' +
          '</div>'
        );
        document.getElementById('newkey-copy').addEventListener('click', () => App.copyText(r.key_value || ''));
        App.flash('已创建');
        loadKeys();
      } catch (err) { /* Api 已提示 */ }
    });
  }

  async function openModels() {
    const { T, typeBadge } = window.UserKeysCtx;
    let d;
    try { d = await Api.call('/api/user.php?route=keys', {}, true); } catch (e) { return; }
    const keys = (d.keys || []).filter(k => k.enabled);
    if (!keys.length) { App.flash('请先创建并启用密钥', true); return; }
    let allModels = [];
    const close = App.modal(`
      <div class="modal" style="max-width:560px;">
        <button class="modal-close" data-close>×</button>
        <h3>可用模型列表</h3>
        <p class="modal-sub">AI 工具不支持自动获取模型时，可手动填入以下模型 ID。</p>
        <label>选择密钥</label>
        <select id="models-key">
          ${keys.map(k => `<option value="${k.id}">${T(k.name)}（${typeBadge(k.key_type)}）</option>`).join('')}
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
      allModels = (r.models || []).map(m => m.id);
      out.innerHTML = '<p class="modal-sub">共 ' + allModels.length + ' 个模型（密钥：' + T(r.key.name) + ' · ' + T(r.key.type_name) + '）</p>' +
        '<div style="max-height:260px;overflow:auto;border:1px solid var(--line);border-radius:8px;">' +
        allModels.map(id => '<div style="padding:6px 10px;border-bottom:1px solid var(--line);font-family:monospace;">' + T(id) + '</div>').join('') +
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
          method: 'POST', csrf: true, body: { key_id: key.id, quota_limit: v },
        });
        App.flash('已更新封顶');
        close();
        loadKeys();
      } catch (e) { App.flash(e.message || '保存失败', true); }
    });
  }

  window.UserKeysDialogs = { openCreate, openModels, openQuota };
}
