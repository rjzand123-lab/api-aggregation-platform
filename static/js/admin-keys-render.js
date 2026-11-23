/* ============================================================
   管理后台 · 客户端密钥列表渲染（admin/keys.html 专用）
   职责：只产出 HTML 字符串（页面外壳 / 表格行 / 类型列），
        不绑定事件、不发请求；事件与弹窗见 admin-keys-20261110.js。
   依赖：App.esc、AdminCommon.keyTypeBadge、KeyTiers.describe。
   ============================================================ */
'use strict';

window.AdminKeysRender = (() => {
  const T = App.esc;
  const fmt = n => (n || 0).toLocaleString();

  // 档位数组 → 位掩码（tier 0/1/2 对应 bit 1/2/4），列表显示与弹窗回显共用
  function tierMask(tiers) {
    if (!Array.isArray(tiers)) return 0;
    return tiers.reduce((m, t) => m | (1 << (+t)), 0);
  }

  // 复选初值：优先用后端返回的 tiers 数组，旧数据按 key_type 反推
  function tiersOf(k) {
    if (Array.isArray(k.tiers) && k.tiers.length) return k.tiers.map(Number);
    const map = { 0: [0], 1: [1], 2: [2], 3: [0, 1, 2], 5: [0, 1, 2] };
    return map[+k.key_type] || [];
  }

  // 类型列：有 tiers 时按档位组合显示；无 tiers（旧数据/反代/付费）回退 keyTypeBadge
  function typeCell(k) {
    const isRelay = +k.key_type === 6;
    const tiersTxt = (Array.isArray(k.tiers) && k.tiers.length)
      ? T(KeyTiers.describe(tierMask(k.tiers))) : '';
    if (isRelay) {
      return '<span class="badge mid" title="可走反代渠道">反代</span>' +
        (tiersTxt ? '<span class="muted" style="margin-left:4px;">' + tiersTxt + '</span>' : '');
    }
    if (tiersTxt) {
      return '<span class="badge on">' + tiersTxt + '</span>';
    }
    const t = (k.key_type === null || k.key_type === undefined) ? null : +k.key_type;
    return AdminCommon.keyTypeBadge(t);
  }

  // 页面外壳：标题栏（批量按钮、新建入口）+ 表头；按钮事件在控制文件里绑定
  function shell() {
    return `
      <div class="view-head">
        <h2>客户端密钥</h2>
        <div style="display:flex;gap:8px;align-items:center;flex-wrap:wrap;">
          <span class="muted" id="key-sel-count">已选 0 项</span>
          <button class="btn sm ghost" id="key-batch-disable" disabled>批量作废</button>
          <button class="btn sm danger" id="key-batch-delete" disabled>批量删除</button>
          <button class="btn primary" id="key-add">＋ 新建密钥</button>
        </div>
      </div>
      <div class="card">
        <table>
          <tr><th style="width:32px"><input type="checkbox" id="key-check-all" title="全选"></th><th>备注</th><th>密钥</th><th>类型</th><th>所属用户</th><th>DS优化</th><th>复读熔断</th><th>字段兼容</th><th>用途</th><th>日限额</th><th>累计</th><th>状态</th><th>操作</th></tr>
          <tbody id="key-rows"></tbody>
        </table>
      </div>`;
  }

  // 单行密钥：tiers 走 KeyTiers.describe，其余字段与原列表保持一致
  function row(k) {
    return `
      <tr>
        <td><input type="checkbox" class="key-check" data-id="${k.id}"></td>
        <td><b>${T(k.name)}</b></td>
        <td><span class="muted">••••（已隐藏，创建时展示一次）</span></td>
        <td>${typeCell(k)}</td>
        <td>${k.user_id !== null && k.user_id !== undefined ? T(k.owner_name || '-') : '<span class="badge on">超级密钥</span>'}</td>
        <td>${+k.ds_opt ? '<span class="badge on" title="网关自动为 DeepSeek 模型注入 thinking+temperature=0.1">开</span>' : '<span class="badge off" title="默认关闭">关</span>'}</td>
        <td>${+k.rep_detect ? '<span class="badge on" title="检测到模型复读死循环时强制截断输出">开</span>' : '<span class="badge off" title="默认关闭，原样透传">关</span>'}</td>
        <td>${window.AdminKeyCompat ? AdminKeyCompat.badge(k) : '<span class="badge off">严格</span>'}</td>
        <td>${k.prefer === 'coding' ? '<span class="badge on" title="模型列表按编程参考分从高到低排序">编程</span>' : '<span class="badge off" title="模型列表按免费优先→速度快排序">聊天</span>'}</td>
        <td>${+k.daily_limit > 0 ? fmt(k.daily_limit) + ' 次/日' : '不限'}</td>
        <td>${fmt(k.request_count)}</td>
        <td>${+k.enabled ? '<span class="badge on">启用</span>' : '<span class="badge off">停用</span>'}</td>
        <td><div class="row-actions">
          <button class="btn sm ghost" data-act="toggle" data-id="${k.id}">${+k.enabled ? '封禁' : '启用'}</button>
          <button class="btn sm ghost" data-act="ds_toggle" data-id="${k.id}">${+k.ds_opt ? '关DS优化' : '开DS优化'}</button>
          <button class="btn sm ghost" data-act="rep_toggle" data-id="${k.id}">${+k.rep_detect ? '关熔断' : '开熔断'}</button>
          <button class="btn sm ghost" data-act="prefer_toggle" data-id="${k.id}" title="切换模型列表排序：聊天/编程倾向">${k.prefer === 'coding' ? '改聊天' : '改编程'}</button>
          <button class="btn sm ghost" data-act="compat" data-id="${k.id}" title="上游不支持某参数时，按此设置转换或舍弃">字段兼容</button>
          ${k.user_id !== null && k.user_id !== undefined ? '<button class="btn sm ghost" data-act="type" data-id="' + k.id + '">改类型</button>' : ''}
          <button class="btn sm danger" data-act="delete" data-id="${k.id}">删除</button>
        </div></td>
      </tr>`;
  }

  function rows(keys) {
    return (keys || []).map(row).join('');
  }

  return { shell, rows, typeCell, tierMask, tiersOf };
})();
