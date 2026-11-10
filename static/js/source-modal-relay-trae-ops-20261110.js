/* ============================================================
   API聚合网站 · API源弹窗「反代接口」面板 · Trae 操作区
   职责：Trae 渠道的四个凭据操作——查询剩余积分、签到、获取模型列表（含倍率）、
         查看倍率表。从 source-modal-relay-trae-*.js 拆出，保持单文件 ≤200 行。
   说明：Trae 上游只给「已消耗/总额」，剩余由后端相减；
         倍率 ×0 表示当前免费，数字越低越便宜。
   依赖：由 RelayTrae.bind 注入 call / currentCred / ctx / needCred / showTip / showBill
   ============================================================ */
'use strict';

const RelayTraeOps = (() => {
  let c = null;

  function bind(opts) {
    c = opts || {};
  /** 查询剩余积分/额度 */
  document.getElementById('relay-trae-credits')?.addEventListener('click', async () => {
    const cred = needCred(); if (!cred) return;
    const btn = document.getElementById('relay-trae-credits');
    btn.disabled = true; btn.textContent = '查询中…';
    showBill('正在查询剩余积分…');
    try {
      const r = await call('trae_credits', { credential: cred });
      const bits = [];
      if (r.remain !== null && r.remain !== undefined) bits.push('剩余 ' + r.remain);
      if (r.total !== null && r.total !== undefined) bits.push('总额 ' + r.total);
      if (r.consumed !== null && r.consumed !== undefined) bits.push('已用 ' + r.consumed);
      if (r.ratio !== null && r.ratio !== undefined) bits.push('消耗比例 ' + r.ratio);
      showBill(bits.length ? bits.join(' · ') : (r.message || '未返回额度信息'));
    } catch (e) {
      showBill('查询失败：' + e.message);
    } finally {
      btn.disabled = false; btn.textContent = '查询积分';
    }
  });

  /** 签到（先查状态，能签就签） */
  document.getElementById('relay-trae-checkin')?.addEventListener('click', async () => {
    const cred = needCred(); if (!cred) return;
    const btn = document.getElementById('relay-trae-checkin');
    btn.disabled = true; btn.textContent = '签到中…';
    showBill('正在查询签到状态…');
    try {
      const s = await call('trae_checkin', { credential: cred });
      if (s.enable === false) { showBill('Trae 当前未开放签到'); return; }
      if (s.checkedIn) { showBill('今天已签到' + (s.credits ? '（可得 ' + s.credits + ' 积分）' : '')); return; }
      showBill('今天未签到，正在领取…');
      const r = await call('trae_checkin', { credential: cred, action: 'claim' });
      showBill(r.message || '签到完成');
    } catch (e) {
      showBill('签到失败：' + e.message);
    } finally {
      btn.disabled = false; btn.textContent = '签到';
    }
  });

  /** 获取模型列表（含倍率，写回主弹窗） */
  document.getElementById('relay-trae-models')?.addEventListener('click', async () => {
    const cred = needCred(); if (!cred) return;
    const btn = document.getElementById('relay-trae-models');
    btn.disabled = true; btn.textContent = '获取中…';
    showTip('正在验证凭据并拉取模型目录（含倍率）…');
    try {
      const r = await call('trae_probe', { credential: cred });
      const list = r.models || [];
      if (ctx.onModels) ctx.onModels(list);
      showTip((r.message || '凭据可用') + '；勾选后保存生效');
    } catch (e) {
      showTip('获取失败：' + e.message);
    } finally {
      btn.disabled = false; btn.textContent = '获取模型列表（含倍率）';
    }
  });

  /** 只查看倍率表（不覆盖模型列表） */
  document.getElementById('relay-trae-rates')?.addEventListener('click', async () => {
    const cred = needCred(); if (!cred) return;
    const btn = document.getElementById('relay-trae-rates');
    btn.disabled = true; btn.textContent = '查询中…';
    showTip('正在拉取倍率注册表…');
    try {
      const r = await call('trae_rates', { credential: cred });
      const rates = r.rates || {};
      const ids = Object.keys(rates).sort();
      const lines = ids.slice(0, 12).map(id => {
        const v = rates[id] || {};
        const rate = v.rate === null || v.rate === undefined ? '未知' : ('×' + v.rate);
        return id + ' ' + rate;
      });
      showTip((r.message || '') + '\n' + lines.join('\n') + (ids.length > 12 ? '\n… 共 ' + ids.length + ' 个' : ''));
    } catch (e) {
      showTip('获取失败：' + e.message);
    } finally {
      btn.disabled = false; btn.textContent = '查看倍率表';
    }
  });
  }

  return { bind };
})();
