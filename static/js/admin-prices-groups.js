/* ============================================================
   管理后台 · 费率规则（admin/prices.html）— 价格分组
   职责：把「一条规则一个模型」的平铺列表，按**价格完全相同**折叠成组，
         每组一个价格表头 + 组内模型勾选，解决「同价模型太多、逐个填太麻烦」。

   为什么按价格分组而不是新增「定价表」实体：
     计费只认 price_rules.model 一列（BillingPrice 的 WHERE 条件），
     所以把一个价位的多个模型写成多条同价记录，计费结果完全等价。
     这样改造不动表结构、不动计费函数，风险最低；而界面上一组就是一个
     「价格表」，改价改整组，用户的体感与「先有定价表再勾模型」一致。

   分组键必须包含峰谷价的三个字段：两条规则主价相同但谷时价不同，
   合并会静默改掉空闲时段的计费，属于资损级错误。
   依赖：无（纯函数，便于测试）
   ============================================================ */
window.PriceGroups = (() => {

  /** 价格数值归一：避免 1 与 1.000000 被当成不同组 */
  const n = v => {
    if (v === null || v === undefined || v === '') return 0;
    const x = +v;
    return Number.isFinite(x) ? x : 0;
  };

  /**
   * 分组键：范围 + 主价三项 + 峰谷三项 + 启用状态
   * 启用状态也入键：同一价位里「启用」和「停用」不能混在一组，
   * 否则整组一键启用会把本来特意停用掉的规则一起打开。
   */
  function keyOf(r) {
    return [
      r.source_id === null || r.source_id === undefined ? 'global' : 'src' + r.source_id,
      n(r.input_price), n(r.output_price), n(r.cached_price),
      n(r.input_price_offpeak), n(r.output_price_offpeak), n(r.cached_price_offpeak),
      r.enabled ? 1 : 0,
    ].join('|');
  }

  /**
   * 把规则列表折叠成组
   * @param rules price_list 返回的规则数组
   * @returns 组数组，组内 models 形如 [{id, model, remark}]
   *          按「组内模型数降序」排序：同价模型最多的组排最前（最值得先看）
   */
  function build(rules) {
    const map = new Map();
    (rules || []).forEach(r => {
      const k = keyOf(r);
      if (!map.has(k)) {
        map.set(k, {
          key: k,
          source_id: (r.source_id === null || r.source_id === undefined) ? null : +r.source_id,
          source_name: r.source_name || '',
          input_price: n(r.input_price),
          output_price: n(r.output_price),
          cached_price: n(r.cached_price),
          input_price_offpeak: (r.input_price_offpeak === null || r.input_price_offpeak === undefined) ? null : n(r.input_price_offpeak),
          output_price_offpeak: (r.output_price_offpeak === null || r.output_price_offpeak === undefined) ? null : n(r.output_price_offpeak),
          cached_price_offpeak: (r.cached_price_offpeak === null || r.cached_price_offpeak === undefined) ? null : n(r.cached_price_offpeak),
          enabled: !!r.enabled,
          models: [],
        });
      }
      map.get(k).models.push({ id: +r.id, model: r.model, remark: r.remark || '' });
    });
    const groups = Array.from(map.values());
    groups.forEach(g => {
      g.models.sort((a, b) => a.model.localeCompare(b.model));
      // 组名：沿用 remark 列（同组各行写同一个值）。
      // 取第一条非空的 remark 作为组名——这样老数据（remark 写的是说明文字）
      // 也能直接当名字显示，不会因为"还没命名"就变成空白。
      const named = g.models.find(m => (m.remark || '').trim());
      g.name = named ? named.remark.trim() : '';
    });
    groups.sort((a, b) => {
      if (b.models.length !== a.models.length) return b.models.length - a.models.length;
      // 同数量时按价位排（便宜的在前），便于一眼看出价格梯队
      if (a.input_price !== b.input_price) return a.input_price - b.input_price;
      return a.key.localeCompare(b.key);
    });
    return groups;
  }

  /** 组内是否有通配规则（*=该范围全部模型）；通配组不适合「勾模型」语义 */
  function hasWildcard(group) {
    return (group.models || []).some(m => m.model === '*');
  }

  return { build, keyOf, hasWildcard };
})();
