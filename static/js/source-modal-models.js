/* ============================================================
   API聚合网站 · API源弹窗「模型列表」子模块
   职责：模型列表的渲染、手动添加、从 API 获取、一键测速。
   从 source-modal.js 抽出（该文件已超 200 行规则）——这里只处理
   模型这一块的 DOM 与状态，保存逻辑仍由主文件负责。
   依赖：window.SourceModels.create(ctx)
   ============================================================ */
'use strict';

const SourceModels = (() => {

  /**
   * @param {object} ctx
   * @param {Array}  ctx.models  模型状态数组（引用共享，push 对主文件可见）
   * @param {string} ctx.apiBase /api/admin.php 或 /api/user.php
   * @param {object} ctx.src     编辑中的源（可为 null）
   * @param {bool}   ctx.isAdmin
   * @param {bool}   ctx.isEdit
   */
  function create(ctx) {
    const { models, apiBase, src, isAdmin, isEdit } = ctx;

    // 固定区域渲染，每行 = 启用勾选 + 模型名 + 倍率 + 能力标记
    // keyword 非空时按模型名包含过滤（大小写不敏感）；data-i 始终保留原始数组索引，
    // 这样勾选事件仍正确写回 models 原数组，与过滤无关
    const renderModels = (keyword = '') => {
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
      box.innerHTML = list.map(({ m, i }) => `
        <div class="model-item">
          <label class="mi-on"><input type="checkbox" data-i="${i}" class="mi-on-cb" ${m.on ? 'checked' : ''}>启用</label>
          <span class="mi-name" title="上游 ID：${App.esc(m.id)}${m.display && m.display !== m.id ? '（界面显示名：' + App.esc(m.display) + '）' : ''}">${App.esc(m.display && m.display !== m.id ? m.display : m.id)}</span>${m.display && m.display !== m.id ? `<span class="mi-mult" title="上游真实 ID：${App.esc(m.id)}">${App.esc(m.id)}</span>` : ''}
          <input type="text" class="mi-alias-input" data-i="${i}" maxlength="191" value="${App.esc(m.alias || '')}" placeholder="别名（可选）" title="给这个模型起一个对外统一的名字。多个源填同一个别名，就会组成故障转移组：某一条的密钥被限流/用满时自动切到另一条。留空 = 不改名，客户端按原名请求。">${m.alias ? `<span class="mi-alias-tag" title="客户端用这个名字请求，落到本源时自动换成上游真名 ${App.esc(m.id)}">⇄ 对外名</span>` : ''}
          ${m.mult !== undefined && m.mult !== null ? `<span class="mi-mult" title="积分倍率（越低越便宜；×0 表示当前免费）">×${(+m.mult)}</span>` : ''}
          ${m.reasoning === true ? `<span class="mi-mult" title="上游声明支持思考档位${Array.isArray(m.effortOptions) && m.effortOptions.length ? '：' + App.esc(m.effortOptions.join('/')) : ''}">思考${Array.isArray(m.effortOptions) && m.effortOptions.length ? ' ' + App.esc(m.effortOptions.join('/')) : ''}</span>` : ''}
          <span class="mi-meta">
            <label title="免费（不按量计费）"><input type="checkbox" data-i="${i}" class="mi-free-cb" ${m.meta.free ? 'checked' : ''}>免费</label>
            <label title="多模态（支持图片输入）"><input type="checkbox" data-i="${i}" class="mi-vis-cb" ${(m.vis || m.meta.vision) ? 'checked' : ''}>图片</label>
            <label title="编程能力强"><input type="checkbox" data-i="${i}" class="mi-coding-cb" ${m.meta.coding ? 'checked' : ''}>编程</label>
            <label title="适合日常聊天"><input type="checkbox" data-i="${i}" class="mi-chat-cb" ${m.meta.chat ? 'checked' : ''}>聊天</label>
            <span class="flabel"><input type="text" class="mi-ref-input" data-i="${i}" maxlength="3" placeholder=" " value="${m.meta.coding_ref ? +m.meta.coding_ref : ''}" title="编程参考分 0-100（公开数据自动打分，≥65 自动勾编程）"><label>参考分</label></span>
            <span class="flabel"><input type="text" class="mi-effort-input" data-i="${i}" placeholder=" " value="${App.esc((Array.isArray(m.effortOptions) ? m.effortOptions : []).join(','))}" title="思考档位，逗号分隔（Trae 原生：light/high/extra_high）。留空 = 不声明档位。快照没解析出来时可在这里手工填。"><label>思考档位</label></span>
            <!-- 思考覆盖：默认「跟随源」，即交给自动探测结论（thinking_probe.go 保存源时
                 自动探测该源认哪种思考形态，结论缓存 24h，请求时由语义层渲染）。
                 只有自动结论明显不对时，才在这里按模型单独覆盖。
                 2026-11-23（第 12 条）：选项文案加上「思考:」前缀，
                 避免只看到「注入/不注入」时不知道在说什么。 -->
            <select class="mi-think-sel" data-i="${i}" title="思考字段覆盖：默认「跟随源」= 由保存时自动探测的结论决定（推荐）。只有自动结论明显不对时，才按模型单独强制注入或不注入。">
              <option value="0" ${(+(m.thinkingMode || 0)) === 0 ? 'selected' : ''}>思考:跟随源</option>
              <option value="1" ${(+(m.thinkingMode || 0)) === 1 ? 'selected' : ''}>思考:强制注入</option>
              <option value="2" ${(+(m.thinkingMode || 0)) === 2 ? 'selected' : ''}>思考:强制不注入</option>
            </select>
            ${typeof ModelCapabilityUI !== 'undefined' ? ModelCapabilityUI.html(m, i) : ''}
            <span class="mi-speed" title="最近测速结果">${m.meta.speed_ms ? m.meta.speed_ms + 'ms' : '—'}</span>
          </span>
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
        renderModels(document.getElementById('models-input').value);
      }));
      box.querySelectorAll('.mi-ref-input').forEach(inp => inp.addEventListener('input', () => {
        const m = models[+inp.dataset.i];
        const v = parseInt(inp.value, 10);
        m.meta.coding_ref = (!isNaN(v) && v > 0 && v <= 100) ? v : 0;
      }));
      // 手工填档位：逗号分隔的原生档位（light/high/extra_high）。
      // 快照没解析出档位时用它补；填了即视为「支持思考」，清空即取消声明。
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
    };

    const addModels = raw => {
      raw.split(',').map(s => s.trim()).filter(Boolean).forEach(id => {
        // 图片能力不按名字猜：手动添加时默认不勾，由用户在列表里确认（上游能力才可信）
        if (!models.some(m => m.id === id)) models.push({ id, on: true, vis: false, meta: { free: false, vision: false, coding: false, chat: true, speed_ms: 0 } });
      });
      document.getElementById('models-input').value = '';
      renderModels();
    };

    /**
     * 把后端返回的模型合并进状态（保留已有勾选；倍率/视觉取上游声明）
     *
     * 兼容两种形状：
     *   - 字符串数组：source_fetch_models（普通源与反代源共用）返回的是**纯 ID 字符串**
     *   - 对象数组：各反代协议的专属路由返回带 multiplier / vision / reasoning 的对象
     *
     * 早期只按对象数组读，字符串被当成「无 id 的空壳」塞进列表，界面渲染成
     * 一行行空白——API 源和反代渠道点「获取模型列表」都是这个症状，
     * 必须走协议专属按钮才能拿到结果。
     *
     * @param {Array}  list  后端返回的 models
     * @param {object} caps   后端返回的 caps（id → {vision,reasoning,tools,...}），可选
     */
    const mergeFromApi = (list, caps) => {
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
            reasoning, effortOptions: Array.isArray(m.effort_options) ? m.effort_options : [],
            effortByFunction: (m.effort_by_function && typeof m.effort_by_function === 'object') ? m.effort_by_function : null,
            meta: { free: false, vision, coding: false, chat: true, speed_ms: 0 } });
        }
      });
      renderModels(document.getElementById('models-input').value);
    };

    function bind() {
      const addBtn = document.getElementById('models-add');
      if (!addBtn) return;
      addBtn.addEventListener('click', () => addModels(document.getElementById('models-input').value));
      document.getElementById('models-input').addEventListener('keydown', e => {
        if (e.key === 'Enter') { e.preventDefault(); addModels(e.target.value); }
      });
      // 实时过滤：输入关键词按模型名模糊过滤下方列表（空输入显示全部）
      document.getElementById('models-input').addEventListener('input', e => renderModels(e.target.value));

      document.getElementById('models-fetch').addEventListener('click', async () => {
        const btn = document.getElementById('models-fetch');
        btn.disabled = true; btn.textContent = '获取中…';
        const tip = document.getElementById('models-tip');
        try {
          const r = await Api.call(apiBase + '?route=source_fetch_models', { method: 'POST', body: { id: src ? src.id : 0 }, csrf: true });
          // items = 结构化目录（带倍率/显示名），优先用；旧后端只回 models（纯 ID 数组）
          const list = Array.isArray(r.items) && r.items.length ? r.items : r.models;
          // caps 一并传入：该接口的 ID 数组不带能力，视觉/思考在 caps 里
          mergeFromApi(list, r.caps);
          tip.style.display = 'block';
          tip.textContent = '已从 ' + r.url + ' 获取 ' + (r.models || []).length + ' 个模型，默认不启用（需手动勾选）；勾选"免费/图片/编程/聊天"可标注模型属性，点"一键测速"测量延迟。输入框可过滤模型列表';
        } catch (err) {
          tip.style.display = 'block';
          tip.textContent = '获取失败：' + err.message;
        } finally {
          btn.disabled = false; btn.textContent = '获取模型列表';
        }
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
          renderModels();
        } catch (err) {
          tip.style.display = 'block';
          tip.textContent = '测速失败：' + err.message;
        } finally {
          btn.disabled = false; btn.textContent = '一键测速';
        }
      });
    }

    return { renderModels, addModels, mergeFromApi, bind };
  }

  return { create };
})();
