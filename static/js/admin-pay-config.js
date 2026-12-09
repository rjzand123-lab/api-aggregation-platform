/* ============================================================
   管理后台 · 订单页 /「支付配置」标签（admin-pay-config.js）
   职责：配置聚合支付平台的商户号、签名密钥、回调地址。
   后端：GET  /api/admin.php?route=pay_settings → { pay_biz_line, pay_api_key_set, pay_notify_base, ready }
        POST /api/admin.php?route=pay_set      → { saved:{…} }

   ## 2026-12-08 从「系统设置」搬到「订单」页
   需求：「有一些可以从系统设置里面拿出来」。支付配置与订单是同一件事的
   两面——订单是钱进来了，支付配置是钱怎么进来的。放在设置页时，改一个
   商户号要跨页面找，而排查「下单报错」又得回来看订单。
   现在两者在同页的两个标签里。

   ## 密钥只写不读
   后端只回布尔标记，输入框永远留空。已配置时提示「留空保持不变」，
   想换密钥就填新的，不想换直接保存（空值不会被当成清空）。
   ============================================================ */
'use strict';

const AdminPayConfig = (() => {

  const esc = App.esc;

  /**
   * 生成配置卡 HTML
   * @param {object} s pay_settings 返回值
   */
  function card(s) {
    s = s || {};
    // 密钥永不回显：后端只给布尔。已配置时输入框留空并提示「留空保持不变」，
    // 这样管理员想换密钥就填新的，不想换就直接保存（空值不会被当成清空）。
    const keyHint = s.pay_api_key_set ? '已配置（留空保持不变）' : '未配置';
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
      <button class="btn primary" id="pay-save">保存支付配置</button>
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

  /** 绑定保存事件（root 默认为整页，传容器时只在该容器内找） */
  function mount(root) {
    const scope = root || document;
    const btn = scope.querySelector('#pay-save');
    if (!btn) return;
    btn.addEventListener('click', async () => {
      const body = {};
      scope.querySelectorAll('input[name^="pay_"]').forEach(el => {
        // 密钥留空 = 保持原值，不提交（提交空串后端也当保持，但少传更清晰）
        if (el.name === 'pay_api_key' && el.value === '') return;
        body[el.name] = el.value;
      });
      try {
        // method/body/csrf 三个都不能省：
        //   method: 'POST' —— Api.call 的默认方法是 GET，而 pay_set 没登记 ro，
        //     requireWriteMethodRO 会直接回 405「该接口仅支持 POST」。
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

// 挂到 window：顶层 const 在浏览器里**不会**自动变成 window 属性，
// 而调用方（admin-logs.js / admin-pay-orders.js / admin-products.js）
// 用的是 `window.AdminPayConfig ? ... : ''` 这种存在性判断。
//
// 不挂的后果不是报错，是**静默渲染成空字符串**：标签页点开一片空白，
// F12 控制台一个字都没有（三元表达式永远走 else 分支）。
// 2026-12-09 实测：日志页「保留期与清理」、商品页「额度包用尽」、
// 支付页配置卡三处同时空白，就是这个原因。
window.AdminPayConfig = AdminPayConfig;
