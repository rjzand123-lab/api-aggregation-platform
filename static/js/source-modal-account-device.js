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
   ============================================================ */
'use strict';

const SourceAccountDevice = (() => {
  /** 当前弹窗上下文（由 mount 注入） */
  let ctx = { call: null, sourceId: 0 };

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

  /** 刷新全部行的签到时间与设备按钮显隐 */
  function refresh() {
    const proto = currentProtocol();
    document.querySelectorAll('#skey-list .skey-row').forEach(row => {
      // ---- 最近签到时间 ----
      const el = row.querySelector('[data-checkin]');
      if (el) {
        // 未保存的新行：服务端没有它的状态，不能谎称「未签到」
        const saved = (row.dataset.accountKey || '') !== '';
        const txt = saved ? checkinText(row.dataset.checkinAt) : '保存后可见';
        if (el.textContent !== txt) el.textContent = txt;
        // 一律显示：空状态本身就是要传达的信息（以前空就隐藏 → 看起来像故障）
        el.style.display = '';
        el.dataset.signed = saved && Number(row.dataset.checkinAt) > 0 ? '1' : '0';
        const st = row.dataset.checkinState || '';
        el.title = saved
          ? ('最近签到：' + txt + (st ? '（' + stateText(st) + '）' : ''))
          : '该账号尚未保存，保存后可看到最近签到时间';
      }
      // ---- 设备身份按钮：只有该协议有设备号概念时才显示 ----
      const btn = row.querySelector('[data-device-btn]');
      if (btn) btn.style.display = hasDevice(proto) ? '' : 'none';
    });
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

  /**
   * 一键签到 / 单次签到返回后，把结果写回行并立即重绘。
   *
   * 为什么要这个入口（2026-11-23 需求第 2 条）：
   *   服务端 relay_checkin_all 早就回了 last_at，但前端 applyBulk 只把积分
   *   写回行、从不更新 data-checkin-at，于是**刚签完到，行内时间还是打开
   *   弹窗时的旧值**（新账号更是一直空白）——看起来像签到没生效。
   *
   * @param {Array} items 服务端 items[]（含 account_key / last_at / state）
   */
  function applyCheckin(items) {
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
    refresh();
  }

  /** 当前弹窗协议（与 SourceAccountInfo 同口径：隐藏下拉是权威来源） */
  function currentProtocol() {
    const sel = document.querySelector('#src-form select[name="protocol"]');
    const v = sel ? String(sel.value || '').trim() : '';
    return v || String(ctx.protocol || '').trim();
  }

  /** 短显示：前 8 位 + 省略号（完整值放 title 与弹窗里的代码块） */
  const short = s => (s && s.length > 10 ? s.slice(0, 8) + '…' : (s || ''));

  /**
   * 打开某账号的「设备身份」二级弹窗。
   *
   * 两个字段各自可随机，也可一键同时随机：上游风控看的是「机器 + 会话」这一对，
   * 只换其中一个可能被识别成「同一台机器的新会话」，两个一起换才是干净设备。
   */
  async function openDeviceModal(row) {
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
      openDeviceModal(row);
    });
  }

  /**
   * 弹窗挂载后调用。
   * @param {object} o
   * @param {Function} o.call       (route, body) => Promise
   * @param {number}   o.sourceId   源 id（新增为 0）
   * @param {string}   o.protocol   源协议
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

  return { mount, refresh, checkinText, stateText, applyCheckin, hasDevice, openDeviceModal };
})();
