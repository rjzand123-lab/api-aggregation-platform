/* 请求载荷「对话视图」编排：系统提示词 / 轮次 / 工具 / 其它参数四块。 */
'use strict';

const LogPayloadView = (() => {

  const core = () => LogPayloadViewCore;
  const esc = s => core().esc(s);

  /**
   * 系统提示词：折叠 + **懒渲染**（展开时才把正文写进 DOM）
   *
   * 实测一段真实载荷的系统提示词就有 11 万字符（占整页 7 成），只折叠
   * 不懒渲染仍然要把它塞进 DOM——<details> 收起只是不显示，排版代价照付。
   * 正文改为展开时由 attach 用 textContent 写入，与工具块同一策略。
   */
  function systemBlock(system) {
    if (!system || system.length === 0) return '';
    const joined = system.map(s => s.text).join('\n\n---\n\n');
    return `<details data-lp-system="1" style="${core().CARD}">
      <summary style="cursor:pointer;font-weight:600;">
        系统提示词（${system.length} 条，${esc(core().sizeOf(joined))}）— 点击展开
      </summary>
    </details>`;
  }

  /** 摘要用：取首行、压空白、截断，避免长问题把折叠标题撑爆 */
  function preview(text, max) {
    const line = String(text || '').split('\n').map(s => s.trim()).find(s => s !== '') || '';
    const flat = line.replace(/\s+/g, ' ');
    return flat.length > max ? flat.slice(0, max) + '…' : flat;
  }

  /**
   * 框架注入的上下文（<system-reminder> 等）：与「用户」分开放
   *
   * 这些内容是客户端自动塞进去的，不是用户打的字。混进轮次会让人
   * 误以为「用户说了这些」，排查时找不到真正的提问。
   */
  function injectionsBlock(injections) {
    if (!injections || injections.length === 0) return '';
    // 只给摘要行，正文在展开时由 bindInjections 懒写入（单段可达上万字符）
    const rows = injections.map((o, i) => `<details data-lp-inj="${i}" style="margin:6px 0;border:1px solid var(--line,#333);border-radius:6px;padding:6px 10px;">
      <summary style="cursor:pointer;font-size:var(--fs-1, 11px);">#${o.index + 1} — ${esc(core().sizeOf(o.text))}</summary>
    </details>`);
    return `<details style="${core().CARD}">
      <summary style="cursor:pointer;font-weight:600;">
        自动注入的上下文（${injections.length} 条）— 非用户输入，点击展开
      </summary>
      ${rows.join('')}
    </details>`;
  }

  /**
   * 对话轮次：每轮一个可折叠块，用户在上、助手在下
   *
   * 默认只展开最新一轮：长对话里全展开会把最新问题推到几屏之外。
   */
  function roundsBlock(rounds) {
    if (!rounds || rounds.length === 0) return '';
    const last = rounds.length;
    const cards = rounds.map(r => {
      const parts = [];
      if (r.user) parts.push(core().msgBlock('user', r.user.text));
      if (r.assistant && r.assistant.length) {
        r.assistant.forEach(a => parts.push(core().msgBlock('assistant', a.text)));
      } else {
        parts.push(`<div style="font-size:var(--fs-1, 11px);opacity:.6;margin:4px 0 8px;">
          （本轮助手没有文字回复，可能只发起了工具调用——见下方「工具调用 / 结果」）</div>`);
      }
      const head = r.user ? (preview(r.user.text, 48) || '（空提问）') : '（无用户消息）';
      const stat = '用户 ' + (r.user ? core().sizeOf(r.user.text) : '0 字')
        + ' · 助手 ' + r.assistant.length + ' 段';
      return `<details data-lp-round="${r.no}"${r.no === last ? ' open' : ''}
        style="margin:8px 0;border-left:2px solid var(--line,#333);padding-left:8px;">
        <summary style="cursor:pointer;font-size:var(--fs-1, 11px);line-height:1.6;">
          <strong>第 ${r.no} 轮</strong>
          <span style="opacity:.6;font-size:var(--fs-1, 11px);">· ${esc(stat)}</span>
          <span style="opacity:.8;">— ${esc(head)}</span>
        </summary>
        <div style="margin-top:6px;">${parts.join('')}</div>
      </details>`;
    });
    return `<div style="display:flex;justify-content:space-between;align-items:center;
        gap:8px;flex-wrap:wrap;margin:14px 0 4px;">
        <h4 style="margin:0;">对话轮次（${rounds.length} 轮）</h4>
        <div style="display:flex;gap:6px;">
          <button class="btn sm ghost" type="button" data-lp-round-all="open">全部展开</button>
          <button class="btn sm ghost" type="button" data-lp-round-all="close">全部收起</button>
        </div>
      </div>${cards.join('')}`;
  }

  /** 其它角色（罕见结构）——原样保留，不丢信息 */
  function othersBlock(others) {
    if (!others || others.length === 0) return '';
    const items = others.map(o => core().msgBlock(o.role, o.text, '（第 ' + (o.index + 1) + ' 条）'));
    return `<details style="${core().CARD}">
      <summary style="cursor:pointer;font-weight:600;">其它消息（${others.length} 条）— 点击展开</summary>
      ${items.join('')}
    </details>`;
  }

  /**
   * 渲染整块对话视图
   *
   * parsed 为 null（JSON 解析失败）时给出明确说明而不是空白——
   * 空白会让人以为「这条日志没有内容」，而真相是「它不是合法 JSON」。
   */
  function render(parsed) {
    if (!parsed) {
      return `<div style="${core().CARD}opacity:.8;">
        请求体不是合法 JSON，无法按对话展示。请切换到「原始 JSON」查看原文。
      </div>`;
    }
    if (!parsed.total) {
      return `<div style="${core().CARD}opacity:.8;">
        请求体里没有 messages 数组（可能是非对话类接口）。请切换到「原始 JSON」查看原文。
      </div>`;
    }
    const heavy = typeof LogPayloadHeavy !== 'undefined' ? LogPayloadHeavy : null;
    const userCount = (parsed.rounds || []).filter(r => r.user).length;
    return [
      `<p style="font-size:var(--fs-1, 11px);opacity:.7;margin:0 0 6px;">
        共 ${parsed.total} 条消息：系统 ${parsed.system.length} · 用户输入 ${userCount} 轮 ·
        自动注入 ${(parsed.injections || []).length} · 工具 ${parsed.tools.length} · 其它 ${parsed.others.length}
      </p>`,
      systemBlock(parsed.system),
      roundsBlock(parsed.rounds),
      injectionsBlock(parsed.injections),
      heavy ? heavy.toolsBlock(parsed.tools) : '',
      othersBlock(parsed.others),
      heavy ? heavy.metaBlock(parsed.meta) : '',
    ].join('');
  }

  /** 轮次折叠的「全部展开 / 全部收起」 */
  function bindRoundToggles(root) {
    const btns = root.querySelectorAll('[data-lp-round-all]');
    if (!btns.length) return;
    btns.forEach(btn => btn.addEventListener('click', () => {
      const open = btn.dataset.lpRoundAll === 'open';
      root.querySelectorAll('[data-lp-round]').forEach(el => { el.open = open; });
    }));
  }

  /** 系统提示词懒渲染：展开时才写入正文（避免 11 万字符常驻 DOM） */
  function bindSystem(root, parsed) {
    const box = root.querySelector('[data-lp-system]');
    if (!box || !parsed || !parsed.system) return;
    box.addEventListener('toggle', () => {
      if (!box.open || box.dataset.lpFilled === '1') return;
      const joined = parsed.system.map(s => s.text || '（空）').join('\n\n---\n\n');
      const pre = document.createElement('pre');
      pre.style.cssText = core().PRE;
      pre.textContent = joined;
      box.appendChild(pre);
      box.dataset.lpFilled = '1';
    });
  }

  /** 注入内容懒渲染：展开时才写正文 */
  function bindInjections(root, parsed) {
    const inj = (parsed && parsed.injections) || [];
    root.querySelectorAll('[data-lp-inj]').forEach(el => {
      el.addEventListener('toggle', () => {
        if (!el.open || el.dataset.lpFilled === '1') return;
        const o = inj[Number(el.dataset.lpInj)];
        if (!o) return;
        const pre = document.createElement('pre');
        pre.style.cssText = core().PRE;
        pre.textContent = o.text || '（空）';
        el.appendChild(pre);
        el.dataset.lpFilled = '1';
      });
    });
  }

  /** 挂载交互：轮次折叠 + 系统提示词/注入内容懒渲染 + 重内容懒渲染 */
  function attach(root, parsed) {
    if (!root) return;
    bindRoundToggles(root);
    bindSystem(root, parsed);
    bindInjections(root, parsed);
    if (typeof LogPayloadHeavy === 'undefined') return;
    LogPayloadHeavy.attach(root, parsed);
  }

  return { render, attach };
})();
