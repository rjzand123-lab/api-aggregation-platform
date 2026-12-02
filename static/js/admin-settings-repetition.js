/* ============================================================
   管理后台 · 系统设置 /「复读熔断」卡片（admin-settings-repetition.js）
   职责：渲染四个复读检测参数 + 展示当前实际生效值。

   为什么补这张卡（2026-11-27）：需求「系统设置的功能好像并不完善」。
   后端 internal/httpsrv/adminrepetition.go 早就提供了 repetition_settings /
   repetition_set 两个路由（参数可运行时调整、改完立即生效），但前端
   **一个引用都没有**（`grep repetition static/js` 为空）——等于这套
   可调参数只能改库。这里把入口补上。

   后端：GET  /api/admin.php?route=repetition_settings
         → { items:[{key,value,default,min,max,label}], effective:{...} }
         POST /api/admin.php?route=repetition_set { rep_window, ... }（CSRF）

   **参数元信息全部来自后端**（items 里带 min/max/default/label），
   前端不硬编码——两处硬编码必然漂移，而后端才是判定合法性的地方。

   注意：节点引用在 mount 时缓存（弹窗打开后卡片不在 #app-view 子树内）。
   依赖：common.js（App.esc / App.flash）、api.js（Api.call）、admin-common.js
   ============================================================ */
'use strict';

const AdminSettingsRepetition = (() => {
  const T = App.esc;

  /**
   * 生成卡片 HTML
   * @param {{items:Array,effective:object}} d repetition_settings 返回值
   */
  function card(d) {
    const items = (d && d.items) || [];
    const eff = (d && d.effective) || {};
    const rows = items.map(it => `
      <div>
        <div class="ff">
          <input type="number" id="rep-${T(it.key)}" data-rep-key="${T(it.key)}"
                 data-default="${+it.default}"
                 min="${+it.min}" max="${+it.max}" step="1" value="${+it.value}">
          <label for="rep-${T(it.key)}">${T(it.label)}</label>
        </div>
        <p class="sw-note" style="display:block;margin:6px 0 0;line-height:1.7;">
          范围 ${+it.min} ~ ${+it.max}，默认 ${+it.default}。
        </p>
      </div>`).join('');

    return `
    <div class="card span-2" id="rep-card">
      <div style="display:flex;align-items:center;gap:10px;flex-wrap:wrap;">
        <b>复读熔断</b>
        <span class="badge mid" id="rep-eff-badge">
          生效：窗口 ${+eff.window || 0} / 单元 ${+eff.unit_min || 0}~${+eff.unit_max || 0} / 连续重复 ${+eff.trigger || 0} 字符
        </span>
      </div>
      <p class="set-desc">
        模型陷入「同一句话反复输出」时，网关会在滚动窗口里检测并主动中止，
        避免白烧上游额度。<b>改完立即生效</b>（下次流式请求即读新值），不需要重启。
      </p>
      <p class="set-desc">
        <b>正文与思维链各自独立判定</b>：两条通道任一命中都会中止本轮生成，
        并向客户端说明中止原因（正文 / 思考过程）。
      </p>
      <p class="set-desc">
        判据是「<b>连续重复了多少字符</b>」，不是「重复了几次」。<br>
        为什么换判据：按次数判定对短单元过于敏感——Markdown 表格分隔行
        <code>|---|---|</code>、分隔线、ASCII 边框在字符层面与真复读完全同构，
        会被误砍。改成数字符之后，这些合法结构（重复不到 100 字符）天然放行，
        而死循环（重复几百上千字符）照砍。
      </p>
      <p class="set-desc">
        调参取向：<b>小模型容易复读</b> → 阈值调低（如 150）更早截断；
        <b>输出超长重复结构的密钥</b>（压测数据、固定格式表格）→ 阈值调高（如 600）。
        注意窗口必须大于阈值，否则死循环累积不到阈值就被截断（后端会自动放大）。
      </p>
      <div style="display:grid;gap:14px;">${rows || '<p class="hint">后端未返回可调参数</p>'}</div>
      <div class="modal-actions" style="justify-content:flex-start;margin-top:14px;">
        <button type="button" class="btn primary" id="rep-save">保存熔断参数</button>
        <button type="button" class="btn ghost" id="rep-reset">恢复默认值</button>
      </div>
    </div>`;
  }

  /**
   * 绑定保存 / 恢复默认
   * @param {HTMLElement} view 设置页容器（#app-view）
   */
  function mount(view) {
    const cardEl = view.querySelector('#rep-card');
    if (!cardEl) return;
    const inputs = [...cardEl.querySelectorAll('[data-rep-key]')];
    const saveBtn = cardEl.querySelector('#rep-save');
    const resetBtn = cardEl.querySelector('#rep-reset');
    const badge = cardEl.querySelector('#rep-eff-badge');

    /** 保存当前所有输入值（按钮与「保存本组全部」共用） */
    const save = async () => {
      // 没有任何输入框说明后端没返回参数（读取失败或接口异常）：
      // 此时提交空 body 会「成功但什么都没改」，必须明确报错而不是静默通过。
      if (!inputs.length) throw new Error('未读取到可调参数，请刷新页面重试');
      const body = {};
      for (const el of inputs) {
        const n = parseInt(String(el.value).trim(), 10);
        if (!Number.isFinite(n)) throw new Error('参数必须填写整数');
        // 原生 min/max 属性不保证被检查（这里是按钮触发，不走表单校验）
        const min = +el.min;
        const max = +el.max;
        if (n < min || n > max) {
          throw new Error('取值需在 ' + min + ' ~ ' + max + ' 之间');
        }
        body[el.getAttribute('data-rep-key')] = n;
      }
      const d = await Api.call('/api/admin.php?route=repetition_set', {
        method: 'POST', body, csrf: true,
      });
      // 用后端回写的 effective 刷新徽标：后端会夹紧，界面必须反映真实生效值
      const eff = (d && d.effective) || {};
      if (badge && eff.window !== undefined) {
        badge.textContent = '生效：窗口 ' + eff.window + ' / 单元 ' + eff.unit_min +
          '~' + eff.unit_max + ' / 触发 ' + eff.trigger;
      }
      App.flash('已保存');
    };

    if (saveBtn) {
      saveBtn.addEventListener('click', async () => {
        saveBtn.disabled = true;
        try {
          await save();
        } catch (err) {
          App.flash(err && err.message ? err.message : '保存失败', true);
        } finally {
          saveBtn.disabled = false;
        }
      });
    }

    // 恢复默认：只填回输入框，仍需按保存才落库（避免误点立刻改变线上行为）
    if (resetBtn) {
      resetBtn.addEventListener('click', () => {
        inputs.forEach(el => {
          if (el.dataset.default) el.value = el.dataset.default;
        });
        App.flash('已填入默认值，按「保存熔断参数」后生效');
      });
    }

    // 「保存本组全部」（见 admin-settings-layout.js 的 settings-save 派发）
    cardEl.addEventListener('settings-save', e => {
      const p = save();
      if (e.detail && typeof e.detail.collect === 'function') e.detail.collect(p);
      e.stopPropagation();
    });
  }

  return { card, mount };
})();
