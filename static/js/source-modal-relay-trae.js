/* ============================================================
   API聚合网站 · API源弹窗「反代接口」面板 · Trae 协议
    职责：用户最关心的一步——「上传文件自动解析出凭据」：
      1) 选桌面端 storage.json（或已导出的 credential.json / models.json
         同目录文件），前端 FormData 上传 → trae_cred_parse 由服务端解密
         dGMF 信封并归一成最小凭据 JSON → 自动写进共享凭据框；
      2) 也支持把文件内容直接粘进文本框解析；
      3) 「获取模型列表」用凭据做只读探测，写回主弹窗模型列表；
      4) 凭据就绪后自动显示剩余积分（不等用户点「查询积分」）。
    说明：Trae token 是 JWT 且官方不自动续期，过期需重新登录并重新上传。
    安全：不回显 token 原文（只显示账号/用户ID/过期时间），文件不落盘。
    依赖：RelayTraeView（标记）、RelayTraeCredits（积分展示）、
          RelayTraeOps（操作区）、寄生面板 SourceRelayPanel、Api.getCsrf。
   拆分（2026-12-07，原文件 259 行超死线，按职责拆）：
     · source-modal-relay-trae-cred.js   —— 凭据上传/粘贴解析 + 同账号覆盖
     · source-modal-relay-trae-models.js —— 模型列表（含档位）导入与诊断提示
     两份都必须在**本文件之前**加载（bind 里直接实例化它们）。
    ============================================================ */
'use strict';

const RelayTrae = (() => {
  const topHtml = () => (window.RelayTraePaths || '') + RelayTraeView.topHtml();
  const opsHtml = () => RelayTraeView.opsHtml();

  /**
   * @param {object} c
   * @param {Function} c.call         (route, body) => Promise
   * @param {Function} c.currentCred  () => 凭据框内容
   * @param {object}   c.ctx          面板上下文（onModels）
   * @param {Function} c.setCredential (json, tip) => void
   * @param {string}   c.apiBase      后台 API 基址
   */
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
          // 先尝试「按 userId 覆盖同名账号」（2026-11-25 需求）
          //
          // 场景：账号 token 过期后重新扫码，如果每次都新增一行，同一个
          // 账号会在列表里堆出多行且旧行全是失效凭据，反而更难管理。
          // 所以先按凭据里的 userId 找到已有行，直接替换其凭据与备注。
          //
          // 只在 userId 能解析且确实匹配上时覆盖；匹配不到才走新增。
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
