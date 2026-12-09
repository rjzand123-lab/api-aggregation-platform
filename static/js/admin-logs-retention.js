/* ============================================================
   管理后台 · 日志页 /「日志保留期」标签（admin-logs-retention.js）
   职责：配置请求日志与余额流水的自动过期天数，并支持立即执行一次清理

   ## 2026-12-08 从「系统设置」搬到「日志」页
   需求：「有一些可以从系统设置里面拿出来」。管日志的地方才该设日志留多久——
   原来要改保留天数得离开日志页、去系统设置里翻，而看到「日志占了多少空间」
   这个决策依据的地方恰恰是日志页本身。

   后端：GET  /api/admin.php?route=log_retention_settings
         → { log_retain_days, balance_log_retain_days, default_log_days,
             default_balance_days, min_days, max_days }
         POST /api/admin.php?route=log_retention_set  （CSRF）
         POST /api/admin.php?route=log_purge_now     （CSRF，立刻清理一次）
   用法：页面先 card(初始值) 拼进标签面板，再 mount(容器) 绑定事件。

   设计取舍：
     · min/max 由后端返回而不是前端写死——两处硬编码必然漂移，
       而后端是唯一能判定「这个值合法吗」的地方。
     · 越界值后端直接拒绝并说明原因（不静默改成边界值）：
       把「填了 0」悄悄改成 1 天，等于管理员以为关掉了清理、实际每天在删数据。
     · 「立即清理」做成独立按钮而不是保存时顺带跑：
       保存是配置意图，清理是破坏性动作，两者必须分开确认。
   依赖：common.js（App.esc / App.flash）、api.js（Api.call）、admin-common.js
   ============================================================ */
'use strict';

