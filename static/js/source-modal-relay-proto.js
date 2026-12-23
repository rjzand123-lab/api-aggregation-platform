/* 反代接口面板：协议 → 面板模块映射、片段拼装、协议清单拉取（新增协议只改这里的一行）。 */
'use strict';

const SourceRelayProto = (() => {
  let protoCache = null;     // 协议清单缓存（打开弹窗预取、打开面板复用）

  const NO_PROTO = `<p class="hint">该协议未登记为反代渠道，按普通源处理：凭据当上游 API Key 用，保存后走普通转发链路。</p>`;
  // 展示名兜底：正常情况下用 wb_protocols 返回的 name（与 common/relay.php 一致），
  // 仅当后端没给 name 时才用这里，避免下拉出现英文 id。
  const PROTO_NAMES = { 'qwen-code': 'Qwen Code', iflow: 'iFlow', kiro: 'Kiro', 'gemini-cli': 'Gemini CLI', alipay: '支付宝 MaaS' };

  // 协议 → 面板模块映射；用 typeof 判断顶层 const（window.X 恒为 undefined）。
  /** 取面板模块：兼容「顶层 const」与「显式挂 window」两种导出方式 */
  const pick = (name) => (typeof window !== 'undefined' && window[name]) ? window[name] : null;

  const PANEL_MODS = {
    workbuddy:    { mod: () => (typeof RelayWb !== 'undefined' ? RelayWb : null),        label: 'WorkBuddy',   file: 'wb' },
    qoder:        { mod: () => (typeof RelayQoder !== 'undefined' ? RelayQoder : null),  label: 'Qoder',       file: 'qoder' },
    'qwen-code':  { mod: () => (typeof RelayDevice !== 'undefined' ? RelayDevice : null), label: '设备码',      file: 'device' },
    kiro:         { mod: () => (typeof RelayDevice !== 'undefined' ? RelayDevice : null), label: '设备码',      file: 'device' },
    'gemini-cli': { mod: () => (typeof RelayCreds !== 'undefined' ? RelayCreds : pick('RelayCreds')), label: '凭据 JSON', file: 'creds' },
    iflow:        { mod: () => (typeof RelayKey !== 'undefined' ? RelayKey : null),      label: 'API Key',     file: 'key' },
    alipay:       { mod: () => (typeof RelayKey !== 'undefined' ? RelayKey : null),      label: 'API Key',     file: 'key' },
    trae:         { mod: () => (typeof RelayTrae !== 'undefined' ? RelayTrae : null),    label: 'Trae',        file: 'trae' },
    // 豆包是「裸 Cookie 头」而不是 JSON，故不复用 RelayCreds
    doubao:       { mod: () => (typeof window !== 'undefined' && window.RelayDoubao ? window.RelayDoubao : null), label: '豆包', file: 'doubao' },
  };

  /** 某协议的面板片段：[顶部控件, 操作区]（中间夹共享凭据框，故拆两段） */
  function parts(id) {
    const spec = PANEL_MODS[id];
    if (!spec) {
      return [NO_PROTO, ''];
    }
    const m = spec.mod();
    if (m === null) {
      console.error('[source-modal-relay] ' + spec.label + ' 面板模块未加载，检查 source-modal-relay-' + spec.file + '*.js');
      return [`<p class="hint">${spec.label} 面板模块未加载，请刷新页面（Ctrl+F5）后重试。</p>`, ''];
    }
    return [m.topHtml(), m.opsHtml()];
  }

  /** 逻辑烟测入口：某协议下渲染出的完整面板主体（含两段） */
  const bodyHtml = id => parts(id).join('');

  /** 拉协议清单（一次会话只请求一次；失败按空清单降级，不阻塞面板） */
  function loadProtocols(apiBase) {
    if (!protoCache) {
      protoCache = Api.call(apiBase + '?route=wb_protocols', { method: 'GET' })
        .then(r => r.protocols || [])
        .catch(() => []);
    }
    return protoCache;
  }

  return { NO_PROTO, PROTO_NAMES, PANEL_MODS, pick, parts, bodyHtml, loadProtocols };
})();
