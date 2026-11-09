/* ============================================================
   个人中心 · 密钥管理（user/keys.html）— 主文件
   ============================================================ */
'use strict';

(async () => {
  let me;
  try { me = await UserCommon.getMe(); } catch (e) {
    console.error('[user-keys] Failed to get user info:', e);
    const view = document.getElementById('app-view');
    if (view) view.innerHTML = '<p class="empty">请先登录</p>';
    return;
  }
  UserCommon.bindLogout();
  const topUser = document.getElementById('top-user');
  if (topUser) topUser.textContent = me.username;

  const view = document.getElementById('app-view');
  const T = App.esc;
  const typeBadge = UserCommon.typeBadge;
  // 密钥档位展示：k.tiers（后端回显的档位数组）→ 掩码（tier0=1,1=2,2=4,3=8）；
  // 没有 tiers（旧接口/旧数据/反代密钥）时返回 -1，由旧 key_type 兜底。
  const tiersMask = k => {
    if (!k || !Array.isArray(k.tiers) || !k.tiers.length) return -1;
    return k.tiers.reduce((m, t) => (+t >= 0 && +t <= 3 ? m | (1 << +t) : m), 0);
  };
  const keyTypeText = k => {
    const m = tiersMask(k);
    const isRelay = +k.key_type === 6;
    // 反代密钥：同时展示「反代」与它携带的公共档位
    if (isRelay) {
      const tiersTxt = m > 0 ? ' ' + T(KeyTiers.describe(m)) : '';
      return '<span class="badge mid" title="可走反代渠道">反代</span>' + (m > 0 ? '<span class="muted" style="margin-left:4px;">' + T(KeyTiers.describe(m)) + '</span>' : '');
    }
    if (m < 0) return typeBadge(k.key_type);
    const cls = (m & 4) ? 'err' : (m & 2) ? 'mid' : 'ok';
    return '<span class="badge ' + cls + '">' + T(KeyTiers.describe(m)) + '</span>';
  };
  const fmt = n => (n || 0).toLocaleString();
  const money = n => (+n || 0).toFixed(4);

  async function loadKeys() {
    view.innerHTML = '<div class="loading">加载中…</div>';
    let d;
    try { d = await Api.call('/api/user.php?route=keys', {}, true); } catch (e) {
      console.error('[user-keys] API call failed:', e);
      App.flash(e.message || '加载密钥失败', true);
      view.innerHTML = '<p class="empty">加载失败，请刷新重试</p>';
      return;
    }
    const keys = d.keys || [];
    const onN = keys.filter(k => k.enabled).length;
    const offN = keys.length - onN;
    view.innerHTML = `
      <div class="view-head">
        <h2>我的密钥</h2>
        <div class="key-sum">
          <span class="badge ok">启用 ${onN}</span>
          <span class="badge off">停用 ${offN}</span>
          <button class="btn ghost" id="key-models" style="margin-left:6px;">模型列表</button>
          <button class="btn primary" id="key-add" style="margin-left:6px;">＋ 新建密钥</button>
        </div>
      </div>
      <div class="card">
        <table>
          <tr><th>备注</th><th>类型</th><th>DS优化</th><th>复读熔断</th><th>用途</th><th>日限额</th><th>累计请求</th><th>状态</th><th>操作</th></tr>
          <tbody id="key-rows"></tbody>
        </table>
        ${keys.length ? '' : '<p class="empty">还没有密钥，点击右上角「新建密钥」创建</p>'}
      </div>`;
    const tbody = document.getElementById('key-rows');
    if (!tbody) { console.error('[user-keys] key-rows element not found'); return; }
    const keyById = Object.fromEntries(keys.map(k => [k.id, k]));
    tbody.innerHTML = keys.map(k => `
      <tr>
        <td><b>${T(k.name)}</b></td>
        <td>${keyTypeText(k)}</td>
        <td>${k.ds_opt ? '<span class="badge on" title="网关自动为 DeepSeek 模型注入 thinking+temperature=0.1">开</span>' : '<span class="badge off" title="默认关闭">关</span>'}</td>
        <td>${k.rep_detect ? '<span class="badge on" title="检测到模型复读死循环时强制截断输出">开</span>' : '<span class="badge off" title="默认关闭，原样透传">关</span>'}</td>
        <td>${k.prefer === 'coding' ? '<span class="badge on" title="模型列表按编程参考分从高到低排序">编程</span>' : '<span class="badge off" title="模型列表按免费优先→速度快排序">聊天</span>'}</td>
        <td>${+k.daily_limit > 0 ? fmt(k.daily_limit) + ' 次/日' : '<span class="muted">不限</span>'}</td>
        <td>${fmt(k.request_count)}</td>
        <td>${k.enabled ? '<span class="badge on">启用</span>' : '<span class="badge off">停用</span>'}</td>
        <td>
          <div class="row-actions">
            <button class="btn sm ghost" data-act="quota" data-id="${k.id}" title="已消费 ${money(k.quota_used)} 元">封顶</button>
            <button class="btn sm ghost" data-act="ds" data-id="${k.id}">${k.ds_opt ? '关DS优化' : '开DS优化'}</button>
            <button class="btn sm ghost" data-act="rep" data-id="${k.id}">${k.rep_detect ? '关熔断' : '开熔断'}</button>
            <button class="btn sm ghost" data-act="prefer" data-id="${k.id}" title="切换模型列表排序：聊天/编程倾向">${k.prefer === 'coding' ? '改聊天' : '改编程'}</button>
            <button class="btn sm ghost" data-act="tiers" data-id="${k.id}" title="修改该密钥可调用的模型档位（不能超出你的等级）">改档位</button>
            <button class="btn sm ghost" data-act="toggle" data-id="${k.id}">${k.enabled ? '停用' : '启用'}</button>
            <button class="btn sm danger" data-act="delete" data-id="${k.id}">删除</button>
          </div>
        </td>
      </tr>
    `).join('');
    tbody.querySelectorAll('[data-act]').forEach(el => el.addEventListener('click', async () => {
      const id = el.dataset.id;
      if (el.dataset.act === 'delete') {
        App.confirmDialog('确认删除该密钥？', async () => {
          await Api.call('/api/user.php?route=key_delete', { method: 'POST', body: { key_id: id }, csrf: true });
          App.flash('已删除'); loadKeys();
        });
      } else if (el.dataset.act === 'quota') {
        window.UserKeysDialogs.openQuota(keyById[id]);
      } else if (el.dataset.act === 'ds') {
        await Api.call('/api/user.php?route=key_ds_toggle', { method: 'POST', body: { key_id: id }, csrf: true });
        App.flash('已切换 DS 优化'); loadKeys();
      } else if (el.dataset.act === 'rep') {
        await Api.call('/api/user.php?route=key_rep_toggle', { method: 'POST', body: { key_id: id }, csrf: true });
        App.flash('已切换复读熔断'); loadKeys();
      } else if (el.dataset.act === 'tiers') {
        window.UserKeysDialogs.openTiers(keyById[id]);
      } else if (el.dataset.act === 'prefer') {
        await Api.call('/api/user.php?route=key_prefer_toggle', { method: 'POST', body: { key_id: id }, csrf: true });
        App.flash('已切换用途'); loadKeys();
      } else {
        await Api.call('/api/user.php?route=key_toggle', { method: 'POST', body: { key_id: id }, csrf: true });
        App.flash('已切换状态'); loadKeys();
      }
    }));
    document.getElementById('key-add').addEventListener('click', () => window.UserKeysDialogs.openCreate());
    document.getElementById('key-models').addEventListener('click', () => window.UserKeysDialogs.openModels());
  }

  await loadKeys();

  window.UserKeysCtx = { me, loadKeys, T, typeBadge, keyTypeText, fmt, money };
})();
