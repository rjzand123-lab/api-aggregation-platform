/* API源弹窗「反代接口」面板 · Trae 协议：上传/粘贴凭据解析、模型列表导入、积分自动展示。
   不回显 token 原文（只显示账号/用户ID/过期时间），文件不落盘；token 是 JWT，过期需重新登录。
   依赖 RelayTraeView、RelayTraeCredits、RelayTraeOps、SourceRelayPanel。
   拆分：source-modal-relay-trae-cred.js（凭据解析）、source-modal-relay-trae-models.js（模型导入），
   两份都必须在本文件之前加载（bind 里直接实例化）。 */
'use strict';

const RelayTrae = (() => {
  const topHtml = src => (window.RelayTraePaths || '') + RelayTraeView.topHtml(src);
  const opsHtml = () => RelayTraeView.opsHtml();

  /** @param {object} c { call, currentCred, ctx, setCredential, apiBase } */
  function bind(c) {
    const { call, currentCred, ctx, setCredential, apiBase } = c;
    const tipEl = () => document.getElementById('relay-trae-tip');
    const showTip = t => { const el = tipEl(); if (el) { el.style.display = 'block'; el.textContent = t; } };
    // 积分默认显示：打开已有账号面板或刚解析出新凭据都自动查一次
    const credits = typeof RelayTraeCredits !== 'undefined'
      ? RelayTraeCredits.create({ call, currentCred }) : null;
    const showCredits = () => { if (credits) credits.show(); };

    // 凭据解析与模型列表导入按职责拆到独立文件：这里只注入依赖并取回事件处理函数，
    // 依赖注入方式与 RelayTraeOps 一致（不在加载阶段读全局）。
    const cred = RelayTraeCred.create({ call, currentCred, apiBase, setCredential, showTip, showCredits });
    const models = RelayTraeModels.create({ currentCred, ctx, apiBase, showTip });
    const { parseFile, parsePaste } = cred;
    const { importModels } = models;
    // 扫码回调要按 userId 覆盖同账号行，取的是凭据分片里的两个纯工具函数
    const traeUserIdOf = RelayTraeCred.userIdOf;
    const overwriteByUserId = RelayTraeCred.overwriteByUserId;

    document.getElementById('relay-trae-parse')?.addEventListener('click', parseFile);
    document.getElementById('relay-trae-paste')?.addEventListener('click', parsePaste);
    document.getElementById('relay-trae-models-import')?.addEventListener('click', importModels);

    // 扫码登录：由后端生成授权链接与设备身份，前端只负责展示与轮询。
    //
    // sourceId 在 ctx 里是个函数（见 SourceModalRelayInline 的 sourceId），
    // 新增渠道时为 0——此时不绑定源，仅用于「先登录、后保存」。
    document.getElementById('relay-trae-login')?.addEventListener('click', () => {
      if (typeof RelayTraeLogin === 'undefined') {
        // 明确点出是哪个文件没加载：这类失败发生在浏览器加载 <script> 阶段，
        // 前端代码根本捕获不到（只能在 F12 Console 看到一行 Failed to load
        // resource），只写「模块未加载」会让人无从下手——实测踩过：
        // 新文件权限是 600、服务以 www 运行读不到，返回 403，排查花了很久。
        App.flash('扫码登录模块未加载：source-modal-relay-trae-login.js 加载失败'
          + '（检查文件权限是否为 644、以及后台「调试日志」里的 403 记录）', true);
        return;
      }
      const sid = (typeof ctx.sourceId === 'function') ? ctx.sourceId() : 0;
      RelayTraeLogin.open({
        call,
        sourceId: sid,
        onCredential: (json, note) => {
          // 先按 userId 覆盖同名账号（2026-11-25）：重扫码时替换旧凭据而非堆行；
          // 只在 userId 能解析且匹配上时覆盖，匹配不到才走新增。
          const uid = traeUserIdOf(json);
          if (uid && overwriteByUserId(uid, json, note)) {
            setCredential(json, 'Trae 扫码成功，已覆盖同一账号的旧凭据，请点弹窗底部「保存」', note);
            showTip('已覆盖账号 ' + uid + ' 的旧凭据（原凭据已失效，被替换）');
          } else {
            setCredential(json, 'Trae 扫码登录成功，请点弹窗底部「保存」', note);
          }
          showCredits();
        },
        onError: msg => showTip(msg),
      });
    });

    /** 需要凭据的操作统一前置检查 */
    const billTip = () => document.getElementById('relay-trae-bill-tip');
    const showBill = t => { const el = billTip(); if (el) { el.style.display = 'block'; el.textContent = t; } };
    const needCred = () => {
      const cred = currentCred();
      if (!cred) { App.flash('请先上传并解析 Trae 凭据', true); return null; }
      return cred;
    };

    // 积分/签到/倍率/模型列表四个操作拆到 RelayTraeOps
    RelayTraeOps.bind({ call, currentCred, ctx, needCred, showTip, showBill });

    // 延迟一拍：主弹窗在 bind 之后才把已保存凭据回填进文本框（见 SourceRelayPanel.bind）
    setTimeout(() => { if (currentCred()) showCredits(); }, 0);
  }

  return { topHtml, opsHtml, bind };
})();
