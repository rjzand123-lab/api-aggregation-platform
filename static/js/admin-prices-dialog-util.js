/* ============================================================
   管理后台 · 费率规则 — 弹窗共享工具
   本文件从 admin-prices-dialogs.js 拆出，原文件超 200 行硬上限。
   职责：价格组弹窗系列（manageModels / editPrice / rename）共用的小工具，
         以及把 sources 结构摊平成「可勾选条目」的纯函数。
   依赖：admin-prices-render.js（PriceRender，延迟取用）
   ============================================================ */
'use strict';

window.PriceDialogUtil = (() => {
  /** 价格渲染模块延迟引用：脚本顺序变了也不会拿到 undefined */
  const P = () => window.PriceRender;

  /**
   * 把 sources 结构摊平成「可勾选条目」列表。
   *
   * 每个条目带：模型真名、别名、所属源（名/状态）、是否已在当前价格组。
   * 这是修「搜 deeps 出现一堆没见过的 ID」的核心：
   *   条目必须能说清"这个模型来自哪个源、那个源是否启用"，
   *   否则用户根本判断不了该不该给它配价。
   */
  function flattenSources(sources) {
    const out = [];
    (sources || []).forEach(src => {
      (src.models || []).forEach(m => {
        out.push({
          model: m.model,
          alias: m.alias || '',
          sourceId: src.id,
          sourceName: src.name,
          sourceEnabled: +src.status === 1,
        });
      });
    });
    // 同一模型可能被多个源提供：按模型名分组，便于展示"多源"
    const byModel = new Map();
    out.forEach(it => {
      if (!byModel.has(it.model)) byModel.set(it.model, []);
      byModel.get(it.model).push(it);
    });
    return Array.from(byModel.entries()).map(([model, list]) => ({
      model,
      alias: list.find(x => x.alias)?.alias || '',
      srcs: list,
      anyEnabled: list.some(x => x.sourceEnabled),
    }));
  }

  /** 价格组 → 提交给 price_group_save 的公共字段（峰谷 null 转空字符串） */
  function groupBody(g) {
    return {
      source_id: g.source_id === null ? 0 : g.source_id,
      input_price: g.input_price, output_price: g.output_price, cached_price: g.cached_price,
      input_price_offpeak: g.input_price_offpeak === null ? '' : g.input_price_offpeak,
      output_price_offpeak: g.output_price_offpeak === null ? '' : g.output_price_offpeak,
      cached_price_offpeak: g.cached_price_offpeak === null ? '' : g.cached_price_offpeak,
      enabled: g.enabled ? 1 : 0,
    };
  }

  return { P, flattenSources, groupBody };
})();
