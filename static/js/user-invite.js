/* ============================================================
   邀请好友页（user/invite.html）
   展示：我的邀请链接 / 已邀请人数 / 累计返利 / 规则说明
   ============================================================ */
'use strict';

(async () => {
  const view = document.getElementById('app-view');

  let me;
  try { me = await UserCommon.getMe(); } catch (e) {
    view.innerHTML = '<div class="alert err">' + App.esc(e.message) + '</div>';
    return;
  }
  UserCommon.bindLogout();
  const topUser = document.getElementById('top-user');
  if (topUser) topUser.textContent = me.nickname || me.username;

  let d;
  try {
    d = await Api.call('/api/user?route=invite', {}, false);
  } catch (e) {
    view.innerHTML = '<div class="alert err">' + App.esc(e.message) + '</div>';
    return;
  }

  // 邀请链接指向注册页，带上邀请码
  const link = location.origin + '/user/register.html?invite=' + encodeURIComponent(d.code || '');
  const rate = d.rate_percent || 5;
  const maxN = d.max_rebates || 3;

  view.innerHTML = `
    <div class="card">
      <h2>邀请好友，双方都有奖励</h2>
      <p class="hint" style="margin:0 0 18px;font-size:var(--fs-nav,14px);line-height:1.8;">
        每邀请 1 位好友注册，你获得 <b>1 个初级额度包（100 万 token）</b>。
        好友之后每次充值或购买额度包，你获得其<b>本次实付金额的 ${rate}%</b>，
        直接进你的充值余额。每位好友最多返 ${maxN} 次。
      </p>

      <div class="invite-link-row">
        <div class="invite-link-box">
          <label for="invite-link">你的专属邀请链接</label>
          <input id="invite-link" readonly value="${App.esc(link)}">
        </div>
        <button id="copy-btn" class="btn primary" type="button">复制链接</button>
      </div>
      <div id="copy-msg" class="hint" role="status"></div>
    </div>

    <div class="stats account-stats">
      <div class="stat"><div class="num">${d.invited || 0}</div><div class="label">已邀请好友</div></div>
      <div class="stat"><div class="num">¥${Number(d.rebate_sum || 0).toFixed(2)}</div><div class="label">累计返利</div></div>
    </div>
  `;

  const btn = document.getElementById('copy-btn');
  btn.addEventListener('click', async () => {
    const input = document.getElementById('invite-link');
    const msg = document.getElementById('copy-msg');
    try {
      await navigator.clipboard.writeText(input.value);
      msg.textContent = '已复制，发给好友即可。';
    } catch (e) {
      // 非 HTTPS 或浏览器不支持剪贴板 API：退回选中文本让用户自己复制
      input.select();
      msg.textContent = '已选中，按 Ctrl+C 复制。';
    }
  });
})();
