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
      // 积分查询失败时把原因放 title，悬停可看，不占版面
      creditEl.title = (row.__credit && row.__credit.error) ? String(row.__credit.error) : '';
    }

    if (meta) meta.style.display = (accText || credit) ? '' : 'none';
    return { label: accText, credit };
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

  /** 读出行上后端下发的积分 JSON（无则 null） */
  function readCredit(row) {
    const el = row.querySelector('[data-credit]');
    const raw = el ? (el.dataset.creditJson || '') : '';
    if (!raw) { row.__credit = null; return; }
    try { row.__credit = JSON.parse(raw); } catch (e) { row.__credit = null; }
  }

  /** 弹窗挂载后调用：protocolHint 为源自身协议（下拉尚未赋值时兜底） */
  function mount(protocolHint) {
    fallbackProto = String(protocolHint || '').trim();
    document.querySelectorAll('#skey-list .skey-row').forEach(row => {
      const input = row.querySelector('.skey-val');
      row.__savedVal = input ? input.value : '';
      readCredit(row);
      bindRow(row);
    });
    refresh();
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

  return { mount, refresh, bindRow, applyBulk, label };
})();