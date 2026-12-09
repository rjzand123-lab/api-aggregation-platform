/* ============================================================
   用户端 · API源编辑弹窗 · 模型列表渲染
   职责：渲染模型勾选/免费/图片/编程/聊天/参考分/测速结果，并把勾选写回传入的 models。
   关联：user-source-modal-20261110.js 调用 UserSourceModalModels.render(models, keyword)。
   ============================================================ */
(function () {
  'use strict';

  function render(models, keyword = '') {
      const box = document.getElementById('models-box');
      if (!models.length) { box.innerHTML = '<p class="empty" style="padding:12px;">暂无模型，从 API 获取或手动输入添加</p>'; return; }
      const kw = keyword.trim().toLowerCase();
      const list = models.map((m, i) => ({ m, i }))
        .filter(({ m }) => m.id && (!kw || String(m.id).toLowerCase().includes(kw)));
      if (!list.length) {
        box.innerHTML = `<p class="empty" style="padding:12px;">没有匹配「${App.esc(keyword.trim())}」的模型</p>`;
        return;
      }
      // 用户端看不到「系统设置」那一层，说明里去掉它（scope:'user'）
      const help = (typeof ModelCapabilityHelp !== 'undefined')
        ? ModelCapabilityHelp.html({ scope: 'user' }) : '';
      box.innerHTML = help + list.map(({ m, i }) => `
        <div class="model-item">
          <label class="mi-on"><input type="checkbox" data-i="${i}" class="mi-on-cb" ${m.on ? 'checked' : ''}>启用</label>
          <span class="mi-name" title="${App.esc(m.id)}">${App.esc(m.id)}</span>
          <input type="text" class="mi-alias-input" data-i="${i}" maxlength="191" value="${App.esc(m.alias || '')}" placeholder="别名（可选）" title="给这个模型起一个对外统一的名字。多个源填同一个别名即组成故障转移组：某条被限流/用满时自动切到另一条。留空 = 按原名请求。">
          ${(m.effortOptions && m.effortOptions.length) ? `<span class="mi-mult" title="上游声明支持思考档位">思考 ${App.esc(m.effortOptions.join('/'))}</span>` : ''}
          <span class="mi-meta">
            <label title="免费（不按量计费）"><input type="checkbox" data-i="${i}" class="mi-free-cb" ${m.meta.free ? 'checked' : ''}>免费</label>
            <label title="多模态（支持图片输入）"><input type="checkbox" data-i="${i}" class="mi-vis-cb" ${(m.vis || m.meta.vision) ? 'checked' : ''}>图片</label>
            <label title="编程能力强"><input type="checkbox" data-i="${i}" class="mi-coding-cb" ${m.meta.coding ? 'checked' : ''}>编程</label>
            <label title="适合日常聊天"><input type="checkbox" data-i="${i}" class="mi-chat-cb" ${m.meta.chat ? 'checked' : ''}>聊天</label>
            <input type="text" class="mi-ref-input" data-i="${i}" maxlength="3" placeholder="参考分" value="${m.meta.coding_ref ? +m.meta.coding_ref : ''}" title="编程参考分 0-100（公开数据自动打分，≥65 自动勾编程）：${m.meta.coding_ref ? '当前 ' + m.meta.coding_ref + ' 分 — ' + App.esc(m.meta.coding_ref_note) : '留空不标注（可手动填数值）'}">
            ${typeof ModelCapabilityUI !== 'undefined' ? ModelCapabilityUI.html(m, i) : ''}
            <span class="mi-speed" title="最近测速结果">${m.meta.speed_ms ? m.meta.speed_ms + 'ms' : '—'}</span>
          </span>
        </div>`).join('');
      box.querySelectorAll('.mi-on-cb').forEach(cb => cb.addEventListener('change', () => { models[+cb.dataset.i].on = cb.checked; }));
      box.querySelectorAll('.mi-vis-cb').forEach(cb => cb.addEventListener('change', () => { models[+cb.dataset.i].vis = cb.checked; models[+cb.dataset.i].meta.vision = cb.checked; }));
      box.querySelectorAll('.mi-free-cb').forEach(cb => cb.addEventListener('change', () => { models[+cb.dataset.i].meta.free = cb.checked; }));
      box.querySelectorAll('.mi-coding-cb').forEach(cb => cb.addEventListener('change', () => { models[+cb.dataset.i].meta.coding = cb.checked; }));
      box.querySelectorAll('.mi-chat-cb').forEach(cb => cb.addEventListener('change', () => { models[+cb.dataset.i].meta.chat = cb.checked; }));
      box.querySelectorAll('.mi-ref-input').forEach(inp => inp.addEventListener('input', () => { const m = models[+inp.dataset.i]; const v = parseInt(inp.value, 10); m.meta.coding_ref = (!isNaN(v) && v > 0 && v <= 100) ? v : 0; }));
      // 别名用 change（失焦/回车）写回，避免边打字边重绘丢焦点；校验交给后端统一出错误文案
      box.querySelectorAll('.mi-alias-input').forEach(inp => inp.addEventListener('change', () => { models[+inp.dataset.i].alias = inp.value.trim(); }));
      // 模型能力字段（窗口/输出上限/工具支持/上下文模式）：写回 models[i].cap
      if (typeof ModelCapabilityUI !== 'undefined') { ModelCapabilityUI.bind(box, models); }
  }

  window.UserSourceModalModels = { render: render };
})();
