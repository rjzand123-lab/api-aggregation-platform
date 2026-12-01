/* ============================================================
   管理后台 · 系统设置 /「质量保障」卡片（admin-settings-quality.js）
   职责：渲染模块 A–E 的六个开关 + 告警阈值，切换即保存。
   设计依据：docs/MODEL_QUALITY_GUARD_DESIGN.md 第 13 章。
   后端：GET  /api/admin.php?route=quality_settings → { settings:{…}, meta:{…} }
         POST /api/admin.php?route=quality_set      → { saved:{…} }
   默认值全部「不改变现有行为」：上下文透明、其余只记录。
   用法：admin-settings.js 先 card(q)，再 mount(view) 绑定事件。
   依赖：common.js（App.esc/App.flash）、api.js（Api.call）、admin-common.js
   ============================================================ */
'use strict';

const AdminSettingsQuality = (() => {

  /** 上下文模式三选（0 透明 / 1 平衡 / 2 保护） */
  const ctxModeSelect = v => {
    const opts = [
      [0, '透明（超限默认拒绝，需手动开「接受降智」才裁剪）'],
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
      <p style="margin:8px 0 14px;font-size:12.5px;color:var(--ink-dim);line-height:1.7;">
        五个模块的开关，<b>默认全部只观察不干预</b>：先把数据攒起来，再逐个放开。
        每个开关置 0 即完全回到改造前的行为，不需要发版；灰度粒度是
        <code>模型 → 源 → 全局</code>三级降级（与 thinking 开关同一套写法）。
      </p>

      <div style="display:grid;gap:12px;">
        <div>
          <label>上下文模式（模块 A）</label>
          <select id="quality-ctx-mode" style="max-width:340px;">${ctxModeSelect(ctxMode)}</select>
          <p class="sw-note" style="display:block;margin:6px 0 0;line-height:1.7;">
            <b>透明</b>＝预算按窗口算：估算超预算后的处置由下面的「接受降智」决定
            （关闭＝返回 400 并告诉调用方怎么改；开启＝按完整轮次裁剪后放行），
            没超原样发出（窗口未知的模型无从判断，只记告警照常发出）；
            <b>平衡</b>＝预算同透明；
            <b>保护</b>＝用窗口 60% 的更严预算（更容易判定为超限）。<br>
            <b>三种模式都只管「预算怎么算」，超限是拒绝还是裁剪只看「接受降智」开关。</b><br>
            当前已配置窗口的模型：<b>${+m.with_window || 0}</b> / ${+m.models_total || 0} 个
            （在「API 源 → 模型列表」每行填「窗口」后才会判断超限，未填=未知=不拒绝也不裁剪）。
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
        </div>
      </div>
    </div>`;
  }

  /**
   * 绑定事件（切换即保存）
   * @param {HTMLElement} view 设置页容器（#app-view）
   */
  function mount(view) {
    const cardEl = view.querySelector('#quality-card');
    if (!cardEl) { return; }

    /**
     * 保存单个键；成功返回 true，失败返回 false（调用方据此回滚开关）。
     * 注意：这里必须把失败「告诉」调用方——早先在函数内吃掉异常，
     * 导致下面 pairs 分支的 catch 永远不触发，开关会停在一个没保存成功的状态。
     */
    const save = async (key, value, after) => {
      try {
        await Api.call('/api/admin.php?route=quality_set', {
          method: 'POST',
          body: { [key]: value },
          csrf: true,
        });
        if (after) { after(); }
        App.flash('已保存');
        return true;
      } catch (err) {
        AdminCommon.apiErr(err);
        return false;
      }
    };

    // 上下文模式
    // 注意：回调里必须用 cardEl 而不是 view —— 弹窗打开后卡片节点已被移出
    // #app-view 子树，view.querySelector 会返回 null（徽标就不会更新，
    // 看起来像「切了没生效」）。mount 时刻取到的 cardEl 引用全程有效。
    const modeSel = cardEl.querySelector('#quality-ctx-mode');
    const ctxBadge = cardEl.querySelector('#quality-ctx-badge');
    if (modeSel) {
      modeSel.addEventListener('change', () => {
        const v = +modeSel.value;
        save('context_guard_mode', v, () => {
          if (ctxBadge) {
            ctxBadge.textContent = '上下文：' + (v === 0 ? '透明（超限拒绝）' : (v === 1 ? '平衡' : '保护'));
            ctxBadge.className = 'badge ' + (v === 0 ? 'on' : 'mid');
          }
        });
      });
    }

    // 告警阈值（失焦保存，避免每敲一个数字就发一次请求）
    const warn = cardEl.querySelector('#quality-warn-tokens');
    if (warn) {
      warn.addEventListener('change', () => {
        const v = Math.max(1, Math.min(100000000, parseInt(warn.value, 10) || 200000));
        warn.value = v;
        save('context_guard_warn_tokens', v);
      });
    }

    // 五个开关
    const pairs = [
      ['#quality-identity-guard', 'model_identity_guard'],
      ['#quality-protocol-validate', 'protocol_validate'],
      ['#quality-param-guard', 'param_guard'],
      ['#quality-response-integrity', 'response_integrity'],
      ['#quality-log-fields', 'quality_log_fields'],
    ];
    // 一次性动作：扫描 docs/ 下历史探测记录并写库（服务端执行，命令行连不上库）
    const runImport = async (overwrite, btn) => {
      if (overwrite && !window.confirm('将用实测值覆盖已有的输入预算配置，确定继续？')) { return; }
      btn.disabled = true;
      try {
        const r = await Api.call('/api/admin.php?route=import_measured_budget', {
          method: 'POST', csrf: true, body: { overwrite: overwrite ? 1 : 0 },
        });
        App.flash((overwrite ? '覆盖完成：' : '导入完成：') +
          `写入 ${r.updated} 条，跳过 ${r.skipped} 条（扫描 ${r.files} 个文件）`);
      } catch (e) {
        App.flash(e.message || '导入失败', true);
      }
      btn.disabled = false;
    };
    const importBtn = cardEl.querySelector('#quality-import-budget');
    if (importBtn) { importBtn.addEventListener('click', () => runImport(false, importBtn)); }
    const importForceBtn = cardEl.querySelector('#quality-import-budget-force');
    if (importForceBtn) { importForceBtn.addEventListener('click', () => runImport(true, importForceBtn)); }

    pairs.forEach(([sel, key]) => {
      const el = cardEl.querySelector(sel);
      if (!el) { return; }
      el.addEventListener('change', async () => {
        const on = el.checked ? 1 : 0;
        el.disabled = true;                        // 防连点：请求期间禁用
        const ok = await save(key, on);
        if (!ok) { el.checked = !el.checked; }     // 保存失败：把开关拨回原状态
        el.disabled = false;
      });
    });
  }

  return { card, mount };
})();