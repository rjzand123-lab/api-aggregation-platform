/* ============================================================
   API 源 / 反代渠道 编辑弹窗 · 账号行「测试」按钮
   ------------------------------------------------------------
   职责：点某行账号的「测试」→ 用**该行自己的凭据**真实发一次最小对话
         → 把结果（成功/失败都算）写回该行。

   与「查积分」的区别（这是本按钮存在的理由）：
     查积分只读余额；余额有剩 ≠ 能产出内容。账号被上游风控、token 半失效、
     appId 不配套时，读接口照样返回 200，只有真跑一次对话才暴露。

   与服务端的关系（2026-11-26 重做）：
     服务端已把「测试」收敛到与线上**同一条**转发管线（app.TestSourceKey →
     attempt → sendAndRepair）。前端只需如实传三样东西：
       ① 该行凭据（未保存的新行直接读输入框）
       ② 要测的模型（**固定**取该渠道第一个启用模型，不再随机）
       ③ 弹窗当前配置（未保存时服务端拿它拼内存态源，否则改了 base_url 测不出来）

   为什么模型不能随机（旧实现的 bug）：
     同一账号连点两次测试会用不同模型，结论自然不一致；管理员会以为
     「这个账号时好时坏」。测试的语义是「这一行能不能用」，
     必须固定一个模型才有可比性。

   依赖：App.flash、App.esc；由两个弹窗的挂载点接线
   ============================================================ */
'use strict';

const SourceAccountTest = (() => {
  let ctx = {
    call: null,
    models: [],
    route: 'trae_test_account',
    protocol: '',
    collect: null,   // () => 弹窗当前配置（未保存时上传）
    sourceId: 0,
  };

  /**
   * 挑一个模型：固定取第一个「启用」的模型
   *
   * 不随机的原因见文件头。on 为 undefined 视为启用
   * （普通源的模型数组可能没有勾选字段）。
   */
  function pickModel(models) {
    const list = (Array.isArray(models) ? models : [])
      .map(m => (typeof m === 'string' ? { id: m } : m))
      .filter(m => m && m.id && (m.on === undefined || m.on));
    if (!list.length) return '';
    return list[0].id;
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

  /** 该行凭据（未保存也能测：直接读输入框里的值） */
  function rowCredential(row) {
    const input = row.querySelector('.skey-val');
    return input ? input.value.trim() : '';
  }

  /**
   * 结果写到行内专属结果位
   *
   * 必须插在 .skey-meta 里（反代）或 .skey-row 尾部（普通源）——
   * 旧实现直接 appendChild 到 .skey-row，而该行是 4 列 grid，
   * 追加的元素会掉到第 3 行第 1 列，视觉上像「结果没显示」。
   */
  function writeOut(row, d) {
    let out = row.querySelector('[data-test-out]');
    if (!out) {
      out = document.createElement('span');
      out.className = 'skey-test-out';
      out.setAttribute('data-test-out', '');
      out.style.cssText = 'font-size:12px;margin-left:6px;';
      // 反代行有 .skey-meta（第二行的 flex 容器），结果放那里才不会挤坏栅格
      const meta = row.querySelector('.skey-meta');
      (meta || row).appendChild(out);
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
      // 两种弹窗的请求体不同：
      //   反代 → { credential, model, protocol, source_id, source? }
      //   普通源 → { key, model, source_id, key_id?, source? }
      // source 为弹窗当前配置：未保存的新行靠它才能测（见服务端 testSourceRecord）
      const extra = (typeof ctx.collect === 'function') ? (ctx.collect() || null) : null;
      const body = ctx.route === 'source_key_test'
        ? {
            key: cred, model,
            source_id: ctx.sourceId || 0,
            // key_id：日志要记到具体哪把密钥（未保存的新行为 0）
            key_id: +(row.dataset.keyId || 0),
            source: extra,
          }
        : {
            credential: cred, model,
            protocol: ctx.protocol || '',
            source_id: ctx.sourceId || 0,
            source: extra,
          };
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
   * @param {Function} call    (route, body) => Promise
   * @param {Array}    models  模型状态数组（勾选状态在 m.on）
   * @param {object}   [opt]   { route, sourceId, protocol, collect }
   */
  function bind(call, models, opt) {
    const o = opt || {};
    ctx = {
      call,
      models: Array.isArray(models) ? models : [],
      route: o.route || 'trae_test_account',
      protocol: o.protocol || '',
      collect: o.collect || null,
      sourceId: o.sourceId || 0,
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
