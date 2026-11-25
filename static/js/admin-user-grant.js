/* ============================================================
   管理后台 · 用户设置弹窗内「额外额度」子弹窗

   功能（2026-11-24 需求）：
     给某个用户临时开放比其等级更高的档位（如免费用户 → 高级/付费），
     但不是指定某个模型，而是「该档位上存在的模型都能调」，只受 token 总量约束。

   三种扣费模式：
     不扣余额（纯白送） / 照常扣费 / 半价扣费（默认）

   设计约束：
     - 档位勾选只列「比该等级更高」的档，本来就能用的档位置灰并说明
       「本来就有」，避免管理员误以为赠送了更多权限
     - 保存时不覆盖已用量（后端保证），因此这里有独立的「清零」按钮
     - 所有状态文案由后端 status_name 给出，前端不自己判过期/用尽

   本文件原 276 行，已按「表单构建 / 动作绑定」拆分：
     · admin-user-grant-util.js     档位定义、数字与徽标工具
     · admin-user-grant-form.js     弹窗 HTML 构建
     · admin-user-grant-actions.js  保存 / 清零 / 收回 / 消耗明细
   对外接口保持不变：AdminUserGrant.open(u, opts)

   依赖：common.js（App.modal/App.esc/App.flash）、api.js（Api.call）
   ============================================================ */
'use strict';

const AdminUserGrant = (() => {

  /**
   * 打开额度配置弹窗。
   *
   * @param {object} u       用户行
   * @param {object} opts    { onChanged, apiErr }
   */
  async function open(u, opts) {
    const o = opts || {};
    const apiErr = o.apiErr || (e => App.flash(e.message, true));
    const onChanged = o.onChanged || (() => {});

    // 先读服务端现状（不能直接用列表行：列表只有摘要，没有扣费模式等细节）
    //
    // 为什么用 async/await 而不是 .then().catch(apiErr)：
    // .catch(apiErr) 会把**渲染阶段的编程错误**（如 res 为 undefined 时
    // 取属性）也一并吞掉，只弹一句笼统的接口错误，真正的 bug 既不出现在
    // 界面上、也不会冒泡到调试面板（被 catch 吃掉后就不再是
    // unhandledrejection）。拆成两段后：接口错误 → apiErr 提示；
    // 渲染错误 → 原样抛出，调试面板能捕获到完整堆栈。
    let data;
    try {
      data = await Api.call('/api/admin.php?route=user_grant_get', {
        method: 'POST', body: { id: +u.id }, csrf: true,
      });
    } catch (e) {
      apiErr(e);
      return;
    }
    render(u, data, apiErr, onChanged);
  }

  function render(u, d, apiErr, onChanged) {
    const close = App.modal(AdminUserGrantForm.build(u, d));

    // 保存 / 清零 / 收回
    AdminUserGrantActions.bind({ u, close, apiErr, onChanged });
    // 消耗明细：异步加载，不阻塞弹窗打开
    AdminUserGrantActions.loadUsage(u);
  }

  return { open };
})();
