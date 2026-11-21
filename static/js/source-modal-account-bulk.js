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
  const tipEl = () => document.getElementById('relay-checkin-all-tip');

  function showTip(text) {
    const el = tipEl();
    if (!el) return;
    el.textContent = text || '';
    el.style.display = text ? '' : 'none';
  }

  /** 渠道/协议变化时决定按钮是否出现（没有签到能力的协议直接隐藏） */
  function setProtocol(p) {
    protocol = String(p || '').trim();
    const ok = SUPPORTED.indexOf(protocol) !== -1;
    const b = btn();
    if (b) b.style.display = ok ? '' : 'none';
    // 整条「账号操作」栏一起显隐：不支持签到的渠道不该留下一条空壳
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
    setProtocol(o.protocol || '');
  }

  return { init, setProtocol };
})();