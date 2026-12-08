/* ============================================================
   个人中心 · 我的钱包 — 「我的额度包」卡片
   ------------------------------------------------------------
   需求（2026-11-26）：用户原本完全看不到自己持有的额外额度包，
   只有管理员能在用户详情里看到「还剩多少 / 什么时候到期」。
   结果是「高级档突然不能用了」时，用户无从判断是额度用完、过期，
   还是被收回，只能来问。

   本文件只负责渲染与挂载，数据来自 /api/user.php?route=grants
   （见 internal/httpsrv/userapi-grants.go，口径与管理端 grantBatchesView 一致）。

   展示重点（按用户真正关心的顺序）：
     ① 现在能用哪些档位（effective_tiers）—— 最直接的回答
     ② 哪些档是额度给的（extra_tiers）—— 额度没了会掉回哪一档
     ③ 每份额度还剩多少 token、几天后到期
   ============================================================ */
'use strict';

const WalletGrants = (() => {
  const T = s => App.esc(s === undefined || s === null ? '' : String(s));

  /**
   * token 数按「万/亿」压缩，避免 44205987 这种长串占满一行
   *
   * 2026-12-08 加括号里的原数（需求方原话：「像那种上亿的你最好用一个
   * 括号把具体数值给它」）。这里是**已购额度**页面，用户最需要核对的
   * 就是「我买的包还剩多少」——只给量级他没法与订单对账。
   *
   * 括号部分用 .qn-exact 压小压淡（样式与购买页共用一份），量级仍然是
   * 一眼能读的主信息。
   */
  function tok(n) {
    n = Number(n) || 0;
    const exact = Math.floor(n).toLocaleString('en-US');
    if (n >= 1e8) return (n / 1e8).toFixed(2) + ' 亿（<span class="qn-exact">' + exact + '</span>）';
    if (n >= 1e4) return (n / 1e4).toFixed(1) + ' 万（<span class="qn-exact">' + exact + '</span>）';
    return exact;
  }

  /** 剩余天数（按服务端时间算，避免依赖用户本机时钟） */
  function daysLeft(expireAt, serverNow) {
    if (!expireAt) return null; // 永不过期
    const end = new Date(String(expireAt).replace(/-/g, '/')).getTime();
    const now = new Date(String(serverNow || '').replace(/-/g, '/')).getTime();
    if (!Number.isFinite(end) || !Number.isFinite(now)) return null;
    return Math.ceil((end - now) / 86400000);
  }

  /** 状态徽标：生效中 / 已用尽 / 已过期 / 已停用 */
  function statusBadge(b) {
    const cls = b.status === 'active' ? 'on' : 'off';
    return '<span class="badge ' + cls + '">' + T(b.status_name || b.status) + '</span>';
  }

  /** 单份额度的进度条：已用百分比 + 剩余量 */
  function progressBar(b) {
    if (b.unlimited) {
      return '<div class="hint" style="margin:2px 0 0;">不限量</div>';
    }
    const pct = Math.max(0, Math.min(100, Number(b.percent) || 0));
    // 快用完时换色：>=90% 红，>=70% 黄，其余绿
    const cls = pct >= 90 ? 'low' : pct >= 70 ? 'mid' : '';
    // 进度条宽度用 --bar-pct 传给 CSS 的 transform: scaleX()，不再写内联 width。
    // 为什么：过渡 width 会触发重排（ui-design/motion.md 第七节），合成层属性只有 transform。
    return '<div class="dash-progress" style="margin:6px 0 4px;"><i class="' + cls + '" style="--bar-pct:' + (pct / 100).toFixed(4) + '"></i></div>' +
      '<div class="hint" style="margin:0;">已用 ' + pct + '% · 剩余 <b>' + tok(b.token_remain) + '</b> / ' + tok(b.token_limit) + ' token</div>';
  }

  /** 一批额度的卡片 */
  function batchCard(b, serverNow) {
    const d = daysLeft(b.expire_at, serverNow);
    let expireTxt;
    if (!b.expire_at) {
      expireTxt = '永不过期';
    } else if (d === null) {
      expireTxt = T(b.expire_at);
    } else if (d < 0) {
      expireTxt = '已过期（' + T(b.expire_at) + '）';
    } else if (d === 0) {
      expireTxt = '今天到期（' + T(b.expire_at) + '）';
    } else {
      expireTxt = d + ' 天后到期（' + T(b.expire_at) + '）';
    }
    return '<div style="border:1px solid var(--line-soft);border-radius:10px;padding:12px 14px;background:var(--bg-2);">' +
      '<div style="display:flex;justify-content:space-between;gap:10px;align-items:center;flex-wrap:wrap;">' +
      '<div><b>' + T(b.tier_names) + '</b> ' + statusBadge(b) + '</div>' +
      '<div class="muted" style="font-size:var(--fs-1, 11px);">' + expireTxt + '</div>' +
      '</div>' +
      progressBar(b) +
      // 说明清楚：额度包不扣余额，这里的口径只影响密钥封顶记账。
      // 不写这句的话，用户看到「按实价累计」会以为在扣他的钱包。
      '<div class="hint" style="margin:4px 0 0;">使用本额度期间<b>不扣账户余额</b>，'
        + '只消耗包内 token。密钥封顶按「' + T(b.deduct_name) + '」记账。</div>' +
      '</div>';
  }

  /**
   * 渲染整个卡片
   * @param {object} d  /api/user.php?route=grants 的返回
   * @returns {string} HTML
   */
  function html(d) {
    if (!d) return '';
    const batches = Array.isArray(d.batches) ? d.batches : [];
    const active = batches.filter(b => b.status === 'active');
    const extra = d.extra_tiers && d.extra_tiers !== '无' ? d.extra_tiers : '';

    // 概览行：现在能用什么、哪些是额度给的
    const summary = '<div style="display:flex;gap:10px;flex-wrap:wrap;margin-bottom:12px;">' +
      '<span class="badge mid" style="font-weight:600;padding:5px 10px;" title="等级本身可用的档位">等级可用 ' + T(d.base_tiers) + '</span>' +
      (extra
        ? '<span class="badge ok" style="font-weight:600;padding:5px 10px;" title="额外额度带来的档位，额度用尽或过期后自动收回">额度加成 ' + T(extra) + '</span>'
        : '') +
      '<span class="badge on" style="font-weight:600;padding:5px 10px;" title="当前实际可调用的全部档位">当前可用 ' + T(d.effective_tiers) + '</span>' +
      '</div>';

    if (!batches.length) {
      return '<div class="card"><h2>🎫 我的额度包</h2>' +
        summary +
        '<p class="hint" style="margin:0;">当前没有额度包。额度包用于临时开放更高档位的模型，' +
        '由管理员发放或活动赠送；有额度时上方「额度加成」会显示对应档位。</p></div>';
    }

    // 有额度：生效中的排前面，失效的折叠到「历史」里避免干扰
    // 批次并排成多列（整行宽度下 1-3 列自适应），避免一份占满一整行
    // 批次网格：minmax 下界用 min(100%,280px)，避免容器比 280px 窄时轨道撑破卡片
    const GRID = 'display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,280px),1fr));gap:10px;';
    const activeHtml = active.length
      ? '<div style="' + GRID + '">' + active.map(b => batchCard(b, d.server_now)).join('') + '</div>'
      : '<p class="hint" style="margin:0 0 10px;">当前没有生效中的额度包（已全部用尽、过期或停用），' +
        '档位已回落到你的等级权限。</p>';
    const dead = batches.filter(b => b.status !== 'active');
    const deadHtml = dead.length
      ? '<details style="margin-top:10px;"><summary class="hint" style="cursor:pointer;">历史额度包（' + dead.length + '）</summary>' +
        '<div style="margin-top:10px;' + GRID + '">' + dead.map(b => batchCard(b, d.server_now)).join('') + '</div></details>'
      : '';

    return '<div class="card"><h2>🎫 我的额度包</h2>' +
      summary + activeHtml + deadHtml +
      '<p class="hint" style="margin:10px 0 0;">额度包之间互不影响：一份到期或耗尽，只收回它自己的档位，' +
      '其余仍可用。扣量按「先到期的先扣」，所以剩余量会先消耗快到期的那些。</p></div>';
  }

  /** 把卡片挂到钱包页指定容器；失败不打断钱包页其它内容 */
  async function mount(container) {
    if (!container) return;
    let d;
    try {
      d = await Api.call('/api/user.php?route=grants');
    } catch (e) {
      container.innerHTML = '<div class="card"><h2>🎫 我的额度包</h2>' +
        '<p class="hint" style="margin:0;">额度包信息加载失败，稍后刷新重试。</p></div>';
      return;
    }
    container.innerHTML = html(d);
  }

  return { html, mount, tok, daysLeft };
})();

// 显式挂到 window：顶层 `const` 声明只创建词法绑定，**不会**成为 window 的属性，
// 因此 user-wallet.js 里的 `window.WalletGrants` 判断恒为 false，mount 从未执行
// → 卡片永远停在「加载中…」。这里必须显式赋值（本项目其它模块同理）。
window.WalletGrants = WalletGrants;
