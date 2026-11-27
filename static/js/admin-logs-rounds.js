/* ============================================================
   API聚合网站 · 请求载荷「对话视图」解析器
   ------------------------------------------------------------
   把上游收到的 messages 数组解析成人类可读的结构：
     · system   —— 系统提示词单独抽出（通常很长，单独折叠）
     · rounds   —— 用户/助手成对成轮
     · tools    —— tool_calls / tool 结果（单独标记，不混进对话）
     · others   —— 其它角色（罕见），原样保留不丢信息

   为什么要有它：
     载荷弹窗原来只把整个请求体 JSON.stringify 出来，几十 KB 的
     messages 数组挤在一屏里，role/content 混在引号与转义中。想知道
     「用户到底问了什么」「助手回了什么」「系统提示词写了啥」得自己在
     JSON 里翻——而这恰恰是排查时最常看的三件事。

     本模块只做**解析**，不碰 DOM：纯函数便于单测，也让渲染层可以
     自由决定展示方式。

   关键约束：解析必须是**无损**的。任何无法识别的结构都要原样保留在
   others 里，绝不能因为「看不懂」就丢掉——排查问题时要看的往往正是
   那些不常见的结构。
   ============================================================ */
'use strict';

const LogPayloadRounds = (() => {

  /** 单条 content 可能是字符串，也可能是 [{type:'text',text:...}] 数组 */
  function contentText(c) {
    if (c === null || c === undefined) return '';
    if (typeof c === 'string') return c;
    if (Array.isArray(c)) {
      // 多模态/分段内容：只抽文本片段，图片等标记出来不丢
      const parts = [];
      c.forEach(p => {
        if (typeof p === 'string') { parts.push(p); return; }
        if (!p || typeof p !== 'object') return;
        if (typeof p.text === 'string') { parts.push(p.text); return; }
        if (p.type) { parts.push('[' + p.type + ']'); return; }
        parts.push('[未识别内容片段]');
      });
      return parts.join('\n');
    }
    if (typeof c === 'object') {
      // 少数客户端直接塞对象：序列化后展示，不丢
      try { return JSON.stringify(c, null, 2); } catch { return '[对象无法序列化]'; }
    }
    return String(c);
  }

  /** 从请求体里取 messages（非数组则返回空数组） */
  function messagesOf(body) {
    if (!body || typeof body !== 'object') return [];
    const m = body.messages;
    return Array.isArray(m) ? m : [];
  }

  /**
   * 解析请求体 → { system, rounds, tools, others, meta }
   *
   * meta 收集模型/温度等散落在顶层的参数，让「非对话参数」也有地方看。
   */
  function parse(body) {
    const msgs = messagesOf(body);
    const system = [];
    const rounds = [];
    const tools = [];
    const others = [];

    msgs.forEach((m, idx) => {
      if (!m || typeof m !== 'object') {
        others.push({ index: idx, role: '', text: String(m) });
        return;
      }
      const role = String(m.role || '');
      const text = contentText(m.content);
      const calls = m.tool_calls;

      if (role === 'system') {
        system.push({ index: idx, text });
        return;
      }
      // tool 结果与带 tool_calls 的助手消息单独归档：它们是「机器交互」，
      // 混进对话里会让人误以为那是用户说的话。
      if (role === 'tool' || role === 'function') {
        tools.push({ index: idx, role, text, name: m.name || m.tool_call_id || '' });
        return;
      }
      if (Array.isArray(calls) && calls.length > 0) {
        tools.push({ index: idx, role: role || 'assistant', text, calls: calls });
        return;
      }
      if (role === 'user' || role === 'assistant') {
        rounds.push({ index: idx, role, text });
        return;
      }
      others.push({ index: idx, role, text });
    });

    return {
      system,
      rounds: pairRounds(rounds),
      tools,
      others,
      meta: metaOf(body),
      total: msgs.length,
    };
  }

  /**
   * 把扁平的 user/assistant 序列配成轮次。
   *
   * 规则（贴近人阅读对话的方式）：
   *   · user 开新一轮，紧随其后的 assistant 归入同一轮
   *   · 连续多条 user（少见，但有些客户端会合并上下文）各自成轮
   *   · 没有 user 开头的 assistant 单独成轮，不丢
   */
  function pairRounds(list) {
    const out = [];
    let cur = null;
    list.forEach(item => {
      if (item.role === 'user') {
        if (cur) out.push(cur);
        cur = { no: out.length + 1, user: item, assistant: [] };
        return;
      }
      // assistant
      if (!cur) {
        cur = { no: out.length + 1, user: null, assistant: [] };
      }
      cur.assistant.push(item);
    });
    if (cur) out.push(cur);
    return out;
  }

  /** 顶层非 messages 参数（模型、温度、工具定义等），供「其它参数」展示 */
  function metaOf(body) {
    if (!body || typeof body !== 'object') return [];
    const skip = { messages: 1 };
    const out = [];
    Object.keys(body).forEach(k => {
      if (skip[k]) return;
      let v = body[k];
      if (v === null || v === undefined) { out.push({ key: k, value: '' }); return; }
      if (typeof v === 'object') {
        try { out.push({ key: k, value: JSON.stringify(v, null, 2), complex: true }); }
        catch { out.push({ key: k, value: '[无法序列化]', complex: true }); }
        return;
      }
      out.push({ key: k, value: String(v) });
    });
    return out;
  }

  /**
   * 解析整段请求体文本（载荷是字符串）
   *
   * 解析失败返回 null —— 调用方据此回落到「原始 JSON」Tab，
   * 绝不能在解析失败时假装成功然后显示空白。
   */
  function parseText(raw) {
    if (!raw || typeof raw !== 'string') return null;
    let body;
    try { body = JSON.parse(raw); } catch { return null; }
    if (!body || typeof body !== 'object') return null;
    return parse(body);
  }

  return { parse, parseText, contentText, messagesOf };
})();
