/* ============================================================
   管理后台 · 用户（users.html）· 列表渲染层（纯 HTML 片段，无副作用）

   职责：只把 users 路由返回的行渲染成表格 HTML / 资金概览文案。
        所有事件绑定、请求、弹窗都在 admin-users.js 里，本文件不碰 DOM 以外的东西。

   为什么单独成文件：admin-users.js 合并财务后已经承担「骨架 + 流程编排 +
   批量操作 + 新建用户」，再放渲染函数会突破 200 行纪律（file-organization）。
   渲染是纯函数，拆出来也能被设置弹窗等地方复用（例如需要重新渲染单行时）。

   依赖：App.esc（common.js）、KeyTiers（key-tiers.js）
   ============================================================ */
'use strict';

const AdminUsersRender = (() => {
  const T = App.esc;
  const fmt = n => (n || 0).toLocaleString();
  // 金额统一 4 位小数，与设置弹窗/财务弹窗（admin-user-billing 的 money 默认 4）
  // 以及余额的库内精度对齐。早期这里用 2 位，充值 0.001 元后列表显示「0.00」，
  // 管理员会以为「充值没生效」——数字其实进去了，只是被四舍五入显示成了 0。
  const money = (n, d = 4) => (+n || 0).toFixed(d);

  /**
   * 充值余额 = 总余额 − 赠送余额（clamp ≥0）
   *
   * 本文件刻意不依赖 AdminUserBillingUtil：脚本加载顺序里 render 在前、
   * billing-util 在后（见 users.html），引用它会 ReferenceError。
   * clamp 的理由同后端 BillingWallet：历史数据可能出现 granted > balance，
   * 直接相减会渲染出「充值 ¥-0.0001」。
   */
  const topupOf = u => Math.max(0, (+u.balance || 0) - (+u.granted_balance || 0));

  /**
   * 赠送余额有效期文案（对齐原财务页口径）。
   *   · 无赠送 / 无有效期 → 「—」
   *   · 已过期           → 红色「已过期」徽标
   *   · 未过期           → 「N 天后」
   */
  function expireText(u) {
    if (!u.granted_expire_at || !(+u.granted_balance > 0)) return '<span class="muted">—</span>';
    const d = new Date(u.granted_expire_at);
    if (isNaN(d.getTime())) return '<span class="muted">—</span>';
    if (d < new Date()) return '<span class="badge err sm">已过期</span>';
    const days = Math.ceil((d - Date.now()) / 86400000);
    return days + ' 天后';
  }

  /**
   * 页面骨架：资金概览占位 + 上下两个固定区域。
   *
   * 用 class 而不是内联样式控制高度，是为了让窄屏媒体查询能整体改写
   * （内联样式优先级高于媒体查询，改了也没用——这是上一版窄屏适配失败的成因）。
   *
   * 表头吸顶（需求第 6 条）：滚动容器必须是**表格自己这一层**，表头才会
   * 固定在框内不随行滚走，所以用 .pane-fill（撑满、不滚动）包住
   * .table-scroll.table-sticky（内部双向滚动、th 粘顶）。
   */
  function shell() {
    return `
      <div class="split-page">
        <section class="split-pane split-pane-main">
          <div class="view-head">
            <h2>用户</h2>
            <div class="row-actions">
              <button class="btn ghost" id="user-batch-ban" disabled>批量封禁</button>
              <button class="btn danger" id="user-batch-del" disabled>批量删除</button>
              <button class="btn primary" id="user-add">＋ 新建用户</button>
            </div>
          </div>
          <p class="hint" id="user-sel-count" style="margin:0 0 8px;">勾选左侧复选框可批量操作</p>
          <div class="pane-fill">
            <div class="table-scroll table-sticky">
              <table>
                <thead>
                  <tr>
                    <th style="width:34px;"><input type="checkbox" id="user-check-all" title="全选本页"></th>
                    <th>ID</th><th>用户名</th><th>余额(元)<br><span class="muted" style="font-weight:400;font-size:var(--fs-1, 11px);">下行为充值额</span></th><th>其中赠送 / 有效期</th>
                    <th>密钥数</th><th>接入源</th><th>额外额度</th><th title="最近一次登录来源 IP；下方小字是上一次。跨网段登录会标「换过」，同网段内换地址不算">登录 IP</th><th>状态</th><th>操作</th>
                  </tr>
                </thead>
                <tbody id="user-rows"></tbody>
              </table>
            </div>
          </div>
        </section>

        <section class="split-pane split-pane-side">
          <div class="pane-scroll" id="register-view">
            <div class="loading">加载中…</div>
          </div>
        </section>
      </div>`;
  }

  /**
   * 单行 HTML。
   *
   * 操作列只有「设置」与「删除」（需求第 4 条）：等级、启停、重置密码、
   * 查看API源、财务操作全部进设置弹窗，窄屏下操作列不会再挤成一团。
   * 等级不单独占列，改成用户名下方的灰色小字（信息还在，只是不占列宽）。
   */
  function row(u) {
    return `
      <tr>
        <td><input type="checkbox" class="user-check" data-id="${+u.id}"></td>
        <td>${+u.id}</td>
        <td><b>${T(u.username)}</b><div class="muted">${T(KeyTiers.levelName(+u.level))}</div>${+u.rpm_unlimited ? '<span class="badge" title="该账号不受每分钟限速约束">免限速</span>' : ''}</td>
        <td>${T(money(u.balance))}<div class="muted">充值 ¥${T(money(topupOf(u)))}</div></td>
        <td>${T(money(u.granted_balance))}<div class="muted">${expireText(u)}</div></td>
        <td>${fmt(u.key_n)}</td>
        <td>${+u.source_n ? '<button class="btn sm ghost" data-act="sources" data-id="' + +u.id + '">' + fmt(u.source_n) + ' 个源</button>' : '<span class="muted">—</span>'}</td>
        <td>${grantCell(u)}</td>
        <td>${loginCell(u)}</td>
        <td>${+u.enabled ? '<span class="badge on">启用</span>' : '<span class="badge off">停用</span>'}</td>
        <td><div class="row-actions">
          <button class="btn sm ghost" data-act="settings" data-id="${+u.id}">设置</button>
          <button class="btn sm danger" data-act="delete" data-id="${+u.id}">删除</button>
        </div></td>
      </tr>`;
  }

  /**
   * 登录 IP 列（2026-12-11）
   *
   * 本次 IP 在上、上次 IP 在下；**跨网段**时加「换过」徽标。
   *
   * 判据是网段不是地址（2026-12-11）：家宽/手机流量重启就换同段内的地址，
   * 按地址比较会让每一行都标「换过」，徽标一多就等于没有。
   *
   * 为什么两行而不是一行：列宽有限，拼成一行会被表格挤到换行，
   * 反而看不清哪个是本次。而上下的顺序本身就说明了先后。
   *
   * 没有任何登录记录（老数据 / 从未登录）时显示「—」，
   * 不用空白占位——空白会被读成「加载失败」。
   */
  function loginCell(u) {
    if (!u.last_login_ip) return '<span class="muted">—</span>';
    const at = u.last_login_at ? String(u.last_login_at).slice(0, 16) : '';
    const head = '<div class="mono" title="最近一次登录：' + T(u.last_login_ip) + (at ? ' · ' + T(at) : '') + '">' +
      T(u.last_login_ip) + (u.login_ip_changed ? ' <span class="badge warn" title="本次与上次不在同一网段（同段内换地址不算）">换过</span>' : '') + '</div>';
    const prev = u.prev_login_ip
      ? '<div class="muted mono" title="上一次登录 IP">' + T(u.prev_login_ip) + '</div>'
      : '';
    const when = at ? '<div class="muted" style="font-size:var(--fs-1, 11px);">' + T(at) + '</div>' : '';
    return head + prev + when;
  }

  /**
   * 额外额度列（2026-11-24）。
   *
   * 只显示「有没有 + 什么状态 + 哪几档」，不显示 token 剩余量：
   * 列宽有限，剩余量放进来会把整行挤到换行；详情进设置弹窗看。
   * 状态文案与颜色全部取后端 grant_status/grant_status_name，前端不自己判。
   */
  function grantCell(u) {
    const st = u.grant_status;
    if (!st || st === 'none') return '<span class="muted">—</span>';
    const cls = st === 'active' ? 'on' : 'off';
    const tier = u.grant_tier_names ? '<div class="muted" style="font-size:var(--fs-1, 11px);">' + T(u.grant_tier_names) + '</div>' : '';
    return '<span class="badge ' + cls + '">' + T(u.grant_status_name || st) + '</span>' + tier;
  }

  /** 资金概览（原财务页顶部统计卡，合并后放在列表标题下方一行） */
  function statsHtml(list) {
    const balance = list.reduce((a, u) => a + (+u.balance || 0), 0);
    const granted = list.reduce((a, u) => a + (+u.granted_balance || 0), 0);
    return '在册余额合计 <b>¥' + T(money(balance)) + '</b>'
      + ' · 其中赠送 <b>¥' + T(money(granted)) + '</b>'
      + ' · 用户 <b>' + list.length + '</b> 个'
      + '<span class="muted">　勾选左侧复选框可批量操作</span>';
  }

  return { shell, row, statsHtml, expireText, money, grantCell };
})();
