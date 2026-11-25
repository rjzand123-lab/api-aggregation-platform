/* ============================================================
   管理后台 · 系统设置 / 表单与开关绑定
   本文件从 admin-settings.js 拆出（原文件 219 行 > 200 行硬上限）。
   职责：命名模式（单选 + 预览 + 保存）、会话空闲超时、营销激励、
        调试开关、请求载荷记录开关的渲染片段与提交逻辑。
   用法：admin-settings.js 拼好骨架后调 bind(view, n)。
   依赖：common.js（App.esc / App.flash）、api.js（Api.call）、admin-common.js
   ============================================================ */
'use strict';

window.AdminSettingsForms = (() => {
  const T = App.esc;

  /** 命名模式单选卡：模式文案/说明全部来自后端 naming_settings.modes，不硬编码 */
  function namingRadios(n) {
    return Object.keys(n.modes || {}).map(k => {
      const opt = n.modes[k];
      return `<label style="display:flex;gap:10px;align-items:flex-start;padding:9px 12px;border:1px solid #3a4456;border-radius:10px;cursor:pointer;">
      <input type="radio" name="naming_mode" value="${k}" ${n.mode === k ? 'checked' : ''} style="margin-top:3px;">
      <span>
        <b>${T(opt.label)}</b>
        <span style="display:block;font-size:12px;color:var(--ink-dim);margin-top:3px;">${T(opt.note)}</span>
      </span>
    </label>`;
    }).join('');
  }

  /** 某个命名模式下的模型 ID 示例（后端 examples[].ids[mode] 直接给成品字符串） */
  function namingPreview(n, modeKey) {
    const exs = (n.examples || []).map(e => `<code class="mono" style="padding:3px 8px;border-radius:6px;background:#0d1220;">${T(e.ids[modeKey] || '')}</code>`).join(' ');
    return exs || '<span style="color:var(--ink-dim);">（当前没有启用源的模型可作示例）</span>';
  }

  /**
   * 绑定页面上所有表单与开关。
   * @param {HTMLElement} view #app-view 容器
   * @param {object} n naming_settings 返回值（预览文案要用）
   */
  function bind(view, n) {
    document.getElementById('idle-form').addEventListener('submit', async e => {
      e.preventDefault();
      try {
        await Api.call('/api/admin.php?route=session_set', { method: 'POST', body: { idle_timeout: +e.target.minutes.value }, csrf: true });
        App.flash('已保存');
      } catch (err) { AdminCommon.apiErr(err); }
    });

    document.getElementById('marketing-form').addEventListener('submit', async e => {
      e.preventDefault();
      const f = e.target;
      try {
        await Api.call('/api/admin.php?route=marketing_set', {
          method: 'POST',
          body: {
            signup_bonus: +f.signup_bonus.value,
            checkin_enabled: f.checkin_enabled.checked ? 1 : 0,
            checkin_min: +f.checkin_min.value,
            checkin_max: +f.checkin_max.value,
            // 赠送默认有效期（天，0 = 永久）。漏传会让该输入框「改了但没保存」。
            grant_expire_days: +(f.grant_expire_days?.value ?? 0) || 0,
          },
          csrf: true,
        });
        App.flash('已保存');
      } catch (err) { AdminCommon.apiErr(err); }
    });

    const updateModeUI = () => {
      const cur = view.querySelector('input[name="naming_mode"]:checked');
      if (cur) view.querySelector('#naming-preview').innerHTML = namingPreview(n, cur.value);
    };
    view.querySelectorAll('#naming-radios input[name="naming_mode"]').forEach(r => r.addEventListener('change', updateModeUI));

    document.getElementById('naming-save').addEventListener('click', async () => {
      const mode = view.querySelector('input[name="naming_mode"]:checked').value;
      try {
        // 后端字段名是 naming_mode（读 body["naming_mode"]），早期前端发 mode 导致保存静默失效
        await Api.call('/api/admin.php?route=naming_set', { method: 'POST', body: { naming_mode: mode }, csrf: true });
        App.flash('命名模式已保存：' + mode + '（/v1/models 已切换）');
      } catch (err) { AdminCommon.apiErr(err); }
    });

    // ---------- 调试模式 ----------
    const debugSwitch = document.getElementById('debug-switch');
    const debugLabel = debugSwitch.closest('.sw').querySelector('.sw-label');
    debugSwitch.addEventListener('change', async () => {
      const on = debugSwitch.checked ? 1 : 0;
      try {
        await Api.call('/api/admin.php?route=debug_set', { method: 'POST', body: { enabled: on }, csrf: true });
        debugLabel.textContent = '当前：' + (on ? '已开启' : '已关闭');
        App.flash(on ? '调试已开启，刷新页面即可看到错误浮层' : '调试已关闭');
      } catch (err) {
        debugSwitch.checked = !debugSwitch.checked;   // 失败回滚开关状态
        AdminCommon.apiErr(err);
      }
    });

    document.getElementById('debug-clear').addEventListener('click', async () => {
      try {
        await Api.call('/api/admin.php?route=debug_clear_log', { method: 'POST', body: {}, csrf: true });
        App.flash('debug.log 已清空');
      } catch (err) { AdminCommon.apiErr(err); }
    });

    // ---------- 请求载荷记录开关 ----------
    const payloadSwitch = document.getElementById('payload-switch');
    const payloadLabel = payloadSwitch.closest('.sw').querySelector('.sw-label');
    payloadSwitch.addEventListener('change', async () => {
      const on = payloadSwitch.checked ? 1 : 0;
      try {
        await Api.call('/api/admin.php?route=payload_set', { method: 'POST', body: { enabled: on }, csrf: true });
        payloadLabel.textContent = '当前：' + (on ? '已开启' : '已关闭');
        App.flash(on ? '已开启请求载荷记录：新请求可回看请求体' : '已关闭请求载荷记录：新请求不再保存请求体');
      } catch (err) {
        payloadSwitch.checked = !payloadSwitch.checked;   // 失败回滚开关状态
        AdminCommon.apiErr(err);
      }
    });
  }

  return { namingRadios, namingPreview, bind };
})();
