/* ============================================================
   API聚合网站 · 反代操作区「自动化设置」
   ------------------------------------------------------------
   本文件从 source-modal-relay-ops.js 拆出，原文件超 200 行硬上限。
   拆法（片段模块 + 主模块编排）：
     本文件        自动化设置：积分刷新间隔 + 签到模式（读回填 / 保存）
     -login.js     登录轮询
     -probe.js     获取模型 / 实测思考档位
     主文件        RelayOps.create 编排（对外接口不变）

   为什么单独一个文件：这一段是「设置项 + 读服务端当前值回填 + 保存」
   的完整闭环，与一次性操作（登录/拉模型）节奏不同，改动时互不干扰。
   依赖：无（只用 call 回调）
   ============================================================ */
'use strict';

const RelayOpsAutomation = (() => {

  /**
   * 自动化设置：积分刷新间隔 + 签到模式
   *
   * @param {object} c
   * @param {Function} c.call        (route, body) => Promise
   * @param {object}   c.ctx         面板上下文（sourceId）
   */
  function bindAutomation(c) {
    const { call, ctx } = c;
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

    // 新增渠道时还没有 source_id（sid=0）：**不能发这个请求**。
    //
    // 后端的读分支要求 source_id > 0，sid=0 会被拒成
    // 400「缺少 source_id」。而下面的 .catch 为了不让弹窗报错把异常吞了，
    // 于是这条 400 只在服务端日志里可见——表现为「页面一切正常，
    // 日志里每次打开弹窗都刷一条 400」。
    // 保存渠道（拿到 id）后重开弹窗才会真正读取配置。
    if (!sid) {
      if (mTip) mTip.textContent = '先保存渠道后才能设置自动签到。';
      if (modeSel) modeSel.value = 'off';
      syncFixed();
      return;
    }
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

  return { bindAutomation };
})();
