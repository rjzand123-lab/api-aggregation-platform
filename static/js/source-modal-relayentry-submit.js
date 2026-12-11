/* ============================================================
   反代渠道编辑弹窗 · 表单提交
   ------------------------------------------------------------
   从 source-modal-relayentry.js 的 open() 抽出（原 open 函数 214 行，
   文件 469 行，均超硬上限）。

   职责：收集表单 → 组装保存 payload → 调 source_save → 提示结果。
   这里是「字段漏传」类 bug 的高发区：后端对缺失字段是「跳过不写」，
   所以漏一个字段的表现是「改了没生效」而不是报错，见下方各字段注释。
   ============================================================ */
'use strict';

const SourceModalRelayEntrySubmit = (() => {

  /**
   * 绑定提交事件
   * @param {object} ctx { src, models, apiBase, close, onSaved }
   */
  function bind(ctx) {
    const { src, models, apiBase, close, onSaved } = ctx;
document.getElementById('src-form').addEventListener('submit', async ev => {
  ev.preventDefault();
  // 整个处理器包在 try 里：handler 是 async，任何漏网的异常都会变成
  // 未捕获的 Promise 拒绝 —— 界面上**一点反应都没有**（连 flash 都没有），
  // 这是最难排查的失败形态（2026-11-26「workbuddy 点保存没反应」）。
  // 之前只包住了 body 构造，而「收集账号凭据」那段在 try 之外，
  // 一旦某行 DOM 结构异常（如 .skey-val 不存在）就整段静默中止。
  try {
    const f = ev.target;
    const fld = n => f.elements.namedItem(n);
    const keys = [];
    document.querySelectorAll('#skey-list .skey-row').forEach(el => {
      const valEl = el.querySelector('.skey-val');
      if (!valEl) return; // 结构异常的行直接跳过，不拖垮整个保存
      const kv = String(valEl.value || '').trim();
      if (!kv) return;
      const noteEl = el.querySelector('.skey-note');
      const onEl = el.querySelector('.skey-on');
      // **必须回传原有 id（2026-11-28 修复）**
      //
      // 原来这里硬编码 id: 0，后端 saveSourceKeys 见到 id<=0 就走 INSERT，
      // 于是每次保存都「插入新行 + 删除旧行」：
      //
      //   · source_keys.id 全部变化 → 历史 request_count/success_count 归零
      //   · enabled 状态随之重置（新行按本次复选框的值，看似正常）
      //   · 更要紧的是 source_key_owners 等按 id 关联的表全部指向失效行
      //
      // 账号行渲染时已带 data-key-id（见 source-modal-relayentry-row.js），
      // 这里取回来即可让后端走 UPDATE 分支，保住 id 与全部历史。
      const keyId = +(el.dataset.keyId || 0);
      // 共享号标记必须显式回传（2026-12-11）：
      // 后端对「没提交 shared」的处理是保持库中原值，所以漏传的表现是
      // 「勾了保存再打开又没勾」——改了没生效，而不是报错。
      const shEl = el.querySelector('.skey-sh');
      keys.push({
        id: keyId,
        note: noteEl ? noteEl.value.trim() : '',
        key_value: kv,
        enabled: (onEl && onEl.checked) ? 1 : 0,
        shared: (shEl && shEl.checked) ? 1 : 0,
      });
    });
    if (!keys.length) { App.flash('至少填写一个账号凭据', true); return; }
    const body = {
      id: src ? src.id : 0,
      name: fld('name').value.trim(),
      priority: +fld('priority').value,
      tier: +fld('tier').value,
      base_url: fld('base_url').value.trim(),
      protocol: fld('protocol').value,
      keys,
      balance_url: fld('balance_url').value.trim(),
      models: models.filter(m => m.on).map(m => m.id),
      vision_models: models.filter(m => m.on && m.vis).map(m => m.id),
      model_map: fld('model_map').value,
      model_aliases: Object.fromEntries(
        models.filter(m => m.on && m.alias && m.alias !== m.id).map(m => [m.id, m.alias])),
      extra_headers: fld('extra_headers').value,
      use_proxy: fld('use_proxy').checked ? 1 : 0,
      rate_limit_codes: (fld('rate_limit_codes')?.value || '').trim(),
      // 额度耗尽三项（2026-11-24 补齐）：与普通 API 源弹窗保持一致。
      // 缺这三项时后端「缺失就跳过」，反代渠道的额度配置永远存不进去。
      quota_exhausted_codes: (fld('quota_exhausted_codes')?.value || '').trim(),
      quota_reset_keywords: (fld('quota_reset_keywords')?.value || '').trim(),
      quota_reset_hour: (() => {
        const el = fld('quota_reset_hour');
        const n = el ? parseInt(String(el.value).trim(), 10) : 0;
        return Number.isFinite(n) && n >= 0 && n <= 23 ? n : 0;
      })(),
      // thinking_mode 不再由反代弹窗设置（2026-11-23 第 11 条）：
      // 现有自动逻辑（thinking_intent.go 的语义翻译 + thinking_probe.go 的
      // 保存时自动探测）会接管它——第一次请求完全按探测结果渲染，
      // 探测到结论后缓存 24h 复用。再放一个手填下拉只会与自动结论打架。
      // 但**既有值必须原样回传**：老源可能已经手工设过，清掉会改变行为。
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
      // 源级上下文模式（2026-12-09）：null = 跟随系统设置（库里存 NULL）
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
      // 第14条：三态开关（-1 跟随全局 / 0 关 / 1 开）
      session_affinity: +((fld('session_affinity') || {}).value ?? -1),
      key_exclusive: +((fld('key_exclusive') || {}).value ?? -1),
      // 三档冷却时长（秒）：空/0 = 跟随全局默认（后端按 0 处理）
      key_cooldown_sec: (() => {
        const el = fld('key_cooldown_sec');
        const n = el ? parseInt(el.value, 10) : 0;
        return Number.isFinite(n) && n > 0 ? n : 0;
      })(),
      quota_cooldown_sec: (() => {
        const el = fld('quota_cooldown_sec');
        const n = el ? parseInt(el.value, 10) : 0;
        return Number.isFinite(n) && n > 0 ? n : 0;
      })(),
      credit_cooldown_sec: (() => {
        const el = fld('credit_cooldown_sec');
        const n = el ? parseInt(el.value, 10) : 0;
        return Number.isFinite(n) && n > 0 ? n : 0;
      })(),
      quota_cooldown_follow_reset: (() => {
        const el = fld('quota_cooldown_follow_reset');
        return el && +el.value === 1 ? 1 : 0;
      })(),
      // 额度包显示开关（渠道级查看偏好，2026-11-26）：
      // 缺这两个键时后端「跳过不写」，于是界面改了也不生效——
      // 必须无条件按开关当前状态回传 0/1。
      credits_pkg_show: (() => {
        const el = fld('credits_pkg_show');
        return el ? (el.checked ? 1 : 0) : 1;
      })(),
      credits_pkg_hide_used: (() => {
        const el = fld('credits_pkg_hide_used');
        return el ? (el.checked ? 1 : 0) : 1;
      })(),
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
    const r = await Api.call(apiBase + '?route=source_save', { method: 'POST', body, csrf: true });
    close();
    if (r && Array.isArray(r.warnings) && r.warnings.length) {
      App.flash('已保存。注意：' + r.warnings.join('；'));
    } else {
      App.flash('已保存');
    }
    if (onSaved) onSaved();
  } catch (err) {
    // 必须给可见反馈：静默失败会让管理员以为「按钮坏了」，
    // 而真正原因（某个字段取值失败 / 接口报错）无处可查。
    console.error('[relayentry-submit] 保存失败：', err);
    App.flash((err && err.message) ? err.message : '保存失败，请按 F12 查看控制台错误', true);
  }
});
  }

  return { bind };
})();
