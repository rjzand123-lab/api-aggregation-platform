/* ============================================================
   API聚合网站 · 请求载荷「对话视图」解析器（纯函数，不碰 DOM）
   ------------------------------------------------------------
   把上游收到的 messages 数组拆成四类，各归各位：
     · system   系统提示词（含 developer 角色）
     · rounds   用户与助手的对话轮次
     · tools    工具调用与工具结果（机器交互，不是人说的话）
     · others   其它罕见角色，原样保留不丢

   归类判据只有一条：**这条消息是不是用户亲手打的字**。不是就不进「用户」。
   实测依据（2026-12-15，40 个真实载荷）：266 条被标成「用户」的消息里
   有 213 条是框架自动注入的上下文（<system-reminder> 之类），真人输入只有
   53 条——正是「AI 的回复、思考、工具结果都显示在用户分组里」的直接成因。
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
   * 框架自动注入的上下文：形如 <system-reminder>...</system-reminder>
   *
   * 它被上游客户端塞进 role=user 的消息里，但用户从没打过这些字。
   * 判据只看开头标签，不做全文正则扫描（长载荷上逐条跑正则没必要）。
   */
  function isInjected(text) {
    const t = String(text || '').trimStart();
    return t.startsWith('<system-reminder') || t.startsWith('<system_reminder');
  }

  /** 单条消息的归类（返回 system / tool / user / assistant / other） */
  function roleOf(m) {
    const role = String(m.role || '');
    if (role === 'system' || role === 'developer') return 'system';
    if (role === 'tool' || role === 'function') return 'tool';
    // 带 tool_calls 的助手消息是「机器交互」，混进对话会让人误以为是人在说
    if (Array.isArray(m.tool_calls) && m.tool_calls.length > 0) return 'tool';
    return role === 'user' || role === 'assistant' ? role : 'other';
  }

  /**
   * 解析请求体 → { system, rounds, tools, others, meta, total }
   *
   * 吸收用户消息里的框架注入内容：单独归入 injections，不进「用户」分组。
   */
  function parse(body) {
    const msgs = messagesOf(body);
    const system = [];
    const flat = [];
    const tools = [];
    const others = [];
    const injections = [];

    msgs.forEach((m, idx) => {
      if (!m || typeof m !== 'object') {
        others.push({ index: idx, role: '', text: String(m) });
        return;
      }
      const text = contentText(m.content);
      const kind = roleOf(m);
      if (kind === 'system') { system.push({ index: idx, text }); return; }
      if (kind === 'tool') {
        tools.push({ index: idx, role: String(m.role || 'assistant'), text, name: m.name || m.tool_call_id || '', calls: m.tool_calls || null });
        return;
      }
      if (kind === 'user' && isInjected(text)) {
        injections.push({ index: idx, text });
        return;
      }
      if (kind === 'user' || kind === 'assistant') { flat.push({ index: idx, role: kind, text }); return; }
      others.push({ index: idx, role: String(m.role || ''), text });
    });

    return {
      system,
      rounds: pairRounds(flat),
      tools,
      others,
      injections,
      meta: metaOf(body),
      total: msgs.length,
    };
  }

  /**
   * 把扁平的 user/assistant 序列配成轮次
   *
   * 规则：user 开新一轮，紧随其后的 assistant 归入同一轮；
   * 没有 user 开头的 assistant 单独成轮，不丢。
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
      if (!cur) cur = { no: out.length + 1, user: null, assistant: [] };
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
      const v = body[k];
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

  /** 解析整段请求体文本；解析失败返回 null，调用方回落到「原始 JSON」 */
  function parseText(raw) {
    if (!raw || typeof raw !== 'string') return null;
    let body;
    try { body = JSON.parse(raw); } catch { return null; }
    if (!body || typeof body !== 'object') return null;
    return parse(body);
  }

  return { parse, parseText, contentText, messagesOf, isInjected };
})();