const AdminLogsRetention = (() => {

  const T = App.esc;

  /**
   * 生成卡片 HTML
   * @param {{log_retain_days:number,balance_log_retain_days:number,
   *          default_log_days:number,default_balance_days:number,
   *          min_days:number,max_days:number}} c
   */
  function card(c) {
    const v = c || {};
    const min = +v.min_days || 1;
    const max = +v.max_days || 3650;
    const logDays = +v.log_retain_days || +v.default_log_days || 7;
    const balDays = +v.balance_log_retain_days || +v.default_balance_days || 15;
    return `
    <div class="card span-2" id="log-retention-card">
      <b>日志保留期</b>
      <p style="margin:8px 0 14px;font-size:var(--fs-1, 11px);color:var(--ink-dim);line-height:1.7;">
        超过保留期的记录会被自动删除（每天检查一次）。<b>只删明细</b>：
        日汇总与累计统计（usage_daily / usage_totals）不受影响，
        所以清掉明细后图表历史仍在；账户余额也不会因为删流水而变化。
      </p>
      <form id="lr-form" style="display:grid;gap:12px;">
        <div style="display:flex;gap:12px;flex-wrap:wrap;">
          <div class="ff" style="flex:1;min-width:220px;">
            <input type="number" id="lr-logs" min="${min}" max="${max}" step="1" value="${logDays}">
            <label for="lr-logs">请求日志保留天数</label>
          </div>
          <div class="ff" style="flex:1;min-width:220px;">
            <input type="number" id="lr-balance" min="${min}" max="${max}" step="1" value="${balDays}">
            <label for="lr-balance">余额流水保留天数</label>
          </div>
        </div>
        <p style="margin:0;font-size:var(--fs-1, 11px);color:var(--ink-faint);">
          允许范围 ${min} ~ ${max} 天。默认值：请求日志 ${+v.default_log_days || 7} 天、余额流水 ${+v.default_balance_days || 15} 天。
        </p>
        <div style="display:flex;gap:10px;flex-wrap:wrap;align-items:center;">
          <button class="btn primary" type="submit" id="lr-save">保存保留期</button>
          <button class="btn ghost" type="button" id="lr-purge">立即按当前保留期清理一次</button>
          <span class="hint" id="lr-msg" style="font-size:var(--fs-1, 11px);"></span>
        </div>
      </form>
    </div>`;
  }

  /** 绑定事件（保存 / 立即清理） */
  function mount(view) {
    const form = view.querySelector('#lr-form');
    if (!form) return;
    const logsEl = view.querySelector('#lr-logs');
    const balEl = view.querySelector('#lr-balance');
    const msgEl = view.querySelector('#lr-msg');
    const saveBtn = view.querySelector('#lr-save');
    const purgeBtn = view.querySelector('#lr-purge');

    const say = (text, bad) => {
      if (!msgEl) return;
      msgEl.textContent = text;
      msgEl.style.color = bad ? 'var(--red)' : 'var(--ink-dim)';
    };

    /**
     * 保存保留期（供按钮与「保存本组全部」共用）
     * @returns {Promise<void>} 非法值直接抛出，由调用方统一提示
     */
    const save = async () => {
      const logDays = parseInt(logsEl.value, 10);
      const balDays = parseInt(balEl.value, 10);
      // 前端先挡一次明显的非法值：后端仍会再校验（前端校验不是权限）
      if (!Number.isFinite(logDays) || !Number.isFinite(balDays)) {
        say('请填写整数天数', true);
        throw new Error('请填写整数天数');
      }
      const d = await Api.call('/api/admin.php?route=log_retention_set', {
        method: 'POST',
        body: { log_retain_days: logDays, balance_log_retain_days: balDays },
        csrf: true,
      });
      // 用后端回写的值刷新输入框：越界被夹紧时用户能立刻看到真实生效值
      if (d) {
        if (d.log_retain_days) logsEl.value = d.log_retain_days;
        if (d.balance_log_retain_days) balEl.value = d.balance_log_retain_days;
      }
      say('已保存');
    };

    form.addEventListener('submit', async (e) => {
      e.preventDefault();
      saveBtn.disabled = true;
      try {
        await save();
      } catch (err) {
        say(err && err.message ? err.message : '保存失败', true);
      } finally {
        saveBtn.disabled = false;
      }
    });

    // 「保存本组全部」（见 admin-settings-layout.js 的 settings-save 派发）
    const cardEl = form.closest('.card');
    if (cardEl) {
      cardEl.addEventListener('settings-save', e => {
        const p = save().catch(err => {
          say(err && err.message ? err.message : '保存失败', true);
          throw err;   // 交给 layout 统计失败数
        });
        if (e.detail && typeof e.detail.collect === 'function') e.detail.collect(p);
        e.stopPropagation();
      });
    }

    purgeBtn.addEventListener('click', async () => {
      // 破坏性动作：明确确认，避免误点后大量历史明细消失
      if (!confirm('按当前保留期立即删除过期明细？此操作不可撤销（日汇总与余额不受影响）。')) return;
      purgeBtn.disabled = true;
      try {
        const d = await Api.call('/api/admin.php?route=log_purge_now', {
          method: 'POST', body: {}, csrf: true,
        });
        const r = (d && d.request_logs) || 0;
        const b = (d && d.balance_logs) || 0;
        say(`已清理：请求日志 ${r} 条 / 余额流水 ${b} 条`);
      } catch (err) {
        say(err && err.message ? err.message : '清理失败', true);
      } finally {
        purgeBtn.disabled = false;
      }
    });

    void T; // 保留 T 供后续插入动态文案时使用（当前模板全为静态值）
  }

  return { card, mount };
})();

// 挂到 window：顶层 const 在浏览器里**不会**自动变成 window 属性，
// 而调用方（admin-logs.js / admin-pay-orders.js / admin-products.js）
// 用的是 `window.AdminLogsRetention ? ... : ''` 这种存在性判断。
//
// 不挂的后果不是报错，是**静默渲染成空字符串**：标签页点开一片空白，
// F12 控制台一个字都没有（三元表达式永远走 else 分支）。
// 2026-12-09 实测：日志页「保留期与清理」、商品页「额度包用尽」、
// 支付页配置卡三处同时空白，就是这个原因。
window.AdminLogsRetention = AdminLogsRetention;