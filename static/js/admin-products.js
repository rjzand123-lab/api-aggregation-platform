/* ============================================================
   管理后台 · 商品（yqapi/products.html）

   职责：拉商品列表、统计条、行内动作分发（补货/编辑/上下架/删除）。
   渲染与弹窗分别拆到：
     · admin-products-util.js  类型定义、金额换算、档位与 token 展示
     · admin-products-form.js  新建/编辑弹窗
     · admin-products-list.js  表格渲染 + 补货弹窗

   后端（见 docs/商品系统设计.md 与 internal/httpsrv/adminproducts.go）：
     GET  ?route=products_list   → { items:[…], total }
     POST ?route=product_save    → { id }        id 缺省=新建
     POST ?route=product_restock → { id, stock }  add=增量
     POST ?route=product_delete  → {}

   为什么上下架复用 product_save 而不是单独的 product_toggle：
   后端没有 product_toggle 这条路由——两个入口改同一个字段，必然有一处
   忘记同步。

   但 product_save 是**全量提交**语义，不是 PATCH：后端 updateProduct 按
   传入值覆盖整行，name 为空直接判参数非法。所以上下架也必须把原行的
   全部字段一起回传；只发 { id, enabled } 会被当成「名字清空」而整单失败。
   为了不把这个坑留给下一个人，请求体统一由 saveBody() 生成。

   依赖：common.js / common-modal.js / api.js / admin-common.js，
         admin-products-util.js、-form.js、-list.js 须先于本文件加载
   ============================================================ */
'use strict';

