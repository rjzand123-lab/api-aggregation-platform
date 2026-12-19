/* ============================================================
   管理后台 · 系统设置 /「质量保障」卡片的 HTML（admin-settings-quality-card.js）
   职责：生成模块 A–E 六个开关 + 告警阈值 + 两个「导入实测预算」按钮的
         整块卡片 HTML（纯字符串，不发请求）。
   关联：从 admin-settings-quality.js 拆出（原文件 207 行，200 目标线之上）。
         那边只剩「绑定事件 + 切换即保存 + 失败回滚」的交互逻辑，
         这里是「这张卡片长什么样」的展示层，两者可分别读通。
         设计依据 docs/MODEL_QUALITY_GUARD_DESIGN.md 第 13 章；
         默认值全部「不改变现有行为」：上下文透明、其余只记录。
   依赖：无（纯字符串拼接；调用方负责把 quality_settings 的返回值传进来）
   ============================================================ */
'use strict';

window.AdminSettingsQualityCard = (() => {

  /** 上下文模式三选（0 透明 / 1 平衡 / 2 保护） */
  const ctxModeSelect = v => {
    const opts = [
      [0, '透明（预算按窗口算）'],
      [1, '平衡（预算同透明）'],
      [2, '保护（用窗口 60% 的更严预算）'],
    ];
    return opts.map(([val, label]) =>
      `<option value="${val}" ${+v === val ? 'selected' : ''}>${label}</option>`).join('');
  };

  /** 单个开关行（复选框 + 说明） */
  const toggle = (id, label, on, note) => `
    <div style="margin-bottom:12px;">
      <label class="sw">
        <input type="checkbox" id="${id}" ${+on ? 'checked' : ''}>
        <span class="sw-track"><span class="sw-knob"></span></span>
        <span class="sw-label">${label}</span>
      </label>
      <p class="sw-note" style="display:block;margin:6px 0 0;line-height:1.7;">${note}</p>
    </div>`;

  /**
   * 生成卡片 HTML
   * @param {{settings:object, meta:object}} q quality_settings 返回值
   */
  function card(q) {
    const s = (q && q.settings) || {};
    const m = (q && q.meta) || {};
    const ctxMode = s.context_guard_mode ?? '0';
    return `
    <div class="card span-2" id="quality-card">
      <div style="display:flex;align-items:center;gap:10px;flex-wrap:wrap;">
        <b>质量保障</b>
        <span class="badge ${+ctxMode === 0 ? 'on' : 'mid'}" id="quality-ctx-badge">上下文：${+ctxMode === 0 ? '透明（超限拒绝）' : (+ctxMode === 1 ? '平衡' : '保护')}</span>
      </div>
      <p style="margin:8px 0 14px;font-size:var(--fs-1, 11px);color:var(--ink-dim);line-height:1.7;">
        五个模块的开关，<b>默认全部只观察不干预</b>：先把数据攒起来，再逐个放开。
        每个开关置 0 即完全回到改造前的行为，不需要发版；灰度粒度是
        <code>模型 → 源 → 全局</code>三级降级（与 thinking 开关同一套写法）。
      </p>

      <div style="display:grid;gap:12px;">
        <div>
          <label>上下文模式（模块 A）</label>
          <select id="quality-ctx-mode" style="max-width:340px;">${ctxModeSelect(ctxMode)}</select>
          <p class="sw-note" style="display:block;margin:6px 0 0;line-height:1.7;">
            <b>透明</b>＝预算按窗口算；<b>平衡</b>＝预算同透明；
            <b>保护</b>＝用窗口 60% 的更严预算。<br>
            <b>2026-12-15 起请求不再按估算提前裁剪</b>：原样发上游，真撞「上下文超限」时
            才裁掉最旧历史重试一次，裁剪规模由实测自动学习（手动填的字符预算优先）。<br>
            当前已配置窗口的模型：<b>${+m.with_window || 0}</b> / ${+m.models_total || 0} 个
            （在「API 源 → 模型列表」每行填「窗口」后才会判断超限，未填=未知=不拒绝也不裁剪）。<br>
            <b>这里的值是全局默认，会被覆盖：</b>优先级是「单个模型 → 这条上游 → 本页全局」。
            在源弹窗里给某个模型单独选了模式，或者给这条上游设了模式，都以那边为准，
            本页怎么改都不影响它们。要确认某个模型实际用哪一档，看「API 源 → 模型列表」
            展开该模型后的下拉——那里显示的就是最终生效值。
          </p>
        </div>

        <div>
          <label>超限告警阈值（估算 token）</label>
          <!-- step="any" 而不是 10000：原生校验要求值是 step 整数倍，
               填 250000 这类常见阈值（不整除）时表单直接判定 invalid，
               浏览器静默拦住保存且不给提示。这是任意整数阈值，无步进语义。 -->
          <input type="number" id="quality-warn-tokens" min="1" max="100000000" step="any"
            value="${+s.context_guard_warn_tokens || 200000}" style="max-width:220px;">
          <p class="sw-note" style="display:block;margin:6px 0 0;line-height:1.7;">
            估算总量超过该值即记一条告警（写进日志的 MSG-DIAG 与 PHP error_log）。
            超限本身由上面的「上下文模式」处置（拒绝或裁剪）；这个阈值只决定「要不要额外记一条告警」，
            用来验证「估算是否准、超限有多频繁」，据此再决定是否开裁剪。
          </p>
        </div>

        <div style="border-top:1px solid #2b3446;padding-top:12px;">
          ${toggle('quality-identity-guard', '模型身份保护（模块 B）', s.model_identity_guard,
            '开启后除「自动选模型」外一律禁止替换模型（现状本来就禁止，此开关把规则写成显式约束）；短时间换源会记告警。')}
          ${toggle('quality-protocol-validate', '协议结构校验（模块 C）', s.protocol_validate,
            '关闭时只把违规项记进日志（如 tool 结果对不上 tool_calls）；开启后对该类非法结构直接返回 400 并指出是第几条消息。')}
          ${toggle('quality-param-guard', '参数分级（模块 D）', s.param_guard,
            '关闭时沿用现有「按上游能力 unset」策略；开启后对「模型明确不支持 tools 却要求工具调用」这类会改变任务意图的参数返回 400，而不是静默摘掉。')}
          ${toggle('quality-response-integrity', '响应五类状态（模块 E）', s.response_integrity,
            '开启后把 ok / 零输出 / 上游错误信封 / 解析失败 / 客户端断开（另含上游 HTTP 错误、传输中断）写进日志 response_state 列，便于按状态统计。')}
          ${toggle('quality-log-fields', '写诊断字段（默认开）', s.quality_log_fields,
            '把上游真实模型名、消息/工具条数、是否裁剪、实际尝试次数、finish_reason 等写进请求日志（纯增列，同一条 INSERT）。关闭后落库语句与改造前一致。')}
          <div style="margin-top:10px;">
            <button class="btn ghost" id="quality-import-budget" title="扫描 docs 下历史探测记录（csv/jsonl），把实测输入上限写进模型配置；只填空值，不覆盖已有配置">导入实测预算（只填空白）</button>
            <button class="btn ghost" id="quality-import-budget-force" title="用实测值覆盖已有配置。确认旧值是错的再用">导入并覆盖已有值</button>
            <span class="muted" style="margin-left:8px;">扫描 docs/ 下的 csv 与 jsonl</span>
          </div>

          <div style="border-top:1px solid #2b3446;margin-top:14px;padding-top:12px;">
            ${toggle('quality-auto-probe', '自动探测模型能力', s.auto_probe_enabled,
              '关闭（默认）后，后台不会自动向上游发探测请求；开启后保存源或定时任务会探测模型能力，每次探测都会消耗上游额度。')}
            <div style="margin-top:10px;display:flex;align-items:center;gap:10px;flex-wrap:wrap;">
              <b style="font-size:var(--fs-2, 12px);">最近探测记录</b>
              <button class="btn ghost" id="quality-refresh-probe-logs">刷新</button>
              <span class="muted" id="quality-probe-logs-state"></span>
            </div>
            <div id="quality-probe-logs" style="margin-top:8px;max-height:320px;overflow:auto;"></div>
          </div>
        </div>
      </div>
    </div>`;
  }

  return { card: card };
})();
