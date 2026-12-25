/* ============================================================
   管理后台 · 用户（users.html）· 「查看该用户接入的 API 源」弹窗
   职责：只读展示某用户自建的 API 源配置（名称/分类/上游URL/密钥备注/模型/状态）。
   凭据：管理端查看展示脱敏掩码；需要原文时在对应源的编辑弹窗内查看（保存仍按原文加密入库）。
   拆分原因：从 admin-users.js 抽出，用户页已同时承担财务职责，行内逻辑必须瘦身。
   依赖：common.js（App.modal / App.esc / App.arr / App.TIERS）、api.js
   ============================================================ */
'use strict';

const AdminUserSources = (() => {
  const T = App.esc;

  /** 打开某用户的接入源弹窗 */
  async function open(uid, apiErr) {
    let d;
    try {
      d = await Api.call('/api/admin?route=user_sources&user_id=' + encodeURIComponent(uid));
    } catch (e) {
      return (apiErr || (err => App.flash(err.message, true)))(e);
    }
    const srcs = d.sources || [];
    if (!srcs.length) { App.flash('该用户未接入任何 API 源'); return; }
    App.modal(`
      <div class="modal modal-wide">
        <button class="modal-close" data-close>×</button>
        <h3>用户接入的 API 源（${srcs.length} 个）</h3>
        <p class="modal-sub">上游账号凭据与密钥展示脱敏掩码；编辑该源时可查看原文</p>
        <div class="table-scroll">
          <table>
            <thead><tr><th>名称</th><th>分类</th><th>上游URL</th><th>密钥备注</th><th>凭据 / 密钥</th><th>模型</th><th>状态</th></tr></thead>
            <tbody>
            ${srcs.map(s => {
              const models = (() => { try { return JSON.parse(s.models || '[]'); } catch (e) { return []; } })();
              const vis = App.arr(s.vision_models).length;
              const keyNotes = (s.keys || []).map(k =>
                (k.enabled ? '<span class="badge on">启用</span> ' : '<span class="badge off">停用</span> ')
                + T(k.note || '未命名')).join('<br>') || '<span class="muted">—</span>';
              const keyVals = (s.keys || []).map(k =>
                '<span class="mono" style="word-break:break-all;">' + T(k.key_value || '—') + '</span>').join('<br>') || '<span class="muted">—</span>';
              return `
              <tr>
                <td><b>${T(s.name)}</b></td>
                <td>${T((App.TIERS || ['', '初级', '中级', '高级'])[+s.tier] ?? +s.tier)}</td>
                <td class="mono muted" style="max-width:220px;word-break:break-all;">${T(s.base_url)}</td>
                <td>${keyNotes}</td>
                <td>${keyVals}</td>
                <td class="mono" style="font-size:var(--fs-1, 11px);">${T(models.slice(0, 5).join(', '))}${models.length > 5 ? '…' : ''}${vis ? ' <span class="badge sm mid">🖼 ' + vis + '</span>' : ''}</td>
                <td>${+s.status ? '<span class="badge on">启用</span>' : '<span class="badge off">停用</span>'}</td>
              </tr>`;
            }).join('')}
            </tbody>
          </table>
        </div>
        <div class="modal-actions"><button class="btn ghost" data-close>关闭</button></div>
      </div>`);
  }

  return { open };
})();
