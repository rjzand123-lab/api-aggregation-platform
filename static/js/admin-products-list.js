/* ============================================================
   管理后台 · 商品 · 列表渲染与补货弹窗（admin-products-list.js）

   为什么从 admin-products.js 拆出：列表的 HTML 很长（每行 7 列 + 4 个按钮），
   补货弹窗又是独立交互；两者都不涉及「什么时候加载、点了之后调哪个接口」，
   与主控的职责边界很清晰。

   后端：GET  /api/admin.php?route=products_list → { items:[…], total }
         POST /api/admin.php?route=product_restock → { id, stock }
         · add 是「本次补货增量」，上限 100000（后端校验，这里先拦一次，
           免得用户填 99999999 白等一次往返）

   依赖：common.js（App.modal / App.esc / App.flash）、api.js、
         admin-products-util.js（须先于本文件加载）
   ============================================================ */
'use strict';

window.AdminProductsList = (() => {
  const { T, kindBadge, priceText, maskText, tok } = window.AdminProductsUtil;

  // 补货单次上限：与后端 product_restock 的校验保持一致。
  // 上限本身是防「多打几个零」的，不是业务规则，所以两端用同一个数。
  const RESTOCK_MAX = 100000;

  /** 上架状态徽标 */
  function enabledBadge(on) {
    return +on === 1
      ? '<span class="badge ok">已上架</span>'
      : '<span class="badge off">已下架</span>';
  }

  /** 库存单元格：0 标红（这是列表里最需要一眼看到的信息） */
  function stockCell(p) {
    const n = +p.stock || 0;
    if (n <= 0) return '<b style="color:#e0685f;">0（已售罄）</b>';
    if (n <= 5) return '<b style="color:#ffa94d;">' + n + '</b>';
    return '<b>' + n + '</b>';
  }

  /**
   * 额度单元格的分项附注（2026-12-06）
   *
   * 只给分项商品显示三项数字：历史商品（三项全 0）多一行「—」纯属噪音，
   * 而管理员最需要一眼看出的恰恰是「这个商品到底按哪种口径发货」。
   */
  function partsNote(p) {
    const h = +p.tokens_hit || 0, m = +p.tokens_miss || 0, o = +p.tokens_out || 0;
    if (!h && !m && !o) return '';
    return '<div class="muted" style="font-size:var(--fs-1, 11px);">分项 '
      + T(tok(h)) + ' / ' + T(tok(m)) + ' / ' + T(tok(o)) + '</div>';
  }

  /** 单行 HTML */
  function row(p) {
    return `<tr data-id="${+p.id}">
      <td>${T(p.name)}
        ${p.remark ? '<div class="muted" style="font-size:var(--fs-1, 11px);">' + T(p.remark) + '</div>' : ''}</td>
      <td>${kindBadge(p.kind)}</td>
      <td>${priceText(p.price_fen)}</td>
      <td>${stockCell(p)}</td>
      <td class="muted">${+p.sold || 0}</td>
      <td class="muted" style="font-size:var(--fs-1, 11px);">${T(maskText(p.tier_mask))}</td>
      <td class="muted" style="font-size:var(--fs-1, 11px);">${T(tok(p.token_limit))}
        ${partsNote(p)}</td>
      <td>${enabledBadge(p.enabled)}</td>
      <td><div class="row-actions">
        <button type="button" class="btn sm ghost" data-act="restock" data-id="${+p.id}">补货</button>
        <button type="button" class="btn sm ghost" data-act="edit" data-id="${+p.id}">编辑</button>
        <button type="button" class="btn sm ghost" data-act="toggle" data-id="${+p.id}">${+p.enabled === 1 ? '下架' : '上架'}</button>
        <button type="button" class="btn sm danger" data-act="del" data-id="${+p.id}">删除</button>
      </div></td>
    </tr>`;
  }

  /**
   * 整张表
   * @param {Array} items products_list 返回的 items
   */
  function table(items) {
    const rows = (items || []).map(row).join('');
    return `<table>
      <tr>
        <th>名称</th><th>类型</th><th>价格</th><th>剩余库存</th><th>已售</th>
        <th>档位</th><th>额度</th><th>状态</th><th>操作</th>
      </tr>
      <tbody id="prod-rows">${rows || '<tr><td colspan="9" class="empty">还没有商品，点右上角「新建商品」开始</td></tr>'}</tbody>
    </table>`;
  }

  /**
   * 补货弹窗
   *
   * 用 input 而不是 prompt()：prompt 在部分浏览器被拦截、也不做校验，
   * 更重要的是它无法显示「当前库存 → 补货后」的对照，
   * 管理员得自己算，算错就是多发或少发。
   *
   * @param {object}   p    商品行
   * @param {object}   opts { onDone, apiErr }
   */
  function restock(p, opts) {
    const o = opts || {};
    const apiErr = o.apiErr || (e => App.flash(e.message, true));
    const cur = +p.stock || 0;

    App.modal(`
      <div class="modal" style="max-width:420px;">
        <button class="modal-close" data-close>×</button>
        <h3>补货 · ${T(p.name)}</h3>
        <p class="modal-sub">当前剩余库存 <b>${cur}</b>，补货只增加，不会覆盖已有库存。</p>
        <div class="ff">
          <input type="number" id="restock-add" min="1" max="${RESTOCK_MAX}" step="1" value="10" placeholder=" ">
          <label>本次补货数量</label>
        </div>
        <p class="ff-hint">补货后库存：<b id="restock-after">${cur + 10}</b>
          <span class="muted">（单次上限 ${RESTOCK_MAX}）</span></p>
        <div class="modal-actions">
          <button type="button" class="btn ghost" data-close>取消</button>
          <button type="button" class="btn primary" id="restock-go">确认补货</button>
        </div>
      </div>`, false);

    const input = document.getElementById('restock-add');
    const after = document.getElementById('restock-after');
    // 实时预览「补货后」，避免管理员心算错
    input.addEventListener('input', () => {
      const add = +input.value || 0;
      after.textContent = String(cur + add);
    });
    input.focus();
    input.select();

    document.getElementById('restock-go').addEventListener('click', async () => {
      const add = Math.floor(+input.value || 0);
      if (add < 1) { App.flash('补货数量必须大于 0', true); return; }
      if (add > RESTOCK_MAX) { App.flash('单次补货不能超过 ' + RESTOCK_MAX, true); return; }
      try {
        const r = await Api.call('/api/admin.php?route=product_restock', {
          method: 'POST', body: { id: +p.id, add: add }, csrf: true,
        });
        // 后端回补货后的新库存，直接用它报数，不用前端自己再加一遍
        App.flash('已补货 ' + add + '，当前库存 ' + ((r && r.stock) ?? (cur + add)));
        if (typeof o.onDone === 'function') o.onDone();
      } catch (e) { apiErr(e); }
    });
  }

  return { table, restock, RESTOCK_MAX };
})();
