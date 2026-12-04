/* ============================================================
   管理后台 · API源 · 单行渲染（admin-sources-row.js）

   从 admin-sources.js 拆出（2026-12-04）：原文件加完等级 TAB 与排序后
   230 行，超 200 目标线。查重无重复，按**职责**拆：
     · 本文件：一行源长什么样（纯函数，无状态、无请求）
     · admin-sources.js：什么时候加载、点了之后调哪个接口

   这样拆的理由：改「行里显示哪几列」与改「切 TAB 后要不要重新请求」
   是两件毫不相干的事，混在一个文件里会让 diff 看不出改动的性质。

   依赖：common.js（App.esc / App.arr / App.jsonObj / App.effortOpts）、
         admin-common.js（tierBadge）。须在 admin-sources.js 之前加载。
   ============================================================ */
'use strict';

window.AdminSourcesRow = (() => {
  const T = App.esc;
  const { tierBadge } = AdminCommon;

  /** 单行：普通源保留原有 Anthropic 标记（反代源不在此页展示） */
  function rowHtml(s) {
    let models = [];
    try { models = JSON.parse(s.models || '[]'); } catch (e) {}
    const keyN = (s.keys || []).filter(k => k.enabled).length;
    const visN = App.arr(s.vision_models).length;
    // 模块 F：别名表 {源内模型名: 对外别名}，用于在模型列标注「真名 → 别名」
    const aliases = App.jsonObj(s.model_aliases);
    // 模型后缀显示思考档位（来自 model_meta.effort_json），如 DeepSeek-V4-Flash[high/extra_high]
    const meta = (s && typeof s.model_meta === 'object') ? s.model_meta : {};
    const modelStr = models.map(id => {
      const eff = App.effortOpts(meta[id] && meta[id].effort_json);
      const base = eff.length ? id + '[' + eff.join('/') + ']' : id;
      const al = aliases[id];
      return al ? base + ' ⇄ ' + al : base;
    }).join(', ') + (visN ? ' 🖼' + visN : '');
    const proto = s.protocol === 'anthropic' ? ' <span class="badge sm mid">Anthropic</span>' : '';
    return `
      <tr>
        <td>${+s.priority}</td>
        <td><b>${T(s.name)}</b>${proto}</td>
        <td>${tierBadge(+s.tier)}</td>
        <td class="cell-fold mono" title="点击展开/收起完整URL">${T(s.base_url)}</td>
        <td><span class="badge on">${keyN} 个密钥</span></td>
        <td class="cell-fold mono" title="点击展开/收起完整模型列表">${T(modelStr)}</td>
        <td>总${+s.request_count} · 成${+s.success_count} · 败${+s.fail_count}</td>
        <td><span class="badge ${+s.status ? 'on' : 'off'} src-status" data-id="${s.id}" style="cursor:pointer;" title="点击切换启用/停用">${+s.status ? '启用' : '停用'}</span></td>
        <td><div class="row-actions">
          <button class="btn sm ghost" data-act="edit" data-id="${s.id}">编辑</button>
          <button class="btn sm ghost" data-act="clone" data-id="${s.id}" title="复制为「(副本)」并停用，用于同平台多 Key 主备">克隆</button>
          <button class="btn sm ghost" data-act="test" data-id="${s.id}">测试</button>
          <button class="btn sm ghost" data-act="health" data-id="${s.id}" title="只读检查冷却原因与剩余时间">检查</button>
          ${(s.balance_url || '').trim() ? '<button class="btn sm ghost" data-act="balance" data-id="' + s.id + '">查余额</button>' : '<span class="btn sm ghost" style="opacity:.3;">—</span>'}
          <button class="btn sm danger" data-act="delete" data-id="${s.id}">删除</button>
        </div></td>
      </tr>`;
  }

  return { rowHtml: rowHtml };
})();
