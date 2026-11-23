/* ============================================================
   API聚合网站 · 反代凭据行「账号信息」（身份 + 积分）
    职责：反代源里「一个账号 = 一条凭据」（source_keys 一行），凭据是一大串
          JSON，光看输入框无法分辨是哪个号、剩多少积分。本模块给每行渲染：
           身份  Trae → 账号名 · UID 前 8 位；WorkBuddy → uid 前 8 位 · domain
           积分  后端 relay_account_state 的缓存（剩余/总额），一键签到后即时更新
         其它反代协议没有前端解析规则，用后端下发的 account 标签兜底。
    说明：新加/刚解析出、尚未保存的行没有后端标签与积分，按与
          common/relay-account.php 相同的规则即时解析身份；积分显示「保存后显示」前的状态。
    安全：只显示截断后的账号标识与库存积分，不显示 token；标签一律用 textContent 写入。
    依赖：无（纯 DOM）；由 source-modal-20261110-3.js 在弹窗渲染后调 mount()。
   ============================================================ */
'use strict';

const SourceAccountInfo = (() => {
  // 有前端解析规则的协议；其余协议只取后端 account 标签。
  // 注意 qoder 不在此列：它的凭据是 token JSON，前端只展示「uid 前 8 位」意义不大，
  // 直接用后端下发的 account 标签（与 PHP relay_account_label 同一口径）。
  const LOCAL = ['trae', 'workbuddy'];
  let fallbackProto = ''; // 弹窗刚打开、隐藏的协议下拉还没被赋值时用源自身协议

  const str = (o, k) => {
    const v = o ? o[k] : '';
    return (typeof v === 'string' || typeof v === 'number') ? String(v).trim() : '';
  };
  const ellipsis = (s, n) => (s.length > n ? s.slice(0, n) + '…' : s);

  /** 凭据明文 → 普通对象；非法/非对象返回 null */
  function parse(json) {
    try {
      const o = JSON.parse(json);
      return (o && typeof o === 'object' && !Array.isArray(o)) ? o : null;
    } catch (e) { return null; }
  }

  /** 与 common/relay-account.php 的标签规则保持一致；识别不出身份返回空串。
   *  非法 JSON 也返回空串（输入过程中半截 JSON 很常见，避免标签闪「凭据格式异常」；
   *  保存后由后端标签在列表页给出明确提示）。 */
  function label(protocol, json) {
    const raw = String(json || '').trim();
    if (!raw) return '';
    const c = parse(raw);
    if (c === null) return '';
    if (protocol === 'trae') {
      const name = str(c, 'username');
      const uid = str(c, 'userId');
      const parts = [];
      if (name) parts.push(name);
      if (uid) parts.push('UID ' + uid.slice(0, 8));
      return parts.join(' · ');
    }
    if (protocol === 'workbuddy') {
      const parts = [];
      const uid = str(c, 'uid');
      const domain = str(c, 'domain');
      if (uid) parts.push(ellipsis(uid, 8));
      if (domain) parts.push(domain);
      return parts.join(' · ');
    }
    return '';
  }

  /** 当前弹窗选中的协议（反代页协议下拉在隐藏面板里，但值仍是权威来源） */
  function protocol() {
    const sel = document.querySelector('#src-form select[name="protocol"]');
    const v = sel ? String(sel.value || '').trim() : '';
    return v || fallbackProto;
  }

  /** 数字收敛：3901.850000 → 3901.85，整数不带 .00 */
  function num(v) {
    const n = Number(v);
    return Number.isFinite(n) ? String(Math.round(n * 100) / 100) : String(v);
  }

  /** 一行的积分文案；未保存的行返回空串（隐藏），已保存但无缓存显示「积分 —」 */
  function creditText(row) {
    const c = row.__credit;
    const saved = (row.dataset.accountKey || '') !== '';
    if (!c) return saved ? '积分 —' : '';
    if (c.error) return '积分获取失败';
    if (c.remain === null || c.remain === undefined || c.remain === '') return saved ? '积分 —' : '';
    let t = '剩余 ' + num(c.remain);
    if (c.total !== null && c.total !== undefined && c.total !== '') t += ' / 总额 ' + num(c.total);
    return t;
  }

  /** 积分悬停提示：把套餐明细放在 title，行内只留一行紧凑文案 */
  function creditTitle(row) {
    const c = row.__credit;
    if (!c) return '';
    if (c.error) return String(c.error);
    const pkgs = Array.isArray(c.packages) ? c.packages : [];
    if (!pkgs.length) return '';
    return pkgs.map(p => {
      const bits = [String(p.name || '套餐')];
      bits.push('剩 ' + num(p.remain) + (p.capacity ? ' / 共 ' + num(p.capacity) : ''));
      if (p.end_time) bits.push('到期 ' + p.end_time);
      return bits.join('：');
    }).join('\n');
  }

  /** 刷新单行：身份 + 积分；两者都为空时整块隐藏，不占第二行 */
  function sync(row) {
    const meta = row.querySelector('.skey-meta');
    const badge = row.querySelector('[data-acc]');
    const input = row.querySelector('.skey-val');
    const creditEl = row.querySelector('[data-credit]');
    if (!input) return { label: '', credit: '' };

    const raw = input.value.trim();
    const proto = protocol();
    const local = LOCAL.indexOf(proto) !== -1 ? label(proto, raw) : '';
    // 记住的值才有后端标签：用户改了凭据就按新内容重新判断，不让旧标签/旧积分挂在改过的行上
    const untouched = (row.__savedVal === undefined || input.value === row.__savedVal);
    const fallback = untouched ? ((badge && badge.dataset.fallback) || '') : '';
    const accText = raw === '' ? '' : (local || fallback);

    if (badge) {
      if (badge.textContent !== accText) badge.textContent = accText;
      badge.style.display = accText ? '' : 'none';
    }

    const credit = untouched ? creditText(row) : '';
    if (creditEl) {
      if (creditEl.textContent !== credit) creditEl.textContent = credit;
      creditEl.style.display = credit ? '' : 'none';
      // 悬停看套餐明细；查询失败时把原因也放这里，不占版面
      const title = untouched ? creditTitle(row) : '';
      if ((creditEl.title || '') !== title) creditEl.title = title;
    }

    // 「查积分」按钮：行内有凭据就显示。
    //
    // 2026-11-23（需求第 9 条）：不再因为「协议不支持积分查询」就隐藏按钮。
    // 隐藏会让管理员以为「这个渠道没有这个功能」，而实际原因是上游没提供
    // 积分接口——点一下给出明确说明比默默消失清楚得多。
    // 真正无凭据的行才隐藏（那种情况确实无从查起）。
    const cbtn = row.querySelector('[data-credit-btn]');
    if (cbtn) cbtn.style.display = raw === '' ? 'none' : '';

    // 套餐明细区：查到套餐就按条列出（2026-11-23 需求第 1 条）
    //
    // 原来是 `pkgs.length > 1` 才显示——只有**一个**套餐时整块隐藏，
    // 于是 WorkBuddy 这类「单套餐账号」点查积分只看到一个数字，
    // 管理员以为不支持套餐。现在 >=1 就显示：一个套餐时那条明细本身就是
    // 「剩余 X / 共 Y · 到期 Z」的完整说明，比一个裸数字有用。
    const detail = row.querySelector('[data-credit-detail]');
    if (detail) {
      const pkgs = (untouched && row.__credit && Array.isArray(row.__credit.packages))
        ? row.__credit.packages : [];
      if (pkgs.length >= 1) {
        detail.innerHTML = pkgs.map(p => `
          <span class="skey-credit-pkg">
            <b>${escHtml(String(p.name || '套餐'))}</b>
            <i>剩 ${num(p.remain)}${p.capacity ? ' / 共 ' + num(p.capacity) : ''}</i>
            ${p.end_time ? `<em>到期 ${escHtml(String(p.end_time))}</em>` : ''}
          </span>`).join('');
        detail.style.display = '';
      } else {
        detail.innerHTML = '';
        detail.style.display = 'none';
      }
    }

    if (meta) meta.style.display = (accText || credit || raw !== '') ? '' : 'none';
    return { label: accText, credit };
  }

  /** 极简转义：套餐名来自上游，不能直接当 HTML 插入 */
  function escHtml(s) {
    return String(s).replace(/[&<>"']/g, ch => ({
      '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;',
    })[ch]);
  }

  /** 刷新全部行，并把账号汇总写到「账号凭据」标题下（未展开也能看出有几个号） */
  function refresh() {
    const labels = [];
    document.querySelectorAll('#skey-list .skey-row').forEach(row => {
      const o = sync(row);
      if (o.label) labels.push(o.label);
    });
    const el = document.getElementById('skey-acc-summary');
    if (el) {
      el.textContent = labels.length ? '当前 ' + labels.length + ' 个账号：' + labels.join(' · ') : '';
      el.style.display = labels.length ? '' : 'none';
    }
    return labels.length;
  }

  /** 给一行绑定输入监听（幂等，动态新增的行可重复调用） */
  function bindRow(row) {
    if (!row || row.dataset.accBound === '1') return;
    const input = row.querySelector('.skey-val');
    if (!input) return;
    row.dataset.accBound = '1';
    input.addEventListener('input', refresh);
    input.addEventListener('change', refresh);
  }

  // 每行「查积分」按钮的调用上下文（由反代面板注入；普通源没有这个按钮）
  let creditCtx = null;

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

  /** 读出行上后端下发的积分 JSON（无则 null） */
  function readCredit(row) {
    const el = row.querySelector('[data-credit]');
    const raw = el ? (el.dataset.creditJson || '') : '';
    if (!raw) { row.__credit = null; return; }
    try { row.__credit = JSON.parse(raw); } catch (e) { row.__credit = null; }
  }

  /**
   * 弹窗挂载后调用：protocolHint 为源自身协议，srcId 为源 id（新增传 0）
   *
   * @param {string}   protocolHint 源自身协议
   * @param {number}   srcId        源 id（新增传 0）
   * @param {Function} [call]       (route, body) => Promise，传入则自动接线「查积分」按钮
   * @param {string}   [route]      积分路由；不传则按协议自动推导
   */
  function mount(protocolHint, srcId, call, route) {
    fallbackProto = String(protocolHint || '').trim();
    currentSrcId = Number(srcId) > 0 ? Number(srcId) : 0;
    document.querySelectorAll('#skey-list .skey-row').forEach(row => {
      const input = row.querySelector('.skey-val');
      row.__savedVal = input ? input.value : '';
      readCredit(row);
      bindRow(row);
    });
    // 自动接线「查积分」按钮（此前需要调用方手动调 bindCreditButtons，
    // 而没人调 → 按钮点了没反应）
    if (typeof call === 'function') {
      bindCreditButtons(call, route !== undefined ? route : defaultCreditRoute(fallbackProto));
    }
    refresh();
  }

  /**
   * 按协议推导积分路由（与 source-modal-account-bulk.js 的 SUPPORTED 同口径）
   *
   * 服务端 relay_credits_refresh 内部按协议分发，所以支持账号视图的协议
   * 统一走这一条；不支持的协议返回空串（按钮隐藏 + 点击给明确提示）。
   */
  function defaultCreditRoute(proto) {
    const SUPPORTED = ['trae', 'workbuddy', 'qoder'];
    return SUPPORTED.indexOf(String(proto || '').trim()) !== -1 ? 'relay_credits_refresh' : '';
  }

  /** 一键签到返回后：按 account_key 把新积分写回对应行，当场更新「账号旁边」的数字 */
  function applyBulk(items) {
    const map = {};
    (items || []).forEach(it => {
      if (it && it.account_key) map[String(it.account_key)] = it.credits || null;
    });
    document.querySelectorAll('#skey-list .skey-row').forEach(row => {
      const key = row.dataset.accountKey || '';
      if (key !== '' && Object.prototype.hasOwnProperty.call(map, key)) {
        row.__credit = map[key];
      }
    });
    refresh();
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
      refresh();
      return { ok: true, data: r };
    } catch (e) {
      row.__credit = { error: e.message || '查询失败' };
      refresh();
      return { ok: false, msg: e.message };
    } finally {
      if (btn) { btn.disabled = false; btn.textContent = old; }
    }
  }

  // 当前弹窗的源 id（0 = 新增、尚未保存）。由 mount 注入，
  // 因为弹窗 DOM 里没有承载源 id 的隐藏字段。
  let currentSrcId = 0;

  /** 当前弹窗正在编辑的源 id（新源为 0） */
  function currentSourceId() {
    return currentSrcId;
  }
  return {
    mount, refresh, bindRow, applyBulk, label, fetchCreditsForRow,
    bindCreditButtons, setCreditRoute, defaultCreditRoute, currentSourceId,
  };
})();