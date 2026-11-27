/* ============================================================
   API聚合网站 · 请求载荷「对话视图」编排
   ------------------------------------------------------------
   把 LogPayloadRounds 的解析结果画成可读界面：
     · 系统提示词  顶部独立折叠块（默认收起，通常很长）
     · 对话轮次    用户/助手成对卡片
     · 工具调用    交给 LogPayloadHeavy 懒渲染
     · 其它参数    交给 LogPayloadHeavy 懒渲染

   依赖：
     LogPayloadRounds   解析（纯函数）
     LogPayloadViewCore 共用样式/转义
     LogPayloadHeavy    重内容懒渲染
     App.esc            转义
   ============================================================ */
'use strict';

const LogPayloadView = (() => {

  const core = () => LogPayloadViewCore;
  const esc = s => core().esc(s);

  /** 系统提示词：默认折叠（通常很长，展开会挤掉对话） */
  function systemBlock(system) {
    if (!system || system.length === 0) return '';
    const joined = system.map(s => s.text).join('\n\n---\n\n');
    return `<details style="${core().CARD}">
      <summary style="cursor:pointer;font-weight:600;">
        系统提示词（${system.length} 条，${esc(core().sizeOf(joined))}）— 点击展开
      </summary>
      ${system.map(s => `<pre style="${core().PRE}">${esc(s.text || '（空）')}</pre>`).join('')}
    </details>`;
  }

  /** 对话轮次：每轮一张卡片，用户在上、助手在下 */
  function roundsBlock(rounds) {
    if (!rounds || rounds.length === 0) return '';
    const cards = rounds.map(r => {
      const parts = [];
      if (r.user) parts.push(core().msgBlock('user', r.user.text));
      if (r.assistant && r.assistant.length) {
        r.assistant.forEach(a => parts.push(core().msgBlock('assistant', a.text)));
      } else {
        // 这轮助手没有「文字」回复，但很可能发了工具调用（那属于机器交互，
        // 统一收在下面的工具区块里）。不解释清楚会让人以为回复丢了。
        parts.push(`<div style="font-size:12px;opacity:.6;margin:4px 0 8px;">
          （本轮助手没有文字回复，可能只发起了工具调用——见下方「工具调用 / 结果」）</div>`);
      }
      return `<div style="margin:10px 0;">
        <div style="font-size:12px;opacity:.7;margin-bottom:4px;">第 ${r.no} 轮</div>
        ${parts.join('')}
      </div>`;
    });
    return `<h4 style="margin:14px 0 4px;">对话轮次（${rounds.length} 轮）</h4>${cards.join('')}`;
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
    return [
      `<p style="font-size:12px;opacity:.7;margin:0 0 6px;">
        共 ${parsed.total} 条消息：系统 ${parsed.system.length} · 对话 ${parsed.rounds.length} 轮 ·
        工具 ${parsed.tools.length} · 其它 ${parsed.others.length}
      </p>`,
      systemBlock(parsed.system),
      roundsBlock(parsed.rounds),
      heavy ? heavy.toolsBlock(parsed.tools) : '',
      othersBlock(parsed.others),
      heavy ? heavy.metaBlock(parsed.meta) : '',
    ].join('');
  }

  /** 懒渲染挂载（委托给 LogPayloadHeavy） */
  function attach(root, parsed) {
    if (typeof LogPayloadHeavy === 'undefined') return;
    LogPayloadHeavy.attach(root, parsed);
  }

  return { render, attach };
})();
