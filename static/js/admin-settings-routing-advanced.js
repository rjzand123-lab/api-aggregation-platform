/* ============================================================
   管理后台 · 系统设置 /「容错与冷却」卡片（admin-settings-routing-advanced.js）
   职责：渲染故障转移上限、冷却总开关、三档冷却时长、编程参考分阈值。

   为什么单独成文件（2026-11-27）：需求「系统设置的功能好像并不完善」。
   这四个参数后端**早就支持**（routing_set 能写、运行时也读），但界面上
   一直没有控件，只能改库——属于「功能有、入口没有」的典型缺口。
   拆成独立文件而不是塞进 admin-settings-routing.js：那个文件已 200 行，
   且它讲的是「对外模型 ID 形态」，本卡片讲的是「上游容错」，职责不同。

   后端：GET  /api/admin.php?route=routing_settings
         → { failover_max_sources, route_cooldown_enabled,
             key_cooldown_sec, quota_cooldown_sec, credit_cooldown_sec,
             coding_ref_threshold, ... }
         POST /api/admin.php?route=routing_set（CSRF）

   **注意**：本卡片是「填完按保存」型，参与弹窗底部的「保存本组全部」
   （见 admin-settings-layout.js 的 settings-save 派发）。节点引用在
   mount 时缓存——弹窗打开后卡片不在 #app-view 子树内，view.querySelector 会失效。
   依赖：common.js（App.esc / App.flash）、api.js（Api.call）、admin-common.js
   ============================================================ */
'use strict';

