/* ============================================================
   管理后台 · 用户设置弹窗内「额外额度」子弹窗（多批次版）

   功能（2026-11-25 改造）：
     给某个用户临时开放比其等级更高的档位，可以**发多份**，
     每份有自己的 token 额度与到期时间，互不影响。

   典型场景（需求原话）：
     「赠送 7 天额度，用了剩 200，我又给他发放了新的额度」
     → 旧的 200 在自己到期日作废，新份不受影响。

   三种扣费模式：
     不扣余额（纯白送） / 照常扣费 / 半价扣费（默认）

   设计约束：
     - 档位勾选只列「比该等级更高」的档，本来就能用的档位置灰并说明
       「本来就有」，避免管理员误以为赠送了更多权限
     - 改某一批不覆盖已用量（后端保证），因此每行有独立的「清零」按钮
     - 所有状态文案由后端 status_name 给出，前端不自己判过期/用尽
     - 没有「保存整份」的入口：新增走 add，修改必须指定 batch_id，
       从接口层面杜绝「以为在追加、实际覆盖了旧的」这种误操作

   本文件原 276 行，已按「表单构建 / 动作绑定」拆分：
      · admin-user-grant-util.js     档位定义、数字与徽标工具
      · admin-user-grant-form.js     弹窗 HTML 构建（含批次列表与新增表单）
      · admin-user-grant-actions.js  新增 / 改份 / 清零 / 收回 / 消耗明细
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
    // 动作层需要原始的批次数据来渲染「改这份」表单，挂在模块上传递，
    // 避免把整个 d 再穿过一层参数（调用点多、易漏）。
    AdminUserGrantActions._d = d;
    AdminUserGrantActions._batches = d.batches || [];

    const close = App.modal(AdminUserGrantForm.build(u, d));
    // 动作成功后重开弹窗：多批次改动会影响整个列表，重开最可靠
    const reopen = () => open(u, { onChanged, apiErr });

    AdminUserGrantActions.bind({ u, close, apiErr, onChanged, reopen });
    // 消耗明细：异步加载，不阻塞弹窗打开
    AdminUserGrantActions.loadUsage(u);
  }

  return { open };
})();
