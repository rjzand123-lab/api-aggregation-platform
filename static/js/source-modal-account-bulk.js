/* 反代「一键签到（全部账号）」：给该渠道所有已保存账号各签一次并回写积分；
   有账号视图的协议才显示（对齐 RelayAccountSupported），新账号需先保存。 */
'use strict';

const SourceAccountBulk = (() => {
  // 支持签到/积分的协议；与服务端 app.RelayAccountSupported() 保持同一清单
  //（加了 qoder：它有每日活动，领取走 POST /sash/api/v1/me/campaigns/<id>/claim）
  const SUPPORTED = ['trae', 'workbuddy', 'qoder', 'doubao'];
  let sourceId = 0;
  let protocol = '';
  let apiBase = '/api/admin';

  const btn = () => document.getElementById('relay-checkin-all');
  const allBtn = () => document.getElementById('relay-credits-all');
  const tipEl = () => document.getElementById('relay-checkin-all-tip');

  function showTip(text) {
    const el = tipEl();
    if (!el) return;
    el.textContent = text || '';
    el.style.display = text ? '' : 'none';
  }

  /** 渠道/协议变化时决定顶部批量按钮显隐：签到仅在有能力的协议显示，
   *  查积分有凭据即显示（点击给明确说明），操作栏任一可用就显示。 */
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

  /** 一键查询全部账号积分：只读、逐个调用行内查询接口就地写回，
   *  新账号（source_id=0）无从查起直接跳过并说明。 */
  async function runAllCredits() {
    const ab = allBtn();
    if (!ab) return;
    if (typeof SourceAccountInfo === 'undefined') return;
    if (!creditsRouteOf()) {
      App.flash('该渠道的上游没有提供积分查询接口', true);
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

  /** 积分查询路由：统一走 relay_credits_refresh（服务端按协议分发），
   *  不按协议分路由——否则新增协议永远没有入口；判据与 SUPPORTED 一致。 */
  function creditsRouteOf() {
    return SUPPORTED.indexOf(protocol) !== -1 ? 'relay_credits_refresh' : '';
  }


  return { init, setProtocol };
})();
