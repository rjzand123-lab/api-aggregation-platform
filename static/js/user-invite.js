/* ============================================================
   邀请好友页（user/invite.html）
   展示：我的邀请链接 / 已邀请人数 / 累计返利 / 规则说明
   ============================================================ */
'use strict';

(async () => {
  const view = document.getElementById('app-view');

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
    <div class="card" style="padding:20px;">
      <h2 style="margin:0 0 8px;font-size:18px;">邀请好友，双方都有奖励</h2>
      <p style="margin:0 0 18px;color:var(--muted,#666);line-height:1.7;">
        每邀请 1 位好友注册，你获得 <b>1 个初级额度包（100 万 token）</b>。<br>
        好友之后每次充值或购买额度包，你获得其<b>本次实付金额的 ${rate}%</b>，
        直接进你的充值余额。每位好友最多返 ${maxN} 次。
      </p>

      <div style="margin-bottom:16px;">
        <div style="font-size:13px;color:var(--muted,#666);margin-bottom:6px;">你的专属邀请链接</div>
        <div style="display:flex;gap:8px;flex-wrap:wrap;">
          <input id="invite-link" readonly value="${App.esc(link)}"
                 style="flex:1;min-width:240px;padding:10px 12px;border:1px solid var(--line,#ddd);border-radius:8px;background:var(--bg,#fff);font-size:13px;">
          <button id="copy-btn" class="btn" style="padding:10px 18px;">复制链接</button>
        </div>
        <div id="copy-msg" style="font-size:13px;color:var(--muted,#666);margin-top:6px;"></div>
      </div>

      <div style="display:flex;gap:24px;flex-wrap:wrap;padding-top:12px;border-top:1px solid var(--line,#eee);">
        <div><div style="font-size:22px;font-weight:600;">${d.invited || 0}</div><div style="font-size:13px;color:var(--muted,#666);">已邀请好友</div></div>
        <div><div style="font-size:22px;font-weight:600;">¥${Number(d.rebate_sum || 0).toFixed(2)}</div><div style="font-size:13px;color:var(--muted,#666);">累计返利</div></div>
      </div>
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
