/* ============================================================
   反代渠道弹窗 · 账号行「最近签到时间」与签到状态
   ------------------------------------------------------------
   本文件从 source-modal-account-device.js 拆出，原文件超 200 行硬上限。
   拆法（片段模块 + 主模块编排）：
     本文件        签到时间文案 / 状态码文案 / 行内签到区渲染 / 结果回写
     -modal.js     设备身份二级弹窗（Machine-ID / Session-ID 随机）
     主文件        mount / refresh 编排 + 「设备身份」按钮事件委托

   数据来源：账号行 data-checkin-at / data-checkin-state
            （服务端 relay_sources 下发的时间戳与状态码）
   依赖：无（纯 DOM）；由主模块调用。
   ============================================================ */
'use strict';

const SourceAccountDeviceCheckin = (() => {

  /**
   * 最近签到时间的展示文案。
   *
   * 规则（需求指定）：
   *   今天 → 「今天 HH:MM」
   *   昨天 → 「昨天 HH:MM」
   *   更早 → 「MM-DD HH:MM」（跨年则带年份 YYYY-MM-DD）
   *   从未签到 → 「未签到」
   *
   * 为什么「从未签到」也要出文案（2026-11-23 需求第 2 条）：
   *   原来时间戳为空时整块 display:none 隐藏，管理员看到的是**一片空白**，
   *   无法区分「这个号今天没签」「这个号从来没签过」和「界面坏了」。
   *   现在空时间戳照样给一句明确的「未签到」，配合 data-saved 区分
   *   未保存的新行（那种情况确实无从判断，显示「保存后可见」）。
   *
   * @param {number|string} ts 秒级时间戳（空/0 返回「未签到」）
   */
  function checkinText(ts) {
    const n = Number(ts);
    if (!n || n <= 0) return '未签到';
    const d = new Date(n * 1000);
    if (isNaN(d.getTime())) return '未签到';
    const pad = v => String(v).padStart(2, '0');
    const hm = pad(d.getHours()) + ':' + pad(d.getMinutes());
    const now = new Date();
    // 用「日历日」比较而不是 24 小时差：23:50 签到、次日 00:10 查看应当算「昨天」
    const dayOf = x => x.getFullYear() * 10000 + (x.getMonth() + 1) * 100 + x.getDate();
    const today = dayOf(now);
    const target = dayOf(d);
    const yesterday = dayOf(new Date(now.getFullYear(), now.getMonth(), now.getDate() - 1));
    if (target === today) return '今天 ' + hm;
    if (target === yesterday) return '昨天 ' + hm;
    const md = pad(d.getMonth() + 1) + '-' + pad(d.getDate());
    if (d.getFullYear() === now.getFullYear()) return md + ' ' + hm;
    return d.getFullYear() + '-' + md + ' ' + hm;
  }

  /** 签到状态码 → 人话（鼠标悬停看细节，行内只留时间） */
  function stateText(state) {
    switch (String(state || '')) {
      case 'claimed': return '签到成功';
      case 'already': return '今日已签过';
      case 'failed': return '上次签到失败';
      case 'unsupported': return '该账号无签到活动';
      case 'disabled': return '签到已关闭';
      default: return '';
    }
  }

  /** 渲染单行的签到时间区（文案 + 悬停提示 + data 属性） */
  function renderRow(row) {
    const el = row.querySelector('[data-checkin]');
    if (!el) return;
    // 未保存的新行：服务端没有它的状态，不能谎称「未签到」
    const saved = (row.dataset.accountKey || '') !== '';
    const txt = saved ? checkinText(row.dataset.checkinAt) : '保存后可见';
    if (el.textContent !== txt) el.textContent = txt;
    // 一律显示：空状态本身就是要传达的信息（以前空就隐藏 → 看起来像故障）
    el.style.display = '';
    const st = row.dataset.checkinState || '';
    // 徽标绿/橙的判据必须同时看「时间」和「状态」：
    // 只看时间戳>0 时，签到失败也会点亮绿点，把失败伪装成「今天已签」。
    const ok = st === 'claimed' || st === 'already';
    el.dataset.signed = saved && Number(row.dataset.checkinAt) > 0 && ok ? '1' : '0';
    el.title = saved
      ? ('最近签到：' + txt + (st ? '（' + stateText(st) + '）' : ''))
      : '该账号尚未保存，保存后可看到最近签到时间';
  }

  /**
   * 一键签到 / 单次签到返回后，把结果写回行并立即重绘。
   *
   * 为什么要这个入口（2026-11-23 需求第 2 条）：
   *   服务端 relay_checkin_all 早就回了 last_at，但前端 applyBulk 只把积分
   *   写回行、从不更新 data-checkin-at，于是**刚签完到，行内时间还是打开
   *   弹窗时的旧值**（新账号更是一直空白）——看起来像签到没生效。
   *
   * @param {Array}    items   服务端 items[]（含 account_key / last_at / state）
   * @param {Function} refresh 回写完成后触发的重绘回调
   */
  function applyCheckin(items, refresh) {
    const map = {};
    (items || []).forEach(it => {
      if (it && it.account_key) map[String(it.account_key)] = it;
    });
    document.querySelectorAll('#skey-list .skey-row').forEach(row => {
      const key = row.dataset.accountKey || '';
      if (key === '' || !Object.prototype.hasOwnProperty.call(map, key)) return;
      const it = map[key];
      if (it.last_at) row.dataset.checkinAt = String(it.last_at);
      if (it.state) row.dataset.checkinState = String(it.state);
    });
    if (typeof refresh === 'function') refresh();
  }

  return { checkinText, stateText, renderRow, applyCheckin };
})();
