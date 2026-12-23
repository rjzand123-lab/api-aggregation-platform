/* ============================================================
   个人中心 · 我的API源（user/sources.html）
   职责：只列「普通接口」自接源（用户端建不了反代源，后端会把 protocol 归一为
         openai/anthropic；历史反代行也不在此展示），单表 + 统计「启用 N · 停用 N」。
   依赖：common.js、api.js、user-common-*.js、user-source-modal-20261110.js（新增/编辑弹窗）
   ============================================================ */
'use strict';

(async () => {
  let me;
  try { me = await UserCommon.getMe(); } catch (e) { return; }
  UserCommon.bindLogout();
  document.getElementById('top-user').textContent = me.nickname || me.username;

  const view = document.getElementById('app-view');
  const T = App.esc;
  const typeBadge = UserCommon.typeBadge;

  // 反代渠道权限上下文：供 user-source-modal-form.js 决定是否渲染反代协议选项
  //
  // can_create_relay 由后端 /api/user?route=me 返回，源自 users.relay_enabled
  // （管理员逐用户开通）。用户端建反代源后，协议下拉才出现 WorkBuddy/Trae 等选项。
  window.UserSourceRelayCtx = {
    canCreate: !!me.can_create_relay,
    // 具体被授权的渠道（后端 me 返回 relay_protocols）；空数组 = 未授权任何渠道
    protocols: Array.isArray(me.relay_protocols) ? me.relay_protocols : []
  };

  const HEAD = '<tr><th>名称</th><th>分类</th><th>上游URL</th><th>模型</th><th>状态</th><th>操作</th></tr>';

  /** 单行：普通源保留原有 Anthropic 标记 */
  function rowHtml(s) {
    let models = [];
    try { models = JSON.parse(s.models || '[]'); } catch (e) {}
    const visN = App.arr(s.vision_models).length;
    const proto = s.protocol === 'anthropic' ? ' <span class="badge sm mid">Anthropic</span>' : '';
    return `
      <tr>
        <td><b>${T(s.name)}</b>${proto}</td>
        <td>${typeBadge(2)}</td>
        <td class="mono muted" style="max-width:220px;word-break:break-all;">${T(s.base_url)}</td>
        <td class="mono" style="font-size:var(--fs-1, 11px);">${T(models.slice(0, 3).map(id => {
          const eff = App.effortOpts((s.model_meta && s.model_meta[id] || {}).effort_json);
          return eff.length ? id + '[' + eff.join('/') + ']' : id;
        }).join(', '))}${models.length > 3 ? '…' : ''}${visN ? ' <span class="badge sm mid">🖼 ' + visN + '</span>' : ''}</td>
        <td>${+s.status ? '<span class="badge on">启用</span>' : '<span class="badge off">停用</span>'}</td>
        <td><div class="row-actions">
          <button class="btn sm ghost" data-act="edit" data-id="${s.id}">编辑</button>
          <button class="btn sm ghost" data-act="test" data-id="${s.id}">测试</button>
          ${(s.balance_url || '').trim() ? '<button class="btn sm ghost" data-act="balance" data-id="' + s.id + '">查余额</button>' : ''}
          <button class="btn sm ghost" data-act="toggle" data-id="${s.id}">${+s.status ? '停用' : '启用'}</button>
          <button class="btn sm danger" data-act="delete" data-id="${s.id}">删除</button>
        </div></td>
      </tr>`;
  }

  async function loadSources() {
    view.innerHTML = '<div class="loading">加载中…</div>';
    let d;
    try { d = await Api.call('/api/user?route=sources', {}, true); } catch (e) { return; }
    // 2026-11-26：用户可建自己的反代源，因此不再过滤反代协议。
    // 后端 userapi_part6.go 已保证只返回 user_id = 本人的源（水平隔离），
    // 管理端全局源不会出现在这里。
    const srcs = d.sources || [];
    const onN = srcs.filter(s => +s.status).length;
    const offN = srcs.length - onN;
    const rows = srcs.length ? srcs.map(rowHtml).join('')
      : '<tr><td colspan="6" class="empty">还没有普通接口源，点右上角「接入自己的API」添加</td></tr>';
    view.innerHTML = `
      <div class="view-head" style="margin-bottom:12px;">
        <h2>我的 API 源</h2>
        <div class="key-sum">
          <span class="muted">启用 ${onN} · 停用 ${offN}</span>
          <button class="btn primary" id="src-add" style="margin-left:6px;">＋ 接入自己的API</button>
        </div>
      </div>
      <p class="muted" style="font-size:var(--fs-1, 11px);margin-bottom:12px;line-height:1.7;">接入你自己的上游（如 DeepSeek / 通义 / 任意 OpenAI 兼容服务），本用户的所有密钥都可直接调用；自有源优先于后台全局源。同一密钥类型仍受全局源的档位限制，但自有源不设限。</p>
      <div class="card"><table>${HEAD}<tbody>${rows}</tbody></table></div>
    `;

    view.querySelectorAll('[data-act]').forEach(btn => btn.addEventListener('click', () => {
      const act = btn.dataset.act, id = btn.dataset.id;
      if (act === 'edit') { const s = srcs.find(x => x.id == id); UserSourceModal.open(s); }
      else if (act === 'test' || act === 'balance') {
        Api.call('/api/user?route=' + (act === 'test' ? 'source_test' : 'balance'), { method: 'POST', body: { id }, csrf: true })
          .then(d => {
            let msg = d.message || '连接正常';
            if (act === 'test' && d.model) msg += `（模型 ${d.model} · ${d.ms ?? 0}ms）`;
            App.flash(msg);
          })
          .catch(e => App.flash(e.message, true));
      }
      else if (act === 'toggle' || act === 'delete') {
        const confirmMsg = act === 'delete' ? '确认删除该 API 源？删除后该源的密钥将无法使用。' : '';
        const go = () => Api.call('/api/user?route=source_' + act, { method: 'POST', body: { id }, csrf: true })
          .then(() => { App.flash('已操作'); loadSources(); }).catch(e => App.flash(e.message, true));
        confirmMsg ? App.confirmDialog(confirmMsg, go) : go();
      }
    }));
  // 2026-12-23：新增源先选「正常接口 / 反代渠道」，反代再选具体渠道（仅列出被授权渠道）
  document.getElementById('src-add').addEventListener('click', () => {
    const ctx = window.UserSourceRelayCtx || {};
    if (typeof SourceModalTwoStep === 'undefined' || !ctx.canCreate || !ctx.protocols.length) {
      UserSourceModal.open(null);
      return;
    }
    const names = { trae: 'Trae', workbuddy: 'WorkBuddy', qoder: 'Qoder', doubao: '豆包', alipay: '支付宝 MaaS' };
    SourceModalTwoStep.open({
      title: '接入自己的API',
      relayProtocols: ctx.protocols.map(id => ({ id, name: names[id] || id })),
      onNormal: () => UserSourceModal.open(null),
      onRelayChannel: id => UserSourceModal.open(null, { protocol: id }),
    });
  });
  }

  loadSources();
})();
