/* ============================================================
   管理后台 · 反代渠道 - 账号展示名口径（单一来源）
   ------------------------------------------------------------
   职责：决定「一个反代账号在界面上叫什么」。

   口径（2026-11-26 起）：**优先用管理员填的备注名**（source_keys.note，
   如「主账号」「备用」），没填备注才回退到凭据派生标识。

   为什么不用 a.account：那是凭据派生的标识（Trae 的 uid、邮箱前缀、
   Key 前 4 位…），管理员日常根本认不出哪个是哪个号；备注名才是人给
   这个号起的名字。列表主行的「账号」列、展开后的账号块都走这里，
   两处口径必须一致，否则同一个号在列表和明细里显示成两个名字。

   依赖：无（纯函数）。使用方：admin-relay-accounts-render.js。
   ============================================================ */
'use strict';

const RelayAccName = (() => {

  /** 该账号的全部备注名（同一账号可能配主/备多把凭据 → 多条备注） */
  function notesOf(a) {
    return (a && a.keys || []).map(k => String((k || {}).note || '').trim()).filter(Boolean);
  }

  /** 展示名：备注名 > 凭据派生标识 > 「—」 */
  function display(a) {
    const notes = notesOf(a);
    if (notes.length) return notes[0];
    return String((a || {}).account || '').trim() || '—';
  }

  /**
   * 悬浮提示：多条备注 + 凭据派生标识，便于对照「这名字对应哪个号」。
   * 没有备注时返回空串——此时展示名本身就是派生标识，再挂一遍是重复噪音。
   */
  function title(a) {
    const notes = notesOf(a);
    if (!notes.length) return '';
    const raw = String((a || {}).account || '').trim();
    const parts = [];
    if (notes.length > 1) parts.push('备注：' + notes.join(' / '));
    if (raw && raw !== '—') parts.push('凭据账号：' + raw);
    return parts.join('\n');
  }

  /** 备注名是否为展示名（有备注 = 是）；明细行据此决定要不要附带派生标识做对照 */
  function hasNote(a) {
    return notesOf(a).length > 0;
  }

  return { display, title, hasNote, notesOf };
})();
