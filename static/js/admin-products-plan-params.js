/* ============================================================
   管理后台 · 商品页 /「额度包参数」入口

   字段与风险分组增加后，卡片 HTML 和写请求分开维护：
   -render.js 生成表单，-actions.js 处理差异、确认和请求。
   两个分片必须先于本文件加载；调用方只使用这里的 card/mount。
   ============================================================ */
'use strict';

const AdminProductsPlanParams = (() => {
  function card(data) {
    return window.AdminProductsPlanParamsRender.card(data);
  }

  function mount(view) {
    if (!view) return;
    window.AdminProductsPlanParamsActions.mount(view);
  }

  return { card, mount };
})();

window.AdminProductsPlanParams = AdminProductsPlanParams;
