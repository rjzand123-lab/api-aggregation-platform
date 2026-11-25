/* ============================================================
   反代渠道编辑弹窗 · 模型状态构建
   ------------------------------------------------------------
   从 source-modal-relayentry.js 的 open() 抽出（原 open 函数 214 行，
   文件 469 行，均超硬上限）。

   职责：把「源记录里的 models / vision_models / model_meta / model_aliases」
   还原成弹窗内部使用的模型数组（含别名、倍率、思考档位、能力位）。
   纯数据变换，不碰 DOM。
   ============================================================ */
'use strict';

const SourceModalRelayEntryModels = (() => {

  /**
   * 从源记录构建模型状态数组
   * @param {object|null} src 源记录
   * @returns {Array} 模型数组
   */
  function build(src) {
// 模型状态
let models = [];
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
} catch (e) { /* 模型列表损坏时按空处理 */ }
    return models;
  }

  return { build };
})();
