/* ============================================================
   API聚合网站 · 反代「一键签到（全部账号）」
    职责：账号凭据区上方的签到按钮——一次给该渠道下**所有已保存账号**各签一次，
         并把签到结果 / 刷新后的积分回写到每行（见 SourceAccountInfo.applyBulk）。
    说明：签到与积分能力目前只有 Trae / WorkBuddy / Qoder 有（对齐
         internal/app/relaycron.go 的 RelayAccountSupported），其它反代协议隐藏按钮；
         未保存的新账号服务端看不到，先保存再签到。
    依赖：Api（api-*.js）、App.flash（common-*.js）、SourceAccountInfo（可选）
   ============================================================ */
'use strict';

const SourceAccountBulk = (() => {
  // 支持签到/积分的协议；与服务端 app.RelayAccountSupported() 保持同一清单
  //（加了 qoder：它有每日活动，领取走 POST /sash/api/v1/me/campaigns/<id>/claim）
  const SUPPORTED = ['trae', 'workbuddy', 'qoder'];
  let sourceId = 0;
  let protocol = '';
  let apiBase = '/api/admin.php';

  const btn = () => document.getElementById('relay-checkin-all');
  const allBtn = () => document.getElementById('relay-credits-all');
  const tipEl = () => document.getElementById('relay-checkin-all-tip');

  function showTip(text) {
    const el = tipEl();
    if (!el) return;
    el.textContent = text || '';
    el.style.display = text ? '' : 'none';
  }

  /**
   * 渠道/协议变化时决定顶部批量按钮是否出现。
   *
   * 2026-11-23（需求第 9 条）调整：
   *   - 「一键签到」仍只在有签到能力的协议出现（签到会真的消耗上游额度，
   *     对没有该接口的渠道显示按钮只会让人白点）
   *   - 「一键查积分」在有账号凭据时就显示，不支持时点击给明确说明
   *     （理由同 SourceAccountInfo：默默消失会让人以为功能缺失）
   *   - 「账号操作」栏只要有任一按钮可用就显示
   */
  function setProtocol(p) {
    protocol = String(p || '').trim();
    const ok = SUPPORTED.indexOf(protocol) !== -1;
    const b = btn();
    if (b) b.style.display = ok ? '' : 'none';
    // 一键查积分：账号行已有凭据即可尝试（后端会给出准确原因）
    const ab = allBtn();
    if (ab) ab.style.display = '';
    // 整条「账号操作」栏：只要有签到能力就显示（查积分已恒显示，
    // 但整栏在没有账号凭据时是无意义的，故仍以签到能力为准）
    const bar = document.getElementById('relay-ck-bar');
    if (bar) bar.style.display = ok ? 'flex' : 'none';
  }

  /** 进度/失败明细拼成一行提示，失败项带上服务端给的原因 */
  function resultText(r) {
    const items = Array.isArray(r.items) ? r.items : [];
    const bad = items.filter(it => it.state !== 'claimed' && it.state !== 'already');
    let msg = r.message || '签到完成';
    if (bad.length) {
      msg += '；' + bad.map(it => (it.account || it.account_key) + '：' + (it.message || it.state)).join('；');
    }
    return msg;
  }

  async function run() {
    const b = btn();
    if (!b) return;
    if (!sourceId) {
      App.flash('请先保存这个反代渠道，再给账号签到', true);
      return;
    }
    b.disabled = true;
    b.textContent = '签到中…';
    showTip('正在给全部账号签到并刷新积分（可能需要几秒）…');
    try {
      const r = await Api.call(apiBase + '?route=relay_checkin_all', {
        method: 'POST',
        body: { source_id: sourceId },
        csrf: true,
      });
      if (typeof SourceAccountInfo !== 'undefined') SourceAccountInfo.applyBulk(r.items || []);
      // 签到时间必须同步回写（2026-11-23 需求第 2 条）：
      // 服务端 items[] 带 last_at/state，只把积分写回行会让「最近签到时间」
      // 停在打开弹窗时的旧值，新账号更是永远空白——看起来像签到没生效。
      if (typeof SourceAccountDevice !== 'undefined') SourceAccountDevice.applyCheckin(r.items || []);
      showTip(resultText(r));
    } catch (e) {
      showTip('签到失败：' + e.message);
    } finally {
      b.disabled = false;
      b.textContent = '一键签到（全部账号）';
    }
  }

  /** 弹窗挂载时调用：srcId=0（新增渠道）时按钮仍显示，点击会提示先保存 */
  function init(opts) {
    const o = opts || {};
    apiBase = o.apiBase || apiBase;
    sourceId = Number(o.srcId) || 0;
    const b = btn();
    if (b && b.dataset.bound !== '1') {
      b.dataset.bound = '1';
      b.addEventListener('click', run);
    }
    const ab = allBtn();
    if (ab && ab.dataset.bound !== '1') {
      ab.dataset.bound = '1';
      ab.addEventListener('click', runAllCredits);
    }
    setProtocol(o.protocol || '');
  }

  /**
   * 一键查询全部账号的积分。
   *
   * 与签到不同：积分查询是只读的（不消耗额度、不改上游状态），
   * 所以这里逐个账号调用行内同一个查询接口，结果就地写回每一行，
   * 复用的也是 SourceAccountInfo 那套渲染，两条路径不会出现
   * "签到能更新、查积分不更新"的分叉。
   *
   * 未保存的新账号（source_id=0）无从查起，直接跳过并在提示里说明。
   */
  async function runAllCredits() {
    const ab = allBtn();
    if (!ab) return;
    if (typeof SourceAccountInfo === 'undefined') return;
    if (!creditsRouteOf()) {
      App.flash('该渠道的上游没有提供积分查询接口（当前仅 Trae / WorkBuddy / Qoder 支持）', true);
      return;
    }
    const rows = Array.from(document.querySelectorAll('#skey-list .skey-row'))
      .filter(row => (row.querySelector('.skey-val') || {}).value);
    if (!rows.length) {
      showTip('还没有账号凭据可查询');
      return;
    }
    ab.disabled = true;
    const label = ab.textContent;
    let ok = 0;
    let fail = 0;
    for (let i = 0; i < rows.length; i++) {
      ab.textContent = '查询中 ' + (i + 1) + '/' + rows.length + '…';
      const r = await SourceAccountInfo.fetchCreditsForRow(
        rows[i],
        (route, body) => Api.call(apiBase + '?route=' + route, { method: 'POST', body, csrf: true }),
        creditsRouteOf()
      );
      if (r.ok) ok++; else fail++;
    }
    ab.disabled = false;
    ab.textContent = label;
    showTip('积分已刷新：成功 ' + ok + ' 个' + (fail ? '，失败 ' + fail + ' 个' : ''));
  }

  /**
   * 积分查询路由（所有支持账号视图的协议统一走一条）。
   *
   * 为什么不再按协议分路由（2026-11-23 修复「点了查积分没反应」）：
   * 旧实现是 `{workbuddy:'wb_credits', trae:'trae_credits'}` 的白名单，
   * 于是 qoder 以及后续新增的任何协议都没有积分入口——按钮被 setProtocol
   * 直接 display:none 隐藏，用户看到的是「这个渠道没有查积分按钮」。
   * 而服务端早就有统一入口 relay_credits_refresh（内部按协议分发到
   * app.RelayAccountCredits），新增协议只改后端一处即可。
   *
   * 判据与 SUPPORTED（签到能力清单）一致：有账号视图就有积分查询。
   */
  function creditsRouteOf() {
    return SUPPORTED.indexOf(protocol) !== -1 ? 'relay_credits_refresh' : '';
  }


  return { init, setProtocol };
})();