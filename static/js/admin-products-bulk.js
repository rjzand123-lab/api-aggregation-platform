/* ============================================================
   管理后台 · 商品 · 批量库存调整（admin-products-bulk.js）

   为什么单独一个文件：列表页（admin-products-list.js）已经 134 行，
   而批量操作是「整货架」的交互，与单行补货的语义、风险、确认强度都不同。

   后端：POST /api/admin.php?route=product_stock_bulk
         body { op: "restock" | "deduct", amount: N }
         → { op, amount, affected, stock_sum }

   ## 两种操作的风险等级不同

   · 补货（restock）可逆：多补了再扣回去即可 → 普通弹窗
   · 扣减（deduct）**不可逆**：扣掉的库存没有任何记录，恢复只能靠
     管理员记得原来是多少 → 必须二次确认，且确认按钮用危险色

   依赖：common.js（App.modal / App.flash）、api.js、admin-products-util.js
   ============================================================ */
'use strict';

window.AdminProductsBulk = (() => {
  const { T } = window.AdminProductsUtil;

  // 与后端 productBulkMax 保持一致（防「多打几个零」）
  const BULK_MAX = 100000;

  /**
   * 批量调整弹窗
   *
   * @param {string} op   "restock" | "deduct"
   * @param {object} opts { total, onDone, apiErr }
   *                      total = 当前全站剩余库存合计，用于预览「调整后」
   */
  function open(op, opts) {
    const o = opts || {};
    const apiErr = o.apiErr || (e => App.flash(e.message, true));
    const isDeduct = op === 'deduct';
    const total = +o.total || 0;
    // 默认值刻意不同：补货默认 10（常见补货量），扣减默认空——
    // 扣减是不可逆操作，不该给一个「直接点确认就能执行」的默认值
    const def = isDeduct ? '' : 10;
    // 初始预览必须与输入框默认值一致：默认 10 就显示「合计 + 10×商品数」。
    // 直接写 total 会让弹窗一打开就自相矛盾（框里是 10，预览却说不变）。
    const initialPreview = isDeduct
      ? '≥ 0'
      : String(total + (+def) * (+o.count || 0));

    App.modal(`
      <div class="modal" style="max-width:440px;">
        <button class="modal-close" data-close>×</button>
        <h3>${isDeduct ? '批量扣减库存' : '批量补货'}</h3>
        <p class="modal-sub">对<b>全部商品</b>统一${isDeduct ? '扣减' : '增加'}同一个数量。
          当前全站剩余库存合计 <b>${total}</b>。</p>
        <div class="ff">
          <input type="number" id="bulk-amount" min="1" max="${BULK_MAX}" step="1"
                 value="${def}" placeholder=" ">
          <label>每个商品${isDeduct ? '扣减' : '补货'}数量</label>
        </div>
        <p class="ff-hint">调整后全站合计约：<b id="bulk-after">${initialPreview}</b>
          <span class="muted">（单次上限 ${BULK_MAX}）</span></p>
        <p class="ff-hint" style="color:#e0685f;">
          ${isDeduct
            ? '扣减不可撤销：被扣掉的库存没有记录，恢复只能手动补回。库存不足的商品会直接归零，不会变成负数。'
            : '补货只增加，不覆盖已有库存；补多了可以再扣回去。'}
        </p>
        <div class="modal-actions">
          <button type="button" class="btn ghost" data-close>取消</button>
          <button type="button" class="btn ${isDeduct ? 'danger' : 'primary'}" id="bulk-go">
            ${isDeduct ? '确认扣减' : '确认补货'}</button>
        </div>
      </div>`, false);

    const input = document.getElementById('bulk-amount');
    const after = document.getElementById('bulk-after');

    // 实时预览：补货是简单相加；扣减每件最多减到 0，无法精确预演
    // （各商品余量不同），所以扣减只给下限提示，不假装算得准。
    function preview() {
      const n = Math.floor(+input.value || 0);
      if (isDeduct) {
        after.textContent = '≥ 0（各商品分别夹住下界）';
        return;
      }
      after.textContent = String(total + n * (o.count || 0));
    }
    input.addEventListener('input', preview);
    input.focus();
    if (def) input.select();

    document.getElementById('bulk-go').addEventListener('click', () => {
      const amount = Math.floor(+input.value || 0);
      if (amount < 1) { App.flash('数量必须大于 0', true); return; }
      if (amount > BULK_MAX) { App.flash('单次不能超过 ' + BULK_MAX, true); return; }
      if (!isDeduct) { run(op, amount, apiErr, o); return; }
      // 不可逆操作：再问一次，并把后果写进问题本身
      App.confirmDialog(
        // confirmDialog 内部走 App.esc 转义，传纯文本即可（不要写 ** 之类标记）
        '确认给「全部商品」各扣减 ' + amount + ' 份库存？此操作不可撤销，'
          + '被扣掉的库存没有任何记录，恢复只能手动补回。',
        () => run(op, amount, apiErr, o));
    });
  }

  /** 真正发请求（两种操作共用） */
  async function run(op, amount, apiErr, o) {
    try {
      const r = await Api.call('/api/admin.php?route=product_stock_bulk', {
        method: 'POST', body: { op: op, amount: amount }, csrf: true,
      });
      const n = (r && r.affected) || 0;
      App.flash((op === 'deduct' ? '已扣减 ' : '已补货 ')
        + amount + ' × ' + n + ' 个商品，全站合计 '
        + ((r && r.stock_sum) ?? '—'));
      if (typeof o.onDone === 'function') o.onDone();
    } catch (e) { apiErr(e); }
  }

  return { open, BULK_MAX };
})();
