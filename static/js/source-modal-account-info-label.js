/* ============================================================
   API聚合网站 · 反代凭据行「账号身份」解析与标签
   ------------------------------------------------------------
   本文件从 source-modal-account-info.js 拆出，原文件超 200 行硬上限。
   拆法（片段模块 + 主模块编排）：本文件只放「纯函数」——
   凭据 JSON 解析、身份标签生成、当前协议读取。
   行同步见 source-modal-account-info-sync.js，
   积分文案见 source-modal-account-info-credit.js，
   查积分交互见 source-modal-account-info-fetch.js。

   职责：凭据是一大串 JSON，光看输入框无法分辨是哪个号。
         本文件把凭据解析成可读身份：
           Trae → 账号名 · UID 前 8 位；WorkBuddy → uid 前 8 位 · domain
         其它反代协议没有前端解析规则，用后端下发的 account 标签兜底
         （兜底逻辑在 sync 模块里）。
   安全：只输出截断后的账号标识，不显示 token；调用方一律用 textContent 写入。
   依赖：无（纯函数）；由 source-modal-account-info.js 主模块调用。
   ============================================================ */
'use strict';

const SourceAccountInfoLabel = (() => {
  // 有前端解析规则的协议；其余协议只取后端 account 标签。
  // 注意 qoder 不在此列：它的凭据是 token JSON，前端只展示「uid 前 8 位」意义不大，
  // 直接用后端下发的 account 标签（与 PHP relay_account_label 同一口径）。
  const LOCAL = ['trae', 'workbuddy'];

  const str = (o, k) => {
    const v = o ? o[k] : '';
    return (typeof v === 'string' || typeof v === 'number') ? String(v).trim() : '';
  };
  const ellipsis = (s, n) => (s.length > n ? s.slice(0, n) + '…' : s);

  /** 凭据明文 → 普通对象；非法/非对象返回 null */
  function parse(json) {
    try {
      const o = JSON.parse(json);
      return (o && typeof o === 'object' && !Array.isArray(o)) ? o : null;
    } catch (e) { return null; }
  }

  /** 与 common/relay-account.php 的标签规则保持一致；识别不出身份返回空串。
   *  非法 JSON 也返回空串（输入过程中半截 JSON 很常见，避免标签闪「凭据格式异常」；
   *  保存后由后端标签在列表页给出明确提示）。 */
  function label(protocol, json) {
    const raw = String(json || '').trim();
    if (!raw) return '';
    const c = parse(raw);
    if (c === null) return '';
    if (protocol === 'trae') {
      const name = str(c, 'username');
      const uid = str(c, 'userId');
      const parts = [];
      if (name) parts.push(name);
      if (uid) parts.push('UID ' + uid.slice(0, 8));
      return parts.join(' · ');
    }
    if (protocol === 'workbuddy') {
      const parts = [];
      const uid = str(c, 'uid');
      const domain = str(c, 'domain');
      if (uid) parts.push(ellipsis(uid, 8));
      if (domain) parts.push(domain);
      return parts.join(' · ');
    }
    return '';
  }

  /** 当前弹窗选中的协议（反代页协议下拉在隐藏面板里，但值仍是权威来源）
   *  @param {string} fallback 弹窗刚打开、下拉还没被赋值时用源自身协议 */
  function protocol(fallback) {
    const sel = document.querySelector('#src-form select[name="protocol"]');
    const v = sel ? String(sel.value || '').trim() : '';
    return v || String(fallback || '').trim();
  }

  return { LOCAL, str, ellipsis, parse, label, protocol };
})();
