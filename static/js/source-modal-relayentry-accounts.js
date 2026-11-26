/* ============================================================
   反代渠道编辑弹窗 · 账号行增删与子模块挂载
   ------------------------------------------------------------
   从 source-modal-relayentry.js 的 open() 抽出（原 open 函数 214 行，
   文件 469 行，均超硬上限）。

   职责：账号行的「删除按钮绑定 / 添加按钮 / 身份-积分-设备-签到子模块挂载」。
   这一块是「点了没反应」类 bug 的高发区（见下方 mount 注释），
   单独成文件便于对照排查。
   ============================================================ */
'use strict';

const SourceModalRelayEntryAccounts = (() => {

  /**
   * 绑定账号行相关交互
   * @param {object} ctx { src, apiBase, models }
   */
  function bind(ctx) {
    const { src, apiBase, models } = ctx;
const bindSkeyRow = el => el.querySelector('.skey-del')?.addEventListener('click', () => {
  el.remove();
  if (typeof SourceAccountInfo !== 'undefined') SourceAccountInfo.refresh();
});
document.querySelectorAll('.skey-row').forEach(bindSkeyRow);
document.getElementById('skey-add').addEventListener('click', () => {
  const list = document.getElementById('skey-list');
  const div = document.createElement('div');
  div.innerHTML = SourceModalRelayEntryRow.accountRowHtml({ note: '', key_value: '', enabled: true }, 0);
  const el = div.firstElementChild;
  list.appendChild(el);
  bindSkeyRow(el);
  if (typeof SourceAccountInfo !== 'undefined') {
    SourceAccountInfo.bindRow(el);
    SourceAccountInfo.refresh();
  }
});

// ---- 额度包显示开关（渠道级，见 source-modal-credit-pkg.js）----
//
// 联动规则：①关 → ②置灰禁用。切换后要立刻重画账号行里的套餐明细，
// 否则开关看起来没生效（明细是渲染时过滤的，不是 CSS 隐藏）。
if (typeof SourceModalCreditPkg !== 'undefined') {
  SourceModalCreditPkg.bind(() => {
    if (typeof SourceAccountInfo !== 'undefined') SourceAccountInfo.refresh();
  });
}

// ---- 账号身份 / 积分 / 设备身份 / 最近签到 ----
//
// 统一在这里把 call 注入进去（2026-11-23 修复「查积分点了没反应」）：
// 之前 SourceAccountInfo.mount 只传了协议与源 id，「查积分」按钮的
// 事件委托（bindCreditButtons）全项目没人调用，按钮就是个死控件。
const adminCall = (route, body) =>
  Api.call(apiBase + '?route=' + route, { method: 'POST', body, csrf: true });
if (typeof SourceAccountInfo !== 'undefined') {
  document.querySelectorAll('.skey-row').forEach(el => SourceAccountInfo.bindRow(el));
  SourceAccountInfo.mount(
    src?.protocol || '',
    src ? src.id : 0,
    adminCall,
    SourceAccountInfo.defaultCreditRoute(src?.protocol || '')
  );
}
// 账号行「测试」按钮：把模型列表交给它（弹窗里勾选的模型）
//
// 反代走 trae_test_account（路由名沿用历史，服务端已按源协议分派，
// 不再假定 Trae——见 internal/httpsrv/adminrelay-trae-test.go）。
// collect：把弹窗当前配置一并上传，未保存的新行/改过的 base_url 才能测。
if (typeof SourceAccountTest !== 'undefined') {
  SourceAccountTest.bind(adminCall, models || [], {
    route: 'trae_test_account',
    sourceId: src ? src.id : 0,
    protocol: src?.protocol || '',
    collect: () => (typeof SourceModalTestConfig !== 'undefined')
      ? SourceModalTestConfig.collect({ srcId: src ? src.id : 0, models })
      : null,
  });
}
if (typeof SourceAccountDevice !== 'undefined') {
  SourceAccountDevice.mount({
    call: adminCall,
    sourceId: src ? src.id : 0,
    protocol: src?.protocol || '',
  });
}
if (typeof SourceAccountBulk !== 'undefined') {
  SourceAccountBulk.init({ srcId: src ? src.id : 0, protocol: src?.protocol || '', apiBase });
}

// ---- 模型区（无状态渲染模块复用）----
  }

  return { bind };
})();
