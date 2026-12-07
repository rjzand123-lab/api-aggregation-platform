/* ============================================================
   API聚合网站 · 反代凭据行「行同步」（身份 + 积分 + 套餐明细）
   ------------------------------------------------------------
   本文件从 source-modal-account-info.js 拆出，原文件超 200 行硬上限。
   拆法（片段模块 + 主模块编排）：本文件负责「把数据写到行 DOM 上」——
   sync() 单行刷新、refresh() 全量刷新、bindRow() 输入监听、
   applyBulk() 一键签到结果回写。

   身份解析见 source-modal-account-info-label.js，
   积分文案见 source-modal-account-info-credit.js，
   查积分按钮交互见 source-modal-account-info-fetch.js。
   依赖：SourceAccountInfoLabel、SourceAccountInfoCredit（加载顺序见 yqapi/sources.html）
   ============================================================ */
'use strict';

const SourceAccountInfoSync = (() => {
  // 弹窗刚打开、隐藏的协议下拉还没被赋值时用源自身协议（由 mount 注入）
  let fallbackProto = '';

  /** 设置兜底协议（主模块 mount 时调用） */
  function setFallbackProto(p) { fallbackProto = String(p || '').trim(); }

  const protocol = () => SourceAccountInfoLabel.protocol(fallbackProto);
  const num = v => SourceAccountInfoCredit.num(v);
  const escHtml = s => SourceAccountInfoCredit.escHtml(s);

  /** 刷新单行：身份 + 积分；两者都为空时整块隐藏，不占第二行 */
  function sync(row) {
    const meta = row.querySelector('.skey-meta');
    const badge = row.querySelector('[data-acc]');
    const input = row.querySelector('.skey-val');
    const creditEl = row.querySelector('[data-credit]');
    if (!input) return { label: '', credit: '' };

    const raw = input.value.trim();
    const proto = protocol();
    const local = SourceAccountInfoLabel.LOCAL.indexOf(proto) !== -1
      ? SourceAccountInfoLabel.label(proto, raw) : '';
    // 记住的值才有后端标签：用户改了凭据就按新内容重新判断，不让旧标签/旧积分挂在改过的行上
    const untouched = (row.__savedVal === undefined || input.value === row.__savedVal);
    const fallback = untouched ? ((badge && badge.dataset.fallback) || '') : '';
    const accText = raw === '' ? '' : (local || fallback);

    if (badge) {
      if (badge.textContent !== accText) badge.textContent = accText;
      badge.style.display = accText ? '' : 'none';
    }

    const credit = untouched ? SourceAccountInfoCredit.creditText(row) : '';
    if (creditEl) {
      if (creditEl.textContent !== credit) creditEl.textContent = credit;
      creditEl.style.display = credit ? '' : 'none';
      // 悬停看套餐明细；查询失败时把原因也放这里，不占版面
      const title = untouched ? SourceAccountInfoCredit.creditTitle(row) : '';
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
      const pkgsRaw = (untouched && row.__credit && Array.isArray(row.__credit.packages))
        ? row.__credit.packages : [];
      // 额度包显示开关（渠道级，见 source-modal-credit-pkg.js）：
      //   ①关 → 不显示明细；②开 → 过滤掉用完的包。
      // 过滤放在渲染前而不是 CSS 隐藏：用完的包不该占 flex 位置，
      // 否则关掉后仍留一圈空白。模块未加载时不过滤（退回旧行为）。
      const pkgs = (typeof SourceModalCreditPkg !== 'undefined')
        ? SourceModalCreditPkg.filterPackages(pkgsRaw) : pkgsRaw;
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

  return { sync, refresh, bindRow, applyBulk, setFallbackProto };
})();
