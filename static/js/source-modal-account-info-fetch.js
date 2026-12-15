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
   * 绑定每行「查积分」按钮（事件委托，行会被增删；历史上本函数写了
   * 从未被调用导致点了没反应，现由 mount() 自动接线）。
   * @param {Function} call (route, body) => Promise; route 积分路由（空串=不支持）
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
   * 查询单行积分并就地刷新（按行查：多账号余额互不相同，整源查一次
   * 会把第一个账号的结果写到别的行上）。
   * @param row .skey-row; call (route,body)=>Promise; route 协议积分路由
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
      // 请求体两种形态：统一路由 {source_id,account_key} 按 account_key 精确
      // 定位；内联路由 {credential, source_id}（wb_credits/trae_credits，未保存行才用）。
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
      // 三种返回结构都认：wb_credits 的 {accounts:[明细]}、统一路由的
      // {packages:[...]}、旧路由扁平 {remain}（无明细）——原来只读 accounts
      // 会把 packages 丢弃，弹窗永远只有一个合计数字。
      const allAccounts = Array.isArray(r.accounts) ? r.accounts
        : (Array.isArray(r.packages) ? r.packages : []);
      // 资源点（unit=point）是云服务额度，不能用于对话，从积分和额度包里拆出去。
      const isPoint = a => String(a && a.unit || '').toLowerCase() === 'point'
        || (!a.unit && String(a && a.name || '').includes('资源点'));
      const accounts = allAccounts.filter(a => !isPoint(a));
      let resourcePoints = Number(r.resource_points) || 0;
      if (!resourcePoints) {
        resourcePoints = allAccounts.filter(isPoint)
          .reduce((s, a) => s + (Number(a.remain) || 0), 0);
      }
      let remain = r.remain;
      // 总额：后端给的 total 优先。只有补给「只按套餐记账、没有独立总额」的老路由
      // （wb_credits）时，才用各套餐容量之和当总额——包明细本身已逐条给出
      // 剩余/容量，行内「/ 总额」不该再被包之和顶替（豆包 remain 是总额度，
      // 用包容量和替换会让「剩余 X / 总额 Y」出现 Y < X 的怪象）。
      let totalCap = (r.total !== undefined && r.total !== null && r.total !== '') ? r.total : null;
      if (Array.isArray(r.accounts) && accounts.length) {
        // 旧形态（仅 wb_credits 有顶层 accounts）：总额 = 各套餐容量之和
        const capSum = accounts.reduce((s, a) => s + (Number(a.capacity) || 0), 0);
        if (capSum > 0) totalCap = capSum;
      }
      if (remain === undefined || remain === null || remain === '') {
        remain = (r.total !== undefined && r.total !== null && r.total !== '') ? r.total : totalCap;
      }
      row.__credit = {
        remain,
        total: totalCap,
        packages: accounts,
        resourcePoints,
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
