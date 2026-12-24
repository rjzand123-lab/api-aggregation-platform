/* ============================================================
   管理后台 · 系统设置 / 表单与开关绑定
   本文件从 admin-settings.js 拆出（原文件 219 行 > 200 行硬上限）。
   职责：命名模式（单选 + 预览 + 保存）、会话空闲超时、营销激励、
        调试开关、请求载荷记录开关的渲染片段与提交逻辑。
   用法：admin-settings.js 拼好骨架后调 bind(view, n)。
   依赖：common.js（App.esc / App.flash）、api.js（Api.call）、admin-common.js

   2026-11-27 两个修复（都与「按钮宫格 → 弹窗」重构有关）：

   ① **view.querySelector 在弹窗内失效**。卡片节点打开弹窗时被移进弹窗
      slot（不在 #app-view 子树内），此时 `view.querySelector('#naming-preview')`
      一律返回 null。旧代码在「保存命名模式」的回调里用它取选中值 →
      抛 TypeError，表现为「点保存完全没反应」。现在一律用 bind 时缓存的
      节点引用（那一刻卡片还在仓库里，view 能取到）。
   ② **新增 settings-save 监听**：设置页弹窗底部的「保存本组全部」会向每张
      卡片派发 settings-save 事件（见 admin-settings-layout.js）。本文件里
      三张需要手动保存的卡（会话/营销/命名）在此响应，与各自的保存按钮
      走同一个函数，避免两份逻辑漂移。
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
        <span style="display:block;font-size:var(--fs-1, 11px);color:var(--ink-dim);margin-top:3px;">${T(opt.note)}</span>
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
   * 把「点击保存」和「一键保存本组」接到同一处。
   *
   * @param {HTMLElement} host   监听 settings-save 的节点（卡片根节点）
   * @param {Function}    saver  保存函数，返回 Promise

   */
  // 「保存本组全部」的接线实现只有一份：AdminSettingsLayout.wireSave
  // （事件约定、冒泡处理、Promise 收集都在那里，见 admin-settings-layout.js）。
  // 本文件不再自带一份拷贝——两份实现迟早漂移。
  const wireSave = (host, saver) => AdminSettingsLayout.wireSave(host, saver);

  /**
   * 绑定页面上所有表单与开关。
   * @param {HTMLElement} view #app-view 容器
   * @param {object} n naming_settings 返回值（预览文案要用）
   */
  function bind(view, n) {
    // ---------- 会话安全 ----------
    const idleForm = document.getElementById('idle-form');
    const saveIdle = async () => {
      await Api.call('/api/admin?route=session_set', {
        method: 'POST', body: { idle_timeout: +idleForm.elements.minutes.value }, csrf: true,
      });
      App.flash('已保存');
    };
    idleForm.addEventListener('submit', async e => {
      e.preventDefault();
      try { await saveIdle(); } catch (err) { AdminCommon.apiErr(err); }
    });
    wireSave(idleForm.closest('.card'), saveIdle);

    // ---------- 界面字号 / 行距 ----------
    // 已随卡片拆到 admin-settings-ui.js（AdminSettingsUI.bind）：四组单选 + 一次
    // 提交的逻辑与那张卡片强绑定，留在这里会让「加一组」要改两个文件。


    // ---------- 营销激励 ----------
    const mkForm = document.getElementById('marketing-form');
    const saveMarketing = async () => {
      await Api.call('/api/admin?route=marketing_set', {
        method: 'POST',
        body: {
          signup_bonus: +mkForm.elements.signup_bonus.value,
          checkin_enabled: mkForm.elements.checkin_enabled.checked ? 1 : 0,
          checkin_min: +mkForm.elements.checkin_min.value,
          checkin_max: +mkForm.elements.checkin_max.value,
          // 赠送默认有效期（天，0 = 永久）。漏传会让该输入框「改了但没保存」。
          grant_expire_days: +(mkForm.elements.grant_expire_days?.value ?? 0) || 0,
          // 充值加送比例（%，0 = 不送）。同样必须传，否则改了等于没保存。
          topup_bonus_percent: +(mkForm.elements.topup_bonus_percent?.value ?? 0) || 0,
        },
        csrf: true,
      });
      App.flash('已保存');
    };
    mkForm.addEventListener('submit', async e => {
      e.preventDefault();
      try { await saveMarketing(); } catch (err) { AdminCommon.apiErr(err); }
    });
    wireSave(mkForm.closest('.card'), saveMarketing);

    // ---------- 模型命名模式 ----------
    // 全部经**卡片节点**查询，而不是 view：卡片在打开弹窗时被移进弹窗 slot，
    // 已不在 #app-view 子树内，view.querySelector 会返回 null（见文件头修复①）。
    const namingCardEl = document.getElementById('naming-radios')?.closest('.card');
    const previewEl = namingCardEl ? namingCardEl.querySelector('#naming-preview') : null;
    const updateModeUI = () => {
      if (!namingCardEl || !previewEl) return;
      const cur = namingCardEl.querySelector('input[name="naming_mode"]:checked');
      if (cur) previewEl.innerHTML = namingPreview(n, cur.value);
    };
    if (namingCardEl) {
      namingCardEl.querySelectorAll('input[name="naming_mode"]').forEach(r =>
        r.addEventListener('change', updateModeUI));
    }

    const saveNaming = async () => {
      if (!namingCardEl) throw new Error('未找到命名模式卡片');
      const cur = namingCardEl.querySelector('input[name="naming_mode"]:checked');
      if (!cur) throw new Error('未找到选中的命名模式');
      // 后端字段名是 naming_mode（读 body["naming_mode"]），早期前端发 mode 导致保存静默失效
      await Api.call('/api/admin?route=naming_set', {
        method: 'POST', body: { naming_mode: cur.value }, csrf: true,
      });
      App.flash('命名模式已保存：' + cur.value + '（/v1/models 已切换）');
    };
    const namingSaveBtn = document.getElementById('naming-save');
    namingSaveBtn.addEventListener('click', async () => {
      try { await saveNaming(); } catch (err) { AdminCommon.apiErr(err); }
    });
    wireSave(namingSaveBtn.closest('.card'), saveNaming);

    // ---------- 调试模式（切换即保存，不参与「保存本组全部」） ----------
    const debugSwitch = document.getElementById('debug-switch');
    const debugLabel = debugSwitch.closest('.sw').querySelector('.sw-label');
    debugSwitch.addEventListener('change', async () => {
      const on = debugSwitch.checked ? 1 : 0;
      try {
        await Api.call('/api/admin?route=debug_set', { method: 'POST', body: { enabled: on }, csrf: true });
        debugLabel.textContent = '当前：' + (on ? '已开启' : '已关闭');
        App.flash(on ? '调试已开启，刷新页面即可看到错误浮层' : '调试已关闭');
      } catch (err) {
        debugSwitch.checked = !debugSwitch.checked;   // 失败回滚开关状态
        AdminCommon.apiErr(err);
      }
    });

    document.getElementById('debug-clear').addEventListener('click', async () => {
      try {
        await Api.call('/api/admin?route=debug_clear_log', { method: 'POST', body: {}, csrf: true });
        App.flash('debug.log 已清空');
      } catch (err) { AdminCommon.apiErr(err); }
    });

    // 会话头观测（2026-12-08）：独立开关，切换即保存。
    // 它是「每次调用写一条」的噪声源，与总开关分开控制——
    // 用户原话是「每一次都是一堆那个会话头指纹之类的东西显示出来」。
    const sessionSwitch = document.getElementById('debug-session-switch');
    if (sessionSwitch) {
      const sessionLabel = sessionSwitch.closest('.sw').querySelector('.sw-label');
      sessionSwitch.addEventListener('change', async () => {
        const on = sessionSwitch.checked ? 1 : 0;
        try {
          await Api.call('/api/admin?route=debug_set', {
            method: 'POST', body: { session_observe: on }, csrf: true,
          });
          sessionLabel.textContent = '记录会话头观测：' + (on ? '已开启' : '已关闭');
          App.flash(on ? '已开始记录会话头观测（每次调用一条）' : '已停止记录会话头观测');
        } catch (err) {
          sessionSwitch.checked = !sessionSwitch.checked;
          AdminCommon.apiErr(err);
        }
      });
    }

    // ---------- 请求载荷记录开关（切换即保存） ----------
    const payloadSwitch = document.getElementById('payload-switch');
    const payloadLabel = payloadSwitch.closest('.sw').querySelector('.sw-label');
    payloadSwitch.addEventListener('change', async () => {
      const on = payloadSwitch.checked ? 1 : 0;
      try {
        await Api.call('/api/admin?route=payload_set', { method: 'POST', body: { enabled: on }, csrf: true });
        payloadLabel.textContent = '当前：' + (on ? '已开启' : '已关闭');
        App.flash(on ? '已开启请求载荷记录：新请求可回看请求体' : '已关闭请求载荷记录：新请求不再保存请求体');
      } catch (err) {
        payloadSwitch.checked = !payloadSwitch.checked;   // 失败回滚开关状态
        AdminCommon.apiErr(err);
      }
    });

    // ---------- 用户自建渠道设置（手动保存，参与「保存本组全部」） ----------
    const usForm = document.getElementById('user-source-form');
    if (usForm) {
      const saveUserSource = async () => {
        const use = usForm.querySelector('#user-source-use').checked ? 1 : 0;
        const pct = +((usForm.elements.payout_percent || {}).value || 0);
        await Api.call('/api/admin?route=user_source_set', {
          method: 'POST',
          body: { use_user_sources: use, payout_percent: pct },
          csrf: true,
        });
        const lbl = usForm.querySelector('.sw-label');
        if (lbl) lbl.textContent = '使用用户添加的账号：' + (use ? '已开启' : '已关闭');
        App.flash('已保存');
      };
      usForm.addEventListener('submit', async e => {
        e.preventDefault();
        try { await saveUserSource(); } catch (err) { AdminCommon.apiErr(err); }
      });
      wireSave(usForm.closest('.card'), saveUserSource);
    }

    // ---------- 客户端身份句改写（手动保存，参与「保存本组全部」） ----------
    const puForm = document.getElementById('prompt-unflag-form');
    if (puForm) {
      const savePromptUnflag = async () => {
        const channels = [...puForm.querySelectorAll('input.prompt-unflag-ch:checked')].map(el => el.value);
        await Api.call('/api/admin?route=prompt_unflag_set', {
          method: 'POST',
          body: { channels },
          csrf: true,
        });
        App.flash('已保存');
      };
      puForm.addEventListener('submit', async e => {
        e.preventDefault();
        try { await savePromptUnflag(); } catch (err) { AdminCommon.apiErr(err); }
      });
      wireSave(puForm.closest('.card'), savePromptUnflag);
    }
  }

  return { namingRadios, namingPreview, bind };
})();
