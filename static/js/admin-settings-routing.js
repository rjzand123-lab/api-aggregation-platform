/* ============================================================
   管理后台 · 系统设置 /「路由与模型 ID」卡片（admin-settings-routing.js）
   职责：渲染两个运行时开关 + 切换即保存（无需改数据库/重启）
   后端：GET  /api/admin?route=routing_settings  → { use_abilities, expose_bare }
         POST /api/admin?route=routing_set       → { message }（后端转写到 expose_bare_model_ids）
   用法：admin-settings-20261110.js 先 card(初始值) 拼进页面，再 mount(view) 绑定事件。
   依赖：common.js（App.esc / App.flash）、api.js（Api.call）、admin-common.js

   行数：237 行（200~240 宽容区，不拆）。原因：四个开关的说明文案占大头，
   文案与控件必须成对阅读；拆成两个文件会让「开关在哪、说明在哪」割裂。
   ============================================================ */
'use strict';

const AdminSettingsRouting = (() => {

  /** 当前对外模型 ID 形态的徽标，让「裸名 / 档位前缀」一眼可见 */
  const bareBadge = on => on
    ? '<span class="badge on" id="routing-bare-badge">当前：兼容裸名调用</span>'
    : '<span class="badge mid" id="routing-bare-badge">当前：档位前缀</span>';

  /**
   * 生成卡片 HTML
   * @param {{use_abilities:number, expose_bare:number}} r routing_settings 返回值
   *        （读取失败时由调用方给默认值 0 / 1；expose_bare 由后端转写到 expose_bare_model_ids）
   */
  function card(r) {
    const abilities = +r.use_abilities === 1;
    const bare = +r.expose_bare === 1;
    // 第14条：会话粘性 / 密钥独占的全局默认值（0/1）
    const affinity = +r.session_affinity === 1;
    const exclusive = +r.key_exclusive === 1;
    // 新后端始终返回 0/1；字段缺失（旧接口）时也按默认开启显示。
    const traeLight = +r.trae_prefer_light_effort !== 0;
    // dsh 会话头强制：缺省开（后端缺省 1）；旧接口无该字段时也按开启显示
    const dshEnforce = +r.dsh_session_enforce !== 0;
    // 自用模式（0/1）：缺失时按关闭处理，与后端缺省值一致
    const selfUse = +r.self_use_mode === 1;
    // 上下文付费闸门（2026-12-11）：免费固定 256K，付费默认 500K、可调至 1M
    const gatePaid = +r.ctx_gate_paid_tokens || 512000;
    const gateFree = +r.ctx_gate_free_tokens || 262144;
    const gateMax = +r.ctx_gate_paid_max || 1048576;
    const gateK = (n) => (n >= 1048576 && n % 1048576 === 0) ? (n / 1048576) + 'M' : (n % 1024 === 0 ? (n / 1024) + 'K' : String(n));
    return `
    <div class="card span-2" id="routing-card">
      <div style="display:flex;align-items:center;gap:10px;flex-wrap:wrap;">
        <b>路由与模型 ID</b>
        ${bareBadge(bare)}
      </div>
      <p class="set-desc">
        两个开关都是<b>运行时生效</b>的：切换即保存，不需要改数据库，也不用重启服务。
        开关后端行为与设置页其它项一致，仅管理员可改。
      </p>
      <div class="set-cols">
        <div>
          <label class="sw">
            <input type="checkbox" id="routing-abilities" ${abilities ? 'checked' : ''}>
            <span class="sw-track"><span class="sw-knob"></span></span>
            <span class="sw-label">路由用 abilities 索引</span>
          </label>
          <p class="sw-note">
            开启后选源走预建索引（上游多了更快）；关闭则回退逐源扫描（旧逻辑）。<br>
            索引在保存 API 源时自动重建。
          </p>
        </div>
        <div>
          <label class="sw">
            <input type="checkbox" id="routing-bare" ${bare ? 'checked' : ''}>
            <span class="sw-track"><span class="sw-knob"></span></span>
            <span class="sw-label">兼容裸模型名调用</span>
          </label>
          <p class="sw-note">
            /v1/models 的模型 ID <b>始终</b>按「模型命名模式」输出（档位前缀或族前缀）；<br>
            此开关只决定是否额外接受<b>裸模型名</b>调用，方便旧客户端过渡；关闭后只认列表里的完整 ID。
          </p>
        </div>
        <div>
          <label class="sw">
            <input type="checkbox" id="routing-affinity" ${affinity ? 'checked' : ''}>
            <span class="sw-track"><span class="sw-knob"></span></span>
            <span class="sw-label">会话粘性（默认值）</span>
          </label>
          <p class="sw-note">
            同一段对话始终用<b>同一把密钥</b>。<br>
            反代渠道的上游本来就不允许第三方转发，同一对话在多账号间来回切换是明显的风控特征。
            会话标识优先取 <span class="mono">X-Session-Id</span> 等请求头，取不到则用
            「system + 首条 user」的内容指纹兜底。<br>
            客户端不发会话头时（如 dsh 默认行为），可让用户在
            <span class="mono">接入指南</span>页复制一行命令安装小插件；命令与撤销方式见该页
            「会话粘性」一节。<br>
            渠道弹窗里可单独覆盖（跟随 / 开 / 关）。<b>默认关闭。</b>
          </p>
        </div>
        <div>
          <label class="sw">
            <input type="checkbox" id="routing-exclusive" ${exclusive ? 'checked' : ''}>
            <span class="sw-track"><span class="sw-knob"></span></span>
            <span class="sw-label">密钥独占（默认值）</span>
          </label>
          <p class="sw-note">
            某密钥正在处理请求时，其它请求<b>直接越过它</b>改用别的密钥。<br>
            目的是不把单个账号的每日额度瞬间打满（WorkBuddy 这类每日限额渠道尤其明显），
            也避免同一账号被并发请求打出异常流量特征。<br>
            渠道弹窗里可单独覆盖。<b>默认关闭</b>（普通源一把 key 就是一条通道，开了会降低并发）。
          </p>
        </div>
        <div>
          <label class="sw">
            <input type="checkbox" id="routing-trae-light" ${traeLight ? 'checked' : ''}>
            <span class="sw-track"><span class="sw-knob"></span></span>
            <span class="sw-label">Trae low 使用 light 低思考</span>
          </label>
          <p class="sw-note">
            开启后，客户端选择 low / minimal 时直接发送 <span class="mono">light</span>，
            不再因能力表只列出 high / extra_high 而被抬成 high。<br>
            已实测上游接受 light；复杂审查若嫌不够深入，关掉此开关即恢复原映射。
          </p>
        </div>
        <div>
          <label class="sw">
            <input type="checkbox" id="routing-dsh-session" ${dshEnforce ? 'checked' : ''}>
            <span class="sw-track"><span class="sw-knob"></span></span>
            <span class="sw-label">dsh 未带会话标识时拒绝</span>
          </label>
          <p class="sw-note">
            dsh 每个请求都带自己的标识，但默认不发会话编号，网关只能退回内容指纹，
            长对话里同一段对话会在多个账号间来回跳，是最容易被上游判成异常的特征。<br>
            <b>只对开启了会话粘性的渠道生效</b>（源级开关或全局默认）：粘性关闭的渠道本来就随机选号，拦了没意义。<br>
            开启时：认出来自 dsh 又没带会话编号，就直接报错并告诉用户怎么配；
            用户也可在密钥页单独勾选「接受随机分配账号」放行该密钥。<br>
            <b>大面积误拦时关掉这里即可全局放开</b>，但密钥里明确勾了「拒绝」的仍然会拦。
          </p>
        </div>
      </div>
    </div>

    <!-- 自用模式（2026-11-23）：把站点从「对外运营」切成「自用/小圈子」形态 -->
    <div class="card span-2" id="selfuse-card">
      <div style="display:flex;align-items:center;gap:10px;flex-wrap:wrap;">
        <b>自用模式</b>
        ${selfUseBadge(selfUse)}
      </div>
      <p class="set-desc">
        开启后本站整体切换为「自用」形态：<b>注册、余额、钱包、卡密、费率定价、等级</b>
        相关的页面与接口一律按「不存在」处理（直接访问返回 404，与访问一个从未存在过的
        路径完全相同），前端菜单同步隐藏。关闭后立即恢复原样，无需重启。
      </p>
      <label class="sw">
        <input type="checkbox" id="selfuse-toggle" ${selfUse ? 'checked' : ''}>
        <span class="sw-track"><span class="sw-knob"></span></span>
        <span class="sw-label">启用自用模式</span>
      </label>
      <p class="sw-note">
        开启时会同时关闭「开放注册」开关（自用场景没有对外注册的概念）。<br>
        关闭自用模式<b>不会</b>自动打开注册 —— 那是一个独立决定。
      </p>
    </div>

    <div class="card span-2" id="ctx-gate-card">
      <div style="display:flex;align-items:center;gap:10px;flex-wrap:wrap;">
        <b>上下文输入上限（分级闸门）</b>
      </div>
      <p class="set-desc">
        这是<b>本站自己设的保护上限</b>，不是模型本身的能力。目的是防止超长上下文把上游打爆——
        上游被撑爆时会直接报错，用户来问「为什么用不了」，而实际原因是他一次塞了太多内容。
      </p>
      <p class="set-desc">
        <b>免费档：${gateK(gateFree)}</b>（固定，不可调）。只持有免费额度的账号按这个上限走。
      </p>
      <label class="sw" style="margin-top:6px;">
        <span class="sw-label" style="min-width:auto;">付费档上限</span>
        <input type="number" id="ctx-gate-paid" class="inp" style="width:130px;"
               value="${gatePaid}" min="${512000}" max="${gateMax}" step="1024">
        <span class="sw-note" style="margin:0;">token（${gateK(gatePaid)}，可选 500K ~ 1M）</span>
      </label>
      <p class="sw-note">
        买过额度包、或选择按量付费的账号，按这个上限走。默认 500K。<br>
        <b>警告：</b>调到 1M 时可能<b>用不了</b>。上游对 1M 长度的上下文处理不稳定，会直接报错或超时——
        这是上游的问题，不是本站限制造成的。若你遇到「设了 1M 反而用不了」，请调回 500K。
      </p>
      <p class="sw-note">
        超限时本站会直接拒绝，并在回复里告诉用户当前多少、上限多少、怎么调整，
        不会静默截断他的对话历史。
      </p>
    </div>`;
  }

  /** 自用模式状态徽标 */
  function selfUseBadge(on) {
    return on
      ? '<span class="badge on" id="selfuse-badge">当前：自用模式</span>'
      : '<span class="badge mid" id="selfuse-badge">当前：公开运营</span>';
  }

  /**
   * 绑定开关事件（切换即保存）
   * @param {HTMLElement} view 设置页容器（#app-view）
   */
  function mount(view) {
    const abilities = view.querySelector('#routing-abilities');
    const bare = view.querySelector('#routing-bare');
    if (!abilities || !bare) { return; }

    /** 提交单个开关/数值：value 缺省读 el.checked（0/1），数字输入显式传值。 */
    const save = async (el, field, after, value) => {
      const on = value !== undefined ? value : (el.checked ? 1 : 0);
      el.disabled = true;                       // 防连点：请求期间禁用
      try {
        await Api.call('/api/admin?route=routing_set', {
          method: 'POST',
          body: { [field]: on },
          csrf: true,
        });
        after(on);
        App.flash('已保存');
      } catch (err) {
        if (value === undefined) el.checked = !el.checked;   // 开关失败拨回原状态
        else el.value = el.dataset.old || '';                // 数字输入失败恢复旧值
        AdminCommon.apiErr(err);
      } finally {
        el.disabled = false;
      }
    };

    // 索引开关：无附属 UI，仅切换自身状态
    abilities.addEventListener('change', () => save(abilities, 'use_abilities', () => {}));

    // 裸名开关：成功后同步卡片顶部徽标（裸名 / 档位前缀）
    bare.addEventListener('change', () => {
      const on = bare.checked ? 1 : 0;
      save(bare, 'expose_bare', () => {
        const badge = document.getElementById('routing-bare-badge');
        if (badge) { badge.outerHTML = bareBadge(on); }
      });
    });

    // 第14条：两个防风控开关（全局默认值，渠道可覆盖）
    const affinity = view.querySelector('#routing-affinity');
    const exclusive = view.querySelector('#routing-exclusive');
    if (affinity) affinity.addEventListener('change', () => save(affinity, 'key_session_affinity', () => {}));
    if (exclusive) exclusive.addEventListener('change', () => save(exclusive, 'key_exclusive', () => {}));
    const traeLightEl = view.querySelector('#routing-trae-light');
    if (traeLightEl) traeLightEl.addEventListener('change', () => save(traeLightEl, 'trae_prefer_light_effort', () => {}));
    // 上下文付费闸门：失焦时保存（数字输入不适合逐字符保存）
    const gateEl = view.querySelector('#ctx-gate-paid');
    if (gateEl) {
      gateEl.addEventListener('change', () => {
        const n = parseInt(gateEl.value, 10);
        if (!n || n < 512000 || n > 1048576) {
          alert('付费档上限必须在 500K ~ 1M 之间（512000 ~ 1048576 token）。');
          gateEl.value = gateEl.dataset.old || 512000;
          return;
        }
        gateEl.dataset.old = n;
        // 数字输入不是复选框：必须显式传值，否则 save 会读成 0（静默失效）。
        save(gateEl, 'ctx_gate_paid_tokens', () => {}, n);
      });
      gateEl.dataset.old = gateEl.value;
    }
    const dshSessionEl = view.querySelector('#routing-dsh-session');
    if (dshSessionEl) dshSessionEl.addEventListener('change', () => save(dshSessionEl, 'dsh_session_enforce', () => {}));

    // 自用模式：独立路由 self_use_set，切换即生效（无需重启）
    const selfUseEl = view.querySelector('#selfuse-toggle');
    if (selfUseEl) {
      selfUseEl.addEventListener('change', async () => {
        const on = selfUseEl.checked ? 1 : 0;
        selfUseEl.disabled = true;
        try {
          await Api.call('/api/admin?route=self_use_set', {
            method: 'POST', body: { self_use_mode: on }, csrf: true,
          });
          const badge = document.getElementById('selfuse-badge');
          if (badge) badge.outerHTML = selfUseBadge(on);
          App.flash(on ? '已开启自用模式' : '已关闭自用模式');
        } catch (err) {
          selfUseEl.checked = !selfUseEl.checked;   // 失败拨回原状态
          AdminCommon.apiErr(err);
        } finally {
          selfUseEl.disabled = false;
        }
      });
    }
  }

  return { card, mount };
})();
