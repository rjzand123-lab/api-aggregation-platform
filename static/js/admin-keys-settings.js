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
            <span>限速与超长<em>每分钟上限 / 内容超长时是否允许删历史</em></span>
            <button type="button" class="btn sm ghost" data-k="limit">打开</button>
          </label>
          ${isSuper ? '' : `<label class="kcfg-row">
            <span>密钥类型<em>档位与反代权限</em></span>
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
        if (act === 'limit') { openLimit(getKey()); return; }
        const req = { id: keyId };
        if (act === 'toggle') req.enabled = +c.enabled ? 0 : 1;
        else if (act === 'ds_toggle') req.value = +c.ds_opt ? 0 : 1;
        else if (act === 'rep_toggle') req.value = +c.rep_detect ? 0 : 1;
        else if (act === 'prefer_toggle') req.value = c.prefer === 'coding' ? 'chat' : 'coding';
        btn.disabled = true;
        Api.call('/api/admin.php?route=key_' + act, { method: 'POST', body: req, csrf: true })
          .then(async () => {
            App.flash(act === 'ds_toggle' ? '已切换 DS 优化'
              : act === 'rep_toggle' ? '已切换复读熔断'
              : act === 'prefer_toggle' ? '已切换排序倾向' : '已操作');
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

  // openLimit 每分钟上限 + 内容超长处置（管理员可越过等级限制设置）
  //
  // 与用户端同名弹窗的区别：管理员这里**不限制** rpm 上限（用户端不能超过
  // 自己等级的值，管理员可以给单把密钥放宽）。其余语义完全一致。
  function openLimit(k) {
    const cur = +k.trim_accept;
    const curTrim = cur === 0 ? '0' : (cur === 1 ? '1' : '-1');
    const curRpm = +(k.rpm_limit || 0);
    const close = App.modal(`
      <div class="modal" style="max-width:460px;">
        <button class="modal-close" data-close>×</button>
        <h3>限速与超长 · ${T(k.name || '')}</h3>
        <p class="modal-sub">该密钥每分钟上限、内容超长时的处置方式</p>

        <label>内容超长时怎么办</label>
        <select id="adm-lim-trim" style="padding:8px 12px;width:100%;margin-bottom:6px;">
          <option value="-1" ${curTrim === '-1' ? 'selected' : ''}>跟随全站默认</option>
          <option value="0" ${curTrim === '0' ? 'selected' : ''}>直接报错（不删历史）</option>
          <option value="1" ${curTrim === '1' ? 'selected' : ''}>允许自动裁剪历史</option>
        </select>
        <p class="modal-sub" style="margin-top:0;">
          全站默认当前为「不裁剪」。设为「允许裁剪」后，该密钥超长时会从最早的
          对话开始删除直到塞得进去，<b>模型会忘记前面的内容</b>。
        </p>

        <label>每分钟请求上限（0 = 按用户等级默认，-1 = 不限）</label>
        <input type="number" id="adm-lim-rpm" min="-1" value="${curRpm}" style="padding:8px 12px;width:100%;">
        <p class="modal-sub" style="margin-top:0;">
          账号与 IP 双重限制：同一 IP 换多个账号也会被拦。此处可放宽至任意值。
        </p>

        <div class="modal-actions">
          <button type="button" class="btn ghost" data-close>取消</button>
          <button type="button" class="btn primary" id="adm-lim-save">保存</button>
        </div>
      </div>`);
    document.getElementById('adm-lim-save').addEventListener('click', async () => {
      const trim = +document.getElementById('adm-lim-trim').value;
      const rpm = +document.getElementById('adm-lim-rpm').value;
      try {
        await Api.call('/api/admin.php?route=key_limit_update', {
          method: 'POST', csrf: true,
          body: { id: k.id, trim_accept: trim, rpm_limit: rpm },
        });
        App.flash('已保存');
        close();
      } catch (e) { App.flash(e.message || '保存失败', true); }
    });
  }

  return { open };
})();
