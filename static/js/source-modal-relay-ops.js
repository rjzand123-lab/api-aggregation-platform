/* ============================================================
   API聚合网站 · API源弹窗「反代接口」操作区（积分/模型/档位）
   从 source-modal-relay.js 抽出（该文件曾超 200 行规则）。
   这些操作都围绕「一次上游调用」，与登录流程（拿凭据）职责不同，故分开。
   依赖：window.RelayOps.create(ctx)，ctx 由 relay 面板注入
   ============================================================ */
'use strict';

const RelayOps = (() => {

  /**
   * @param {object} c
   * @param {Function} c.call        (route, body) => Promise
   * @param {Function} c.currentCred () => string
   * @param {object}   c.ctx         面板上下文（onModels / firstEnabledModel）
   */
  function create(c) {
    // 解构出宿面板提供的三个依赖，下面的函数体沿用这些名字，保持可读
    const { call, currentCred, ctx, setCredential } = c;

    // 登录轮询定时器随操作区生命周期管理（切走 Tab 时由 detach 调 stopPoll 停掉）
    let timer = null;
    const stopPoll = () => { if (timer) { clearInterval(timer); timer = null; } };

    /** 需要凭据的操作（积分/签到/档位）统一前置检查 */
    const needCred = () => {
      const c = currentCred();
      if (!c) { App.flash('请先登录获取凭据，或手动粘贴凭据 JSON', true); return null; }
      return c;
    };

  /** 登录：拿授权链接并开始轮询 */
  async function login() {
    stopPoll();
    const region = document.getElementById('relay-region').value;
    const btn = document.getElementById('relay-login');
    const box = document.getElementById('relay-login-box');
    const tip = document.getElementById('relay-login-tip');
    btn.disabled = true; btn.textContent = '发起中…';
    try {
      const r = await call('wb_login_start', { region });
      box.style.display = 'block';
      const a = document.getElementById('relay-authurl');
      a.href = r.authUrl; a.textContent = '点击打开授权链接 →';
      tip.textContent = '等待授权中…（最长 15 分钟）';
      btn.textContent = '等待授权…';
      let left = Math.max(1, Math.floor((r.ttl || 900) / 2));
      timer = setInterval(async () => {
        if (left-- <= 0) { stopPoll(); tip.textContent = '授权码已过期，请重新点「登录获取凭据」'; resetBtn(); return; }
        try {
          const p = await call('wb_login_poll', { state: r.state, region });
          if (p.status === 'ready') {
            stopPoll(); resetBtn();
            tip.textContent = '登录成功' + (p.nickname ? '：' + p.nickname : '');
            setCredential(p.credential, '已登录' + (p.nickname ? '（' + p.nickname + '）' : '') + '，凭据会自动续期');
            box.style.display = 'none';
          }
        } catch (e) { /* 单次轮询失败不终止，等下一轮 */ }
      }, 2000);
    } catch (err) {
      tip.textContent = '发起失败：' + err.message;
      box.style.display = 'block';
      resetBtn();
    }
  }
  const resetBtn = () => {
    const btn = document.getElementById('relay-login');
    if (btn) { btn.disabled = false; btn.textContent = '登录获取凭据'; }
  };


    /** 从 API 获取模型（带倍率/视觉/工具能力），交给主面板渲染 */
    async function fetchModels() {
      const c = needCred(); if (!c) return;
      const tip = document.getElementById('relay-probe-tip');
      tip.className = 'relay-tip';
      tip.style.display = 'block'; tip.textContent = '获取模型中…';
      try {
        const r = await call('wb_fetch_models', { credential: c });
        if (ctx.onModels) ctx.onModels(r.models || [], r.url || '');
        const n = (r.models || []).length;
        if (n === 0) {
          tip.className = 'relay-tip is-warn';
          tip.textContent = '上游未返回任何模型' + (r.url ? '（请求地址：' + r.url + '）' : '');
        } else {
          tip.className = 'relay-tip is-ok';
          tip.textContent = '已从 ' + (r.url || '上游') + ' 获取 ' + n
            + ' 个模型；倍率已在下方列表显示（越低越便宜）';
        }
      } catch (e) {
        tip.className = 'relay-tip is-err';
        tip.textContent = '获取失败：' + e.message;
      }
    }

    /** 实测某模型支持的思考档位 */
    async function probe() {
      const c = needCred(); if (!c) return;
      const tip = document.getElementById('relay-effort-tip');
      const model = ctx.firstEnabledModel ? ctx.firstEnabledModel() : '';
      if (!model) { App.flash('请先在下方模型列表中勾选至少一个模型', true); return; }
      tip.className = 'relay-tip';
      tip.style.display = 'block'; tip.textContent = '正在实测「' + model + '」的思考档位（会消耗少量积分）…';
      try {
        const r = await call('wb_probe_effort', { credential: c, model });
        let msg;
        if (r.validation === 'validating') {
          msg = r.efforts && r.efforts.length
            ? '「' + model + '」支持档位：' + r.efforts.join(' / ') + '（实测 ' + r.requests + ' 次请求）'
            : '「' + model + '」实测不支持任何档位';
        } else if (r.validation === 'non-validating') {
          msg = '「' + model + '」不校验思考档位——传什么都会被接受，因此档位对该模型无意义';
        } else {
          msg = '无法判定（' + (r.reason || '上游响应异常') + '）';
          tip.className = 'relay-tip is-warn';
        }
        tip.textContent = msg;
      } catch (e) {
        tip.className = 'relay-tip is-err';
        tip.textContent = '实测失败：' + e.message;
      }
    }

    /**
     * 设备身份设置：给选中的账号换一组新设备号。
     *
     * 下拉里的账号来自「账号凭据」区每一行的 account_key：
     *   - 已保存的账号有 account_key（服务端派生，uid 或 k: 前缀）
     *   - 新加未保存的行还没有，先保存再换
     */
    function bindDevice() {
      const sel = document.getElementById('relay-device-account');
      const btn = document.getElementById('relay-device-reset');
      const tip = document.getElementById('relay-device-tip');
      const out = document.getElementById('relay-device-result');
      if (!sel || !btn) return;

      const collect = () => {
        const rows = Array.from(document.querySelectorAll('#skey-list .skey-row'));
        sel.innerHTML = rows.map((row, i) => {
          const key = row.dataset.accountKey || '';
          const note = (row.querySelector('.skey-note') || {}).value || '';
          const label = note || (key ? key.slice(0, 12) : '未保存账号 ' + (i + 1));
          // 没有 account_key 的行不能换设备号（服务端定位不到）
          return `<option value="${escAttr(key)}"${key ? '' : ' disabled'}>${escAttr(label)}${key ? '' : '（需先保存）'}</option>`;
        }).join('') || '<option value="">还没有账号</option>';
        if (tip) {
          tip.textContent = rows.some(r => r.dataset.accountKey)
            ? '选一个账号，点右侧按钮即可为该账号换一组新的设备号（只影响该账号）。'
            : '还没有已保存的账号——先把凭据保存，再回来换设备号。';
        }
      };

      sel.addEventListener('focus', collect);
      sel.addEventListener('mousedown', collect);
      collect();

      btn.addEventListener('click', async () => {
        const accountKey = sel.value || '';
        if (!accountKey) { App.flash('请先选择一个已保存的账号', true); return; }
        const sid = ctx.sourceId ? ctx.sourceId() : 0;
        if (!sid) { App.flash('请先保存这个渠道，再更换设备号', true); return; }
        btn.disabled = true;
        const label = btn.textContent;
        btn.textContent = '更换中…';
        try {
          const r = await call('relay_device_reset', { source_id: sid, account_key: accountKey });
          if (out) {
            out.style.display = '';
            out.textContent = '已更换：Machine-ID ' + String(r.machine_id || '').slice(0, 12)
              + '… / Session-ID ' + String(r.session_id || '').slice(0, 12) + '…（立即生效）';
          }
        } catch (e) {
          App.flash('更换失败：' + e.message, true);
        } finally {
          btn.disabled = false;
          btn.textContent = label;
        }
      });
    }

    /** 自动化设置：积分刷新间隔 + 签到模式 */
    function bindAutomation() {
      const sel = document.getElementById('relay-credits-interval');
      const customWrap = document.getElementById('relay-credits-custom-wrap');
      const customInput = document.getElementById('relay-credits-custom');
      const cTip = document.getElementById('relay-credits-interval-tip');
      const modeSel = document.getElementById('relay-checkin-mode');
      const fixedWrap = document.getElementById('relay-checkin-fixed-wrap');
      const timeInput = document.getElementById('relay-checkin-time');
      const mTip = document.getElementById('relay-checkin-mode-tip');
      const sid = ctx.sourceId ? ctx.sourceId() : 0;

      /** 把下拉的值换算成秒（自定义读输入框分钟数） */
      const intervalSeconds = () => {
        const v = sel ? sel.value : '';
        if (v === 'custom') {
          const m = Number(customInput ? customInput.value : 0);
          return Math.max(1, Math.min(1440, m || 5)) * 60;
        }
        return Number(v) || 300;
      };

      const syncCustom = () => {
        if (customWrap) customWrap.style.display = (sel && sel.value === 'custom') ? '' : 'none';
      };
      if (sel) sel.addEventListener('change', () => { syncCustom(); saveCreditsInterval(); });
      if (customInput) customInput.addEventListener('change', saveCreditsInterval);

      // 首次加载：读服务端当前值回填
      call('relay_credits_settings', {}).then(r => {
        const sec = Number(r.interval) || 300;
        if (sel) {
          const hit = Array.from(sel.options).find(o => Number(o.value) === sec);
          if (hit) sel.value = String(sec);
          else { sel.value = 'custom'; if (customInput) customInput.value = String(Math.round(sec / 60)); }
        }
        syncCustom();
        if (cTip) cTip.textContent = '当前：每 ' + Math.round(sec / 60) + ' 分钟自动刷新一次积分（后台定时任务执行）。';
      }).catch(() => { syncCustom(); });

      async function saveCreditsInterval() {
        const sec = intervalSeconds();
        try {
          const r = await call('relay_credits_settings', { interval: sec });
          if (cTip) cTip.textContent = '已保存：每 ' + Math.round((r.interval || sec) / 60) + ' 分钟刷新一次。';
        } catch (e) {
          if (cTip) cTip.textContent = '保存失败：' + e.message;
        }
      }

      // 签到模式：关 / 固定时间 / 当日随机
      const syncFixed = () => {
        if (fixedWrap) fixedWrap.style.display = (modeSel && modeSel.value === 'fixed') ? '' : 'none';
      };
      if (modeSel) modeSel.addEventListener('change', () => { syncFixed(); saveCheckinMode(); });
      if (timeInput) timeInput.addEventListener('change', saveCheckinMode);

      call('relay_checkin_settings', { source_id: sid }).then(r => {
        if (!modeSel) return;
        if (!r.enabled) modeSel.value = 'off';
        else if (r.mode === 'fixed') modeSel.value = 'fixed';
        else modeSel.value = 'random';
        if (timeInput && r.start) timeInput.value = r.start === '00:00' ? '09:00' : r.start;
        syncFixed();
        if (mTip) mTip.textContent = r.enabled
          ? (r.mode === 'fixed'
            ? '每天固定 ' + r.start + ' 签到。'
            : '每天在 ' + r.start + '–' + r.end + ' 之间随机挑一个时间签到（更像真人，降低风控概率）。')
          : '自动签到已关闭，只能在账号区手动点「一键签到」。';
      }).catch(() => { syncFixed(); });

      async function saveCheckinMode() {
        const mode = modeSel ? modeSel.value : 'random';
        if (!sid) { if (mTip) mTip.textContent = '先保存渠道后才能设置自动签到。'; return; }
        const time = timeInput ? timeInput.value : '09:00';
        const body = {
          source_id: sid,
          enabled: mode === 'off' ? 0 : 1,
          mode,
        };
        if (mode === 'fixed') { body.start = time; body.end = time; }
        else { body.start = '00:00'; body.end = '23:59'; }
        try {
          await call('relay_checkin_settings', body);
          if (mTip) {
            mTip.textContent = mode === 'off'
              ? '已关闭自动签到。'
              : (mode === 'fixed' ? '已保存：每天 ' + time + ' 签到。' : '已保存：每天 00:00–23:59 内随机签到。');
          }
        } catch (e) {
          if (mTip) mTip.textContent = '保存失败：' + e.message;
        }
      }
    }

    /** 属性值转义：账号备注来自用户输入，不能直接拼进 HTML 属性 */
    function escAttr(s) {
      return String(s).replace(/[&<>"']/g, ch => ({
        '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;',
      })[ch]);
    }

    return { login, stopPoll, fetchModels, probe, bindDevice, bindAutomation };
  }

  return { create };
})();
