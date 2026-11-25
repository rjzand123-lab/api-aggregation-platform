/* ============================================================
   API聚合网站 · API源弹窗「模型列表」获取 / 测速
   ------------------------------------------------------------
   本文件从 source-modal-models.js 拆出，原文件超 200 行硬上限。
   拆法（片段模块 + 主模块编排）：
     本文件            从 API 获取模型（合并进状态）+ 一键测速
     -render.js        列表渲染 + 手动添加
     主文件            SourceModels.create 编排（对外接口不变）

   这一段的坑集中在「后端返回形状不统一」：source_fetch_models 回纯 ID
   字符串数组，各反代协议专属路由回对象数组，早期只按对象读，字符串被当成
   空壳塞进列表 → 界面一行行空白。合并逻辑必须两种都认。
   依赖：Api.call、App.flash、SourceModelsRender（渲染回显）
   ============================================================ */
'use strict';

const SourceModelsFetch = (() => {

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
   * @param {Array}    models 模型状态数组（引用共享）
   * @param {Array}    list   后端返回的 models
   * @param {object}   caps   后端返回的 caps（id → {vision,reasoning,tools,...}），可选
   */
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
    SourceModelsRender.render(models, document.getElementById('models-input').value);
  }

  /**
   * 绑定模型区工具栏（添加 / 过滤 / 获取列表 / 一键测速）
   *
   * @param {object} c
   * @param {Array}    c.models  模型状态数组
   * @param {string}   c.apiBase /api/admin.php 或 /api/user.php
   * @param {object}   c.src     编辑中的源（可为 null）
   * @param {bool}     c.isAdmin
   * @param {Function} c.render  () => void，重绘列表
   */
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
