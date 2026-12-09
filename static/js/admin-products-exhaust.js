/* ============================================================
   管理后台 · 商品页 /「额度包口径」标签（admin-products-exhaust.js）
   职责：渲染口径下拉 + 累计分歧计数（切换后能多放行多少）+ 保存。

   ## 2026-12-08 从「系统设置」搬到「商品」页
   需求：「有一些可以从系统设置里面拿出来」。这个口径是**商品规则**——
   三项额度能不能互相顶替，直接决定用户什么时候被停用，与「这个包卖多少钱、
   给多少量」是同一类决定。放在系统设置里，运营调商品规则时根本想不到去那儿找。

   后端：GET  /api/admin.php?route=part_exhaust_settings
         POST /api/admin.php?route=part_exhaust_set   body:{policy:0|1}
   契约：settings 只读返回 policy/name/count/pending/since/options；
         set 返回同形状（保存后立即同步，故 policy 即生效值）。
   依赖：common.js（App.esc/App.flash）、api.js（Api.call）、admin-common.js
   ============================================================ */
'use strict';

const AdminProductsExhaust = (() => {

  /** 口径下拉选项（文案由后端下发，见 adminsettings_partexhaust.go） */
  const options = (opts, cur) => (opts || []).map(o =>
    `<option value="${o.v}" ${+cur === +o.v ? 'selected' : ''}>${App.esc(o.label)}</option>`
  ).join('');

  /** 单个口径的说明段落（选中项才有意义，但全列出来便于对比决策） */
  const notes = opts => (opts || []).map(o =>
    `<li><b>${App.esc(o.label)}</b><br>${App.esc(o.note || '')}</li>`).join('');

  /**
   * 生成卡片 HTML
   * @param {object} q part_exhaust_settings 返回值
   */
  function card(q) {
    const s = q || {};
    const opts = s.options || [];
    const isTotal = +s.policy === 1;
    // 未落库的部分（调度器每分钟刷一次）单独显示，管理员据此判断落库是否正常
    const pending = +s.pending || 0;
    return `
    <div class="card span-2" id="exhaust-card">
      <div style="display:flex;align-items:center;gap:10px;flex-wrap:wrap;">
        <b>额度包用尽口径</b>
        <span class="badge ${isTotal ? 'mid' : 'on'}" id="exhaust-badge">${App.esc(s.name || '')}</span>
      </div>
      <p style="margin:8px 0 14px;font-size:var(--fs-1, 11px);color:var(--ink-dim);line-height:1.7;">
        分项额度包的「用尽」怎么判。<b>这是产品规则，不是技术开关</b>：
        它决定偏科用户（比如只让模型生成代码、不喂长上下文）能用多久。
        默认保持「任一项满即用尽」——出错方向是少放行（用户可感知、可反馈），
        另一种口径的风险窗口是无声的。
      </p>

      <div style="display:grid;gap:12px;">
        <div>
          <label>当前口径</label>
          <select id="exhaust-policy" style="max-width:420px;">${options(opts, s.policy)}</select>
          <div style="margin-top:8px;">
            <button class="btn" id="exhaust-save">保存口径</button>
            <span class="muted" style="margin-left:8px;">保存后最迟一分钟内对所有实例生效</span>
          </div>
          <ul style="margin:10px 0 0;padding-left:18px;font-size:var(--fs-1, 11px);line-height:1.8;color:var(--ink-dim);">
            ${notes(opts)}
          </ul>
        </div>

        <div style="border-top:1px solid #2b3446;padding-top:12px;">
          <label>切换后能多放行多少（决策依据）</label>
          <p style="margin:6px 0 0;font-size:var(--fs-1, 11px);line-height:1.8;color:var(--ink-dim);">
            计数口径：某分项已耗尽、而三项折算等价总量仍有余额。
            满足它的每一次扣减，在当前口径下会被停掉，在「等价总量」口径下能继续跑——
            所以这个数就是<b>切换后能多放行的调用次数</b>，不是估算。
          </p>
          <div style="display:flex;gap:24px;margin-top:10px;flex-wrap:wrap;">
            <div><div style="font-size:var(--fs-3, 18px);font-weight:600;">${+s.count || 0}</div>
              <div class="muted" style="font-size:var(--fs-1, 11px);">已落库累计</div></div>
            <div><div style="font-size:var(--fs-3, 18px);font-weight:600;">${pending}</div>
              <div class="muted" style="font-size:var(--fs-1, 11px);">本分钟未落库</div></div>
            <div><div style="font-size:var(--fs-1, 11px);font-weight:600;">${App.esc(s.since || '（尚未记录）')}</div>
              <div class="muted" style="font-size:var(--fs-1, 11px);">本次口径生效起点</div></div>
          </div>
          <p class="sw-note" style="display:block;margin:10px 0 0;line-height:1.7;">
            <b>切换前先看这个数</b>：它长期为 0 说明没有偏科用户，切了也没人受益；
            数值很大说明有相当一批调用被分项卡住，切换会立刻放行它们。
            起点之后若切过口径再切回来，累计值会混两个时期，需要人工清零
            （<code>settings.part_exhaust_policy_count</code>）。
          </p>
        </div>
      </div>
    </div>`;
  }

  /**
   * 绑定事件（点保存才写，不是切换即保存）
   *
   * 为什么不「切换即保存」：这是产品规则变更，误点一次就改变全站停摆语义。
   * 需求方明确要先看数据再切，多一次点击是刻意的摩擦。
   * @param {HTMLElement} view 设置页容器（#app-view）
   */
  function mount(view) {
    const cardEl = view.querySelector('#exhaust-card');
    if (!cardEl) { return; }
    const sel = cardEl.querySelector('#exhaust-policy');
    const btn = cardEl.querySelector('#exhaust-save');
    const badge = cardEl.querySelector('#exhaust-badge');
    if (!sel || !btn) { return; }

    btn.addEventListener('click', async () => {
      const v = +sel.value;
      btn.disabled = true;
      try {
        // method: 'POST' 必须显式写：Api.call 默认 GET，写路由会回 405
        // （见 internal/httpsrv/admin_write_calls_test.go 的守门测试）。
        const r = await Api.call('/api/admin.php?route=part_exhaust_set', {
          method: 'POST',
          body: { policy: v },
          csrf: true,
        });
        if (badge && r && r.name) {
          badge.textContent = r.name;
          badge.className = 'badge ' + (+r.policy === 1 ? 'mid' : 'on');
        }
        App.flash('已保存并同步：' + ((r && r.name) || ''));
      } catch (err) {
        AdminCommon.apiErr(err);
      }
      btn.disabled = false;
    });
  }

  return { card, mount };
})();

// 挂到 window：顶层 const 在浏览器里**不会**自动变成 window 属性，
// 而调用方（admin-logs.js / admin-pay-orders.js / admin-products.js）
// 用的是 `window.AdminProductsExhaust ? ... : ''` 这种存在性判断。
//
// 不挂的后果不是报错，是**静默渲染成空字符串**：标签页点开一片空白，
// F12 控制台一个字都没有（三元表达式永远走 else 分支）。
// 2026-12-09 实测：日志页「保留期与清理」、商品页「额度包用尽」、
// 支付页配置卡三处同时空白，就是这个原因。
window.AdminProductsExhaust = AdminProductsExhaust;