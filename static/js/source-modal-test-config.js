/* 弹窗「测试」按钮 · 当前配置收集：把弹窗里此刻（可能未保存）的配置读成最小源记录。
   服务端用它拼内存态源，因此改了 base_url/protocol 未保存、或新增渠道（id=0）也能测。
   只收集影响单次请求的字段，费率/优先级等与单次对话无关的不传。 */
'use strict';

const SourceModalTestConfig = (() => {

  /** 收集当前弹窗配置 @param {object} opts { srcId, models } @returns {object|null} 弹窗表单不在时返回 null */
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
    // Trae 通道开关：复选框要读 checked，不能读 value
    if (f.elements.namedItem('trae_legacy')) out.trae_legacy = checked('trae_legacy');
    return out;
  }

  return { collect };
})();
