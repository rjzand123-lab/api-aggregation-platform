/* ============================================================
   个人中心 · 请求日志顶部金额条（余额 / 今日消费 / 累计消费）
   ------------------------------------------------------------
   为什么单独一个文件：自用模式下「余额/消费」整套付费概念不存在，
   而日志页在自用模式仍要能用（排障工具）。本文件由
   internal/app/selfuse.go 的 selfUseAssetOverrides 在自用模式下换成
   空占位（static/selfuse/user-logs-amounts-stub.js）——直接访问
   /static/js/user-logs-amounts.js 也就看不到「余额」字样。
   拆出来比在 user-logs.js 里塞 if 更彻底：if 只能隐藏渲染，源码仍可读。

   数据由 route=logs 响应的 amounts 字段提供（后端 userlogs_amounts.go），
   口径与钱包页一致；amounts 为 null（自用模式）时本模块返回空串。
   ============================================================ */
'use strict';

window.UserLogAmounts = (() => {

  const T = s => App.esc(s === undefined || s === null ? '' : String(s));
  const money = v => '¥' + (+v || 0).toFixed(2);

  /** 三个数字卡；a 为 null/undefined 时返回空串（不渲染） */
  function card(a) {
    if (!a) return '';
    return `
      <div class="stats" style="margin-bottom:20px;">
        <div class="stat"><div class="num">${T(money(a.balance))}</div><div class="label">当前余额</div></div>
        <div class="stat"><div class="num">${T(money(a.today))}</div><div class="label">今日消费</div></div>
        <div class="stat"><div class="num">${T(money(a.total))}</div><div class="label">累计消费</div></div>
      </div>`;
  }

  return { card };
})();
