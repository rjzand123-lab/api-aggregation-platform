/* ============================================================
   弹窗「测试」按钮 · 当前配置收集
   ------------------------------------------------------------
   职责：把**弹窗里此刻的配置**（可能尚未保存）读成一条最小源记录，
         供「测试」按钮一并上传。服务端用它拼内存态源，因此：
           · 改了 base_url / protocol 但还没保存时，测的就是新配置
           · 新增渠道（还没有 api_sources 行）也能直接测

   为什么必须做这一步（2026-11-26）：
     旧实现只传 source_id，服务端只能查已保存的源。于是
       ① 新增的源（id=0）一律「参数错误」
       ② 改了 base_url 还没保存时，测的其实是旧地址
     两个都让「测试」按钮在管理员最需要它的时刻失效。

   只收集「影响这一次请求」的字段：base_url / protocol / models / 代理 /
   上下文预算。费率、优先级之类与单次对话无关，不传。

   依赖：无（纯 DOM 读取）；由两个弹窗的挂载点传给 SourceAccountTest.bind
   ============================================================ */
'use strict';

const SourceModalTestConfig = (() => {

  /**
   * 收集当前弹窗配置
   *
   * @param {object} opts { srcId, models }
   * @returns {object|null} 最小源记录；弹窗表单不在时返回 null
   */
  function collect(opts) {
    const o = opts || {};
    const f = document.getElementById('src-form');
    if (!f) return null;
    const val = n => {
      const el = f.elements.namedItem(n);
      return el ? String(el.value || '').trim() : '';
    };
    const num = n => {
      const n2 = parseInt(val(n), 10);
      return Number.isFinite(n2) ? n2 : 0;
    };
    const checked = n => {
      const el = f.elements.namedItem(n);
      return el && el.checked ? 1 : 0;
    };
    const models = Array.isArray(o.models) ? o.models : [];

    const out = {
      id: o.srcId || 0,
      name: val('name'),
      base_url: val('base_url'),
      protocol: val('protocol'),
      // 只传启用的模型：服务端用它挑默认模型（与线上选源口径一致）
      models: JSON.stringify(models.filter(m => m.on !== false).map(m => m.id)),
      use_proxy: checked('use_proxy'),
      tier: num('tier'),
      status: checked('status'),
    };
    // 可选字段：只有控件存在时才带，避免给服务端塞一堆空串
    ['context_budget_chars', 'thinking_mode', 'model_map', 'rate_limit_codes'].forEach(k => {
      if (f.elements.namedItem(k)) out[k] = val(k);
    });
    return out;
  }

  return { collect };
})();
