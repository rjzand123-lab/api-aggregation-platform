/* ============================================================
   反代渠道弹窗 · 账号行「设备身份」二级弹窗
   ------------------------------------------------------------
   本文件从 source-modal-account-device.js 拆出，原文件超 200 行硬上限。
   拆法（片段模块 + 主模块编排）：
     本文件        设备身份弹窗（Machine-ID / Session-ID 读取与随机）
     -checkin.js   最近签到时间与签到状态
     主文件        mount / refresh 编排 + 「设备身份」按钮事件委托

   为什么两个字段各自可随机，也可一键同时随机：上游风控看的是
   「机器 + 会话」这一对，只换其中一个可能被识别成「同一台机器的新会话」，
   两个一起换才是干净设备。

   数据来源：relay_device_get（读当前值，含「未覆盖=按本机盐派生」状态）
            relay_device_reset（随机并写入，支持只随机其中一个）
            relay_device_clear（恢复默认：删除覆盖档）
   安全：设备号本身不是凭据，可展示；但一律用 textContent 写入，不拼 HTML。
   依赖：common.js（App.flash/modal）
   ============================================================ */
'use strict';

const SourceAccountDeviceModal = (() => {
  /**
   * 该协议是否有「设备身份」概念。
   *
   * 2026-11-23（需求第 9 条）：所有反代协议都给这个按钮。
   *
   * 为什么不再按协议白名单：设备号覆盖档本身是通用的（relay_account_state 的
   * device_machine/device_session 对任何账号都能存），转发侧也是"有覆盖就用覆盖"
   * 的通用逻辑。按协议硬编码白名单的结果是——新增一家反代渠道时忘了加进清单，
   * 那个渠道就永远看不到设备身份按钮（而它明明可以用）。
   *
   * 由 app.RelayProtocols() 的同一份清单驱动（前端拿不到后端常量，
   * 所以这里保持同一组协议名，并在注释里标注单一来源）。
   */
  const RELAY_PROTOCOLS = ['trae', 'kiro', 'workbuddy', 'gemini-cli', 'qoder', 'qwen-code', 'iflow'];

  const hasDevice = proto => RELAY_PROTOCOLS.indexOf(String(proto || '').trim()) !== -1;

  /** 短显示：前 8 位 + 省略号（完整值放 title 与弹窗里的代码块） */
  const short = s => (s && s.length > 10 ? s.slice(0, 8) + '…' : (s || ''));

  /**
   * 打开某账号的「设备身份」二级弹窗。
   *
   * @param {Element}  row  .skey-row
   * @param {object}   ctx  { call, sourceId }
   */
  async function openDeviceModal(row, ctx) {
    const accountKey = row.dataset.accountKey || '';
    const sid = ctx.sourceId || 0;
    if (!sid) { App.flash('请先保存这个渠道，再查看设备身份', true); return; }
    if (!accountKey) { App.flash('该账号尚未保存，请先保存渠道', true); return; }

    // 先取当前值（可能是覆盖档，也可能是「按本机盐派生」的默认值）
    let cur = {};
    try {
      cur = await ctx.call('relay_device_get', { source_id: sid, account_key: accountKey });
    } catch (e) {
      App.flash('读取设备身份失败：' + e.message, true);
      return;
    }

    const close = App.modal(`
      <div class="modal" style="max-width:560px;">
        <button class="modal-close" data-close>×</button>
        <h3>设备身份</h3>
        <p class="modal-sub">上游把设备号当风控维度。账号被标记时换一组干净的设备号往往就能恢复，
          只影响这个账号（不影响站内其它账号）。</p>
        <div style="margin:14px 0;">
          <label style="display:block;margin-bottom:6px;">Machine-ID</label>
          <div style="display:flex;gap:8px;align-items:center;">
            <code class="mono" id="dev-machine"
              style="flex:1;padding:9px 12px;word-break:break-all;background:var(--bg-2);border-radius:8px;"></code>
            <button type="button" class="btn sm ghost" id="dev-machine-rand" title="只随机这一个">随机</button>
          </div>
        </div>
        <div style="margin:14px 0;">
          <label style="display:block;margin-bottom:6px;">Session-ID</label>
          <div style="display:flex;gap:8px;align-items:center;">
            <code class="mono" id="dev-session"
              style="flex:1;padding:9px 12px;word-break:break-all;background:var(--bg-2);border-radius:8px;"></code>
            <button type="button" class="btn sm ghost" id="dev-session-rand" title="只随机这一个">随机</button>
          </div>
        </div>
        <p class="hint" id="dev-tip"></p>
        <div class="modal-actions">
          <button type="button" class="btn ghost" data-close>关闭</button>
          <button type="button" class="btn" id="dev-restore" title="删除覆盖档，回到按本机盐派生">恢复默认</button>
          <button type="button" class="btn primary" id="dev-rand-all">一键随机（两个都换）</button>
        </div>
      </div>`);

    const mEl = document.getElementById('dev-machine');
    const sEl = document.getElementById('dev-session');
    const tipEl = document.getElementById('dev-tip');

    /** 把一组设备号写进弹窗 */
    const render = d => {
      if (mEl) mEl.textContent = d.machine_id || '（按本机盐派生，未单独设置）';
      if (sEl) sEl.textContent = d.session_id || '（按本机盐派生，未单独设置）';
      if (mEl && d.machine_id) mEl.title = d.machine_id;
      if (sEl && d.session_id) sEl.title = d.session_id;
      if (tipEl) {
        tipEl.textContent = d.overridden
          ? '当前使用为该账号单独设置的一组设备号（已生效）。'
          : '当前沿用「按本机盐 + 账号」派生的默认设备号。点随机可只影响该账号。';
      }
    };
    render(cur);

    /**
     * 随机设备号。
     * @param {'machine'|'session'|'both'} which
     */
    const doRandom = async which => {
      const btns = ['dev-machine-rand', 'dev-session-rand', 'dev-rand-all', 'dev-restore']
        .map(id => document.getElementById(id)).filter(Boolean);
      btns.forEach(b => { b.disabled = true; });
      const label = tipEl ? tipEl.textContent : '';
      if (tipEl) tipEl.textContent = '正在随机…';
      try {
        const r = await ctx.call('relay_device_reset', {
          source_id: sid, account_key: accountKey, which,
        });
        render({
          machine_id: r.machine_id,
          session_id: r.session_id,
          overridden: true,
        });
        if (tipEl) {
          tipEl.textContent = which === 'both'
            ? '已同时随机 Machine-ID 与 Session-ID（立即生效）。'
            : (which === 'machine' ? '已随机 Machine-ID（Session-ID 保持不变）。' : '已随机 Session-ID（Machine-ID 保持不变）。');
        }
        App.flash('设备身份已更新');
      } catch (e) {
        if (tipEl) tipEl.textContent = label || '';
        App.flash('随机失败：' + e.message, true);
      } finally {
        btns.forEach(b => { b.disabled = false; });
      }
    };

    document.getElementById('dev-machine-rand').addEventListener('click', () => doRandom('machine'));
    document.getElementById('dev-session-rand').addEventListener('click', () => doRandom('session'));
    document.getElementById('dev-rand-all').addEventListener('click', () => doRandom('both'));
    document.getElementById('dev-restore').addEventListener('click', async () => {
      try {
        await ctx.call('relay_device_clear', { source_id: sid, account_key: accountKey });
        render({ overridden: false });
        App.flash('已恢复默认设备号');
      } catch (e) {
        App.flash('恢复失败：' + e.message, true);
      }
    });

    void close;
  }

  return { RELAY_PROTOCOLS, hasDevice, short, openDeviceModal };
})();