const AdminSettingsRoutingAdvanced = (() => {

  /** 单个数字输入行 */
  const numRow = (id, label, val, min, max, hint) => `
    <div>
      <div class="ff">
        <input type="number" id="${id}" min="${min}" max="${max}" step="1" value="${+val || min}">
        <label for="${id}">${label}</label>
      </div>
      <p class="sw-note" style="display:block;margin:6px 0 0;line-height:1.7;">${hint}</p>
    </div>`;

  /**
   * 生成卡片 HTML
   * @param {object} r routing_settings 返回值
   */
  function card(r) {
    const failover = +r.failover_max_sources || 3;
    const cooldownOn = +r.route_cooldown_enabled === 1;
    const keyCd = +r.key_cooldown_sec || 60;
    const quotaCd = +r.quota_cooldown_sec || 3600;
    const creditCd = +r.credit_cooldown_sec || 3600;
    const codingRef = +r.coding_ref_threshold || 50;
    return `
    <div class="card span-2" id="routing-adv-card">
      <div style="display:flex;align-items:center;gap:10px;flex-wrap:wrap;">
        <b>容错与冷却</b>
      </div>
      <p class="set-desc">
        上游出问题时的行为：一次请求最多换几个源、失败后多久不再用它。
        这几个值都是<b>全局默认</b>，渠道弹窗里可单独覆盖（配 0 = 跟随这里）。
      </p>

      <div style="display:grid;gap:14px;">
        ${numRow('adv-failover', '单次请求最多尝试源数', failover, 1, 8,
          '客户端一次请求在失败时最多切换到几个源（1~8）。<b>调大更稳但更慢</b>：' +
          '每个备源都是一次真实上游请求，且都会消耗额度。默认 3。')}

        <div>
          <label class="sw">
            <input type="checkbox" id="adv-cooldown-on" ${cooldownOn ? 'checked' : ''}>
            <span class="sw-track"><span class="sw-knob"></span></span>
            <span class="sw-label">启用失败冷却</span>
          </label>
          <p class="sw-note" style="display:block;margin:6px 0 0;line-height:1.7;">
            关闭后源失败不再进入冷却，每次请求都会重新尝试。仅在
            <b>怀疑冷却逻辑误伤</b>时临时关掉排查，日常必须开启——
            关着会让持续失败的上游被反复打，可能触发风控。
          </p>
        </div>

        ${numRow('adv-key-cd', '密钥限流冷却（秒）', keyCd, 1, 604800,
          '密钥被上游限流（429 等）后暂停使用的时长。默认 60 秒。')}
        ${numRow('adv-quota-cd', '额度耗尽冷却（秒）', quotaCd, 1, 604800,
          '密钥额度用完后暂停使用的时长。默认 3600 秒；' +
          '若源配了「额度刷新整点」，实际冷却会锁到那个时刻。')}
        ${numRow('adv-credit-cd', '反代积分用完冷却（秒）', creditCd, 1, 604800,
          '反代渠道账号积分用完后的暂停时长。默认 3600 秒。')}

        ${numRow('adv-coding-ref', '编程参考分阈值（0~100）', codingRef, 10, 100,
          '模型列表里编程参考分<b>达到该值</b>的模型会被自动打上「编程」标记。' +
          '默认 50（约前 24%）。调低会标更多模型，调高更严。')}
      </div>

      <div class="modal-actions" style="justify-content:flex-start;margin-top:14px;">
        <button type="button" class="btn primary" id="adv-save">保存容错设置</button>
      </div>
    </div>`;
  }

  /** 读整数输入，非法时返回 null */
  const intOf = (el, min, max) => {
    if (!el) return null;
    const n = parseInt(String(el.value).trim(), 10);
    if (!Number.isFinite(n) || n < min || n > max) return null;
    return n;
  };

  /**
   * 绑定保存（按钮与「保存本组全部」共用同一个函数）
   * @param {HTMLElement} view 设置页容器（#app-view）
   */
  function mount(view) {
    const cardEl = view.querySelector('#routing-adv-card');
    if (!cardEl) return;
    const failoverEl = cardEl.querySelector('#adv-failover');
    const cooldownEl = cardEl.querySelector('#adv-cooldown-on');
    const keyEl = cardEl.querySelector('#adv-key-cd');
    const quotaEl = cardEl.querySelector('#adv-quota-cd');
    const creditEl = cardEl.querySelector('#adv-credit-cd');
    const codingRefEl = cardEl.querySelector('#adv-coding-ref');
    const saveBtn = cardEl.querySelector('#adv-save');

    const save = async () => {
      // 前端先挡明显非法值：后端会夹紧，但「夹紧」意味着管理员以为存了 0
      // 实际存了 1，静默偏差比明确报错更难查。
      const failover = intOf(failoverEl, 1, 8);
      const keyCd = intOf(keyEl, 1, 604800);
      const quotaCd = intOf(quotaEl, 1, 604800);
      const creditCd = intOf(creditEl, 1, 604800);
      const codingRef = intOf(codingRefEl, 10, 100);
      if (failover === null) throw new Error('单次请求最多尝试源数需在 1~8 之间');
      if (keyCd === null || quotaCd === null || creditCd === null) {
        throw new Error('冷却时长需在 1~604800 秒之间');
      }
      if (codingRef === null) throw new Error('编程参考分阈值需在 10~100 之间');
      await Api.call('/api/admin.php?route=routing_set', {
        method: 'POST',
        body: {
          failover_max_sources: failover,
          route_cooldown_enabled: cooldownEl && cooldownEl.checked ? 1 : 0,
          key_cooldown_sec: keyCd,
          quota_cooldown_sec: quotaCd,
          credit_cooldown_sec: creditCd,
          coding_ref_threshold: codingRef,
        },
        csrf: true,
      });
      App.flash('已保存');
    };

    if (saveBtn) {
      saveBtn.addEventListener('click', async () => {
        saveBtn.disabled = true;
        try {
          await save();
        } catch (err) {
          App.flash(err && err.message ? err.message : '保存失败', true);
        } finally {
          saveBtn.disabled = false;
        }
      });
    }

    // 「保存本组全部」（见 admin-settings-layout.js 的 settings-save 派发）
    cardEl.addEventListener('settings-save', e => {
      const p = save();
      if (e.detail && typeof e.detail.collect === 'function') e.detail.collect(p);
      e.stopPropagation();
    });
  }

  return { card, mount };
})();
