/* ============================================================
   管理后台 · 系统设置 /「质量保障」卡片的交互（admin-settings-quality.js）
   职责：绑定模块 A–E 开关与告警阈值，切换即保存（失败回滚），
         以及「导入实测预算」两个一次性动作。
   设计依据：docs/MODEL_QUALITY_GUARD_DESIGN.md 第 13 章。
   后端：GET  /api/admin?route=quality_settings → { settings:{…}, meta:{…} }
         POST /api/admin?route=quality_set      → { saved:{…} }
         POST /api/admin?route=import_measured_budget → { updated, skipped, files }
   用法：admin-settings.js 先 card(q)（实现在 admin-settings-quality-card.js），
         再 mount(view) 绑定事件。
   拆分（2026-12-07，原文件 207 行，200 目标线之上）：卡片 HTML 是纯展示层，
   移到 admin-settings-quality-card.js；本文件只留交互，对外仍是
   window.AdminSettingsQuality = { card, mount }，形状不变。
   依赖：common.js（App.esc/App.flash）、api.js（Api.call）、admin-common.js、
         admin-settings-quality-card.js（须先于本文件加载）
   ============================================================ */
'use strict';

const AdminSettingsQuality = (() => {
  // 卡片 HTML 由 admin-settings-quality-card.js 生成（纯展示层）
  const card = q => window.AdminSettingsQualityCard.card(q);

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
        await Api.call('/api/admin?route=quality_set', {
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
      ['#quality-auto-probe', 'auto_probe_enabled'],
    ];
    // 一次性动作：扫描 docs/ 下历史探测记录并写库（服务端执行，命令行连不上库）
    const runImport = async (overwrite, btn) => {
      if (overwrite && !window.confirm('将用实测值覆盖已有的输入预算配置，确定继续？')) { return; }
      btn.disabled = true;
      try {
        const r = await Api.call('/api/admin?route=import_measured_budget', {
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

    // 探测记录：可视化查看最近每次自动探测的结果
    const logsEl = cardEl.querySelector('#quality-probe-logs');
    const logsState = cardEl.querySelector('#quality-probe-logs-state');
    const kindLabel = k => ({ input_budget: '输入预算', thinking: '思考能力', max_output: '输出上限', relay_effort: '反代档位' }[k] || k || '探测');
    const loadLogs = async () => {
      if (!logsEl) { return; }
      if (logsState) { logsState.textContent = '加载中…'; }
      try {
        const r = await Api.call('/api/admin?route=probe_logs&limit=50', {}, true);
        const list = (r && r.list) || [];
        if (!list.length) {
          logsEl.innerHTML = '<p class="muted" style="margin:0;">暂无探测记录</p>';
        } else {
          logsEl.innerHTML = '<table><thead><tr><th>时间</th><th>类型</th><th>来源</th><th>模型</th><th>结果</th><th>说明</th></tr></thead><tbody>' +
            list.map(x => '<tr>' +
              '<td>' + App.esc(x.created_at) + '</td>' +
              '<td>' + App.esc(kindLabel(x.kind)) + '</td>' +
              '<td>' + App.esc(x.source_name || ('源 #' + x.source_id)) + '</td>' +
              '<td>' + App.esc(x.model) + '</td>' +
              '<td>' + (x.ok ? '<span class="badge on">成功</span>' : '<span class="badge off">未得出结论</span>') + '</td>' +
              '<td>' + App.esc(x.tokens ? ('预算 ' + x.tokens + ' token，' + x.steps + ' 步') : (x.note || (x.steps ? (x.steps + ' 步') : ''))) + '</td>' +
              '</tr>').join('') +
            '</tbody></table>';
        }
        if (logsState) { logsState.textContent = '共 ' + list.length + ' 条'; }
      } catch (e) {
        if (logsState) { logsState.textContent = '加载失败'; }
        if (logsEl) { logsEl.innerHTML = '<p class="muted" style="margin:0;">加载探测记录失败</p>'; }
      }
    };
    const refreshBtn = cardEl.querySelector('#quality-refresh-probe-logs');
    if (refreshBtn) { refreshBtn.addEventListener('click', loadLogs); }
    loadLogs();
  }

  return { card, mount };
})();
