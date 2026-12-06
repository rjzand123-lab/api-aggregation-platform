/* ============================================================
   管理后台 · 商品 · 新建 / 编辑弹窗（admin-products-form.js）

   为什么从 admin-products.js 拆出：主控要管列表渲染、四类行内动作与
   补货弹窗，已经接近 200 行；弹窗这边字段多（类型联动、元→分换算、
   档位勾选），混在一起必然超 240 死线。

   后端：POST /api/admin.php?route=product_save
         body { id?, name, kind, price_fen, tier_mask, token_limit,
                expire_days, stock, sort, remark }
         · id 缺省或为 0 = 新建
         · stock 只在新建时生效，已有商品改库存必须走 product_restock。
           后端刻意这样收口：编辑表单里手滑改库存会把真实库存覆盖掉，
           而库存是「卖出去多少」的事实，不该被一次表单提交抹平。

   依赖：common.js（App.modal / App.esc / App.flash）、api.js、
         admin-products-util.js（须先于本文件加载）
   ============================================================ */
'use strict';

window.AdminProductsForm = (() => {
  const { T, KINDS, fenToYuan, yuanToFen, tierBoxes, readMask, partsFields } = window.AdminProductsUtil;

  /** 表单字段取值（不用 form.name 这类写法：控件的 name 会遮蔽表单自身属性） */
  function fld(name) {
    return document.querySelector('#prod-form [name="' + name + '"]');
  }

  /**
   * 类型联动：充值不需要档位与额度，留着可填会让管理员以为充值也能带额度
   *（后端收到 topup 会忽略这两个字段，界面上「填了却没用」是最坏的体验）
   */
  function bindKindSwitch() {
    const sel = document.getElementById('prod-kind');
    const tip = document.getElementById('prod-kind-tip');
    const box = document.getElementById('prod-grant-box');
    if (!sel) return;
    const sync = () => {
      const k = KINDS.find(x => x.v === sel.value) || KINDS[0];
      if (tip) tip.textContent = k.tip;
      const off = sel.value === 'topup';
      if (!box) return;
      // 置灰而不是隐藏：管理员能看见「这里有档位/额度」，但知道充值用不上，
      // 比整块消失更容易理解「为什么充值没有档位」
      box.style.opacity = off ? '.45' : '1';
      box.querySelectorAll('input, select').forEach(el => { el.disabled = off; });
    };
    sel.addEventListener('change', sync);
    sync();
  }

  /**
   * 打开新建 / 编辑弹窗
   * @param {object|null} p    商品行；null 或省略 = 新建
   * @param {object}      opts { onDone, apiErr }
   */
  function open(p, opts) {
    const o = opts || {};
    const apiErr = o.apiErr || (e => App.flash(e.message, true));
    const isNew = !p;
    const d = p || {
      kind: 'quota', price_fen: 0, tier_mask: 0, token_limit: 0,
      expire_days: 0, stock: 0, sort: 0, remark: '',
    };

    App.modal(`
      <div class="modal" style="max-width:560px;">
        <button class="modal-close" data-close>×</button>
        <h3>${isNew ? '新建商品' : '编辑商品'}</h3>
        <p class="modal-sub">${isNew
          ? '保存后用户端立即可见（需已上架且库存 > 0）。'
          : '库存不在这里改：请用列表里的「补货」按钮，避免手滑覆盖真实库存。'}</p>
        <form id="prod-form">
          <div class="ff">
            <input type="text" name="name" maxlength="100" value="${T(d.name || '')}" placeholder=" " required>
            <label>商品名称</label>
          </div>

          <div class="ff">
            <select name="kind" id="prod-kind">
              ${KINDS.map(k => '<option value="' + k.v + '"' +
                (d.kind === k.v ? ' selected' : '') + '>' + k.name + '</option>').join('')}
            </select>
            <label>商品类型</label>
          </div>
          <p class="ff-hint" id="prod-kind-tip"></p>

          <div class="ff">
            <input type="number" name="price" step="0.01" min="0.01" max="50000"
              value="${fenToYuan(d.price_fen)}" placeholder=" " required>
            <label>售价（元）</label>
          </div>
          <p class="ff-hint">单笔 0.01 – 50000 元。下限放到 0.01 是为了能建测试包
            验证支付链路（平台实测 1 分可下单）；正式售卖不要定这么低——
            平台手续费会高于订单金额本身。</p>

          <div id="prod-grant-box">
            <label style="margin-top:10px;">解锁档位</label>
            <div id="prod-tiers">${tierBoxes(d.tier_mask, 'prod')}</div>
            <div class="ff">
              <input type="number" name="token_limit" min="0" step="1000"
                value="${+d.token_limit || 0}" placeholder=" ">
              <label>token 总额度</label>
            </div>
            <p class="ff-hint">0 = 不限量；发货时写进额度包的 token_limit。
              填了下方的分项额度后，这里会被三项之和覆盖（展示用）</p>

            ${partsFields(d)}

            <!-- 自动换算（2026-12-06）：售价与 token 双向联动 -->
            <div class="plan-calc" id="plan-calc">
              <div class="plan-calc-row">
                <button type="button" class="btn ghost sm" id="plan-fill-token">
                  按售价算 token
                </button>
                <button type="button" class="btn ghost sm" id="plan-fill-price">
                  按 token 算售价
                </button>
                <button type="button" class="btn ghost sm" id="plan-split-parts">
                  拆三项
                </button>
              </div>
              <p class="plan-calc-out" id="plan-calc-out">—</p>
            </div>
            <div class="ff">
              <input type="number" name="expire_days" min="0" max="3650"
                value="${+d.expire_days || 0}" placeholder=" ">
              <label>有效期天数</label>
            </div>
            <p class="ff-hint">0 = 永久；发货时按「今天 + N 天」算额度包到期</p>
          </div>

          ${isNew ? `
          <div class="ff" style="margin-top:12px;">
            <input type="number" name="stock" min="0" step="1" value="${+d.stock || 0}" placeholder=" ">
            <label>初始库存</label>
          </div>
          <p class="ff-hint">建好后用列表里的「补货」按钮追加</p>` : ''}

          <div class="ff" style="margin-top:12px;max-width:180px;">
            <input type="number" name="sort" min="0" step="1" value="${+d.sort || 0}" placeholder=" ">
            <label>排序</label>
          </div>
          <p class="ff-hint">数字越小越靠前（用户端按它排序）</p>

          <div class="ff" style="margin-top:12px;">
            <input type="text" name="remark" maxlength="200" value="${T(d.remark || '')}" placeholder=" ">
            <label>商品描述（可选，用户端可见）</label>
          </div>
          <p class="ff-hint">显示在用户端商品卡片上。写卖点，不要写具体渠道名——
            渠道会变，写死就得改代码。<br>留空则不显示描述行。</p>

          <div class="modal-actions">
            <button type="button" class="btn ghost" data-close>取消</button>
            <button type="submit" class="btn primary">${isNew ? '创建' : '保存'}</button>
          </div>
        </form>
      </div>`, false);

    bindKindSwitch();
    // 售价 ↔ token 自动换算（实现在 admin-products-plan-calc.js）
    if (window.AdminProductsPlanCalc) window.AdminProductsPlanCalc.bind();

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


  return { open };
})();