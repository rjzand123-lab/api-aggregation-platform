/* ============================================================
   API聚合网站 · API源弹窗「反代接口」操作区（积分/模型/档位）
   从 source-modal-relay.js 抽出（该文件曾超 200 行规则）。
   这些操作都围绕「一次上游调用」，与登录流程（拿凭据）职责不同，故分开。
   依赖：window.RelayOps.create(ctx)，ctx 由 relay 面板注入

   拆分（2026-11-25）：原文件 233 行，超 200 行硬上限，按职责切成 3 个片段模块，
   本文件只保留 create() 编排与共享的轮询定时器，对外接口
   （login / stopPoll / fetchModels / probe / bindAutomation）完全不变：
     source-modal-relay-ops-login.js       登录轮询
     source-modal-relay-ops-probe.js       获取模型 / 实测思考档位
     source-modal-relay-ops-automation.js  自动化设置（积分间隔 / 签到模式）
   ============================================================ */
'use strict';

const RelayOps = (() => {

  /**
   * 「本主体没有操作区」的占位实现。
   *
   * 反代面板统一由 SourceRelayProto 拼成「顶部控件 + 操作区」两段，
   * 但设备码 / 纯 Key / 凭据 JSON / 豆包 Cookie 这四种主体根本没有操作区，
   * 于是四个模块各自写了一份 `opsHtml = () => ''`（2026-12-07 重复代码自查）。
   * 收成一份后，「返回空串」这个约定只有一处定义，新增主体直接引用即可。
   */
  const emptyOps = () => '';

  /**
   * @param {object} c
   * @param {Function} c.call        (route, body) => Promise
   * @param {Function} c.currentCred () => string
   * @param {object}   c.ctx         面板上下文（onModels / firstEnabledModel）
   */
  function create(c) {
    // 解构出宿面板提供的三个依赖，下面的函数体沿用这些名字，保持可读
    const { call, currentCred, ctx, setCredential } = c;

    // 登录轮询定时器随操作区生命周期管理（切走 Tab 时由 detach 调 stopPoll 停掉）
    let timer = null;
    const stopPoll = () => { if (timer) { clearInterval(timer); timer = null; } };
    /** 启动轮询并把定时器交给本模块托管（登录片段不自己持有 timer） */
    const startPoll = (fn, ms) => { stopPoll(); timer = setInterval(fn, ms); };

    /** 需要凭据的操作（积分/签到/档位）统一前置检查 */
    const needCred = () => {
      const cred = currentCred();
      if (!cred) { App.flash('请先登录获取凭据，或手动粘贴凭据 JSON', true); return null; }
      return cred;
    };

    /** 登录：拿授权链接并开始轮询（见 source-modal-relay-ops-login.js） */
    const login = () => RelayOpsLogin.login({ call, setCredential, stopPoll, startPoll });

    /** 从 API 获取模型（带倍率/视觉/工具能力），交给主面板渲染 */
    const fetchModels = () => RelayOpsProbe.fetchModels({ call, needCred, ctx });

    /** 实测某模型支持的思考档位 */
    const probe = () => RelayOpsProbe.probe({ call, needCred, ctx });

    /** 自动化设置：积分刷新间隔 + 签到模式 */
    const bindAutomation = () => RelayOpsAutomation.bindAutomation({ call, ctx });

    /** 属性值转义：账号备注来自用户输入，不能直接拼进 HTML 属性 */
    function escAttr(s) {
      return String(s).replace(/[&<>"']/g, ch => ({
        '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;',
      })[ch]);
    }

    // bindDevice 已移除（2026-11-23，需求第 10 条）：
    // 设备身份改到「账号凭据」区每一行自己的按钮上（SourceAccountDevice），
    // 不再需要在面板底部先选账号再点按钮。
    return { login, stopPoll, fetchModels, probe, bindAutomation };
  }

  return { create, emptyOps };
})();
