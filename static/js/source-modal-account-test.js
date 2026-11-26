/* ============================================================
   API 源 / 反代渠道 编辑弹窗 · 账号行「测试」按钮
   ------------------------------------------------------------
   职责：点某行账号的「测试」→ 用**该行自己的凭据**真实发一次最小对话
         → 把结果（成功/失败都算）写回该行。

   与「查积分」的区别（这是本按钮存在的理由）：
     查积分只读余额；余额有剩 ≠ 能产出内容。账号被上游风控、token 半失效、
     appId 不配套时，读接口照样返回 200，只有真跑一次对话才暴露。

   与渠道列表页的「测试」的区别：
     列表页那个是渠道级（整源连通性）；这里是**行级**，多账号渠道里
     每个账号各自测，互不影响。

   模型怎么选：优先用该行已勾选的模型（渠道 models 里勾选的那些），
   勾多个随机挑一个，勾一个就用它；拿不到勾选列表时退回渠道第一个模型。

   依赖：App.flash、App.esc；由 SourceAccountInfo.mount() 接线
   ============================================================ */
'use strict';

const SourceAccountTest = (() => {
  let ctx = { call: null, models: [], route: 'trae_test_account' };

  /** 从模型状态数组里挑一个：多个随机，单个直接用 */
  function pickModel(models) {
    const list = (Array.isArray(models) ? models : [])
      .map(m => (typeof m === 'string' ? { id: m } : m))
      // on 为 undefined 视为启用（普通源的模型数组可能没有勾选字段）
      .filter(m => m && m.id && (m.on === undefined || m.on));
    if (!list.length) return '';
    return list[Math.floor(Math.random() * list.length)].id;
  }
  /** 结果文案：成功说清模型/耗时/回复，失败说清原因 */
  function describe(r) {
    if (!r) return { text: '测试没有返回结果', bad: true };
    const model = r.model || '—';
    const ms = (r.ms === null || r.ms === undefined) ? '—' : r.ms + 'ms';
    if (r.ok) {
      const reply = (r.reply || '').trim();
      return {
        text: '✓ 可用 · ' + model + ' · ' + ms + (reply ? ' · 回复「' + reply + '」' : ''),
        bad: false
      };
    }
    let why = r.reason || '未知原因';
    if (r.error_code) why += '（code ' + r.error_code + '）';
    if (r.http && r.http !== 200) why += '（HTTP ' + r.http + '）';
    return { text: '✗ 不可用 · ' + model + ' · ' + ms + ' · ' + why, bad: true };
  }

  /** 该行凭据（未保存也能测：直接读输入框里的 JSON） */
  function rowCredential(row) {
    const input = row.querySelector('.skey-val');
    return input ? input.value.trim() : '';
  }

  /** 结果写到行内（没有结果位就临时插一个） */
  function writeOut(row, d) {
    let out = row.querySelector('[data-test-out]');
    if (!out) {
      out = document.createElement('span');
      out.className = 'skey-test-out';
      out.setAttribute('data-test-out', '');
      out.style.cssText = 'font-size:12px;margin-left:6px;';
      row.appendChild(out);
    }
    out.textContent = d.text;
    out.style.color = d.bad ? 'var(--danger, #e0685f)' : 'var(--ok, #4caf7d)';
  }

  /** 执行一次测试 */
  async function run(btn) {
    const row = btn.closest('.skey-row');
    if (!row) { App.flash('找不到该账号行', true); return; }
    const cred = rowCredential(row);
    if (!cred) { App.flash('该行还没有凭据：请先登录或粘贴凭据 JSON', true); return; }

    const model = pickModel(ctx.models);
    if (!model) {
      App.flash('该渠道没有可用模型：请先在「支持模型」里勾选至少一个', true);
      return;
    }

    const label = btn.textContent;
    btn.disabled = true;
    btn.textContent = '测试中…';
    writeOut(row, { text: '正在用 ' + model + ' 发起真实对话…', bad: false });
    try {
      // 两种弹窗的凭据形态不同，请求体随之不同：
      //   反代（Trae 等）→ { credential: <凭据 JSON>, model }
      //   普通源        → { key: <API Key 明文>, model }（服务端还需 source_id 定位 base_url）
      const body = ctx.route === 'source_key_test'
        ? { key: cred, model, source_id: ctx.sourceId || 0 }
        : { credential: cred, model };
      const r = await ctx.call(ctx.route, body);
      const d = describe(r);
      writeOut(row, d);
      App.flash(d.text, d.bad);
    } catch (e) {
      const d = { text: '✗ 测试失败 · ' + (e.message || e), bad: true };
      writeOut(row, d);
      App.flash(d.text, true);
    } finally {
      btn.disabled = false;
      btn.textContent = label;
    }
  }

  /**
   * 接线（事件委托绑在 #skey-list：账号行会被反复增删，逐行绑会失效）
   *
   * @param {Function} call   (route, body) => Promise
   * @param {Array}    models 模型状态数组（勾选状态在 m.on）
   * @param {object}   [opt]  { route: 'trae_test_account' | 'source_key_test', sourceId }
   */
  function bind(call, models, opt) {
    ctx = {
      call,
      models: Array.isArray(models) ? models : [],
      route: (opt && opt.route) || 'trae_test_account',
      sourceId: (opt && opt.sourceId) || 0,
    };
    const list = document.getElementById('skey-list');
    if (!list) {
      // 容器不在：说明调用发生在弹窗 DOM 就绪之前，按钮会点了没反应。
      // 打印出来便于定位（而不是静默失败）。
      console.warn('[SourceAccountTest] 找不到 #skey-list，测试按钮未接线');
      return;
    }
    if (list.dataset.testBound === '1') return;
    list.dataset.testBound = '1';
    list.addEventListener('click', ev => {
      const btn = ev.target && ev.target.closest ? ev.target.closest('[data-test-btn]') : null;
      if (!btn) return;
      ev.preventDefault();
      run(btn);
    });
    // 接线成功标记：按钮上挂 data-test-ready，方便在开发者工具里确认是否已生效
    list.querySelectorAll('[data-test-btn]').forEach(b => { b.dataset.testReady = '1'; });
  }

  /** 模型列表变化时更新（弹窗里勾选/取消勾选后不用重新绑事件） */
  function setModels(models) {
    ctx.models = Array.isArray(models) ? models : [];
  }

  return { bind, setModels, pickModel, describe, run };
})();
