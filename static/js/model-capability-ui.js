/* ============================================================
   模型能力控件（模块 A/D 的配置入口）
   职责：在「API 源 → 模型列表」每行渲染 上下文窗口 / 最大输出 / 工具支持 / 上下文模式
        四个能力字段，并把改动写回前端 models 状态（由 source-modal 随 model_meta 提交）。
   为什么单独一个文件：source-modal-models.js 已接近 200 行上限，能力字段又是
        admin 与 user 两个弹窗共用的同一套控件，抽出来避免两边各写一份。
   三态约定（docs/MODEL_QUALITY_GUARD_DESIGN.md 8.4）：空 = 未知（后端存 NULL，
        绝不推断）；工具支持/上下文模式是下拉选择，天然三态。
   关联：static/js/source-modal-models.js（调用）、static/js/user-source-modal-models.js（调用）、
        common/model-meta.php（落库）、common/context-budget.php（消费）。
   ============================================================ */
'use strict';

const ModelCapabilityUI = (() => {

  /** 三态下拉的选项（0/1/2 或空） */
  const TRISTATE = (val, unknownText, yesText, noText, thirdValue, thirdText) => {
    const v = (val === null || val === undefined || val === '') ? '' : String(val);
    const opts = [
      `<option value="" ${v === '' ? 'selected' : ''}>${unknownText}</option>`,
      `<option value="1" ${v === '1' ? 'selected' : ''}>${yesText}</option>`,
      `<option value="0" ${v === '0' ? 'selected' : ''}>${noText}</option>`,
    ];
    if (thirdValue !== undefined) {
      opts.push(`<option value="${thirdValue}" ${v === String(thirdValue) ? 'selected' : ''}>${thirdText}</option>`);
    }
    return opts.join('');
  };

  /**
   * 单行能力字段的 HTML（插到 .mi-meta 里）
   * @param {object} m 模型状态项（含 cap 子对象）
   * @param {number} i 原始索引（过滤不影响）
   */
  function html(m, i) {
    const cap = m.cap || {};
    // 2026-11-23（第 12 条）：四个控件全部改成「浮动标签」结构。
    //
    // 原来只有 placeholder、没有可见标签，输入内容后 placeholder 消失，
    // 就不知道这一格是什么了（「窗口」到底是上下文窗口还是最大输出？）。
    // 现在标签浮在边框线上，任何时候都在。
    //
    // 结构必须是 input 在前、label 在后（CSS 用相邻兄弟选择器 + :placeholder-shown），
    // 且 input 的 placeholder 必须是「一个空格」——空串会让 :placeholder-shown
    // 恒为 false，标签就永远浮着不落回中间。
    // step 必须用 any（2026-11-26 修复「反代渠道保存点了没反应」）
    //
    // 原来写的是 step="1000" / step="256"：HTML 的原生校验要求输入值必须是
    // step 的整数倍。管理员填 50000（最大输出，50000/256=195.31）或 65536
    // （上下文窗口，/1000 不整除）时表单就判定 invalid，浏览器**静默阻止
    // 提交**——而且这两个控件在折叠区里不可聚焦，连「请填写有效值」的气泡
    // 都弹不出来，控制台只有一句 "An invalid form control with name='' is
    // not focusable"。表现为「保存按钮点了完全没反应」。
    //
    // 这两个字段本质是「任意非负整数」（token 数），没有任何步进语义，
    // 所以 step="any" 才是正确表达。min/max 仍保留做范围校验。
    // 同一坑在 context_budget_chars 上已踩过一次，见 source-modal-relayentry-frag3.js。
    return `
      <span class="flabel">
        <input type="number" class="mi-ctxw-input" data-i="${i}" min="0" max="20000000" step="any"
          placeholder=" " value="${cap.context_window ? +cap.context_window : ''}"
          title="模型上下文窗口（token，如 128000）。留空=未知：上下文模块对该模型走「透明模式」，绝不裁剪">
        <label>上下文窗口</label>
      </span>
      <span class="flabel">
        <input type="number" class="mi-maxout-input" data-i="${i}" min="0" max="1000000" step="any"
          placeholder=" " value="${cap.max_output_tokens ? +cap.max_output_tokens : ''}"
          title="最大输出 token（如 8192）。留空=未知：预算计算只按客户端 max_tokens 预留">
        <label>最大输出</label>
      </span>
      <span class="flabel">
        <select class="mi-tools-sel" data-i="${i}" title="是否支持工具调用（tools）。选「不支持」且开启参数分级时，带 tools 的请求会被明确拒绝而不是静默摘掉">
          ${TRISTATE(cap.supports_tools, '未知', '支持', '不支持')}
        </select>
        <label>工具调用</label>
      </span>
      <span class="flabel">
        <select class="mi-ctxmode-sel" data-i="${i}" title="上下文模式：跟随=用全局设置；透明=不裁剪只告警；平衡=超预算按完整轮次裁剪；保护=用窗口 60% 的更严预算">
          ${TRISTATE(cap.context_mode === 2 ? 2 : (cap.context_mode === 1 ? 1 : (cap.context_mode === 0 ? 0 : '')), '跟随', '平衡', '透明', 2, '保护')}
        </select>
        <label>上下文模式</label>
      </span>`;
  }

  /** 数字输入 → 整数或 null（清空即未知） */
  const numOrNull = el => {
    const raw = el ? String(el.value).trim() : '';
    if (raw === '') return null;
    const n = parseInt(raw, 10);
    return Number.isFinite(n) && n >= 0 ? n : null;
  };

  /** 三态下拉 → 0/1/2 或 null */
  const triOrNull = el => {
    const raw = el ? String(el.value).trim() : '';
    if (raw === '') return null;
    const n = parseInt(raw, 10);
    return n === 0 || n === 1 || n === 2 ? n : null;
  };

  /**
   * 绑定事件：一律写回 models[i].cap，保存时由 source-modal 一并提交
   * @param {HTMLElement} box    模型列表容器
   * @param {Array}       models 模型状态数组（引用共享）
   */
  function bind(box, models) {
    if (!box || !Array.isArray(models)) return;
    const capOf = i => (models[i].cap = models[i].cap || {});
    box.querySelectorAll('.mi-ctxw-input').forEach(el => el.addEventListener('input', () => {
      capOf(+el.dataset.i).context_window = numOrNull(el);
    }));
    box.querySelectorAll('.mi-maxout-input').forEach(el => el.addEventListener('input', () => {
      capOf(+el.dataset.i).max_output_tokens = numOrNull(el);
    }));
    box.querySelectorAll('.mi-tools-sel').forEach(el => el.addEventListener('change', () => {
      capOf(+el.dataset.i).supports_tools = triOrNull(el);
    }));
    box.querySelectorAll('.mi-ctxmode-sel').forEach(el => el.addEventListener('change', () => {
      capOf(+el.dataset.i).context_mode = triOrNull(el);
    }));
  }

  /** 从后端返回的 model_meta 行读取能力（编辑既有源时回填） */
  function fromMeta(m) {
    return {
      context_window: (m && m.context_window !== undefined) ? m.context_window : null,
      max_output_tokens: (m && m.max_output_tokens !== undefined) ? m.max_output_tokens : null,
      supports_tools: (m && m.supports_tools !== undefined) ? m.supports_tools : null,
      context_mode: (m && m.context_mode !== undefined) ? m.context_mode : null,
    };
  }

  /** 保存时并入 model_meta 的那几个字段 */
  function toPayload(cap) {
    const c = cap || {};
    return {
      context_window: c.context_window === undefined ? null : c.context_window,
      max_output_tokens: c.max_output_tokens === undefined ? null : c.max_output_tokens,
      supports_tools: c.supports_tools === undefined ? null : c.supports_tools,
      context_mode: c.context_mode === undefined ? null : c.context_mode,
    };
  }

  return { html, bind, fromMeta, toPayload };
})();