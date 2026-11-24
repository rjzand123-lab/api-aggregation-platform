/* ============================================================
   管理后台 · 用户设置弹窗内「额外额度」子弹窗

   功能（2026-11-24 需求）：
     给某个用户临时开放比其等级更高的档位（如免费用户 → 高级/付费），
     但不是指定某个模型，而是「该档位上存在的模型都能调」，只受 token 总量约束。

   三种扣费模式：
     不扣余额（纯白送） / 照常扣费 / 半价扣费（默认）

   设计约束：
     - 档位勾选只列「比该等级更高」的档，本来就能用的档位置灰并说明
       「本来就有」，避免管理员误以为赠送了更多权限
     - 保存时不覆盖已用量（后端保证），因此这里有独立的「清零」按钮
     - 所有状态文案由后端 status_name 给出，前端不自己判过期/用尽

   依赖：common.js（App.modal/App.esc/App.flash）、api.js（Api.call）
   ============================================================ */
'use strict';

const AdminUserGrant = (() => {
  const T = App.esc;
  // 档位定义：bit 与后端 app.GrantMaskAll 对齐（bit0-3 四档 + bit4 反代）
  const TIERS = [
    { name: '免费', bit: 1 },
    { name: '中等', bit: 2 },
    { name: '高级', bit: 4 },
    { name: '付费', bit: 8 },
    { name: '反代', bit: 16, is_relay: true },
  ];

  /** 千分位数字（token 数量大，不加分隔符读不出量级） */
  function num(n) {
    n = +n || 0;
    if (n < 0) return '不限量';
    return n.toLocaleString('zh-CN');
  }

  /** 状态徽标：颜色区分「生效中 / 已用尽 / 已过期 / 已停用」 */
  function badge(status, name) {
    const cls = status === 'active' ? 'on'
      : status === 'exhausted' ? 'mid'
      : status === 'expired' ? 'off' : 'off';
    return `<span class="badge ${cls}">${T(name || status || '未设置')}</span>`;
  }

  /**
   * 打开额度配置弹窗。
   *
   * @param {object} u       用户行
   * @param {object} opts    { onChanged, apiErr }
   */
  async function open(u, opts) {
    const o = opts || {};
    const apiErr = o.apiErr || (e => App.flash(e.message, true));
    const onChanged = o.onChanged || (() => {});

    // 先读服务端现状（不能直接用列表行：列表只有摘要，没有扣费模式等细节）
    //
    // 为什么用 async/await 而不是 .then().catch(apiErr)：
    // .catch(apiErr) 会把**渲染阶段的编程错误**（如 res 为 undefined 时
    // 取属性）也一并吞掉，只弹一句笼统的接口错误，真正的 bug 既不出现在
    // 界面上、也不会冒泡到调试面板（被 catch 吃掉后就不再是
    // unhandledrejection）。拆成两段后：接口错误 → apiErr 提示；
    // 渲染错误 → 原样抛出，调试面板能捕获到完整堆栈。
    let data;
    try {
      data = await Api.call('/api/admin.php?route=user_grant_get', {
        method: 'POST', body: { id: +u.id }, csrf: true,
      });
    } catch (e) {
      apiErr(e);
      return;
    }
    render(u, data, apiErr, onChanged);
  }

  async function render(u, d, apiErr, onChanged) {
    const g = d.grant || {};
    const baseMask = +d.base_mask || 0;
    const curMask = +g.tier_mask || 0;
    const modes = d.deduct_modes || [];
    const curMode = g.exists ? +g.deduct_mode : +d.default_deduct_mode;

    // 档位复选框：本来就有权限的档位置灰（但可见，让管理员看清现状）。
    //
    // 用「位值」而不是「序号」做 checkbox value：反代不是第 5 个模型档位，
    // 而是 bit4=16（见后端 GrantMaskAll）。用序号会让 4 与 bit2 的高级档
    // 冲突，勾反代等于勾高级。
    const tierBoxes = TIERS.map(t => {
      const owned = (baseMask & t.bit) !== 0;
      const checked = (curMask & t.bit) !== 0 || owned;
      // 反代本来就需要等级 >= 4，等级不够时 base_mask 不含该位 → owned=false
      const tip = owned
        ? (t.is_relay ? '该用户等级本来就能用反代' : '该等级本来就能用这一档')
        : (t.is_relay ? '勾选后该用户可创建反代密钥（受 token 额度限制，用完自动收回）' : '勾选后额外开放这一档');
      return `<label class="tier-check${owned ? ' is-off' : ''}"
        style="display:inline-flex;align-items:center;gap:6px;margin:0 14px 8px 0;"
        title="${tip}">
        <input type="checkbox" value="${t.bit}"${checked ? ' checked' : ''}${owned ? ' disabled' : ''}> ${T(t.name)}
        ${t.is_relay ? '<span class="muted" style="font-size:11px;">渠道类型</span>' : ''}
        ${owned ? '<span class="muted" style="font-size:11px;">（本来就有）</span>' : ''}
      </label>`;
    }).join('');

    const modeOpts = modes.map(m =>
      `<option value="${+m.v}"${+m.v === curMode ? ' selected' : ''}>${T(m.name)}</option>`).join('');

    // 剩余量进度条：不限量时不显示进度条（无意义）
    const pct = Math.max(0, Math.min(100, +g.percent || 0));
    const bar = g.exists && !g.unlimited ? `
      <div style="margin:8px 0 4px;height:8px;border-radius:4px;background:rgba(255,255,255,.08);overflow:hidden;">
        <div style="height:100%;width:${pct}%;border-radius:4px;
          background:${pct >= 90 ? '#ff6b6b' : pct >= 70 ? '#ffa94d' : '#4dd4ac'};"></div>
      </div>
      <p class="hint" style="margin:0 0 10px;">已用 ${T(num(g.token_used))} / ${T(num(g.token_limit))}
        （${pct}%），剩余 ${T(num(g.token_remain))}</p>` : (g.exists ? `
      <p class="hint" style="margin:8px 0 10px;">已用 ${T(num(g.token_used))}，本额度<b>不限量</b></p>` : '');

    const statusLine = g.exists
      ? `<p class="hint" style="margin:0 0 10px;">当前状态：${badge(g.status, g.status_name)}
           ${g.expire_at ? '· 到期 ' + T(g.expire_at) : '· 永不过期'}
           · 扣费：${T(g.deduct_name)}</p>`
      : `<p class="hint" style="margin:0 0 10px;">该用户当前<b>没有</b>额外额度，仅能使用「${T(KeyTiers.describe(baseMask))}」档。</p>`;

    const close = App.modal(`
      <div class="modal" style="max-width:560px;">
        <button class="modal-close" data-close>×</button>
        <h3>额外额度 · ${T(u.username)}</h3>
        <p class="modal-sub">当前等级：${T(d.level_name || KeyTiers.levelName(d.level))}
          （本来可用：${T(KeyTiers.describe(baseMask))}）</p>

        ${statusLine}
        ${bar}

        <div class="usec">
          <label style="margin-top:0;">额外开放的档位
            <span class="fld-tip">勾选后该用户可调用这些档位上的任意模型</span></label>
          <div id="ugrant-tiers">${tierBoxes}</div>
        </div>

        <div class="usec">
          <!-- 分节标题保留（用于把「额度/扣费/有效期」几组分开），
               字段本身的说明交给浮动标签，避免同一句话出现两遍 -->
          <label style="margin-top:0;">额度与扣费</label>
          <div class="ff">
            <input type="number" id="ugrant-limit" min="0" step="1000"
              value="${g.exists ? +g.token_limit : 1000000}" placeholder=" ">
            <label>token 总额度</label>
          </div>
          <p class="ff-hint">0 = 不限量；用完自动回落到原等级。例：1000000</p>
          <div class="ff" style="margin-top:12px;">
            <select id="ugrant-mode">${modeOpts}</select>
            <label>扣费模式</label>
          </div>
          <p class="hint" style="margin:6px 0 0;">半价 = 按模型原价的 50% 结算（峰谷各按其时段单价）；等级折扣与它取较低者。</p>
        </div>

        <div class="usec">
          <label style="margin-top:0;">有效期</label>
          <div class="ff" style="max-width:180px;">
            <input type="number" id="ugrant-days" min="0" max="3650"
              value="${d.default_expire_days || 7}" placeholder=" ">
            <label>有效天数</label>
          </div>
          <p class="ff-hint">天后到期（0 = 永不过期）</p>
        </div>

        <div class="usec">
          <label style="margin-top:0;">密钥消耗明细
            <span class="fld-tip">哪把密钥在花这份额度</span></label>
          <div id="ugrant-usage" class="muted" style="font-size:13px;">加载中…</div>
        </div>

        <div class="modal-actions" style="flex-wrap:wrap;gap:8px;">
          ${g.exists ? '<button type="button" class="btn ghost sm" id="ugrant-reset">清零已用</button>' : ''}
          ${g.exists ? '<button type="button" class="btn danger sm" id="ugrant-del">收回额度</button>' : ''}
          <button type="button" class="btn ghost" data-close>取消</button>
          <button type="button" class="btn primary" id="ugrant-save">保存</button>
        </div>
      </div>`);

    // ---- 保存 ----
    document.getElementById('ugrant-save').addEventListener('click', async () => {
      // 只收集「未禁用」的勾选项：禁用的（本来就有）不算额外档位，
      // 否则会把用户原有权限写进额外额度，导致额度用尽后也回不去
      // value 本身就是位值（1/2/4/8/16），直接按位或
      const mask = Array.prototype.slice
        .call(document.querySelectorAll('#ugrant-tiers input[type=checkbox]'))
        .filter(c => c.checked && !c.disabled)
        .reduce((m, c) => m | (+c.value), 0);
      if (!mask) {
        App.flash('请至少勾选一个「额外」档位（本来就有权限的档位不用勾）', true);
        return;
      }
      const body = {
        id: +u.id,
        tier_mask: mask,
        token_limit: +document.getElementById('ugrant-limit').value || 0,
        deduct_mode: +document.getElementById('ugrant-mode').value,
        expire_days: +document.getElementById('ugrant-days').value || 0,
      };
      try {
        await Api.call('/api/admin.php?route=user_grant_save', {
          method: 'POST', body, csrf: true,
        });
        App.flash('额外额度已保存');
        close(); onChanged();
      } catch (e) { apiErr(e); }
    });

    // ---- 清零已用 ----
    const resetBtn = document.getElementById('ugrant-reset');
    if (resetBtn) {
      resetBtn.addEventListener('click', async () => {
        if (!confirm('把已用 token 清零（额度重新给满）？')) return;
        try {
          await Api.call('/api/admin.php?route=user_grant_reset', {
            method: 'POST', body: { id: +u.id }, csrf: true,
          });
          App.flash('已清零');
          close(); onChanged();
        } catch (e) { apiErr(e); }
      });
    }

    // ---- 收回额度 ----
    const delBtn = document.getElementById('ugrant-del');
    if (delBtn) {
      delBtn.addEventListener('click', async () => {
        if (!confirm('彻底收回该用户的额外额度？此操作立即生效，该用户会回到原等级档位。')) return;
        try {
          await Api.call('/api/admin.php?route=user_grant_del', {
            method: 'POST', body: { id: +u.id }, csrf: true,
          });
          App.flash('已收回');
          close(); onChanged();
        } catch (e) { apiErr(e); }
      });
    }

    // ---- 消耗明细（异步加载，不阻塞弹窗打开）----
    // 同 open() 的理由：只对「接口失败」兜底，渲染异常照常抛出给调试面板，
    // 否则明细表格渲染出错时用户只看到「明细加载失败」，真实原因被掩盖。
    let usage = null;
    try {
      usage = await Api.call('/api/admin.php?route=user_grant_usage', {
        method: 'POST', body: { id: +u.id }, csrf: true,
      });
    } catch (e) {
      const el0 = document.getElementById('ugrant-usage');
      if (el0) el0.innerHTML = '<span class="muted">明细加载失败（不影响额度配置）</span>';
      return;
    }
    {
      const list = (usage && usage.usage) || [];
      const el = document.getElementById('ugrant-usage');
      if (!el) return;
      if (!list.length) {
        el.innerHTML = '<span class="muted">近 30 天没有消费记录</span>';
        return;
      }
      el.innerHTML = '<table style="width:100%;font-size:13px;">'
        + '<tr><th style="text-align:left;">密钥</th><th>请求</th><th>token</th><th>金额</th></tr>'
        + list.map(r => `<tr>
            <td style="text-align:left;">${T(r.key_name || ('#' + r.key_id))}</td>
            <td style="text-align:right;">${+r.req_n || 0}</td>
            <td style="text-align:right;">${T(num(r.tokens))}</td>
            <td style="text-align:right;">¥${(+r.cost || 0).toFixed(4)}</td>
          </tr>`).join('')
        + '</table>';
    }
  }

  return { open };
})();
