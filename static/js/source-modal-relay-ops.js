/* 反代面板操作区矩阵：create() 编排 login/probe/automation/media，定时器统一托管。 */
'use strict';

const RelayOps = (() => {

  /** 无操作区主体的占位实现（device/key/creds/doubao 共用，返回空串） */
  const emptyOps = () => '';

  /** @param c {call, currentCred, ctx, setCredential} */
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

    /** WorkBuddy 付费能力弹窗（生图/生视频/搜索），懒创建避免加载期依赖 */
    const wbMedia = () => (typeof RelayWbMedia !== 'undefined' ? RelayWbMedia.create({ call, currentCred }) : null);
    const openDraw = () => { const m = wbMedia(); if (m) m.open('draw'); };
    const openVideo = () => { const m = wbMedia(); if (m) m.open('video'); };
    const openSearch = () => { const m = wbMedia(); if (m) m.open('search'); };

    /** 属性值转义：账号备注来自用户输入，不能直接拼进 HTML 属性 */
    function escAttr(s) {
      return String(s).replace(/[&<>"']/g, ch => ({
        '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;',
      })[ch]);
    }

    // bindDevice 已移除（2026-11-23，需求第 10 条）：
    // 设备身份改到「账号凭据」区每一行自己的按钮上（SourceAccountDevice），
    // 不再需要在面板底部先选账号再点按钮。
    return { login, stopPoll, fetchModels, probe, bindAutomation, openDraw, openVideo, openSearch };
  }

  return { create, emptyOps };
})();
