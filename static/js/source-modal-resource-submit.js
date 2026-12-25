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

  /** 绑定表单提交：c={src,models,apiBase,isAdmin,close,onSaved} */
  function bind(c) {
    const { src, models, apiBase, isAdmin, close, onSaved } = c;

    document.getElementById('src-form').addEventListener('submit', async ev => {
      ev.preventDefault();
      // 防连点：提交期间禁用保存按钮，避免同一表单被重复 POST 刷出多次保存与报错
      const submitBtn = ev.submitter || ev.target.querySelector('button[type="submit"]');
      if (submitBtn && submitBtn.disabled) return;
      if (submitBtn) submitBtn.disabled = true;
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
      if (!keys.length) { if (submitBtn) submitBtn.disabled = false; App.flash('至少填写一个上游密钥', true); return; }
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
          // thinking_mode 由自动探测接管，既有值原样回传保留。
          thinking_mode: +(src?.thinking_mode || 0),
	  ...(() => {
	    const out = {};
	    document.querySelectorAll('#alipay-settings .alipay-model-item').forEach(it => {
	      const mid = it.getAttribute('data-model');
	      const checked = Array.from(it.querySelectorAll('input.alipay-provider-cb:checked')).map(x => x.getAttribute('data-provider'));
	      const m = models.find(x => String(x.id) === mid);
	      if (mid && checked.length && (!m || m.on)) out[mid] = checked;
	    });
	    return { alipay_json: Object.keys(out).length ? JSON.stringify({ models: out }) : '' };
	  })(),
          // 上下文预算：空 = 0（不裁剪），不再回填 18000。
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
			providers: Array.isArray(m.providers) && m.providers.length ? m.providers : undefined,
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
      finally { if (submitBtn) submitBtn.disabled = false; }
    });
  }

  return { bind };
})();