(async () => {
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');
  const { apiErr } = AdminCommon;

  // 当前页数据：动作回调里要按 id 找回原始行（弹窗需要完整字段），
  // 每次都重新请求一遍列表既慢又可能拿到与用户所见不一致的数据
  let items = [];

  /**
   * 把一行商品转成 product_save 的完整请求体（overrides 覆盖其中若干字段）。
   *
   * 为什么必须全量：后端 updateProduct 按传入值覆盖整行，缺 name 会被
   * 校验拦下。只发改动字段在「编辑」里能过（弹窗本来就全量），
   * 但「上下架」只发 { id, enabled } 时一定失败——所以统一从这里生成。
   *
   * 注意 stock 不在其中：后端 updateProduct 明确不更新 stock / sold，
   * 库存只能经 product_restock 增量修改（防止编辑时手滑覆盖真实库存）。
   */
  function saveBody(p, overrides) {
    return Object.assign({
      id: +p.id,
      name: p.name,
      kind: p.kind,
      price_fen: +p.price_fen || 0,
      tier_mask: +p.tier_mask || 0,
      token_limit: +p.token_limit || 0,
      // 分项额度三项必须全量回传（2026-12-06）：product_save 是全量覆盖语义，
      // 上下架只发 { id, enabled } 会被当成「清空名字」整单失败；
      // 这里漏掉三项则会被当成「把商品改回历史包」——静默改发货口径。
      tokens_hit: +p.tokens_hit || 0,
      tokens_miss: +p.tokens_miss || 0,
      tokens_out: +p.tokens_out || 0,
      expire_days: +p.expire_days || 0,
      sort: +p.sort || 0,
      remark: p.remark || '',
      enabled: +p.enabled === 1 ? 1 : 0,
    }, overrides || {});
  }

  /** 统计条：上架数 / 总库存 / 总已售，三个数都是运营每天要看的口径 */
  function stats(list) {
    const on = list.filter(p => +p.enabled === 1).length;
    const stock = list.reduce((s, p) => s + (+p.stock || 0), 0);
    const sold = list.reduce((s, p) => s + (+p.sold || 0), 0);
    return '<div class="stats">'
      + '<div class="stat"><div class="num">' + list.length + '</div>'
      + '<div class="label">商品总数（上架 ' + on + '）</div></div>'
      + '<div class="stat"><div class="num">' + stock + '</div>'
      + '<div class="label">总剩余库存</div></div>'
      + '<div class="stat"><div class="num">' + sold + '</div>'
      + '<div class="label">累计已售</div></div></div>';
  }

  async function load() {
    view.innerHTML = '<div class="loading">加载中…</div>';
    let d;
    try {
      d = await Api.call('/api/admin.php?route=products_list');
    } catch (e) { return apiErr(e); }
    items = (d && d.items) || [];

    view.innerHTML = '<div class="view-head">'
      + '<h2>商品</h2>'
      + '<div class="row-actions">'
      + '<button class="btn ghost" id="prod-bulk-restock">批量补货</button>'
      + '<button class="btn ghost" id="prod-bulk-deduct">批量扣减</button>'
      + '<button class="btn primary" id="prod-add">＋ 新建商品</button>'
      + '</div></div>'
      + '<p class="hint" style="margin:-8px 0 14px;">'
      + '商品是用户端「购买」区块的货源：用户下单即扣 1 份库存，超时未付款会自动归还。'
      + '库存为 0 时用户端显示「已售罄」且无法下单，需要手动点「补货」。</p>'
      + stats(items)
      + '<div class="card">' + window.AdminProductsList.table(items) + '</div>';

    document.getElementById('prod-add').addEventListener('click', () => {
      window.AdminProductsForm.open(null, { onDone: load, apiErr });
    });
    bindBulk();
    bindRows();
  }

  /**
   * 批量库存动作（补货 / 扣减，作用于全部商品）
   *
   * 为什么放在统计条而不是每行：需求是「一键」，作用于整货架；
   * 单行的「补货」按钮仍然保留（那是「这件商品到货了」的日常操作）。
   *
   * total / count 从当前 items 现算：批量操作后 load() 会重算，
   * 弹窗里的「当前合计」始终与列表显示一致。
   */
  function bindBulk() {
    const total = items.reduce((s, p) => s + (+p.stock || 0), 0);
    const opts = { total: total, count: items.length, onDone: load, apiErr };
    const restock = document.getElementById('prod-bulk-restock');
    const deduct = document.getElementById('prod-bulk-deduct');
    if (restock) restock.addEventListener('click', () => {
      window.AdminProductsBulk.open('restock', opts);
    });
    if (deduct) deduct.addEventListener('click', () => {
      window.AdminProductsBulk.open('deduct', opts);
    });
  }

  /** 行内动作（事件委托：表格随 load 重建，逐个绑定会随刷新泄漏监听器） */
  function bindRows() {
    const tb = document.getElementById('prod-rows');
    if (!tb) return;
    tb.addEventListener('click', ev => {
      const btn = ev.target.closest('[data-act]');
      if (!btn) return;
      const id = +btn.dataset.id;
      const p = items.find(x => +x.id === id);
      if (!p) return;
      const act = btn.dataset.act;
      if (act === 'restock') {
        window.AdminProductsList.restock(p, { onDone: load, apiErr });
        return;
      }
      if (act === 'edit') {
        window.AdminProductsForm.open(p, { onDone: load, apiErr });
        return;
      }
      if (act === 'toggle') {
        const next = +p.enabled === 1 ? 0 : 1;
        // 全量回传原行 + 只改 enabled（见 saveBody 的注释：save 不是 PATCH）
        Api.call('/api/admin.php?route=product_save', {
          method: 'POST', body: saveBody(p, { enabled: next }), csrf: true,
        }).then(() => { App.flash(next ? '已上架' : '已下架'); load(); }).catch(apiErr);
        return;
      }
      if (act === 'del') {
        App.confirmDialog('删除「' + p.name + '」？已有订单不受影响（下单时已存价格快照），'
          + '但用户端会立即看不到这个商品。', () => {
          Api.call('/api/admin.php?route=product_delete', {
            method: 'POST', body: { id: id }, csrf: true,
          }).then(() => { App.flash('已删除'); load(); }).catch(apiErr);
        });
      }
    });
  }

  await load();
})();
