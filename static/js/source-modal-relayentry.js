/* ============================================================
   管理后台 · 「反代渠道」编辑弹窗（admin/sources.html 的「反代渠道」TAB）
   （2026-12-07 渠道合并：反代渠道页并入 API源 页）
   职责：只管反代渠道的新增与编辑——选协议、登录/上传拿凭据、管理多账号、
         配模型与倍率、渠道级高级选项。
         完全不含普通源的字段（上游完整 URL / 限流码 / 走代理 / 模型映射等
         反代用不到的东西），也不再有「普通接口 / 反代接口」Tab。

   为什么独立（2026-11-22 拆分）：原来与普通源共用 SourceModal，
     用 relayOnly 开关在同一套 DOM 里隐藏普通面板。副作用是：
       · 反代页必须把普通面板的 required 控件 disabled 掉，否则它们
         display:none 后浏览器无法聚焦提示，原生校验静默拦住 submit
         （历史 bug：授权成功后点保存没反应）
       · 反代页要依赖「隐藏面板里的 name/base_url 输入框」来承载名称与 URL，
         协议切换时还得反向写入那些看不见的控件
     现在反代弹窗自己就是完整表单，名称/URL/凭据都在明面上，无隐藏依赖。

   保留的复用（都是无状态纯 UI）：source-modal-models（模型区）、
   source-modal-relay-*（协议面板）、source-modal-account-*（账号身份/签到）。

   依赖（加载顺序敏感，见 yqapi/sources.html）：
         common.js、api.js、admin-common.js、source-modal-relay.js、
         source-modal-relay-*.js、source-modal-account-*.js、source-modal-models.js、
         source-modal-relayentry-frag1/2/3.js（表单分节）、
         source-modal-relayentry-row.js（账号行渲染）
   ============================================================ */
'use strict';

const SourceModalRelayEntry = (() => {

  function buildHtml(p) {
    const { src, isEdit, rowHtml } = p;
    const v = s => (s === undefined || s === null) ? '' : s;
    const sec = (n, title, desc, body) => `
      <section class="fsec">
        <div class="fsec-h">
          <span class="fsec-n">${n}</span>
          <div class="fsec-t"><b>${title}</b>${desc ? `<span>${desc}</span>` : ''}</div>
        </div>
        ${body}
      </section>`;

    return `
      <div class="modal modal-src">
        <button class="modal-close" data-close>×</button>
        <h3>${isEdit ? '编辑反代渠道' : '新增反代渠道'}</h3>
        <div class="modal-sub">借用官方客户端的登录态转发，只对本渠道的反代密钥开放；凭据加密入库、永不回显。</div>
        <form id="src-form">
${SourceModalRelayEntryFrag1.html({ src, isEdit, sec })}${SourceModalRelayEntryFrag2.html({ src, rowHtml, isEdit, sec })}${SourceModalRelayEntryFrag3.html({ src, sec })}${SourceModalRelayEntryFrag3.tail({ src })}
    `;
  }

  async function open(opts) {
    const src = opts.src || null;
    // 两级选择器已选定渠道时，新增弹窗直接锁定该渠道（编辑时以源自身协议为准）
    const presetProtocol = String(opts.protocol || '').trim();
    const isEdit = !!src;
    const onSaved = opts.onSaved;
    // 服务端接口前缀由调用方决定：管理端 /api/admin，用户端 /api/user
    //（用户端复用同一套渠道面板，归属由各接口内部按会话 uid 校验）。
    const apiBase = opts.apiBase || '/api/admin';

    // 列表只下发脱敏掩码；编辑弹窗需显示原始凭据，按源 id 单独取一次原文。
    let keyMap = {};
    if (isEdit && src.id) {
      try { keyMap = await App.revealSourceKeys(apiBase, src.id); }
      catch (e) { App.flash(e.message || '读取原始凭据失败', true); return; }
    }
    // 额度包显示偏好（渠道级）：必须在账号行渲染前初始化——
    // 账号行里的套餐明细由 SourceAccountInfo.sync 按该偏好过滤，
    // 晚一步就会先按默认值画一遍再闪一下（见 source-modal-credit-pkg.js）。
    if (typeof SourceModalCreditPkg !== 'undefined') SourceModalCreditPkg.init(src);

    const rows = (src?.keys && src.keys.length)
      ? src.keys.map(k => Object.assign({}, k, {
          key_value: (k.id && keyMap[String(k.id)] !== undefined) ? keyMap[String(k.id)] : k.key_value,
        }))
      : [{ id: 0, note: '', key_value: '', enabled: true }];
    const rowHtml = rows.map((k, i) => SourceModalRelayEntryRow.accountRowHtml(k, i)).join('');

    // 模型状态（纯数据变换，见 source-modal-relayentry-models.js）
    const models = SourceModalRelayEntryModels.build(src);


    const close = App.modal(buildHtml({ src, isEdit, rowHtml }), false);
    // 新版布局：左侧分节目录 + 右侧当前节（仅视觉壳，不改字段与绑定）
    if (typeof SourceModalShell !== 'undefined') SourceModalShell.enhance(close.root);

    // 提交接线必须最先绑定：任何后续子模块抛异常都不会影响保存主链路（否则表现为点保存无反应）
    SourceModalRelayEntrySubmit.bind({ src, models, apiBase, close, onSaved });

    // 以下子模块互不依赖，任一失败只降级它自己的功能，不连累保存。
    // 每个都单独 try：抛出时 console.error 留痕，方便对照排查。
    const guard = (name, fn) => {
      try {
        fn();
      } catch (e) {
        console.error('[source-modal-relayentry] 子模块 ' + name + ' 初始化失败：', e);
      }
    };

    // 账号行增删与子模块挂载（见 source-modal-relayentry-accounts.js）
    // models 一并传入：账号行的「测试」按钮要从中挑一个已勾选的模型
    guard('账号行', () => SourceModalRelayEntryAccounts.bind({ src, apiBase, models }));
    guard('账号导入导出', () => {
      if (typeof SourceModalRelayAccountIO !== 'undefined') SourceModalRelayAccountIO.bind({ src, apiBase });
    });

    // ---- 模型区（无状态渲染模块复用）----
    const modelPanel = (typeof SourceModels !== 'undefined')
      ? SourceModels.create({ models, apiBase, src, isAdmin: true, isEdit })
      : { renderModels() {}, mergeFromApi() {}, bind() {} };
    guard('模型区', () => { modelPanel.bind(); modelPanel.renderModels(); });

    // ---- 反代协议面板：直接挂载（本弹窗没有普通面板，不需要 Tab）----
    if (typeof SourceRelayPanel !== 'undefined') {
      guard('反代面板', () => SourceRelayPanel.mountInline({
        models, apiBase, src, rows, isEdit, presetProtocol,
        mergeModels: list => modelPanel.mergeFromApi(list),
      }));
    } else {
      console.error('[source-modal-relayentry] SourceRelayPanel 未加载，检查 source-modal-relay*.js');
      App.flash('反代面板未加载，请刷新页面（Ctrl+F5）后重试', true);
    }
  }

  return { open };
})();
