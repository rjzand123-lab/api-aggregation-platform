/* API聚合网站 · API源弹窗「模型列表」获取 / 测速
   从 source-modal-models.js 拆出：从 API 获取模型（合并进状态）+ 一键测速。
   后端可能回纯 ID 字符串或对象数组，合并逻辑两种都认（否则渲染空白行）。
   依赖：Api.call、App.flash、SourceModelsRender。 */
'use strict';

const SourceModelsFetch = (() => {

  /** 把后端返回的模型合并进状态（保留已有勾选；倍率/视觉/促销/负载取上游声明）。
   *  兼容纯 ID 字符串数组与对象数组两种形状；@param models 状态数组，list 返回的 models，caps 能力表。 */
  function merge(models, list, caps) {
    const capOf = id => {
      const k = String(id);
      return (caps && caps[k] && typeof caps[k] === 'object') ? caps[k] : null;
    };
    (list || []).forEach(raw => {
      // 统一成对象：字符串 = 只有 id；对象 = 带倍率/能力等附加字段
      const m = typeof raw === 'string' ? { id: raw } : (raw || {});
      const id = m.id;
      if (id === undefined || id === null || id === '') return; // 跳过无 id 脏数据，避免渲染空白行

      // 同模型只有大小写差异（Trae 内部 ID DeepSeek-V4-Flash vs 目录写法
      // deepseek-v4-flash）时也算同一个：保留已有条目的 ID，避免列表里出现两条。
      const key = String(id).toLowerCase();
      const hit = models.find(x => x.id === id) || models.find(x => String(x.id).toLowerCase() === key);

      const vision = !!(m.vision !== undefined ? m.vision : (capOf(id) || {}).vision);
      const reasoning = !!(m.reasoning !== undefined ? m.reasoning : (capOf(id) || {}).reasoning);

      if (hit) {
        if (m.multiplier !== undefined) hit.mult = m.multiplier;
        if (Array.isArray(m.promos)) hit.promos = m.promos;
        if (typeof m.busy_level === 'string') hit.busyLevel = m.busy_level;
        if (typeof m.note === 'string' && m.note !== '') hit.note = m.note;
		if (Array.isArray(m.providers)) hit.providers = m.providers.filter(Boolean).map(String);
        hit.vis = vision;
        hit.meta.vision = vision;
        // 档位声明（Trae 的 models.json 会带；上游下发，不在前端猜）
        if (m.reasoning !== undefined) hit.reasoning = !!m.reasoning;
        if (Array.isArray(m.effort_options)) hit.effortOptions = m.effort_options;
        // 按 function 分组的档位声明（同一模型在不同槽位支持度不同，必须原样带给后端落库）
        if (m.effort_by_function && typeof m.effort_by_function === 'object') {
          hit.effortByFunction = m.effort_by_function;
        }
        // 上游的显示名（IDE 界面看到的名字）与内部 ID 可能不同：
        // 如 id=DeepSeek-V4-Flash / display=DeepSeek-V4.1-Flash。请求必须用 id，
        // 但界面上要显示 display，否则用户会以为「扫出来的不是 IDE 里那个」。
        if (typeof m.name === 'string' && m.name !== '') hit.display = m.name;
      } else {
        models.push({ id, display: (typeof m.name === 'string' && m.name !== '') ? m.name : '', on: false, vis: vision, mult: m.multiplier,
          promos: Array.isArray(m.promos) ? m.promos : [],
          busyLevel: typeof m.busy_level === 'string' ? m.busy_level : '',
          note: typeof m.note === 'string' ? m.note : '',
		  providers: Array.isArray(m.providers) ? m.providers.filter(Boolean).map(String) : [],
          reasoning, effortOptions: Array.isArray(m.effort_options) ? m.effort_options : [],
          effortByFunction: (m.effort_by_function && typeof m.effort_by_function === 'object') ? m.effort_by_function : null,
          meta: { free: false, vision, coding: false, chat: true, speed_ms: 0 } });
      }
    });
    SourceModelsRender.render(models, document.getElementById('models-input').value);
  }

  /** 绑定模型区工具栏（添加/过滤/获取列表/一键测速）。@param c {models, apiBase, src, isAdmin, render} */
  function bind(c) {
    const { models, apiBase, src, isAdmin, render } = c;
    const addBtn = document.getElementById('models-add');
    if (!addBtn) return;
    addBtn.addEventListener('click', () => SourceModelsRender.add(models, document.getElementById('models-input').value));
    document.getElementById('models-input').addEventListener('keydown', e => {
      if (e.key === 'Enter') { e.preventDefault(); SourceModelsRender.add(models, e.target.value); }
    });
    // 实时过滤：输入关键词按模型名模糊过滤下方列表（空输入显示全部）
    document.getElementById('models-input').addEventListener('input', e => render(e.target.value));

    document.getElementById('models-fetch').addEventListener('click', async () => {
      const btn = document.getElementById('models-fetch');
      btn.disabled = true; btn.textContent = '获取中…';
      const tip = document.getElementById('models-tip');
      try {
        const r = await Api.call(apiBase + '?route=source_fetch_models', { method: 'POST', body: { id: src ? src.id : 0 }, csrf: true });
        // items = 结构化目录（带倍率/显示名），优先用；旧后端只回 models（纯 ID 数组）
        const list = Array.isArray(r.items) && r.items.length ? r.items : r.models;
        // caps 一并传入：该接口的 ID 数组不带能力，视觉/思考在 caps 里
        merge(models, list, r.caps);
        tip.style.display = 'block';
        tip.textContent = '已从 ' + r.url + ' 获取 ' + (r.models || []).length + ' 个模型，默认不启用（需手动勾选）；勾选"免费/图片/编程/聊天"可标注模型属性，点"一键测速"测量延迟。输入框可过滤模型列表';
      } catch (err) {
        tip.style.display = 'block';
        tip.textContent = '获取失败：' + err.message;
      } finally {
        btn.disabled = false; btn.textContent = '获取模型列表';
      }
    });

    // 单个模型「探/测」：先查可用性，再测输出速度（仅 WorkBuddy 协议支持）。
    document.getElementById('models-box').addEventListener('click', async ev => {
      const btn = ev.target.closest('.mi-probe-btn');
      if (!btn) return;
      const i = +btn.dataset.i;
      const m = models[i];
      if (!m || !m.id) return;
      const out = btn.parentElement.querySelector('.mi-probe-res[data-i="' + i + '"]');
      const credEl = document.getElementById('relay-cred');
      const credential = credEl ? credEl.value.trim() : '';
      const payload = { model: m.id, source_id: src ? src.id : 0, credential };
      btn.disabled = true; if (out) out.textContent = '检测中…';
      try {
        const r = await Api.call(apiBase + '?route=wb_model_probe', { method: 'POST', body: payload, csrf: true });
        if (!r || !r.ok) {
          if (out) out.textContent = '不可用' + (r && r.outcome ? '（' + r.outcome + '）' : '') + (r && r.message ? ' ' + r.message : '');
        } else {
          if (out) out.textContent = '可用 ' + (r.elapsed_ms || 0) + 'ms';
          const t = await Api.call(apiBase + '?route=wb_model_tps', { method: 'POST', body: payload, csrf: true });
          if (t && t.ok && out) {
            out.textContent += ' · ' + (t.tokens_per_second || 0) + ' 字/秒';
          } else if (out && t && t.message) {
            out.textContent += ' · 测速：' + t.message;
          }
        }
      } catch (e) { if (out) out.textContent = '检测失败：' + e.message; }
      btn.disabled = false;
    });
    document.getElementById('models-speed').addEventListener('click', async () => {
      if (!models.length) { App.flash('先配置或获取模型再测速', true); return; }
      if (!src && !isAdmin) { App.flash('新源需先保存一次，再打开弹窗测速', true); return; }
      const btn = document.getElementById('models-speed');
      const tip = document.getElementById('models-tip');
      btn.disabled = true; btn.textContent = '测速中…';
      tip.style.display = 'block'; tip.textContent = '正在逐个测速，约每模型数秒…';
      try {
        const r = await Api.call(apiBase + '?route=source_speed_test', { method: 'POST', body: { id: src ? src.id : 0 }, csrf: true });
        (r.results || []).forEach(res => {
          const hit = models.find(m => m.id === res.model);
          if (hit) hit.meta.speed_ms = res.ok ? res.ms : 0;
        });
        const okN = (r.results || []).filter(x => x.ok).length;
        tip.textContent = '测速完成：' + okN + '/' + (r.results || []).length + ' 个模型成功，延迟已更新（保存后生效）';
        render();
      } catch (err) {
        tip.style.display = 'block';
        tip.textContent = '测速失败：' + err.message;
      } finally {
        btn.disabled = false; btn.textContent = '一键测速';
      }
    });
  }

  return { merge, bind };
})();
