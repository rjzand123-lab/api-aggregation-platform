/* ============================================================
   管理后台 · 反代账号签到/积分交互（admin/sources.html 的折叠明细行）
   （2026-12-07 渠道合并：反代渠道页并入 API源 页，本模块随迁）
   职责：
     1) 明细行里每个账号的「自动签到时间窗口保存」与「刷新积分」；
     2) 明细行顶部「一键签到（全部账号）」：一次给该渠道所有已保存账号各签一次，
        并把刷新后的积分回写（服务端 relay_checkin_all 返回 items[]）。
   用事件委托挂一次（渲染层每次重绘 innerHTML，不能逐行绑）。
   依赖：common.js（App.flash）、api.js（Api.call）
   ============================================================ */
'use strict';

const RelayAccounts = (() => {
  /** 从被点按钮向上找账号容器，取出源/账号与窗口控件 */
  function readBox(btn) {
    const box = btn.closest('.relay-acc');
    if (!box) return null;
    return {
      box,
      sourceId: Number(box.dataset.src || 0),
      accountKey: box.dataset.acc || '',
      enabled: !!box.querySelector('.relay-ck-en')?.checked,
      start: (box.querySelector('.relay-ck-start')?.value || '').trim(),
      end: (box.querySelector('.relay-ck-end')?.value || '').trim()
    };
  }

  async function saveCheckin(btn, reload) {
    const v = readBox(btn);
    if (!v || !v.sourceId || !v.accountKey) return;
    if (!v.start || !v.end) { App.flash('请填写签到的开始与结束时间', true); return; }
    btn.disabled = true;
    try {
      const r = await Api.call('/api/admin.php?route=relay_checkin_save', {
        method: 'POST',
        body: { source_id: v.sourceId, account_key: v.accountKey, enabled: v.enabled, start: v.start, end: v.end },
        csrf: true
      });
      App.flash(r.message || '已保存');
      reload();
    } catch (e) {
      App.flash(e.message, true);
    } finally {
      btn.disabled = false;
    }
  }

  /**
   * 批量设置本渠道所有账号的「自动签到」开关并逐个保存。
   *
   * 为什么需要（2026-11-26 用户反馈）：原来每个账号块各有独立的勾选框与
   * 保存按钮，6 个账号要勾 6 次、点 6 次保存；漏掉任何一个，那个账号就
   * 永远不参与自动签到，且界面上看不出来（勾选框空着而已）。
   *
   * 用「逐个调用既有单账号接口」而不是新开一个批量路由：
   * 服务端 relay_checkin_save 已含时间窗校验与 next_checkin_at 重排，
   * 批量路由等于把同一套逻辑再写一遍，反而容易漂移。账号数是个位数，
   * 串行几次请求的代价可以忽略。
   *
   * @param {boolean} on       true=全部勾上，false=全部取消
   * @param {Element} btn      触发按钮（用于禁用与文案）
   * @param {Function} reload  保存后重新拉数据
   */
  async function bulkCheckin(on, btn, reload) {
    const srcId = Number(btn.dataset.src || 0);
    if (!srcId) { App.flash('找不到该渠道的 ID，请刷新页面重试', true); return; }
    const box = btn.closest('[data-detail]');
    const tip = box ? box.querySelector('[data-ck-all-tip]') : null;
    const rows = box ? [...box.querySelectorAll('.relay-acc')] : [];
    if (!rows.length) { App.flash('该渠道没有账号', true); return; }

    const label = btn.textContent;
    btn.disabled = true;
    btn.textContent = on ? '开启中…' : '关闭中…';
    if (tip) tip.textContent = '正在' + (on ? '开启' : '关闭') + '全部 ' + rows.length + ' 个账号的自动签到…';

    let ok = 0;
    const bad = [];
    for (const row of rows) {
      const accountKey = row.dataset.acc || '';
      if (!accountKey) continue;
      // 时间窗沿用该行当前输入框的值（管理员可能刚改过），空则用默认全天
      const start = (row.querySelector('.relay-ck-start')?.value || '00:00').trim();
      const end = (row.querySelector('.relay-ck-end')?.value || '23:59').trim();
      try {
        await Api.call('/api/admin.php?route=relay_checkin_save', {
          method: 'POST',
          body: { source_id: srcId, account_key: accountKey, enabled: on ? 1 : 0, start, end },
          csrf: true
        });
        ok++;
      } catch (e) {
        bad.push(accountKey + '：' + (e.message || '失败'));
      }
    }

    btn.disabled = false;
    btn.textContent = label;
    const msg = '已' + (on ? '开启' : '关闭') + ' ' + ok + '/' + rows.length + ' 个账号的自动签到'
      + (bad.length ? '；失败：' + bad.join('；') : '');
    if (tip) tip.textContent = msg;
    App.flash(msg, bad.length > 0);
    reload();
  }

  async function refreshCredits(btn, reload) {
    const v = readBox(btn);
    if (!v || !v.sourceId || !v.accountKey) return;
    btn.disabled = true;
    btn.textContent = '刷新中…';
    try {
      const r = await Api.call('/api/admin.php?route=relay_credits_refresh', {
        method: 'POST',
        body: { source_id: v.sourceId, account_key: v.accountKey },
        csrf: true
      });
      const bits = [];
      if (r.remain !== null && r.remain !== undefined) bits.push('剩余 ' + r.remain);
      if (r.total !== null && r.total !== undefined) bits.push('总额 ' + r.total);
      if (r.consumed !== null && r.consumed !== undefined) bits.push('已用 ' + r.consumed);
      App.flash(bits.length ? bits.join(' · ') : (r.message || '积分已刷新'));
      reload();
    } catch (e) {
      App.flash(e.message, true);
    } finally {
      btn.disabled = false;
      btn.textContent = '刷新积分';
    }
  }

  /** 「一键签到（全部账号）」：给该渠道所有已保存账号各签一次，并顺手刷新积分 */
  async function checkinAll(btn, reload) {
    const srcId = Number(btn.dataset.src || 0);
    const box = btn.closest('[data-detail]');
    const tip = box ? box.querySelector('[data-ck-all-tip]') : null;
    if (!srcId) { App.flash('找不到该渠道的 ID，请刷新页面重试', true); return; }
    btn.disabled = true;
    const label = btn.textContent;
    btn.textContent = '签到中…';
    if (tip) tip.textContent = '正在给该渠道所有账号签到并刷新积分，可能需要几秒…';
    try {
      const r = await Api.call('/api/admin.php?route=relay_checkin_all', {
        method: 'POST', body: { source_id: srcId }, csrf: true
      });
      const items = Array.isArray(r.items) ? r.items : [];
      const bad = items.filter(it => it.state !== 'claimed' && it.state !== 'already');
      let msg = r.message || '签到完成';
      if (bad.length) {
        msg += '；' + bad.map(it => (it.account || it.account_key) + '：' + (it.message || it.state)).join('；');
      }
      if (tip) tip.textContent = msg;
      App.flash(msg, bad.length > 0);
      reload();
    } catch (e) {
      if (tip) tip.textContent = '签到失败：' + e.message;
      App.flash(e.message, true);
    } finally {
      btn.disabled = false;
      btn.textContent = label;
    }
  }

  /** 只挂一次：view 是常驻容器，重绘不会丢委托 */
  function bind(view, reload) {
    if (!view) return;
    view.addEventListener('click', e => {
      const allBtn = e.target.closest('[data-ck-all]');
      if (allBtn) { e.preventDefault(); checkinAll(allBtn, reload); return; }
      const bulkBtn = e.target.closest('[data-ck-bulk]');
      if (bulkBtn) {
        e.preventDefault();
        bulkCheckin(bulkBtn.dataset.ckBulk === '1', bulkBtn, reload);
        return;
      }
      const saveBtn = e.target.closest('[data-ck-save]');
      if (saveBtn) { e.preventDefault(); saveCheckin(saveBtn, reload); return; }
      const refreshBtn = e.target.closest('[data-ck-refresh]');
      if (refreshBtn) { e.preventDefault(); refreshCredits(refreshBtn, reload); return; }
      // 单账号可用性测试：真实发一次对话，成功/失败都会写回该账号块下方
      const testBtn = e.target.closest('[data-test-acc]');
      if (testBtn) {
        e.preventDefault();
        RelayTraeTest.run(testBtn, reload);
      }
    });
  }

  return { bind };
})();