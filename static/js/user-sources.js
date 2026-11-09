/* ============================================================
   个人中心 · 我的API源（user/sources.html）
   职责：把自接源按「普通接口 / 反代接口」分成两张表渲染（列结构一致），
         反代源挂「反代 + 协议名」徽章；其余交互与原平表一致。
   依赖：common.js、api.js、user-common-*.js、source-split.js（分层口径）、
         user-source-modal.js（新增/编辑弹窗）
   ============================================================ */
'use strict';

(async () => {
  let me;
  try { me = await UserCommon.getMe(); } catch (e) { return; }
  UserCommon.bindLogout();
  document.getElementById('top-user').textContent = me.username;

  const view = document.getElementById('app-view');
  const T = App.esc;
  const typeBadge = UserCommon.typeBadge;
  const S = window.SourceSplit;
  // 缺依赖时明确报错，避免静默只渲染半截
  if (!S) {
    view.innerHTML = '<div class="alert err">页面资源加载不完整，请强制刷新（Ctrl+Shift+R）后重试</div>';
    return;
  }

  // 两张表列结构必须一致：表头只定义一次
  const HEAD = '<tr><th>名称</th><th>分类</th><th>上游URL</th><th>模型</th><th>状态</th><th>操作</th></tr>';

  /** 单行：反代源挂「反代 + 协议名」；普通源保留原有 Anthropic 标记 */
  function rowHtml(s) {
    let models = [];
    try { models = JSON.parse(s.models || '[]'); } catch (e) {}
    const visN = App.arr(s.vision_models).length;
    const proto = S.isRelay(s) ? ' ' + S.badge(s)
      : (s.protocol === 'anthropic' ? ' <span class="badge sm mid">Anthropic</span>' : '');
    return `
      <tr>
        <td><b>${T(s.name)}</b>${proto}</td>
        <td>${typeBadge(2)}</td>
        <td class="mono muted" style="max-width:220px;word-break:break-all;">${T(s.base_url)}</td>
        <td class="mono" style="font-size:11.5px;">${T(models.slice(0, 3).join(', '))}${models.length > 3 ? '…' : ''}${visN ? ' <span class="badge sm mid">🖼 ' + visN + '</span>' : ''}</td>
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

  /** 一段（普通 / 反代）的卡片：标题带数量；空组显示引导文案 */
  function sectionHtml(title, list, emptyText) {
    const rows = list.length ? list.map(rowHtml).join('')
      : '<tr><td colspan="6" class="empty">' + emptyText + '</td></tr>';
    return `
      <div class="card">
        <h3 style="margin:0 0 10px;font-size:14.5px;">${title}</h3>
        <table>${HEAD}<tbody>${rows}</tbody></table>
      </div>`;
  }

  async function loadSources() {
    view.innerHTML = '<div class="loading">加载中…</div>';
    let d;
    try { d = await Api.call('/api/user.php?route=sources', {}, true); } catch (e) { return; }
    const srcs = d.sources || [];
    const onN = srcs.filter(s => +s.status).length;
    const { normal, relay } = S.split(srcs);
    view.innerHTML = `
      <div class="view-head" style="margin-bottom:12px;">
        <h2>我的 API 源</h2>
        <div class="key-sum">
          <span class="badge ok">启用 ${onN}</span>
          <span class="badge mid">普通 ${normal.length}</span>
          <span class="badge warn">反代 ${relay.length}</span>
          <button class="btn primary" id="src-add" style="margin-left:6px;">＋ 接入自己的API</button>
        </div>
      </div>
      <p class="muted" style="font-size:12.5px;margin-bottom:12px;line-height:1.7;">接入你自己的上游（如 DeepSeek / 通义 / 任意 OpenAI 兼容服务），本用户的所有密钥都可直接调用；自有源优先于后台全局源。同一密钥类型仍受全局源的档位限制，但自有源不设限。</p>
      ${sectionHtml('普通接口 ' + normal.length, normal, '还没有普通接口源，点右上角「接入自己的API」添加')}
      ${sectionHtml('反代接口 ' + relay.length, relay, '还没有反代渠道')}
    `;

    view.querySelectorAll('[data-act]').forEach(btn => btn.addEventListener('click', () => {
      const act = btn.dataset.act, id = btn.dataset.id;
      if (act === 'edit') { const s = srcs.find(x => x.id == id); UserSourceModal.open(s); }
      else if (act === 'test' || act === 'balance') {
        Api.call('/api/user.php?route=' + (act === 'test' ? 'source_test' : 'balance'), { method: 'POST', body: { id }, csrf: true })
          .then(d => {
            let msg = d.message || '连接正常';
            if (act === 'test' && d.model) msg += `（模型 ${d.model} · ${d.ms ?? 0}ms）`;
            App.flash(msg);
          })
          .catch(e => App.flash(e.message, true));
      }
      else if (act === 'toggle' || act === 'delete') {
        const confirmMsg = act === 'delete' ? '确认删除该 API 源？删除后该源的密钥将无法使用。' : '';
        const go = () => Api.call('/api/user.php?route=source_' + act, { method: 'POST', body: { id }, csrf: true })
          .then(() => { App.flash('已操作'); loadSources(); }).catch(e => App.flash(e.message, true));
        confirmMsg ? App.confirmDialog(confirmMsg, go) : go();
      }
    }));
    document.getElementById('src-add').addEventListener('click', () => UserSourceModal.open(null));
  }

  loadSources();
})();
