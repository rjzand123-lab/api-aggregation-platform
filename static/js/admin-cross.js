/* ============================================================
   管理后台 · 异常交叉分析（yqapi/cross.html）

   职责：把三条「单看都正常、交叉才露馅」的线索列成三张表。

   为什么单独一页而不是塞进日志页：
     日志页的视角是「一条请求」，本页的视角是「一个主体（密钥/账号/网段）
     在一段时间内的行为」。两者筛选维度完全不同，塞在一起会让日志页
     的筛选器变成一锅粥（既有「某模型某状态」又有「近 2 小时跨几个网段」）。

   依赖：AdminCommon（登录/错误）、Api（请求）、App（转义/弹窗）
   ============================================================ */
'use strict';

(async () => {
  if (!(await AdminCommon.requireLogin())) return;
  AdminCommon.bindLogout();

  const view = document.getElementById('app-view');
  const T = App.esc;
  const { apiErr } = AdminCommon;
  const fmt = n => (+n || 0).toLocaleString();
  let hours = 2;

  /** 三条线索的说明文案（放在表格上方，回答「这行为什么上榜」） */
  const HINTS = {
    keys: '同一密钥在窗口内从多个不同网段调用。人在物理上换不了几个城市，' +
      '这通常意味着密钥被转卖或多人共用。注意：出差开 VPN、手机与电脑切换也会命中，需人工判断。',
    accounts: '同一账号的多个密钥同时在不同网段活跃。与上一条的区别：' +
      '上一条是「一个密钥被多人用」，这一条是「一个账号开了多个密钥各自在不同地方用」。',
    registers: '同一网段在 24 小时内注册了大量账号，通常是批量注册。' +
      '局限：注册后从未登录过的账号不在统计内（来源 IP 取的是最近登录 IP）。',
  };

  /**
   * 空状态文案
   *
   * 必须区别于「加载失败」：查不到异常是**好消息**，不能显示成
   * 一片空白或「—」，否则管理员会以为功能坏了。
   */
  const emptyRow = (cols, msg) =>
    `<tr><td colspan="${cols}" class="empty">${T(msg)}</td></tr>`;

  function keyTable(list) {
    if (!list.length) return emptyRow(6, '窗口内没有密钥跨多个网段调用');
    return list.map(k => `
      <tr>
        <td class="mono">${+k.key_id}</td>
        <td>${T(k.key_name || '—')}</td>
        <td>${T(k.username || '—')}</td>
        <td><b>${fmt(k.segments)}</b> 个</td>
        <td class="mono">${fmt(k.calls)}</td>
        <td class="mono">${T(k.last_at || '—')}</td>
      </tr>`).join('');
  }

  function accountTable(list) {
    if (!list.length) return emptyRow(5, '窗口内没有账号的多密钥分布在不同网段');
    return list.map(a => `
      <tr>
        <td class="mono">${+a.user_id}</td>
        <td>${T(a.username || '—')}</td>
        <td><b>${fmt(a.keys)}</b> 个</td>
        <td><b>${fmt(a.segments)}</b> 个</td>
        <td class="mono">${fmt(a.calls)}</td>
      </tr>`).join('');
  }

  function registerTable(list) {
    if (!list.length) return emptyRow(3, '24 小时内没有同网段批量注册');
    return list.map(g => `
      <tr>
        <td class="mono">${T(g.segment)}.*</td>
        <td><b>${fmt(g.users)}</b> 个</td>
        <td class="muted" style="max-width:520px;white-space:pre-wrap;word-break:break-word;">${T(g.names)}</td>
      </tr>`).join('');
  }

  function card(title, hint, thead, body) {
    return `
      <div class="card" style="margin-bottom:20px;">
        <h3 style="margin:0 0 6px;">${T(title)}</h3>
        <p class="muted" style="margin:0 0 12px;line-height:1.6;">${T(hint)}</p>
        <div>
          <table>
            <thead><tr>${thead}</tr></thead>
            <tbody>${body}</tbody>
          </table>
        </div>
      </div>`;
  }

  function shell(d) {
    const th = d.thresholds || {};
    return `
      <div class="card" style="margin-bottom:20px;">
        <div class="row" style="align-items:flex-end;gap:12px;flex-wrap:wrap;">
          <label style="flex:0 0 auto;">回看
            <select id="cross-hours">
              ${[2, 6, 24, 72, 168].map(h =>
                `<option value="${h}"${+d.hours === h ? ' selected' : ''}>近 ${h} 小时</option>`).join('')}
            </select>
          </label>
          <button class="btn primary" id="cross-go" type="button">刷新</button>
        </div>
        <p class="muted" style="margin:10px 0 0;line-height:1.6;">
          判定口径：${T(th.segment_desc || 'IPv4 按 /24、IPv6 按 /64 归并')}；
          密钥跨 <b>${+th.min_segments || 3}</b> 个网段上榜；
          同网段 <b>${+th.min_accounts || 5}</b> 个账号注册上榜。
          <b>本页只提供线索，不会自动封号或扣费</b>——误报场景真实存在（出差、多设备切换），处置请人工判断。
        </p>
      </div>
      ${card('线索一 · 密钥跨多网段', HINTS.keys,
        '<th>密钥 ID</th><th>密钥名</th><th>归属账号</th><th>网段数</th><th>调用次数</th><th>最近一次</th>',
        keyTable(d.keys || []))}
      ${card('线索二 · 账号多密钥异网段', HINTS.accounts,
        '<th>账号 ID</th><th>用户名</th><th>密钥数</th><th>网段数</th><th>调用次数</th>',
        accountTable(d.accounts || []))}
      ${card('线索三 · 同网段批量注册', HINTS.registers,
        '<th>网段</th><th>账号数</th><th>用户名（截断）</th>',
        registerTable(d.registers || []))}`;
  }

  async function load() {
    view.innerHTML = '<div class="loading">加载中…</div>';
    let d;
    try { d = await Api.call('/api/admin?route=cross&hours=' + hours); }
    catch (e) { return apiErr(e); }
    hours = +d.hours || hours;
    view.innerHTML = shell(d);
    document.getElementById('cross-go').addEventListener('click', () => {
      hours = +document.getElementById('cross-hours').value || 2;
      load();
    });
  }

  load();
})();
