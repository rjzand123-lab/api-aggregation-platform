/* ============================================================
   API聚合网站 · 反代凭据行「查积分」按钮交互
   ------------------------------------------------------------
   本文件从 source-modal-account-info.js 拆出，原文件超 200 行硬上限。
   拆法（片段模块 + 主模块编排）：本文件只管「点每行『查积分』→ 发请求 →
   把结果写回行」，DOM 渲染交给 sync 模块、文案交给 credit 模块。

   为什么单独一个文件：这一块是「点了没反应」类 bug 的高发区
   （见 bindCreditButtons 的历史缺陷注释），单独成文件便于对照排查。
   依赖：App.flash、SourceAccountInfoSync.refresh、SourceAccountInfoCredit
   ============================================================ */
'use strict';

const SourceAccountInfoFetch = (() => {
  // 每行「查积分」按钮的调用上下文（由反代面板注入；普通源没有这个按钮）
  let creditCtx = null;

  // 当前弹窗的源 id（0 = 新增、尚未保存）。由 mount 注入，
  // 因为弹窗 DOM 里没有承载源 id 的隐藏字段。
  let currentSrcId = 0;

  /** 当前弹窗正在编辑的源 id（新源为 0） */
  function currentSourceId() { return currentSrcId; }

  /** 设置当前源 id（主模块 mount 时调用） */
  function setSourceId(id) { currentSrcId = Number(id) > 0 ? Number(id) : 0; }

  /**
   * 绑定每行「查积分」按钮。
   *
   * 用事件委托绑在列表容器上：凭据行会被反复增删（扫码登录会追加行、
   * 删除按钮会移除行），逐行绑监听会在新行上失效。
   *
   * **历史缺陷（2026-11-23 修复）**：本函数写好了但**全项目从未被调用**，
   * 于是每行「查积分」按钮点了完全没反应（既不发请求也不报错）——
   * 用户看到的就是「点了没反应，不知道为什么」。
   * 现在由 mount() 自动调用，协议变更时由 setRoute() 更新路由，
   * 不再依赖调用方记得手动接线。
   *
   * @param {Function} call    (route, body) => Promise
   * @param {string}   route   积分路由（如 relay_credits_refresh）；空串表示当前协议不支持
   */
  function bindCreditButtons(call, route) {
    creditCtx = { call, route };
    const list = document.getElementById('skey-list');
    if (!list || list.dataset.creditBound === '1') return;
    list.dataset.creditBound = '1';
    list.addEventListener('click', async ev => {
      const btn = ev.target && ev.target.closest ? ev.target.closest('[data-credit-btn]') : null;
      if (!btn) return;
      ev.preventDefault();
      if (!creditCtx || !creditCtx.route) {
        // 说清「为什么没有」而不是只说不支持：上游没开放余额接口是渠道限制，
        // 不是本站配置问题，管理员据此才不会反复去改配置。
        App.flash('该渠道的上游没有提供积分查询接口（当前仅 Trae / WorkBuddy / Qoder 支持）', true);
        return;
      }
      const row = btn.closest('.skey-row');
      const r = await fetchCreditsForRow(row, creditCtx.call, creditCtx.route);
      if (!r.ok && r.msg) App.flash('查询失败：' + r.msg, true);
    });
  }

  /** 切换协议时更新积分路由（按钮已在 mount 时绑好，这里只改路由） */
  function setCreditRoute(call, route) {
    creditCtx = { call, route };
  }

  /**
   * 查询单行账号的积分并就地刷新（点该行「查积分」按钮时调用）。
   *
   * 为什么按行查而不是整源查一次：反代源可以是多个账号共存（一行一个号），
   * 每个号的余额互不相同。整源查一次只能拿到"第一个可用密钥"的结果，
   * 写到行上就是错的号配错的数。这里用该行自己的凭据查，结果也只写回该行。
   *
   * @param {Element} row    .skey-row
   * @param {Function} call  (route, body) => Promise
   * @param {string} route   协议对应的积分路由（如 wb_credits）
   * @returns {Promise<{ok:boolean,msg?:string}>}
   */
  async function fetchCreditsForRow(row, call, route) {
    if (!row) return { ok: false, msg: '行不存在' };
    const input = row.querySelector('.skey-val');
    const cred = input ? input.value.trim() : '';
    if (!cred) return { ok: false, msg: '该行还没有凭据' };
    const btn = row.querySelector('[data-credit-btn]');
    const old = btn ? btn.textContent : '';
    if (btn) { btn.disabled = true; btn.textContent = '查询中…'; }
    try {
      // 请求体两种形态都要兼容（2026-11-23）：
      //   relay_credits_refresh → { source_id, account_key }（服务端自己查库定位账号）
      //   wb_credits / trae_credits → { credential, source_id }（内联凭据）
      //
      // 统一路由优先：它按 account_key 精确定位，多账号渠道不会张冠李戴
      // （内联凭据方式在「同一行凭据未保存」时才用）。
      const sid = currentSourceId();
      const accountKey = row.dataset.accountKey || '';
      const useUnified = route === 'relay_credits_refresh';
      const body = useUnified
        ? { source_id: sid, account_key: accountKey }
        : { credential: cred, source_id: sid };
      if (useUnified && (!sid || !accountKey)) {
        // 未保存的源 / 新加未保存的账号：服务端定位不到，明确告知而不是静默失败
        return { ok: false, msg: sid ? '该账号尚未保存，请先保存渠道再查询积分' : '请先保存该渠道，再查询积分' };
      }
      const r = await call(route, body);
      // 三种返回结构都要认（2026-11-23 需求第 1 条：查积分看不到套餐）：
      //   wb_credits              → { total, accounts:[{name,remain,capacity,end_time}] }
      //   relay_credits_refresh   → { remain, total, consumed, ratio, packages:[...] }
      //   trae/qoder 旧路由        → { total, remain, consumed, ratio }（扁平，无明细）
      // 原来只读 r.accounts，于是统一路由返回的 packages 被整段丢弃，
      // 弹窗里「查积分」永远只有一个合计数字——看起来就像不支持套餐。
      const accounts = Array.isArray(r.accounts) ? r.accounts
        : (Array.isArray(r.packages) ? r.packages : []);
      let remain = r.remain;
      let totalCap = (r.total !== undefined && r.total !== null && r.total !== '') ? r.total : null;
      if (accounts.length) {
        // 后端（workbuddy 分支）已按套餐逐个 clamp 后求和，直接用它当剩余；
        // 总额 = 各套餐容量之和（任一缺容量时保持后端给的 null，不编造）
        const capSum = accounts.reduce((s, a) => s + (Number(a.capacity) || 0), 0);
        if (capSum > 0) totalCap = capSum;
        if (remain === undefined || remain === null || remain === '') remain = r.total;
      } else if (remain === undefined || remain === null || remain === '') {
        remain = r.total;
      }
      row.__credit = {
        remain,
        total: totalCap,
        packages: accounts,
      };
      // 后端回传的 account_key 写回行，后续一键查询/刷新能精确定位该账号
      if (r.account_key) row.dataset.accountKey = String(r.account_key);
      SourceAccountInfoSync.refresh();
      return { ok: true, data: r };
    } catch (e) {
      row.__credit = { error: e.message || '查询失败' };
      SourceAccountInfoSync.refresh();
      return { ok: false, msg: e.message };
    } finally {
      if (btn) { btn.disabled = false; btn.textContent = old; }
    }
  }

  return {
    bindCreditButtons, setCreditRoute, fetchCreditsForRow,
    currentSourceId, setSourceId,
  };
})();
