/* ============================================================
   API聚合网站 · 请求载荷「重内容」懒渲染
   ------------------------------------------------------------
   负责两类**体积大**的内容：工具调用/结果、复杂顶层参数（如 tools 定义）。

   为什么要单独一个模块：
     实测一个 776 条消息的真实载荷里，工具结果合计 39.8 万字符，
     对话正文只有 1.4 万——也就是说「让页面卡死的从来不是对话，
     是工具结果」。全量渲染时 HTML 达 123 万字符，拆出懒渲染后
     降到 21 万，且折叠（<details>）**解决不了**：内容仍在 DOM 里。

   策略：默认只输出一行摘要（条数 + 字数），用户点开时才用
   createElement + textContent 把正文写进 DOM。

   依赖：LogPayloadViewCore（共用样式与转义）
   ============================================================ */
'use strict';

const LogPayloadHeavy = (() => {

  const core = () => LogPayloadViewCore;
  const esc = s => core().esc(s);
  const PRE = () => core().PRE;

  /** 单条工具正文的展示上限（字符）
   *
   * 工具结果动辄几十 KB（读文件、跑命令的输出），一条就够撑满屏幕。
   * 超过上限就截断并注明总长，完整内容仍可去「原始 JSON」Tab 看。
   */
  const TOOL_ITEM_MAX = 4000;

  /** 单条工具正文长度（用于摘要显示） */
  function bodyLen(t) {
    if (t.calls) {
      try { return JSON.stringify(t.calls, null, 2).length; } catch { return 0; }
    }
    return (t.text || '').length;
  }

  /** 单条工具正文（默认截断到 TOOL_ITEM_MAX；full=true 时给全文） */
  function toolBody(t, full) {
    let body = t.text || '';
    if (t.calls) {
      try { body = JSON.stringify(t.calls, null, 2); } catch { body = String(t.calls); }
    }
    if (!full && body.length > TOOL_ITEM_MAX) {
      return body.slice(0, TOOL_ITEM_MAX)
        + '\n…（本条共 ' + body.length + ' 字，已省略 ' + (body.length - TOOL_ITEM_MAX) + ' 字）';
    }
    return body || '（空）';
  }

  /** 工具调用与工具结果：只输出摘要行 */
  function toolsBlock(tools) {
    if (!tools || tools.length === 0) return '';
    const rows = tools.map((t, i) => {
      const label = t.name ? (' · ' + esc(t.name)) : '';
      return `<details data-lp-tool="${i}" style="border:1px solid var(--line,#333);border-radius:6px;margin:6px 0;padding:6px 10px;">
        <summary style="cursor:pointer;font-size:var(--fs-1, 11px);">#${i + 1}${label} — ${bodyLen(t)} 字</summary>
      </details>`;
    });
    const total = tools.reduce((n, t) => n + bodyLen(t), 0);
    return `<details style="${core().CARD}">
      <summary style="cursor:pointer;font-weight:600;">工具调用 / 结果（${tools.length} 条，合计 ${total} 字）— 点击展开</summary>
      ${rows.join('')}
    </details>`;
  }

  /** 顶层参数：简单值直接显示，复杂值（如 tools 定义）同样懒渲染 */
  function metaBlock(meta) {
    if (!meta || meta.length === 0) return '';
    const rows = meta.map(m => {
      if (m.complex) {
        return `<details data-lp-meta="${esc(m.key)}" style="margin:6px 0;">
          <summary style="cursor:pointer;font-size:var(--fs-1, 11px);"><code>${esc(m.key)}</code> — ${(m.value || '').length} 字</summary>
        </details>`;
      }
      return `<div style="margin:3px 0;"><code>${esc(m.key)}</code> = <strong>${esc(m.value || '（空）')}</strong></div>`;
    });
    return `<details style="${core().CARD}">
      <summary style="cursor:pointer;font-weight:600;">请求参数（${meta.length} 项）— 点击展开</summary>
      ${rows.join('')}
    </details>`;
  }

  /**
   * 挂载交互：展开时才把正文写进 DOM（懒渲染）
   *
   * 必须用 DOM API（createElement + textContent）而不是拼 innerHTML：
   * 正文里可能有任意字符（HTML、引号、反引号），拼字符串既慢又要转义。
   *
   * @param {HTMLElement} root 对话视图容器
   * @param {Object} parsed    解析结果（用其中的 tools 与 meta）
   */
  function attach(root, parsed) {
    if (!root || !parsed) return;
    const tools = parsed.tools || [];
    root.querySelectorAll('[data-lp-tool]').forEach(el => {
      el.addEventListener('toggle', () => {
        if (!el.open || el.dataset.lpFilled === '1') return;
        const t = tools[Number(el.dataset.lpTool)];
        if (!t) return;
        const pre = document.createElement('pre');
        pre.style.cssText = PRE();
        pre.textContent = toolBody(t, false);
        // 「看全文」：大载荷默认只给前 4000 字（整段排版会让页面卡死），
        // 但排查时经常正是要看那一大段。按需二次展开，不默认付出排版代价。
        const len = bodyLen(t);
        if (len > TOOL_ITEM_MAX) {
          const btn = document.createElement('button');
          btn.className = 'btn sm ghost';
          btn.type = 'button';
          btn.textContent = '展开全文（共 ' + len + ' 字）';
          btn.addEventListener('click', () => {
            pre.textContent = toolBody(t, true);
            btn.remove();
          });
          el.appendChild(btn);
        }
        el.appendChild(pre);
        el.dataset.lpFilled = '1';
      });
    });
    const meta = parsed.meta || [];
    root.querySelectorAll('[data-lp-meta]').forEach(el => {
      el.addEventListener('toggle', () => {
        if (!el.open || el.dataset.lpFilled === '1') return;
        const m = meta.find(x => x.key === el.dataset.lpMeta);
        if (!m) return;
        const pre = document.createElement('pre');
        pre.style.cssText = PRE() + 'max-height:180px;';
        pre.textContent = m.value;
        el.appendChild(pre);
        el.dataset.lpFilled = '1';
      });
    });
  }

  return { toolsBlock, metaBlock, attach };
})();
