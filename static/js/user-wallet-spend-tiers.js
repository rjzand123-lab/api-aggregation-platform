/* ============================================================
   钱包「消费去向」区块（user/wallet.html 的「消费统计」卡片内）
   把「钱花在哪一档、有没有跨档加价」用几行文字说清楚。

   为什么单独成文件：user-wallet.js 已负责整页装配与流水渲染，
   再塞一段带倍率文案的渲染逻辑会超过单文件职责边界（也逼近行数上限）。

   数据来源：后端 route=wallet 的 data.spend_tiers（见
   internal/app/billingspendtiers.go 与 internal/httpsrv/userwallet.go）。
   字段缺失时整块隐藏，绝不让钱包页因为这块渲染失败而崩。
   ============================================================ */
'use strict';

window.WalletSpendTiers = (() => {
  const money = (n, d = 4) => (+n || 0).toFixed(d);
  const T = s => App.esc(String(s == null ? '' : s));

  /* 倍率文案：1 → 「原价」，1.6 → 「×1.6」 */
  function factorText(f) {
    const v = +f || 0;
    if (v <= 1.0001) return '原价';
    return '×' + (Math.round(v * 100) / 100);
  }

  /* 单档一行：档位名 + 金额 + 笔数 + 倍率标记 */
  function tierRow(r) {
    const cross = r.cross_tier
      ? ` <span class="badge warn" style="font-size:var(--fs-1, 11px);">跨档 ${T(factorText(r.factor))}</span>`
      : '';
    return `<li style="margin:2px 0;">
      <b>${T(r.tier_name)}</b> 档：¥${money(r.amount)}
      <span class="muted" style="font-size:var(--fs-1, 11px);">（${r.requests} 笔${r.cross_tier ? '，原价 ¥' + money(r.base) : ''}）</span>${cross}
    </li>`;
  }

  /**
   * 渲染消费去向
   * @param {HTMLElement} box  容器
   * @param {object} st        后端 data.spend_tiers
   */
  function render(box, st) {
    if (!box) return;
    // 无数据（老接口/未消费）：整块隐藏，不占位
    if (!st || !Array.isArray(st.today) || st.today.length === 0) {
      box.innerHTML = '';
      return;
    }

    const rows = st.today;
    const cross = +st.today_cross || 0;
    let html = '<h3 style="margin:16px 0 6px;font-size:var(--fs-1, 11px);">钱花在哪了（今日）</h3><ul style="margin:0;padding-left:18px;">';
    html += rows.map(tierRow).join('');
    html += '</ul>';

    // 跨档加价说明：只有真的多付了才提示，避免给用户制造无谓疑虑
    if (cross > 0.000001) {
      html += `<p class="hint" style="margin:8px 0 0;">
        其中 <b>¥${money(cross)}</b> 属于跨档加价：你当前是「${T(levelName(st.level))}」等级，
        调用了更高档位的模型，按阶梯倍率计价（跨 1 档 ×1.3、跨 2 档 ×1.6、跨 3 档 ×2）。
        调回本档模型即按原价结算。
      </p>`;
    } else {
      html += `<p class="hint" style="margin:8px 0 0;">今日消费均按原价结算，未产生跨档加价。</p>`;
    }
    box.innerHTML = html;
  }

  /* 等级名（与后端 app.LevelName 一致：0 免费 / 1 付费，2026-12-04 两级） */
  function levelName(lv) {
    return ['免费', '付费'][+lv || 0] || '免费';
  }

  /**
   * 「消费统计」卡片整块 HTML（含 token 分项表 + 消费去向）
   *
   * 为什么放在本文件：这块内容与消费去向强相关（同属「钱花在哪」的说明），
   * 且主文件 user-wallet.js 已接近 200 行上限，抽出来让两处职责都清晰。
   * @param {object} spent 后端 data.spent
   * @returns {string} HTML
   */
  function card(spent) {
    const s = spent || {};
    return `
      <div class="card">
        <h2>📊 消费统计</h2>
        <table>
          <tr><th></th><th>累计</th><th>今日</th><th>本月</th></tr>
          <tr><td>消费总额(元)</td><td>${money(s.total)}</td><td>${money(s.today)}</td><td>${money(s.month)}</td></tr>
          <tr><td>未命中缓存(元)</td><td>${money(s.total_uncached_cost)}</td><td>${money(s.today_uncached_cost)}</td><td>${money(s.month_uncached_cost)}</td></tr>
          <tr><td>命中缓存(元)</td><td>${money(s.total_hit_cost)}</td><td>${money(s.today_hit_cost)}</td><td>${money(s.month_hit_cost)}</td></tr>
          <tr><td>输出(元)</td><td>${money(s.total_output_cost)}</td><td>${money(s.today_output_cost)}</td><td>${money(s.month_output_cost)}</td></tr>
        </table>
        <p class="hint" style="margin:8px 0 0;">分项按当前费率估算并与消费总额对齐。</p>
        <div id="spend-tiers-box"></div>
      </div>`;
  }

  return { render, card };
})();
