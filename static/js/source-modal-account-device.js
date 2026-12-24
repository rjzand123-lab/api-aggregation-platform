/* ============================================================
   反代渠道弹窗 · 账号行「设备身份」与「最近签到时间」
   职责：
     1) 设备身份按钮 → 二级弹窗展示该账号的 Machine-ID / Session-ID，
        可分别随机，也可一键同时随机（两个一起换，更像一台新设备）。
     2) 最近签到时间 → 行内显示「今天 09:12」/「昨天 09:12」/「03-21 09:12」。
   为什么单独一个文件：source-modal-account-info.js 已负责身份/积分渲染，
        本文件只管这两个新增控件，职责不重叠（该文件已接近 350 行）。
   数据来源：
     - 设备身份：relay_device_get（读当前值，含「未覆盖=按本机盐派生」状态）
                 relay_device_reset（随机并写入，支持只随机其中一个）
     - 签到时间：账号行 data-checkin-at（服务端 relay_sources 下发的时间戳）
   安全：设备号本身不是凭据，可展示；但一律用 textContent 写入，不拼 HTML。
   依赖：common.js（App.flash/modal）、api.js（Api.call）

   拆分（2026-11-25）：原文件 302 行，超 200 行硬上限，按职责切成 2 个片段模块，
   本文件只保留「对外接口编排」，调用方（SourceAccountDevice.mount / refresh /
   applyCheckin / hasDevice / openDeviceModal / checkinText / stateText）完全不受影响：
     source-modal-account-device-checkin.js  签到时间与状态（checkinText/stateText/applyCheckin）
     source-modal-account-device-modal.js    设备身份二级弹窗（openDeviceModal/hasDevice）
   ============================================================ */
'use strict';

const SourceAccountDevice = (() => {
  /** 当前弹窗上下文（由 mount 注入） */
  let ctx = { call: null, sourceId: 0 };

  /** 刷新全部行的签到时间与设备按钮显隐 */
  function refresh() {
    const proto = currentProtocol();
    document.querySelectorAll('#skey-list .skey-row').forEach(row => {
      // ---- 最近签到时间 ----
      SourceAccountDeviceCheckin.renderRow(row);
      // ---- 设备身份按钮：只有该协议有设备号概念时才显示 ----
      const btn = row.querySelector('[data-device-btn]');
      if (btn) {
        btn.style.display = SourceAccountDeviceModal.hasDevice(proto) ? '' : 'none';
        if (typeof window !== 'undefined' && window.__relayUserSide) {
          btn.textContent = '随机设备身份';
          btn.title = '随机该账号的设备身份（由后台计算，不展示明细）';
        }
      }
    });
  }

  /** 当前弹窗协议（与 SourceAccountInfo 同口径：隐藏下拉是权威来源） */
  function currentProtocol() {
    const sel = document.querySelector('#src-form select[name="protocol"]');
    const v = sel ? String(sel.value || '').trim() : '';
    return v || String(ctx.protocol || '').trim();
  }

  /**
   * 用户端随机设备身份：不展示设备号明文，直接让后端换一组并生效。
   * @param {object} c   当前上下文 { call, sourceId }
   * @param {Element} row .skey-row
   */
  async function randomUserDevice(c, row) {
    const accountKey = row.dataset.accountKey || '';
    const sid = c.sourceId || 0;
    if (!sid) { App.flash('请先保存这个渠道，再随机设备身份', true); return; }
    if (!accountKey) { App.flash('该账号尚未保存，请先保存渠道', true); return; }
    const btn = row.querySelector('[data-device-btn]');
    if (btn) btn.disabled = true;
    try {
      await c.call('relay_device_reset', { source_id: sid, account_key: accountKey, which: 'both' });
      App.flash('设备身份已随机（立即生效）');
    } catch (e) {
      App.flash('随机失败：' + e.message, true);
    } finally {
      if (btn) btn.disabled = false;
    }
  }

  /**
   * 绑定「设备身份」按钮（事件委托，行会被增删所以不逐行绑）
   */
  function bindDeviceButtons() {
    const list = document.getElementById('skey-list');
    if (!list || list.dataset.deviceBound === '1') return;
    list.dataset.deviceBound = '1';
    list.addEventListener('click', ev => {
      const btn = ev.target && ev.target.closest ? ev.target.closest('[data-device-btn]') : null;
      if (!btn) return;
      ev.preventDefault();
      const row = btn.closest('.skey-row');
      if (!row) return;
      if (!ctx.call) { App.flash('面板未就绪，请刷新页面后重试', true); return; }
      if (typeof window !== 'undefined' && window.__relayUserSide) {
        randomUserDevice(ctx, row);
        return;
      }
      SourceAccountDeviceModal.openDeviceModal(row, ctx);
    });
  }

  /**
   * 弹窗挂载后调用。
   * @param {object} o { call: (route, body) => Promise, sourceId: number, protocol: string }
   */
  function mount(o) {
    ctx = {
      call: (o && o.call) || null,
      sourceId: Number(o && o.sourceId) || 0,
      protocol: String((o && o.protocol) || ''),
    };
    bindDeviceButtons();
    refresh();
  }

  return {
    mount, refresh,
    // 签到时间与状态（source-modal-account-device-checkin.js）
    checkinText: ts => SourceAccountDeviceCheckin.checkinText(ts),
    stateText: st => SourceAccountDeviceCheckin.stateText(st),
    applyCheckin: items => SourceAccountDeviceCheckin.applyCheckin(items, refresh),
    // 设备身份（source-modal-account-device-modal.js）
    hasDevice: proto => SourceAccountDeviceModal.hasDevice(proto),
    openDeviceModal: row => SourceAccountDeviceModal.openDeviceModal(row, ctx),
  };
})();
