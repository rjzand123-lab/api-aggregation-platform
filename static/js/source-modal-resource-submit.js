/* ============================================================
   管理后台 · 「普通接口」源编辑弹窗 · 表单提交
   ------------------------------------------------------------
   本文件从 source-modal-resource.js 拆出，原文件超 200 行硬上限。
   拆法（片段模块 + 主模块编排）：本文件只负责「读表单 → 组 payload →
   调 source_save」，弹窗 DOM 与打开流程见主文件、表单 HTML 见 -form.js。

   为什么单独成文件：payload 里每个字段都带着踩坑注释（thinking_mode 为何
   不再由弹窗设置、context_budget_chars 为何不再回填 18000），
   这些注释是知识库损坏时的检索兜底，必须与字段一一相邻保留。
   依赖：Api.call、App.flash、ModelCapabilityUI（可选）
   ============================================================ */
'use strict';

const SourceModalResourceSubmit = (() => {

  /**
   * 绑定表单提交
   *
   * @param {object} c
   * @param {object}   c.src      编辑中的源（可为 null）
   * @param {Array}    c.models   模型状态数组
   * @param {string}   c.apiBase  /api/admin 或 /api/user
   * @param {bool}     c.isAdmin
   * @param {Function} c.close    关闭弹窗
   * @param {Function} c.onSaved  保存成功回调
   */
  function bind(c) {
    const { src, models, apiBase, isAdmin, close, onSaved } = c;

    document.getElementById('src-form').addEventListener('submit', async ev => {
      ev.preventDefault();
      const f = ev.target;
      const fld = n => f.elements.namedItem(n);
      const keys = [];
      document.querySelectorAll('#skey-list .skey-row').forEach(el => {
        const kv = el.querySelector('.skey-val').value.trim();
        if (!kv) return;
        keys.push({
          id: 0,
          note: el.querySelector('.skey-note').value.trim(),
          key_value: kv,
          enabled: el.querySelector('.skey-on').checked ? 1 : 0,
          // 共享号（2026-12-11）：漏传会被后端当成「未提交」而保留原值，
          // 表现为「勾了保存后还是没勾」。
          shared: el.querySelector('.skey-sh')?.checked ? 1 : 0,
        });
      });
      if (!keys.length) { App.flash('至少填写一个上游密钥', true); return; }
      try {
        const body = {
          id: src ? src.id : 0,
          name: fld('name').value.trim(),
          priority: +fld('priority').value,
          base_url: fld('base_url').value.trim(),
          protocol: fld('protocol').value,
          keys,
          balance_url: fld('balance_url').value.trim(),
          models: models.filter(m => m.on).map(m => m.id),
          vision_models: models.filter(m => m.on && m.vis).map(m => m.id),
          model_map: fld('model_map').value,
          // 模块 F：别名表（只提交启用且有别名的模型）
          model_aliases: Object.fromEntries(
            models.filter(m => m.on && m.alias && m.alias !== m.id).map(m => [m.id, m.alias])),
          extra_headers: fld('extra_headers').value,
          use_proxy: fld('use_proxy').checked ? 1 : 0,
          rate_limit_codes: (fld('rate_limit_codes')?.value || '').trim(),
          quota_exhausted_codes: (fld('quota_exhausted_codes')?.value || '').trim(),
          quota_reset_keywords: (fld('quota_reset_keywords')?.value || '').trim(),
          quota_reset_hour: (() => {
            const el = fld('quota_reset_hour');
            const n = el ? parseInt(String(el.value).trim(), 10) : 0;
            return Number.isFinite(n) && n >= 0 && n <= 23 ? n : 0;
          })(),
          // thinking_mode 不再由弹窗设置（2026-11-23 第 12 条）：
          // 思考形态已由自动逻辑接管——保存源时后台会异步探测该源认哪种
          // 思考字段（thinking_probe.go），探测结论缓存 24h，请求时由
          // thinking_intent.go 的语义层按结论渲染。手工下拉与自动结论冲突时
          // 只会让人以为「设置了没生效」，因此移除；既有值原样回传保留。
          thinking_mode: +(src?.thinking_mode || 0),
          // 上下文预算：空 = 0（不裁剪），**不再回填 18000**
          //
          // 2026-11-24 修复「清空保存后重开又变回 18000」：
          // 原来空值一律回填 18000，等于管理员的「清空」动作永远不生效——
          // 保存后库里有值，下次打开弹窗又看到 18000，看起来像清理失败。
          //
          // 为什么默认不给 18000：字符预算完全取决于上游实际能收多少，
          // 各家差别很大，凭空设一个数会让短上下文的上游被截断、长上下文的
          // 上游被白白浪费。留空/0 = 不裁剪，由上游自己决定，这才是正确的
          // 默认行为；发现问题时管理员再手工填。
          // 源级上下文模式（2026-12-09）：-1 表示「跟随系统设置」，后端存 NULL。
          // 与 token 预算、模型级 context_mode 是三层不同的东西，别合并。
          context_mode: (() => {
            const el = fld('context_mode');
            const n = el ? parseInt(el.value, 10) : -1;
            return (n === 0 || n === 1 || n === 2) ? n : null;
          })(),
          context_budget_chars: (() => {
            const el = fld('context_budget_chars');
            const raw = el ? String(el.value).trim() : '';
            if (raw === '') return 0;
            const n = parseInt(raw, 10);
            return Number.isFinite(n) && n >= 0 ? n : 0;
          })(),
          status: fld('status').checked ? 1 : 0,
          session_affinity: +((fld('session_affinity') || {}).value ?? -1),
          key_exclusive: +((fld('key_exclusive') || {}).value ?? -1),
          model_meta: Object.fromEntries(models.map(m => [m.id, {
            is_free: m.meta.free ? 1 : 0,
            vision: (m.vis || m.meta.vision) ? 1 : 0,
            coding: m.meta.coding ? 1 : 0,
            chat: m.meta.chat ? 1 : 0,
            speed_ms: m.meta.speed_ms || 0,
            coding_ref: m.meta.coding_ref || '',
            coding_ref_note: m.meta.coding_ref_note || '',
            multiplier: (m.mult === undefined || m.mult === null) ? '' : m.mult,
            thinking_mode: m.thinkingMode || 0,
            ...(typeof ModelCapabilityUI !== 'undefined' ? ModelCapabilityUI.toPayload(m.cap) : {}),
            effort_json: m.effortByFunction
              ? { by_function: m.effortByFunction, options: Array.isArray(m.effortOptions) ? m.effortOptions : [] }
              : (Array.isArray(m.effortOptions) && m.effortOptions.length ? { options: m.effortOptions } : null),
          }])),
        };
        if (isAdmin) body.tier = +fld('tier').value;
        const r = await Api.call(apiBase + '?route=source_save', { method: 'POST', body, csrf: true });
        close();
        if (r && Array.isArray(r.warnings) && r.warnings.length) {
          App.flash('已保存。注意：' + r.warnings.join('；'));
        } else {
          App.flash('已保存');
        }
        if (onSaved) onSaved();
      } catch (err) { App.flash(err.message, true); }
    });
  }

  return { bind };
})();
