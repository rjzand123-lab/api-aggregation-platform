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
  /**
   * 「档位范围」单元格：把「密钥档位是否锁定」直接摊在列表里
   *
   * 为什么必须露出这一步：tier_locked=0（跟随）时密钥随用户等级+额外额度
   * 自动变化，管理员发额度后立即生效；tier_locked=1（已锁定）则严格只用
   * 勾选的档位，之后加额度也不放开。这个区别只在「改档位」弹窗第三层才看得到，
   * 用户和管理员都容易忽略「额度为什么没生效」，所以在列表里直接给状态 + 一键切换。
   *
   * 后端字段：client_keys.tier_locked（见 internal/app/tiers.go 的 keyTierLocked）
   */
  const tierScopeCell = k => {
    const locked = +k.tier_locked;
    const txt = locked
      ? '<span class="badge mid" title="严格只用勾选的档位，之后新增的额外额度不会自动开放">已锁定</span>'
      : '<span class="badge ok" title="随你的等级与额外额度自动变化，加额度后立即生效">跟随</span>';
    return '<span class="tier-scope" style="display:inline-flex;align-items:center;gap:6px;">' + txt +
      '<button class="btn sm ghost" data-act="tierlock" data-id="' + k.id +
      '" title="' + (locked ? '改为跟随等级与额外额度' : '锁定为当前勾选的档位') + '">' +
      (locked ? '解锁' : '锁定') + '</button></span>';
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
    // 后端列表回的是整数掩码 key_tiers，本页展示与改档位弹窗都用 tiers 数组，这里统一补齐
    keys.forEach(k => { k.tiers = KeyTiers.listOf(k.key_tiers); });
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
          <tr><th>备注</th><th>类型</th><th title="跟随=随你的等级与额外额度自动变化；已锁定=严格只用勾选的档位">档位范围</th><th>DS优化</th><th>复读熔断</th><th>用途</th><th>字段兼容</th><th>日限额</th><th>累计请求</th><th>状态</th><th>操作</th></tr>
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
        <td>${tierScopeCell(k)}</td>
        <td>${k.ds_opt ? '<span class="badge on" title="网关自动为 DeepSeek 模型注入 thinking+temperature=0.1">开</span>' : '<span class="badge off" title="默认关闭">关</span>'}</td>
        <td>${k.rep_detect ? '<span class="badge on" title="检测到模型复读死循环时强制截断输出">开</span>' : '<span class="badge off" title="默认关闭，原样透传">关</span>'}</td>
        <td>${k.prefer === 'coding' ? '<span class="badge on" title="模型列表按编程参考分从高到低排序">编程</span>' : '<span class="badge off" title="模型列表按免费优先→速度快排序">聊天</span>'}</td>
        <td>${window.UserKeyCompat.badge(k)}</td>
        <td>${+k.daily_limit > 0 ? fmt(k.daily_limit) + ' 次/日' : '<span class="muted">不限</span>'}</td>
        <td>${fmt(k.request_count)}</td>
        <td>${k.enabled ? '<span class="badge on">启用</span>' : '<span class="badge off">停用</span>'}</td>
        <td>
          <div class="row-actions">
            <button class="btn sm ghost" data-act="settings" data-id="${k.id}" title="档位 / 封顶 / DS优化 / 熔断 / 用途 / 字段兼容 / 启停">设置</button>
            <button class="btn sm danger" data-act="delete" data-id="${k.id}">删除</button>
          </div>
        </td>
      </tr>
    `).join('');
    tbody.querySelectorAll('[data-act]').forEach(el => el.addEventListener('click', async () => {
      const id = el.dataset.id;
      if (el.dataset.act === 'settings') {
        window.UserKeysDialogs.openSettings(keyById[id]);
        return;
      }
      if (el.dataset.act === 'tierlock') {
        // 只翻转开关，不动档位掩码：下发当前 key_tiers 原样 + 新的 tier_locked。
        // 后端 key_tiers_update 在缺 key_type 时会「原为反代就保持反代」，
        // 这里显式回传当前 key_type，避免翻转锁定状态时把反代标记弄丢。
        const k = keyById[id];
        const next = +k.tier_locked ? 0 : 1;
        try {
          await Api.call('/api/user.php?route=key_tiers_update', {
            method: 'POST',
            body: {
              id: +id,
              key_tiers: +k.key_tiers || 0,
              key_type: k.key_type === null || k.key_type === undefined ? undefined : +k.key_type,
              tier_locked: next,
            },
            csrf: true,
          });
          App.flash(next ? '已锁定档位范围' : '已改为跟随等级与额度');
          loadKeys();
        } catch (e) { /* Api 已提示 */ }
        return;
      }
      if (el.dataset.act === 'delete') {
        App.confirmDialog('确认删除该密钥？', async () => {
          await Api.call('/api/user.php?route=key_delete', { method: 'POST', body: { id: +id }, csrf: true });
          App.flash('已删除'); loadKeys();
        });
      } else if (el.dataset.act === 'quota') {
        window.UserKeysDialogs.openQuota(keyById[id]);
      } else if (el.dataset.act === 'ds') {
        // 切换类接口按「传入目标值」写库，字段缺失时后端当 0，必须显式传目标值
        await Api.call('/api/user.php?route=key_ds_toggle', { method: 'POST', body: { id: +id, value: keyById[id].ds_opt ? 0 : 1 }, csrf: true });
        App.flash('已切换 DS 优化'); loadKeys();
      } else if (el.dataset.act === 'rep') {
        await Api.call('/api/user.php?route=key_rep_toggle', { method: 'POST', body: { id: +id, value: keyById[id].rep_detect ? 0 : 1 }, csrf: true });
        App.flash('已切换复读熔断'); loadKeys();
      } else if (el.dataset.act === 'tiers') {
        window.UserKeysDialogs.openTiers(keyById[id]);
      } else if (el.dataset.act === 'prefer') {
        await Api.call('/api/user.php?route=key_prefer_toggle', { method: 'POST', body: { id: +id, value: keyById[id].prefer === 'coding' ? 'chat' : 'coding' }, csrf: true });
        App.flash('已切换用途'); loadKeys();
      } else {
        await Api.call('/api/user.php?route=key_toggle', { method: 'POST', body: { id: +id, enabled: keyById[id].enabled ? 0 : 1 }, csrf: true });
        App.flash('已切换状态'); loadKeys();
      }
    }));
    document.getElementById('key-add').addEventListener('click', () => window.UserKeysDialogs.openCreate());
    document.getElementById('key-models').addEventListener('click', () => window.UserKeysDialogs.openModels());
  }

  await loadKeys();

  window.UserKeysCtx = { me, loadKeys, T, typeBadge, keyTypeText, fmt, money };
})();
