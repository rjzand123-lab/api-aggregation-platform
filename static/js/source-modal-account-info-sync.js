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

    // 「查积分」按钮：有凭据就行内显示；协议不支持积分查询也显示，点了给出说明而非静默消失。
    const cbtn = row.querySelector('[data-credit-btn]');
    if (cbtn) cbtn.style.display = raw === '' ? 'none' : '';

    // 套餐明细区：查到 >=1 条就显示（单套餐也显示那条「剩余/共/到期」的完整说明）。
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
        // 与列表页共用 relay-credit-pkg-list.js：一个包一个 chip，按到期升序。
        // 弹窗里全列出来（这是管理员点开看细节的地方，截断反而要再点一次），
        // 但样式仍是同一套，不会出现「列表里是卡片、弹窗里是一行分号串」。
        detail.innerHTML = (typeof RelayPkgList !== 'undefined')
          ? RelayPkgList.html(pkgs)
          : pkgs.map(p => '<span class="rpk"><b class="rpk-name">'
              + escHtml(String(p.name || '套餐')) + '</b></span>').join('');
        detail.style.display = '';
      } else {
        detail.innerHTML = '';
        detail.style.display = 'none';
      }
    }

    if (meta) meta.style.display = (accText || credit || raw !== '') ? '' : 'none';
    return { label: accText, credit };
  }

  /** 刷新全部行（重渲账号标签/积分/额度包明细）；2026-12-15 去掉重复的账号汇总行。 */
  function refresh() {
    let n = 0;
    document.querySelectorAll('#skey-list .skey-row').forEach(row => {
      const o = sync(row);
      if (o.label) n++;
    });
    return n;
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
