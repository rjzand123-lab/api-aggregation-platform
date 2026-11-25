/* ============================================================
   管理后台 · 费率规则（admin/prices.html）— 主控
   职责：加载规则 → 按价格折叠成组 → 渲染 → 绑定交互。
   交互入口：
     · 改价格     整组一起改（admin-prices-dialogs.js editPrice）
     · 管理模型   勾选哪些模型用这组价（manageModels）
     · 套用已有定价 把一组的价格整份复制到另一组（同价模型多时免逐个填）
       → 弹窗本体在 admin-prices-apply.js（本文件超 200 行后拆出）
   ============================================================ */
'use strict';

(async () => {
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');
  const { apiErr } = AdminCommon;
  const P = () => window.PriceRender;

  let groups = [];      // 折叠后的价格组
  let allModels = [];   // 可勾选的模型清单（扁平名集合）
  let priceSources = []; // 按源组织的模型清单（含别名）：套用模板时按源展开
  let catalogOnly = [];  // 仅存在于模型目录、没有任何源支持的模型（配了价也不生效）
  let enforce = 0;
  const expandedKeys = {}; // 「＋N 个」展开状态，按组 key 记录

  async function load() {
    view.innerHTML = '<div class="loading">加载中…</div>';
    let d;
    try { d = await Api.call('/api/admin.php?route=price_list'); } catch (e) { return apiErr(e); }
    enforce = d.enforce;
    groups = PriceGroups.build(d.rules || []);
    // 模型清单只在首次需要时拉取（弹窗里用），失败不影响列表渲染
    if (!allModels.length) {
      try {
        const m = await Api.call('/api/admin.php?route=price_models');
        allModels = m.models || [];
        priceSources = m.sources || [];   // 按源组织，含 alias 与源启用状态
        catalogOnly = m.catalog || [];    // 仅存在于目录、无源支持的模型
      } catch (e) { allModels = []; priceSources = []; catalogOnly = []; }
    }
    render();
  }

  /** 某模型当前挂在哪张价格表（显示组名，没名字时退回价格摘要） */
  function pricedOf(model) {
    for (const g of groups) {
      if (g.models.some(m => m.model === model)) {
        return g.name || P().summary(g);
      }
    }
    return '';
  }

  function render() {
    view.innerHTML = `
      <div class="view-head">
        <h2>费率规则</h2>
        <div style="display:flex;gap:8px;flex-wrap:wrap;">
          <button class="btn ghost" id="apply-btn" title="把某个价格组的价格整份套用到另一批模型">套用已有定价</button>
          <button class="btn primary" id="group-add">＋ 新建价格组</button>
        </div>
      </div>
      ${P().page(groups, { enforce, expandedKeys })}`;

    document.getElementById('enforce-btn').addEventListener('click', () => {
      Api.call('/api/admin.php?route=billing_switch', {
        method: 'POST', body: { enforce: enforce ? 0 : 1 }, csrf: true,
      }).then(() => { App.flash(enforce ? '已关闭欠费拦截' : '已开启欠费拦截'); load(); }).catch(apiErr);
    });

    // 「＋N 个」：展开该组全部模型
    view.querySelectorAll('.pg-more').forEach(el => el.addEventListener('click', () => {
      expandedKeys[el.dataset.group] = true;
      render();
    }));

    view.querySelectorAll('[data-act]').forEach(btn => btn.addEventListener('click', () => {
      const g = groups.find(x => x.key === btn.dataset.key);
      if (!g) return;
      const act = btn.dataset.act;
      if (act === 'rename') {
        PriceDialog.rename(g, { onSaved: load });
      } else if (act === 'manage') {
        PriceDialog.manageModels(g, {
          sources: priceSources, catalog: catalogOnly, allModels,
          priceOf: pricedOf, onSaved: load,
        });
      } else if (act === 'edit') {
        PriceDialog.editPrice(g, { onSaved: load });
      } else if (act === 'delgroup') {
        App.confirmDialog(
          `确认删除这组费率？将删除 ${g.models.length} 个模型的规则，这些模型会回到默认价。`,
          () => {
            Api.call('/api/admin.php?route=price_group_save', {
              method: 'POST', csrf: true,
              body: {
                source_id: g.source_id === null ? 0 : g.source_id,
                models: g.models.map(m => m.model).filter(m => m !== '*'),
                // 关键：models 传空会让后端「至少勾选一个」拒绝；整组删除走单独语义
                delete_all: 1,
                input_price: g.input_price, output_price: g.output_price, cached_price: g.cached_price,
                enabled: g.enabled ? 1 : 0,
              },
            }).then(() => { App.flash('已删除整组'); load(); }).catch(apiErr);
          });
      }
    }));

    document.getElementById('group-add').addEventListener('click', () => {
      // 新建：先给一个空价位的组，让用户改价并勾模型
      PriceDialog.manageModels({
        key: 'new', name: '', source_id: null, source_name: '',
        input_price: 1, output_price: 2, cached_price: 0.1,
        input_price_offpeak: null, output_price_offpeak: null, cached_price_offpeak: null,
        enabled: true, models: [],
      }, {
        sources: priceSources, catalog: catalogOnly, allModels,
        priceOf: pricedOf, onSaved: load,
      });
    });

    // 套用已有定价：弹窗实现已拆到 admin-prices-apply.js
    document.getElementById('apply-btn').addEventListener('click', () => {
      PriceApply.open({ groups, priceSources, onSaved: load });
    });
  }

  await load();
})();
