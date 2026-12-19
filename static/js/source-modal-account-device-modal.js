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
   */
  const RELAY_PROTOCOLS = ['trae', 'kiro', 'workbuddy', 'gemini-cli', 'qoder', 'qwen-code', 'iflow'];

  const hasDevice = proto => RELAY_PROTOCOLS.indexOf(String(proto || '').trim()) !== -1;

  /** 短显示：前 8 位 + 省略号（完整值放 title 与弹窗里的代码块） */
  const short = s => (s && s.length > 10 ? s.slice(0, 8) + '…' : (s || ''));

  /**
   * 打开某账号的「设备身份」二级弹窗。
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
        <div id="dev-trae-wrap" style="display:none;margin:12px 0;">
          <p class="hint" id="dev-trae-warn" style="color:var(--warn,#d9a441);"></p>
          <table class="table" style="width:100%;font-size:12px;">
            <thead><tr><th>参数</th><th>实际发送值</th><th>范围</th></tr></thead>
            <tbody id="dev-trae-body"></tbody>
          </table>
          <details style="margin-top:10px;">
            <summary style="cursor:pointer;">登录设备信息</summary>
            <div id="dev-trae-login" class="hint" style="margin-top:6px;word-break:break-all;"></div>
          </details>
        </div>
        <div id="dev-generic-wrap">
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
    const traeWrap = document.getElementById('dev-trae-wrap');
    const genericWrap = document.getElementById('dev-generic-wrap');
    const traeBody = document.getElementById('dev-trae-body');
    const traeWarn = document.getElementById('dev-trae-warn');
    const traeLogin = document.getElementById('dev-trae-login');

    /** 渲染 Trae 实际发送参数（逐项，textContent 写入） */
    const renderTrae = t => {
      if (!t || !Array.isArray(t.items)) return;
      if (traeBody) {
        traeBody.textContent = '';
        t.items.forEach(it => {
          const tr = document.createElement('tr');
          const td1 = document.createElement('td');
          td1.textContent = it.label || it.name || '';
          td1.title = it.name || '';
          const td2 = document.createElement('td');
          td2.className = 'mono';
          td2.style.wordBreak = 'break-all';
          td2.textContent = it.value || '（未发送）';
          const td3 = document.createElement('td');
          td3.textContent = it.scope_text || '';
          tr.append(td1, td2, td3);
          traeBody.appendChild(tr);
        });
      }
      if (traeWarn) traeWarn.textContent = (t.warnings || []).join(' ');
      if (traeLogin) {
        const l = t.login || {};
        traeLogin.textContent = '';
        [
          ['账号 UID', l.user_id], ['账号名', l.username], ['登录设备号', l.device_id],
          ['登录机器码', l.machine_id], ['设备名', l.device_name],
          ['设备型号', l.device_model], ['登录密钥', l.has_key ? '已保存' : '缺失'],
        ].forEach(pair => {
          const p = document.createElement('div');
          p.textContent = pair[0] + '：' + (pair[1] || '（空）');
          traeLogin.appendChild(p);
        });
      }
    };

    const isTrae = !!(cur.trae && Array.isArray(cur.trae.items));
    if (isTrae) {
      if (traeWrap) traeWrap.style.display = '';
      if (genericWrap) genericWrap.style.display = 'none';
      renderTrae(cur.trae);
      const randAll = document.getElementById('dev-rand-all');
      if (randAll) randAll.textContent = '换一个设备号';
      const restore = document.getElementById('dev-restore');
      if (restore) restore.title = '删除单独设置的设备号，回到该账号登录设备号';
    }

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

    /** 重新读取并刷新弹窗（Trae 改设备号后表格需同步） */
    const reload = async () => {
      try {
        const d = await ctx.call('relay_device_get', { source_id: sid, account_key: accountKey });
        if (isTrae && d && d.trae) renderTrae(d.trae);
      } catch (e) { /* 刷新失败不打断当前弹窗 */ }
    };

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
        await reload();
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
        await reload();
        App.flash('已恢复默认设备号');
      } catch (e) {
        App.flash('恢复失败：' + e.message, true);
      }
    });

    void close;
  }

  return { RELAY_PROTOCOLS, hasDevice, short, openDeviceModal };
})();
