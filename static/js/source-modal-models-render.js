/* ============================================================
   API聚合网站 · API源弹窗「模型列表」渲染
   ------------------------------------------------------------
   本文件从 source-modal-models.js 拆出，原文件超 200 行硬上限。
   拆法（片段模块 + 主模块编排）：
     本文件            模型列表 DOM 渲染 + 手动添加（render / add）
     -fetch.js         从 API 获取模型（合并）+ 一键测速（mergeFromApi / bind）
     主文件            SourceModels.create 编排（对外接口不变）

   为什么把渲染单独拆出来：这一段是「获取模型后列表空白」类 bug 的现场
   （m.id 缺失会抛 TypeError 整块渲染不出），改动时最好一次只读这一段。
   依赖：App.esc、ModelCapabilityUI（可选）
   ============================================================ */
'use strict';

const SourceModelsRender = (() => {

  /** 渲染模型列表。@param models 模型状态数组（引用共享），keyword 非空时按模型名过滤。 */
  function render(models, keyword = '') {
    const box = document.getElementById('models-box');
    if (!box) return;
    if (!models.length) { box.innerHTML = '<p class="empty" style="padding:12px;">暂无模型，从 API 获取或手动输入添加</p>'; return; }
    const kw = keyword.trim().toLowerCase();
    // m.id 缺失的脏条目直接跳过：若放行，下面 m.id.toLowerCase() 会抛
    // TypeError，整块列表渲染不出（这也是「获取模型后列表空白」的一种形态）
    const list = models.map((m, i) => ({ m, i }))
      .filter(({ m }) => m.id && (!kw || String(m.id).toLowerCase().includes(kw)));
    if (!list.length) {
      box.innerHTML = `<p class="empty" style="padding:12px;">没有匹配「${App.esc(keyword.trim())}」的模型</p>`;
      return;
    }
    // 说明块放在列表上方一次（不是每个模型行都印一遍）：它讲的是「这个区域的
    // 规则」，20 个模型印 20 份会把列表变得没法扫读。
    const help = (typeof ModelCapabilityHelp !== 'undefined')
      ? ModelCapabilityHelp.html({ scope: 'source' }) : '';
    box.innerHTML = help + list.map(({ m, i }) => `
        <div class="model-item">
          <label class="mi-on"><input type="checkbox" data-i="${i}" class="mi-on-cb" ${m.on ? 'checked' : ''}>启用</label>
          <span class="mi-name" title="上游 ID：${App.esc(m.id)}${m.display && m.display !== m.id ? '（界面显示名：' + App.esc(m.display) + '）' : ''}">${App.esc(m.display && m.display !== m.id ? m.display : m.id)}</span>${m.display && m.display !== m.id ? `<span class="mi-mult" title="上游真实 ID：${App.esc(m.id)}">${App.esc(m.id)}</span>` : ''}
          <input type="text" class="mi-alias-input" data-i="${i}" maxlength="191" value="${App.esc(m.alias || '')}" placeholder="别名（可选）" title="给这个模型起一个对外统一的名字。多个源填同一个别名，就会组成故障转移组：某一条的密钥被限流/用满时自动切到另一条。留空 = 不改名，客户端按原名请求。">${m.alias ? `<span class="mi-alias-tag" title="客户端用这个名字请求，落到本源时自动换成上游真名 ${App.esc(m.id)}">⇄ 对外名</span>` : ''}
          ${m.mult !== undefined && m.mult !== null ? `<span class="mi-mult" title="积分倍率（越低越便宜；×0 表示当前免费）">×${(+m.mult)}</span>` : ''}
          ${(Array.isArray(m.promos) ? m.promos.slice(0, 2) : []).filter(p => p && p.badge).map(p => `<span class="mi-mult" title="促销/档位标记">${App.esc(p.badge)}</span>`).join('')}
          ${m.busyLevel && m.busyLevel !== 'unknown' ? `<span class="mi-tag" title="模型当前负载">${App.esc(m.busyLevel)}</span>` : ''}
          ${m.note ? `<span class="mi-mult" title="上游目录备注">${App.esc(m.note)}</span>` : ''}
          <button type="button" class="mi-probe-btn" data-i="${i}" title="对模型发一次最小请求判断当前是否可用，并测输出速度" style="margin-left:4px;">探/测</button>
          <span class="mi-probe-res" data-i="${i}"></span>
          ${m.reasoning === true ? `<span class="mi-mult" title="上游声明支持思考档位${Array.isArray(m.effortOptions) && m.effortOptions.length ? '：' + App.esc(m.effortOptions.join('/')) : ''}">思考${Array.isArray(m.effortOptions) && m.effortOptions.length ? ' ' + App.esc(m.effortOptions.join('/')) : ''}</span>` : ''}
          <!-- 紧凑态标签：只展示「已开启的能力」，一眼看清不用展开 -->
          <span class="mi-tags">
            ${m.meta.free ? '<span class="mi-tag on" title="免费（不按量计费）">免费</span>' : ''}
            ${(m.vis || m.meta.vision) ? '<span class="mi-tag on" title="支持图片输入">图片</span>' : ''}
            ${m.meta.coding ? '<span class="mi-tag on" title="编程能力强">编程</span>' : ''}
            ${m.meta.chat ? '<span class="mi-tag" title="适合日常聊天">聊天</span>' : ''}
            ${m.meta.speed_ms ? `<span class="mi-tag speed" title="最近测速结果">${m.meta.speed_ms}ms</span>` : ''}
          </span>
          <!-- 展开按钮：高级设置默认收起，让列表一眼能扫完 -->
          <button type="button" class="mi-expand" data-i="${i}"
            title="展开/收起该模型的高级设置（能力勾选、上下文窗口、思考档位等）"
            aria-expanded="false">⚙</button>
          <!-- 高级设置区：默认 display:none，点 ⚙ 才展开。
               2026-11-25 重排：原来每个模型固定占 3 行（勾选 + 能力字段），
               模型一多整个列表就极长极臃肿。现在收起时只占 1 行，
               需要精调时再展开，列表密度大幅提高。 -->
          <div class="mi-meta">
            <div class="mi-meta-row">
              <span class="mi-meta-label">能力</span>
              <label title="免费（不按量计费）"><input type="checkbox" data-i="${i}" class="mi-free-cb" ${m.meta.free ? 'checked' : ''}>免费</label>
              <label title="多模态（支持图片输入）"><input type="checkbox" data-i="${i}" class="mi-vis-cb" ${(m.vis || m.meta.vision) ? 'checked' : ''}>图片</label>
              <label title="编程能力强"><input type="checkbox" data-i="${i}" class="mi-coding-cb" ${m.meta.coding ? 'checked' : ''}>编程</label>
              <label title="适合日常聊天"><input type="checkbox" data-i="${i}" class="mi-chat-cb" ${m.meta.chat ? 'checked' : ''}>聊天</label>
            </div>
            <div class="mi-meta-row">
              <span class="mi-meta-label">评分</span>
              <span class="flabel"><input type="text" class="mi-ref-input" data-i="${i}" maxlength="3" placeholder=" " value="${m.meta.coding_ref ? +m.meta.coding_ref : ''}" title="编程参考分 0-100（公开数据自动打分，≥65 自动勾编程）"><label>参考分</label></span>
              <span class="mi-meta-label" style="margin-left:6px;">思考</span>
              <span class="flabel"><input type="text" class="mi-effort-input" data-i="${i}" placeholder=" " value="${App.esc((Array.isArray(m.effortOptions) ? m.effortOptions : []).join(','))}" title="思考档位，逗号分隔（Trae 原生：light/high/extra_high）。留空 = 不声明档位。快照没解析出来时可在这里手工填。"><label>思考档位</label></span>
              <!-- 思考覆盖：默认「跟随源」，即交给自动探测结论（thinking_probe.go 保存源时
                   自动探测该源认哪种思考形态，结论缓存 24h，请求时由语义层渲染）。
                   只有自动结论明显不对时，才在这里按模型单独覆盖。 -->
              <select class="mi-think-sel" data-i="${i}" title="思考字段覆盖：默认「跟随源」= 由保存时自动探测的结论决定（推荐）。只有自动结论明显不对时，才按模型单独强制注入或不注入。">
                <option value="0" ${(+(m.thinkingMode || 0)) === 0 ? 'selected' : ''}>跟随源</option>
                <option value="1" ${(+(m.thinkingMode || 0)) === 1 ? 'selected' : ''}>强制注入</option>
                <option value="2" ${(+(m.thinkingMode || 0)) === 2 ? 'selected' : ''}>强制不注入</option>
              </select>
            </div>
            <div class="mi-meta-row">
              <span class="mi-meta-label">上下文</span>
              ${typeof ModelCapabilityUI !== 'undefined' ? ModelCapabilityUI.html(m, i) : ''}
            </div>
          </div>
        </div>`).join('');
    const on = (sel, fn) => box.querySelectorAll(sel).forEach(el => el.addEventListener('change', () => fn(+el.dataset.i, el.checked)));
    on('.mi-on-cb', (i, v) => { models[i].on = v; });
    on('.mi-vis-cb', (i, v) => { models[i].vis = v; models[i].meta.vision = v; });
    on('.mi-free-cb', (i, v) => { models[i].meta.free = v; });
    on('.mi-coding-cb', (i, v) => { models[i].meta.coding = v; });
    on('.mi-chat-cb', (i, v) => { models[i].meta.chat = v; });
    box.querySelectorAll('.mi-think-sel').forEach(sel => sel.addEventListener('change', () => {
      models[+sel.dataset.i].thinkingMode = +(sel.value || 0);
    }));
    // 别名：写回 models[i].alias；保存时统一收成 {源内模型名: 别名} 提交。
    // 合法性不在这里判断——真正的校验在后端（含斜杠 / 同源重名 / auto 保留字），
    // 前端再写一份必然与后端漂移，改成保存失败时由后端给出明确原因。
    // 用 change（失焦/回车）而不是 input 重绘：边打字边重绘会不断丢焦点。
    box.querySelectorAll('.mi-alias-input').forEach(inp => inp.addEventListener('change', () => {
      models[+inp.dataset.i].alias = inp.value.trim();
      render(models, document.getElementById('models-input').value);
    }));
    box.querySelectorAll('.mi-ref-input').forEach(inp => inp.addEventListener('input', () => {
      const m = models[+inp.dataset.i];
      const v = parseInt(inp.value, 10);
      m.meta.coding_ref = (!isNaN(v) && v > 0 && v <= 100) ? v : 0;
    }));
    // 手工填档位：逗号分隔的原生档位，填了即视为支持思考、清空即取消声明。
    // 展开/收起高级设置只切 DOM class（不重建列表），用按钮 + 受控 div 而非 <details>。
    box.querySelectorAll('.mi-expand').forEach(btn => {
      btn.addEventListener('click', () => {
        const item = btn.closest('.model-item');
        if (!item) return;
        const open = item.classList.toggle('mi-open');
        btn.setAttribute('aria-expanded', open ? 'true' : 'false');
        btn.title = open ? '收起高级设置' : '展开高级设置（能力勾选、上下文窗口、思考档位等）';
      });
    });
    // 模型能力字段（上下文窗口/最大输出/工具支持/上下文模式）：写回 models[i].cap
    if (typeof ModelCapabilityUI !== 'undefined') { ModelCapabilityUI.bind(box, models); }
    box.querySelectorAll('.mi-effort-input').forEach(inp => inp.addEventListener('input', () => {
      const m = models[+inp.dataset.i];
      const arr = inp.value.split(/[,，\s]+/).map(s => s.trim()).filter(Boolean);
      m.effortOptions = arr;
      m.reasoning = arr.length > 0;
      // 手工值优先：清掉导入的 by_function，避免空声明把手工档位盖掉
      m.effortByFunction = null;
    }));
  }

  /**
   * 手动添加模型（逗号分隔）
   * @param {Array}  models 模型状态数组
   * @param {string} raw    输入框原文
   */
  function add(models, raw) {
    raw.split(',').map(s => s.trim()).filter(Boolean).forEach(id => {
      // 图片能力不按名字猜：手动添加时默认不勾，由用户在列表里确认（上游能力才可信）
      if (!models.some(m => m.id === id)) models.push({ id, on: true, vis: false, meta: { free: false, vision: false, coding: false, chat: true, speed_ms: 0 } });
    });
    document.getElementById('models-input').value = '';
    render(models);
  }

  return { render, add };
})();
