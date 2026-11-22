/* ============================================================
   管理后台 · 费率规则（admin/prices.html）— 主控
   职责：加载规则 → 按价格折叠成组 → 渲染 → 绑定交互。
   交互入口：
     · 改价格     整组一起改（admin-prices-dialogs.js editPrice）
     · 管理模型   勾选哪些模型用这组价（manageModels）
     · 套用已有定价 把一组的价格整份复制到另一组（同价模型多时免逐个填）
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

    document.getElementById('apply-btn').addEventListener('click', openApply);
  }

  /**
   * 套用已有定价（重做 2026-11-22）
   *
   * 用户原话：不该"选完上游源之后还要我自己猜哪个模型是哪个"。
   * 现在的流程：
   *   ① 选价格模板（要套用的那组价）
   *   ② 选上游源 → 立刻列出**该源下的全部模型**，并显示每个模型的
   *      别名（同一物理模型在各源名字不同，别名是唯一的"同一个模型"线索）
   *   ③ 勾选要套用这批模型的条目 → 套用
   * 列表里同时给出：
   *     真名（源内模型名）、别名（若有，荧光标注）、当前已配价格（若有）
   * 这样用户不用记模型名，看着源和别名就能直接勾。
   */
  function openApply() {
    if (!groups.length) { App.flash('还没有任何价格模板可套用', true); return; }
    if (!priceSources.length) { App.flash('没有可用的上游源', true); return; }

    // 模板下拉：把价格摘要写清楚，选的时候就能看出是哪组价
    const tplOpts = groups.map((g, i) => {
      const scope = g.source_id === null ? '全站' : ('源：' + (g.source_name || ('#' + g.source_id)));
      // 用「名字」标识模板：同价的两组靠名字才能区分
      return `<option value="${i}">${App.esc(P().groupName(g))} · ${App.esc(scope)} · ${App.esc(P().summary(g))}（${g.models.length} 个）</option>`;
    }).join('');

    const close = App.modal(`
      <div class="modal" style="max-width:820px;">
        <button class="modal-close" data-close>×</button>
        <h3>套用已有定价模板</h3>
        <p class="modal-sub">
          先选要套用的<strong>价格模板</strong>，再选<strong>上游源</strong>，
          下方会列出该源的全部模型（含别名），勾选即可套用同一套价格。
        </p>

        <label>① 价格模板</label>
        <select id="ap-tpl">${tplOpts}</select>
        <p class="hint" id="ap-tpl-info" style="margin:6px 0 12px;"></p>

        <label>② 上游源</label>
        <select id="ap-src">
          ${priceSources.map(s => `<option value="${s.id}">${App.esc(s.name)}（${s.models.length} 个模型）</option>`).join('')}
        </select>

        <label style="margin-top:12px;">③ 勾选要套用该价格的模型</label>
        <div class="pm-tools">
          <input type="text" id="ap-search" placeholder="搜索模型名或别名…">
          <button type="button" class="btn ghost sm" id="ap-all">全选</button>
          <button type="button" class="btn ghost sm" id="ap-none">清空</button>
          <span class="pm-count" id="ap-count"></span>
        </div>
        <div class="pm-list" id="ap-list"></div>

        <div class="modal-actions">
          <button type="button" class="btn ghost" data-close>取消</button>
          <button type="button" class="btn primary" id="ap-save">套用到选中的模型</button>
        </div>
      </div>`, false);

    const tplSel = document.getElementById('ap-tpl');
    const srcSel = document.getElementById('ap-src');
    const listEl = document.getElementById('ap-list');
    const countEl = document.getElementById('ap-count');
    const infoEl = document.getElementById('ap-tpl-info');

    /** 当前模板对应的组 */
    const curGroup = () => groups[+tplSel.value];

    /** 某模型当前挂在哪组价上（用于提示"已有价格将被覆盖"） */
    const priceOf = (model) => {
      for (const g of groups) {
        if (g.models.some(m => m.model === model)) {
          // 显示组名（能看出"属于哪个价格表"），没有名字时退回价格
          return g.name ? g.name : P().summary(g);
        }
      }
      return '';
    };

    const refreshInfo = () => {
      const g = curGroup();
      infoEl.innerHTML = g
        ? `将使用：<b>${App.esc(P().groupName(g))}</b>（<span class="mono">${App.esc(P().summary(g))}</span>）` +
          (g.input_price_offpeak !== null
            ? ` · 空闲 <b>${App.esc(P().offpeak(g).replace(/<[^>]+>/g, ''))}</b>`
            : ' · 不分峰谷')
        : '';
    };

    /** 重建模型列表：按当前选中的源展开 */
    const rebuild = () => {
      const srcId = +srcSel.value;
      const src = priceSources.find(s => s.id === srcId);
      const tpl = curGroup();
      if (!src) { listEl.innerHTML = '<p class="empty">该源没有模型</p>'; countEl.textContent = ''; return; }
      // 已在模板组里的模型：勾上并锁定（重复套用无意义，也避免误改）
      const inTpl = new Set((tpl ? tpl.models : []).map(m => m.model));

      listEl.innerHTML = src.models.map(m => {
        const locked = inTpl.has(m.model);
        const cur = priceOf(m.model);
        const aliasTag = m.alias
          ? `<span class="pm-alias" title="对外别名：客户端用这个名字请求">别名 ${App.esc(m.alias)}</span>`
          : '<span class="pm-alias pm-alias-none">无别名</span>';
        const priceTag = cur
          ? `<span class="pm-cur" title="该模型当前已有价格，套用后会被覆盖">现价 ${App.esc(cur)}</span>`
          : '<span class="pm-cur pm-cur-none">未配价</span>';
        return `
          <label class="pm-item${locked ? ' is-on' : ''}" data-model="${App.esc(m.model)}"
                 data-kw="${App.esc((m.model + ' ' + (m.alias || '')).toLowerCase())}">
            <input type="checkbox" value="${App.esc(m.model)}" ${locked ? 'checked disabled' : ''}>
            <span class="pm-name">${App.esc(m.model)}</span>
            ${aliasTag}
            ${priceTag}
            ${locked ? '<span class="badge sm on">已在此模板</span>' : ''}
          </label>`;
      }).join('') || '<p class="empty">该源没有模型</p>';
      refreshCount();
    };

    const refreshCount = () => {
      const n = listEl.querySelectorAll('input:checked:not(:disabled)').length;
      countEl.textContent = '已选 ' + n + ' 个';
    };

    listEl.addEventListener('change', e => {
      if (e.target.type !== 'checkbox') return;
      e.target.closest('.pm-item').classList.toggle('is-on', e.target.checked);
      refreshCount();
    });
    document.getElementById('ap-search').addEventListener('input', e => {
      const kw = e.target.value.trim().toLowerCase();
      listEl.querySelectorAll('.pm-item').forEach(el => {
        const hit = !kw || (el.dataset.kw || '').includes(kw);
        el.style.display = hit ? '' : 'none';
      });
    });
    document.getElementById('ap-all').addEventListener('click', () => {
      listEl.querySelectorAll('.pm-item').forEach(el => {
        if (el.style.display === 'none') return;
        const cb = el.querySelector('input');
        if (cb.disabled) return;          // 已在本模板的不重复勾
        cb.checked = true;
        el.classList.add('is-on');
      });
      refreshCount();
    });
    document.getElementById('ap-none').addEventListener('click', () => {
      listEl.querySelectorAll('.pm-item').forEach(el => {
        if (el.style.display === 'none') return;
        const cb = el.querySelector('input');
        if (cb.disabled) return;
        cb.checked = false;
        el.classList.remove('is-on');
      });
      refreshCount();
    });

    tplSel.addEventListener('change', () => { refreshInfo(); rebuild(); });
    srcSel.addEventListener('change', rebuild);
    refreshInfo();
    rebuild();

    document.getElementById('ap-save').addEventListener('click', async () => {
      const tpl = curGroup();
      const src = priceSources.find(s => s.id === +srcSel.value);
      const picked = Array.from(listEl.querySelectorAll('input:checked:not(:disabled)')).map(b => b.value);
      if (!picked.length) { App.flash('至少勾选一个要套用的模型', true); return; }

      // 套用 = 把这些模型挂到模板价上。
      // 范围用模板自己的范围（全站模板 → 全站价；源模板 → 该源专属价），
      // 而不是"用户刚选的那个源"，否则会把全站价写成源专属价。
      const merged = Array.from(new Set(tpl.models.map(m => m.model).concat(picked)));
      try {
        await Api.call('/api/admin.php?route=price_group_save', {
          method: 'POST', csrf: true,
          body: {
            source_id: tpl.source_id === null ? 0 : tpl.source_id,
            models: merged,
            input_price: tpl.input_price, output_price: tpl.output_price, cached_price: tpl.cached_price,
            input_price_offpeak: tpl.input_price_offpeak === null ? '' : tpl.input_price_offpeak,
            output_price_offpeak: tpl.output_price_offpeak === null ? '' : tpl.output_price_offpeak,
            cached_price_offpeak: tpl.cached_price_offpeak === null ? '' : tpl.cached_price_offpeak,
            enabled: tpl.enabled ? 1 : 0,
            remark: (tpl.models.find(m => m.remark) || {}).remark || '',
          },
        });
        close();
        App.flash('已套用：' + picked.length + ' 个模型并入该价格模板（来源：' + (src ? src.name : '') + '）');
        load();
      } catch (e) { App.flash(e.message, true); }
    });
  }

  await load();
})();
