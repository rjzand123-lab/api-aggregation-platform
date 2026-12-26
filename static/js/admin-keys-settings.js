/* ============================================================
   管理后台 · 客户端密钥 /「密钥设置」弹窗
   本文件从 admin-keys.js 拆出（原文件 330 行 > 200 行硬上限）。
   职责：把原来挤在行内的 6 个开关收进一个弹窗（封禁/启用、DS 优化、
        复读熔断、排序倾向、字段兼容、改类型）。
   用法：admin-keys.js 行内「设置」按钮调 open(keyId, ctx)。
   依赖：App.modal / App.flash、Api.call、admin-keys-compat.js（字段兼容）
   ============================================================ */
'use strict';

window.AdminKeysSettings = (() => {
  const T = App.esc;

  /**
   * 「设置」弹窗。
   *
   * 交互取向：一次只改一项就立即生效并刷新列表（不要求「保存」），
   * 因为这些都是独立的布尔开关，没有「组合提交」的语义；
   * 弹窗在改动后保持打开，便于连续调整多项。
   *
   * @param {number} keyId
   * @param {{getKey:Function, reload:Function, apiErr:Function, openType:Function}} ctx
   *        getKey 每次取最新数据（reload 后 keyIndex 会整体重建，不能用旧快照）
   */
  function open(keyId, ctx) {
    const { getKey, reload, apiErr, openType } = ctx;
    const k = getKey();
    const close = App.modal(`
      <div class="modal" style="max-width:460px;">
        <button class="modal-close" data-close>×</button>
        <h3>密钥设置</h3>
        <p class="modal-sub">${T(k.name || '')} · 改动立即生效</p>
        <div id="key-set-body"></div>
        <div class="modal-actions">
          <button type="button" class="btn ghost" data-close>关闭</button>
        </div>
      </div>`);
    const body = document.getElementById('key-set-body');

    /** 重新渲染弹窗内容（每次改动后按最新数据刷新，避免显示与实际不一致） */
    const renderBody = () => {
      const cur = getKey();
      const isSuper = cur.user_id === null || cur.user_id === undefined;
      body.innerHTML = `
        <div class="kcfg">
          <label class="kcfg-row">
            <span>启用状态</span>
            <button type="button" class="btn sm ghost" data-k="toggle">${+cur.enabled ? '封禁（当前启用）' : '启用（当前停用）'}</button>
          </label>
          <label class="kcfg-row">
            <span>DeepSeek 优化<em>自动注入 thinking + temperature=0.1</em></span>
            <button type="button" class="btn sm ghost" data-k="ds_toggle">${+cur.ds_opt ? '关闭' : '开启'}</button>
          </label>
          <label class="kcfg-row">
            <span>复读熔断<em>检测到复读死循环时强制截断输出</em></span>
            <button type="button" class="btn sm ghost" data-k="rep_toggle">${+cur.rep_detect ? '关闭' : '开启'}</button>
          </label>
          <label class="kcfg-row">
            <span>模型排序倾向<em>影响模型列表排序，不影响可用范围</em></span>
            <button type="button" class="btn sm ghost" data-k="prefer_toggle">${cur.prefer === 'coding' ? '改为聊天' : '改为编程'}</button>
          </label>
          <label class="kcfg-row">
            <span>字段兼容策略<em>上游不支持某参数时如何转换或舍弃</em></span>
            <button type="button" class="btn sm ghost" data-k="compat">打开</button>
          </label>
          <label class="kcfg-row">
            <span>平台生成会话 ID<em>客户端未发送会话 ID 时由平台生成；存在缺陷，可能导致会话串/绘画串</em></span>
            <button type="button" class="btn sm ghost" data-k="autogen">${+cur.auto_gen_session_id === 1 ? '关闭' : '开启'}</button>
          </label>
          ${isSuper ? '' : `<label class="kcfg-row">
            <span>密钥类型<em>模型档位</em></span>
            <button type="button" class="btn sm ghost" data-k="type">修改</button>
          </label>`}
        </div>`;

      body.querySelectorAll('[data-k]').forEach(btn => btn.addEventListener('click', () => {
        const act = btn.dataset.k;
        const c = getKey();
        if (act === 'compat') {
          if (window.AdminKeyCompat) AdminKeyCompat.open(c);
          return;
        }
        if (act === 'type') { close(); openType(); return; }
        const req = { id: keyId };
        if (act === 'toggle') req.enabled = +c.enabled ? 0 : 1;
        else if (act === 'ds_toggle') req.value = +c.ds_opt ? 0 : 1;
        else if (act === 'rep_toggle') req.value = +c.rep_detect ? 0 : 1;
        else if (act === 'prefer_toggle') req.value = c.prefer === 'coding' ? 'chat' : 'coding';
        else if (act === 'autogen') req.auto_gen_session_id = +c.auto_gen_session_id === 1 ? 0 : 1;
        const route = act === 'autogen' ? 'key_limit_update' : ('key_' + act);
        btn.disabled = true;
        Api.call('/api/admin?route=' + route, { method: 'POST', body: req, csrf: true })
          .then(async () => {
            App.flash(act === 'ds_toggle' ? '已切换 DS 优化'
              : act === 'rep_toggle' ? '已切换复读熔断'
              : act === 'prefer_toggle' ? '已切换排序倾向'
              : act === 'autogen' ? '已切换平台生成会话 ID' : '已操作');
            // 重新拉数据并刷新弹窗内容：不能只翻转本地状态，
            // 后端可能因校验（如超级密钥不允许某些操作）而没有真正改动。
            await reload();
            renderBody();
          })
          .catch(e => { btn.disabled = false; apiErr(e); });
      }));
    };

    renderBody();
  }

  return { open };
})();
