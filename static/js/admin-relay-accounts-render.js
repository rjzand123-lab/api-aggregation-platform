/* ============================================================
   管理后台 · 反代账号「每个账号一行」渲染（admin/sources.html 的折叠明细行）
   （2026-12-07 渠道合并：反代渠道页并入 API源 页，本模块随迁）
   职责：把后端 relay_sources 的 accounts[]（已按账号去重）渲染成
         「账号标签 + 该账号自己的积分 + 签到状态 + 签到计划编辑器」。
   为什么要按账号：一个渠道常有多个账号（Trae 两个号、WorkBuddy 主备登录态），
         只看主行一个数字无法判断哪个号还能用；积分用完的账号会亮出「已用完」，
         请求侧已不再选它（见 common/relay-credit-gate.php）。
   依赖：App.esc（common-*.js）；交互（保存签到窗口 / 刷新积分 / 全部签到）
         由 admin-relay-accounts-20261111.js 事件委托处理。
   ============================================================ */
'use strict';

const RelayAccRender = (() => {
  const T = App.esc;
  const pad = n => String(n).padStart(2, '0');

  /** 时间戳 → MM-DD HH:MM（积分缓存时间用，跨天也能看出来） */
  const stamp = ts => {
    if (!ts) return '';
    const d = new Date(ts * 1000);
    return pad(d.getMonth() + 1) + '-' + pad(d.getDate()) + ' ' + pad(d.getHours()) + ':' + pad(d.getMinutes());
  };
  const num = v => (v === null || v === undefined || v === '') ? null : String(Math.round(Number(v) * 100) / 100);

  /**
   * 最近签到时间：今天/昨天/更早三档（跨年带年份）。
   * 与弹窗 source-modal-account-device.js 同一口径，避免两处对不上。
   */
  function lastCheckinText(ck) {
    const ts = Number((ck || {}).last_at);
    if (!ts || ts <= 0) return '';
    const d = new Date(ts * 1000);
    if (isNaN(d.getTime())) return '';
    const hm = pad(d.getHours()) + ':' + pad(d.getMinutes());
    const now = new Date();
    const dayOf = x => x.getFullYear() * 10000 + (x.getMonth() + 1) * 100 + x.getDate();
    const yesterday = dayOf(new Date(now.getFullYear(), now.getMonth(), now.getDate() - 1));
    const target = dayOf(d);
    if (target === dayOf(now)) return '今天 ' + hm;
    if (target === yesterday) return '昨天 ' + hm;
    const md = pad(d.getMonth() + 1) + '-' + pad(d.getDate());
    if (d.getFullYear() === now.getFullYear()) return md + ' ' + hm;
    return d.getFullYear() + '-' + md + ' ' + hm;
  }

  /** 签到状态一句话 */
  function checkinSummary(ck) {
    if (!ck || !ck.enabled) return '未开启自动签到';
    const d = new Date();
    const today = d.getFullYear() + '-' + pad(d.getMonth() + 1) + '-' + pad(d.getDate());
    const signed = ck.last_date === today && (ck.state === 'claimed' || ck.state === 'already');
    const parts = [];
    if (signed) parts.push('今日已签');
    else if (ck.state === 'failed') parts.push('上次失败');
    else if (ck.state === 'unsupported') parts.push('无签到活动');
    else if (ck.next_at) parts.push('待签到');
    if (ck.next_at) parts.push('下次 ' + stamp(ck.next_at).slice(6));
    return parts.join(' · ');
  }

  /** 额度包查看偏好（与弹窗 source-modal-credit-pkg.js 同一口径）。
      来源渠道级开关；列表行默认都开（历史行为），避免旧缓存源全部不显示。 */
  function pkgPrefs(it) {
    const show = it ? +it.credits_pkg_show !== 0 : true;
    const hideUsed = it ? +it.credits_pkg_hide_used !== 0 : true;
    return { show, hideUsed };
  }

  /** 按渠道偏好过滤额度包列表（不修改入参；剩余 NaN/缺失按「未用完」保留） */
  function filterPkgs(list, prefs) {
    const pkgs = Array.isArray(list) ? list : [];
    if (!prefs.show) return [];
    if (!prefs.hideUsed) return pkgs;
    return pkgs.filter(p => {
      const n = Number((p || {}).remain);
      return !Number.isFinite(n) || n > 0;
    });
  }

  /** 积分一行：剩余 / 总额 + 更新时间；<=0 高亮「已用完」，未知给出原因。
      src 为源行（上面的额度包查看开关在此行），账号对象本身没有该字段。 */
  function creditLine(a, src) {
    const c = a.credits || {};
    const err = String(c.error || '').trim();
    const remain = num(c.remain);
    if (remain === null) {
      return err
        ? '<span class="badge err sm" title="' + T(err) + '">积分查询失败</span>'
        : '<span class="muted">积分 —</span>';
    }
    const zero = Number(c.remain) <= 0;
    let html = '<b' + (zero ? ' style="color:var(--red)"' : '') + '>剩余 ' + T(remain) + '</b>';
    const total = num(c.total);
    if (total !== null) html += '<span class="muted"> / 总额 ' + T(total) + '</span>';
    // 「已用完」只说状态，「什么时候能再用」才是管理员真正要的——
    // 徽标与倒计时的拼装统一在 admin-relay-recover-text.js。
    if (zero) html += (typeof RelayRecoverText !== 'undefined')
      ? RelayRecoverText.usedUpHtml(a) : ' <span class="badge err sm">已用完</span>';
    if (Number(c.resource_points) > 0) {
      html += '<span class="muted" title="资源点只能用于应用云服务，不能用于对话"> · 资源点 '
        + T(num(c.resource_points)) + '（仅云服务）</span>';
    }
    if (c.at) html += '<span class="muted"> · ' + T(stamp(c.at)) + ' 更新</span>';
    // 额度包明细：一个包一个 chip，按到期升序（先到期先烧），见 relay-credit-pkg-list.js。
    // 明细行可以换行，不必折叠；但包太多时仍然截断，否则一个账号块能占掉半屏。
    const prefs = pkgPrefs(src || a);
    const pkgs = filterPkgs(c.packages, prefs);
    if (pkgs.length) {
      const totalN = Array.isArray(c.packages) ? c.packages.length : pkgs.length;
      // 折叠阈值 8：超过就只列前 8 个 + 「另有 N 个」。过期包很多时（Trae 常见 20+），
      // 全列出来会把「还剩几个能用」这个真正的信息淹掉。
      const listHtml = (typeof RelayPkgList !== 'undefined')
        ? RelayPkgList.html(pkgs, { limit: 8 })
        : T(pkgs.map(p => String(p.name || '额度包')).join('；'));
      const hiddenUsed = totalN - pkgs.length;
      // 全用 span：调用方（accountBlock / creditLine）常把它塞进 <span>，
      // 放 <div> 会形成非法的块级嵌套，浏览器会自动断行补标签，布局随即崩掉。
      html += '<span class="relay-pkg-block"><span class="relay-pkg-cap">额度包 '
        + (hiddenUsed > 0 ? pkgs.length + '/' + totalN : String(totalN)) + '</span>'
        + '<span class="relay-pkg-list">' + listHtml + '</span></span>';
    }
    return html;
  }

  /**
   * 账号展示名口径统一在 admin-relay-account-name.js（RelayAccName）：
   * 优先备注名，没备注才回退凭据派生标识。这里只做兜底转发，
   * 避免本文件在没加载该模块时直接抛错导致整列空白。
   */
  const AccName = typeof RelayAccName !== 'undefined' ? RelayAccName : {
    display: a => String((a || {}).account || '').trim() || '—',
    title: () => '',
    hasNote: () => false,
  };
  const accountName = a => AccName.display(a);
  const accountTitle = a => AccName.title(a);

  /**
   * 主行「账号」列：每账号一段，备注名后跟它自己的积分。
   * 用 span 而非 div：主行默认单行，展开浮层才每账号一行（CSS 控制）。
   */
  function accountCell(it) {
    const list = Array.isArray(it.accounts) ? it.accounts : [];
    if (!list.length) return T(it.account || '—');
    return list.map(a => {
      const remain = num((a.credits || {}).remain);
      const zero = remain !== null && Number((a.credits || {}).remain) <= 0;
      const tail = remain === null ? '<span class="muted"> · 积分 —</span>'
        : '<span' + (zero ? ' style="color:var(--red)"' : '') + '> · 剩余 ' + T(remain) + '</span>';
      // 悬停提示：备注名说明打底，末尾补该账号「还剩哪些额度包」——
      // 主行默认只露「剩余 N」，包明细在展开浮层/明细行才完整可见。
      const tip = accountTitle(a) + pkgTip(it, a);
      return '<span class="mono src-acc-item"'
        + (tip ? ' title="' + T(tip) + '"' : '') + '>'
        + '<span class="src-acc-name">' + T(accountName(a))
        + (a.enabled === false ? ' <span class="badge off sm">停用</span>' : '') + '</span>'
        + '<span class="src-acc-credit">' + tail + '</span></span>';
    }).join('');
  }

  /** 主行账号格悬停补丁：该账号「还剩哪些额度包」（按渠道偏好过滤，耗尽不显示）
      主行高度固定单行，塞不进 chip 列表，只能用 title；但排序与日期格式
      必须和明细块一致（共享模块同源），否则两处对不上会让人以为数据不同。 */
  function pkgTip(it, a) {
    const prefs = pkgPrefs(it);
    const pkgs = filterPkgs((a.credits || {}).packages, prefs);
    if (!pkgs.length) return '';
    const txt = (typeof RelayPkgList !== 'undefined')
      ? RelayPkgList.text(pkgs, { limit: 10 })
      : pkgs.map(p => String(p.name || '额度包') + ' 剩 ' + (num(p.remain) || '?')).join('；');
    return '\n额度包（先到期先烧）：' + txt;
  }

  /** 主行「积分 / 签到」列：合计剩余 + 已用完账号数（同样只用行内元素，见上） */
  function creditCell(it) {
    if (!it.account_supported) return '—';
    const sum = num(it.credits_sum);
    const exhausted = Number(it.accounts_exhausted || 0);
    const unknown = Number(it.accounts_unknown || 0);
    const expN = (typeof RelayExpiring !== 'undefined') ? RelayExpiring.countForSource(it) : 0;
    const expBtn = expN > 0
      ? '<button type="button" class="btn sm ghost relay-expiring-btn" data-exp-src="' + T(it.id) + '"'
        + ' title="7 天内到期额度包 ' + expN + ' 个，点击查看账号与额度包">快到期 ' + expN + ' 个</button> '
      : '';
    const bits = [];
    if (exhausted > 0) bits.push('<span class="badge err sm">' + exhausted + ' 个账号积分已用完</span>');
    if (unknown > 0) bits.push('<span class="badge off sm">' + unknown + ' 个待查询</span>');
    return expBtn + '<b>合计剩余 ' + T(sum === null ? '—' : sum) + '</b> <span>' + (bits.join(' ') || '<span class="muted">全部可用</span>') + '</span>';
  }

  /** 单个账号块：身份 + 积分 + 签到计划 + 状态 */
  function accountBlock(it, a) {
    const ck = a.checkin || {};
    const on = a.enabled !== false;
    // 标题用备注名（见 admin-relay-account-name.js）；有备注时把派生标识降为次要信息，仍可对照
    const name = accountName(a);
    const raw = String(a.account || '').trim();
    const sub = AccName.hasNote(a) && raw && raw !== '—' && raw !== name ? raw : '';
    return '<div class="relay-acc" data-src="' + T(it.id) + '" data-acc="' + T(a.account_key) + '"'
      + ' style="padding:8px 10px;margin:0 0 8px;border:1px solid var(--line-soft);border-radius:8px;background:var(--bg-2);">'
      + '<div style="display:flex;flex-wrap:wrap;gap:8px;align-items:center;line-height:1.7;">'
      + '<span class="badge ' + (on ? 'on' : 'off') + ' sm">' + (on ? '启用' : '停用') + '</span>'
      + '<span class="mono"' + (accountTitle(a) ? ' title="' + T(accountTitle(a)) + '"' : '') + '>' + T(name) + '</span>'
      + (sub ? '<span class="muted">' + T(sub) + '</span>' : '')
      + '<span>' + creditLine(a, it) + '</span>'
      + '</div>'
      + '<div style="display:flex;flex-wrap:wrap;gap:8px;align-items:center;margin-top:6px;">'
      + '<label style="display:flex;align-items:center;gap:4px;"><input type="checkbox" class="relay-ck-en"' + (ck.enabled ? ' checked' : '') + '>自动签到</label>'
      + '<input type="time" class="relay-ck-start" value="' + T(ck.start || '00:00') + '" style="width:110px;">'
      + '<span class="muted">–</span>'
      + '<input type="time" class="relay-ck-end" value="' + T(ck.end || '23:59') + '" style="width:110px;">'
      + '<button type="button" class="btn sm ghost" data-ck-save>保存</button>'
      + '<button type="button" class="btn sm ghost" data-ck-refresh>刷新积分</button>'
      // 可用性测试：真实发一次对话（消耗极少量额度），结果写在下方 data-test-out
      + '<button type="button" class="btn sm ghost" data-test-acc data-src="' + T(it.id) + '"'
      + ' data-acc="' + T(a.account_key) + '" title="真实发一次最小对话，会消耗极少量额度">测试</button>'
      // 最近签到时间：紧跟在操作按钮后，一眼能看出「今天几点签的」
      + (lastCheckinText(ck) ? '<span class="muted" title="最近一次签到时间">🕒 ' + T(lastCheckinText(ck)) + '</span>' : '')
      + '<span class="muted">' + T(checkinSummary(ck)) + (ck.message ? '（' + T(ck.message) + '）' : '') + '</span>'
      + '</div>'
      // 测试结果位：无论成功失败都显示在这里，便于对照（不依赖 flash 一闪而过）
      + '<div class="muted" data-test-out="' + T(a.account_key) + '" style="margin-top:6px;font-size:var(--fs-1, 11px);"></div>'
      + '</div>';
  }

  /**
   * 明细行内容：顶部「一键签到（全部账号）」+ 账号块 + 模型块。
   * 签到按钮放在**账号列表上方**，点一次给该渠道所有账号各签一次。
   */
  function detailBody(it) {
    const list = Array.isArray(it.accounts) ? it.accounts : [];
    const accs = list.length
      ? list.map(a => accountBlock(it, a)).join('')
      : '<div class="muted">该渠道没有可用账号</div>';
    const mrows = Array.isArray(it.model_rows) ? it.model_rows : [];
    const mdl = mrows.length ? mrows.map(m => {
      const has = !(m.multiplier === null || m.multiplier === undefined || m.multiplier === '');
      return '<div class="muted" style="line-height:1.9;">'
        + '<span class="badge off sm">' + T(m.id) + '</span> '
        + (has ? '<span class="badge mid sm">×' + T(+m.multiplier) + '</span>' : '<span class="muted" title="该渠道未提供倍率">—</span>')
        + (m.vision ? ' <span title="支持图片输入">🖼</span>' : '') + '</div>';
    }).join('') : '<div class="muted">该渠道暂无模型</div>';

    // 批量签到设置（2026-11-26 用户反馈「要一个一个勾选保存」）：
    // 全选/全不选 + 一次保存全部。原来每个账号块各有独立的勾选框与保存按钮，
    // 多账号渠道要逐个点，极易漏掉某个账号（漏掉就等于它永远不自动签到）。
    const bar = it.account_supported
      ? '<div style="display:flex;flex-wrap:wrap;gap:8px;align-items:center;margin:0 0 10px;">'
        + '<button type="button" class="btn sm primary" data-ck-all data-src="' + T(it.id) + '">一键签到（全部 ' + list.length + ' 个账号）</button>'
        + '<span class="muted">｜</span>'
        + '<button type="button" class="btn sm ghost" data-ck-bulk="1" data-src="' + T(it.id) + '" title="把本渠道所有账号的「自动签到」勾上并保存">全选自动签到</button>'
        + '<button type="button" class="btn sm ghost" data-ck-bulk="0" data-src="' + T(it.id) + '" title="把本渠道所有账号的「自动签到」取消并保存">全部取消</button>'
        + '<span class="muted" data-ck-all-tip></span></div>'
      : '';
    return bar
      + '<div class="hint" style="display:inline;">账号 ' + list.length + '（每行一个账号，积分各自独立）：</div>'
      + '<div style="margin:6px 0 12px;">' + accs + '</div>'
      + '<div class="hint" style="display:inline;">模型 ' + mrows.length + '：</div>'
      + '<div style="margin-top:6px;">' + mdl + '</div>';
  }

  return { accountCell, creditCell, detailBody, checkinSummary, creditLine, lastCheckinText };
})();
