/* ============================================================
   管理后台 · 商品 · 新建 / 编辑弹窗的提交逻辑（admin-products-form-submit.js）
   职责：把弹窗表单的「字段校验 → 组装请求体 → POST product_save」这一段
         独立出来：必填/价格区间校验、充值类与额度类的字段分叉、档位必选校验。
   关联：从 admin-products-form.js 拆出（原文件 218 行，200 目标线之上）。
         那边同时管「弹窗 HTML 模板」与「提交校验/组装」，是两件可独立
         理解的事；提交侧规则（充值不带档位/额度、三项之和覆盖 token_limit、
         库存只在新建时提交）与后端 ValidateProductPrice 一一对应，
         集中在一处才好核对。
         表单取值函数 fld 由 admin-products-form.js 注入（它按 #prod-form
         前缀取控件），本文件不重复实现。
   依赖：common.js（App.flash）、api.js（Api.call）、
         admin-products-util.js（yuanToFen / readMask）
   ============================================================ */
'use strict';

window.AdminProductsFormSubmit = (() => {
  const { yuanToFen, readMask } = window.AdminProductsUtil;

  /**
   * 绑定提交事件
   *
   * @param {object} ctx
   *   fld     {function} name => 表单控件（由调用方按 #prod-form 取值）
   *   isNew   {boolean}  是否新建（新建才提交初始库存）
   *   product {object}   编辑时的商品行（取 id）
   *   apiErr  {function} 错误提示
   *   onDone  {function} 保存成功后的回调（刷新列表）
   */
  function bind(ctx) {
    const fld = ctx.fld;
    const isNew = ctx.isNew;
    const p = ctx.product;
    const apiErr = ctx.apiErr;
    const o = { onDone: ctx.onDone };

    document.getElementById('prod-form').addEventListener('submit', async ev => {
      ev.preventDefault();
      const name = (fld('name').value || '').trim();
      if (!name) { App.flash('商品名称不能为空', true); return; }
      // 下限 0.01 元（1 分）：允许建测试包，与后端 ValidateProductPrice 同口径
      const priceFen = yuanToFen(fld('price').value);
      if (priceFen < 1 || priceFen > 5000000) {
        App.flash('售价必须在 0.01 – 50000 元之间', true);
        return;
      }
      const kind = fld('kind').value;
      const isTopup = kind === 'topup';
      // 分项额度三项（2026-12-06）：充值类不带额度，传 0 让库里的值与
      // 发货逻辑严格对应。三项全 0 = 历史商品，与改造前的商品行为一致。
      const parts = isTopup ? { hit: 0, miss: 0, out: 0 } : {
        hit: +fld('tokens_hit').value || 0,
        miss: +fld('tokens_miss').value || 0,
        out: +fld('tokens_out').value || 0,
      };
      const body = {
        name: name,
        kind: kind,
        price_fen: priceFen,
        // 充值类商品不带档位与额度：传 0 而不是「不管它」，
        // 让库里的值与发货逻辑严格对应，事后查数据不会出现「充值是档位包」的错觉
        tier_mask: isTopup ? 0 : readMask('prod'),
        token_limit: isTopup ? 0 : (+fld('token_limit').value || 0),
        // 三项额度一并提交：后端在落库前用三项之和覆盖 token_limit，
        // 所以即使上面那个输入框被管理员忘改，也不会出现展示与发货不一致。
        tokens_hit: parts.hit,
        tokens_miss: parts.miss,
        tokens_out: parts.out,
        expire_days: isTopup ? 0 : (+fld('expire_days').value || 0),
        sort: +fld('sort').value || 0,
        remark: (fld('remark').value || '').trim(),
      };
      // 档位包/额度包至少要有一个档位，否则发货后用户拿不到任何权限
      if (!isTopup && !body.tier_mask) {
        App.flash('请至少勾选一个解锁档位', true);
        return;
      }
      if (isNew) body.stock = +fld('stock').value || 0;
      else body.id = +p.id;
      try {
        await Api.call('/api/admin.php?route=product_save', {
          method: 'POST', body: body, csrf: true,
        });
        App.flash(isNew ? '已创建商品' : '已保存');
        if (typeof o.onDone === 'function') o.onDone();
      } catch (e) { apiErr(e); }
    });
  }

  return { bind: bind };
})();
