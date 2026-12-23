/* ============================================================
   管理后台 · 「普通接口」源编辑弹窗 · 模型状态初始化
   ------------------------------------------------------------
   本文件从 source-modal-resource.js 拆出，原文件超 200 行硬上限。
   拆法（片段模块 + 主模块编排）：本文件只负责把「后端返回的源对象」
   还原成模型区要用的状态数组（含别名、倍率、思考档位、能力字段）。
   表单 HTML 见 -form.js，提交见 -submit.js。

   为什么单独成文件：这一段是「打开弹窗时列表缺字段/别名丢失」类 bug 的现场
   （effort_json 可能是字符串也可能是对象、chat 的三态语义），
   改动时最好一次只读这一段，别和提交 payload 混在一起看。
   依赖：App.jsonObj / App.arr、ModelCapabilityUI（可选）
   ============================================================ */
'use strict';

const SourceModalResourceModels = (() => {

  /**
   * 由源对象还原模型状态数组
   * @param {object} src 编辑中的源（可为 null）
   * @returns {Array} 模型状态数组
   */
  function build(src) {
    // 模型状态（含模块 F 的别名回填）
    const models = [];
    const srcMeta = (src && typeof src.model_meta === 'object') ? (src.model_meta || {}) : {};
    const aliasMap = App.jsonObj(src?.model_aliases);
    try {
      (JSON.parse(src?.models || '[]') || []).forEach(id => {
        const m = srcMeta[id] || {};
        let ej = null;
        if (m.effort_json) {
          if (typeof m.effort_json === 'string') {
            try { ej = JSON.parse(m.effort_json); } catch (e) { ej = null; }
          } else if (typeof m.effort_json === 'object') {
            ej = m.effort_json;
          }
        }
        models.push({
          id: String(id),
          alias: aliasMap[id] || aliasMap[String(id).toLowerCase()] || '',
          on: true,
          vis: App.arr(src?.vision_models).indexOf(id) !== -1,
          mult: (m.multiplier === undefined || m.multiplier === null) ? null : m.multiplier,
          thinkingMode: +(m.thinking_mode || 0),
		  providers: Array.isArray(m.providers) ? m.providers : [],
          cap: (typeof ModelCapabilityUI !== 'undefined') ? ModelCapabilityUI.fromMeta(m) : {},
          reasoning: !!(ej && (Array.isArray(ej.options) || ej.by_function)),
          effortOptions: (ej && Array.isArray(ej.options)) ? ej.options : [],
          effortByFunction: (ej && ej.by_function && typeof ej.by_function === 'object') ? ej.by_function : null,
          meta: {
            free: +m.is_free === 1,
            vision: +m.vision === 1,
            coding: +m.coding === 1,
            chat: +m.chat === 1 || +m.chat === 0 ? +m.chat === 1 : true,
            speed_ms: +m.speed_ms || 0,
            coding_ref: m.coding_ref || '',
            coding_ref_note: m.coding_ref_note || '',
          },
        });
      });
    } catch (e) { /* 模型列表损坏时按空处理，不阻塞弹窗 */ }
    return models;
  }

  return { build };
})();
