/* ============================================================
   管理后台 · 系统设置 /「在线支付」卡片（admin-settings-pay.js）

   职责：配置聚合支付平台的商户号、签名密钥、回调地址。
   后端：GET  /api/admin.php?route=pay_settings → { pay_biz_line, pay_api_key_set, pay_notify_base, ready }
        POST /api/admin.php?route=pay_set      → { saved:{…} }

   为什么单独一张卡：支付配置是「填一次就不动」的东西，混进别的卡片
   会让运营每次找它都要翻。且它涉及密钥，需要明确的「已配置/未配置」状态。
   ============================================================ */
'use strict';

const AdminSettingsPay = (() => {

  /**
   * 生成卡片 HTML
   * @param {object} s pay_settings 返回值
   */
  function card(s) {
    // 密钥永不回显：后端只给布尔。已配置时输入框留空并提示「留空保持不变」，
    // 这样管理员想换密钥就填新的，不想换就直接保存（空值不会被当成清空）。
    const keyHint = s.pay_api_key_set
      ? '已配置（留空保持不变）'
      : '未配置';
    const state = s.ready
      ? '<span class="badge ok">已就绪</span>'
      : '<span class="badge err">未配置完整</span>';

    return `<div class="card">
      <h3>在线支付 ${state}</h3>
      <p class="modal-sub">
        聚合支付平台 <code>pay.yiqion.cn</code> 的接入配置。
        商户号与签名密钥在平台商户后台获取；三项填齐后用户端才能下单。
      </p>
      <div class="ff" style="margin-bottom:10px;">
        <input type="text" name="pay_biz_line" value="${esc(s.pay_biz_line)}" placeholder=" " autocomplete="off">
        <label>商户号（biz_line）</label>
      </div>
      <div class="ff" style="margin-bottom:10px;">
        <input type="password" name="pay_api_key" value="" placeholder=" " autocomplete="new-password">
        <label>签名密钥 — ${keyHint}</label>
      </div>
      <div class="ff" style="margin-bottom:10px;">
        <input type="text" name="pay_notify_base" value="${esc(s.pay_notify_base)}" placeholder=" " autocomplete="off">
        <label>站点公网地址（可选，如 https://api.yiqion.cn）</label>
      </div>
      <button class="btn" id="pay-save">保存</button>
      <p class="modal-sub" style="margin-top:8px;">
        <strong>密钥只写不读</strong>：保存后不会再显示，页面上只标「已配置」。
        回调地址留空时下单不传 <code>notify_url</code>，改由前端轮询确认到账，功能不受影响。
      </p>
      <p class="modal-sub">
        为什么回调地址必须在这里配、而不是自动取当前域名：域名来自请求头，可被伪造。
        让请求头决定「平台把回调推到哪」，等于把回调报文（含签名）送给攻击者。
      </p>
    </div>`;
  }

  /** HTML 转义：配置值直接插进模板，不转义会有注入风险 */
  function esc(v) {
    if (v === null || v === undefined) return '';
    return String(v).replace(/[&<>"']/g, c => ({
      '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;'
    }[c]));
  }

  /** 绑定保存事件 */
  function mount(view) {
    const btn = view.querySelector('#pay-save');
    if (!btn) return;
    btn.addEventListener('click', async () => {
      const body = {};
      view.querySelectorAll('input[name^="pay_"]').forEach(el => {
        // 密钥留空 = 保持原值，不提交（提交空串后端也当保持，但少传更清晰）
        if (el.name === 'pay_api_key' && el.value === '') return;
        body[el.name] = el.value;
      });
      try {
        // method/body/csrf 三个都不能省：
        //   method: 'POST' —— Api.call 的默认方法是 GET（见 api.js 的
        //     request 默认值），而 pay_set 在 adminHandlers 里没登记 ro，
        //     requireWriteMethodRO 会直接回 405「该接口仅支持 POST」。
        //     这就是「点保存提示仅支持 POST」的那个 bug（2026-12-03）。
        //   body —— 参数必须走请求体，拼进 URL 会被当查询串且无法承载空串。
        //   csrf —— 写路由必须带 CSRF 头，否则 403。
        await Api.call('/api/admin.php?route=pay_set', {
          method: 'POST', body, csrf: true,
        });
        App.flash('已保存', 'ok');
      } catch (e) {
        App.flash(e.message || '保存失败', 'err');
      }
    });
  }

  return { card, mount };
})();
