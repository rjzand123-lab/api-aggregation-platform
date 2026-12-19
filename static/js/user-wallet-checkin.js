/* ============================================================
   钱包页「每日签到」卡片（user/wallet.html）
   独立成文件：签到是独立业务单元（有自己的接口、状态机与按钮交互），
   留在 user-wallet.js 里会让主文件越过 200 行上限并混两个职责。

   依赖：window.WalletCtx（user-wallet-ctx.js 挂载，必须在本文件之前加载）
         window.CheckinCrypto（checkin-crypto.js，HMAC-SHA256 计算）
   接口：?route=checkin_status（查状态 + 取一次性票据）、?route=checkin（签到）
   防护：票据一次性 + 请求签名（含时间窗/nonce）+ 页面停留与指针轨迹摘要
   ============================================================ */
'use strict';

window.WalletCheckin = (() => {
  const { money, apiErr } = window.WalletCtx;

  /** 收集行为特征：停留毫秒、指针移动次数、轨迹摘要 */
  function collectBehavior(shownAt, moves, trailSeed) {
    const dwell = Math.max(0, Date.now() - shownAt);
    const trail = CheckinCrypto.sha256Hex(trailSeed + '|' + moves + '|' + Math.round(dwell / 100));
    return { dwell, moves, trail };
  }

  /** 生成随机十六进制串（nonce） */
  function randomHex(n) {
    const b = new Uint8Array(n / 2);
    if (window.crypto && window.crypto.getRandomValues) window.crypto.getRandomValues(b);
    else for (let i = 0; i < b.length; i++) b[i] = Math.floor(Math.random() * 256);
    let s = '';
    for (let i = 0; i < b.length; i++) s += (b[i] >>> 4).toString(16) + (b[i] & 15).toString(16);
    return s;
  }

  /**
   * 挂载签到卡片
   * @param {HTMLElement} box  容器（#checkin-box）
   * @param {Function} onDone  签到成功后的回调（用于刷新整页数据）
   */
  async function mount(box, onDone) {
    if (!box) return;
    let st;
    try {
      st = await Api.call('/api/user?route=checkin_status');
    } catch (e) {
      box.innerHTML = '<div class="hint">签到状态加载失败</div>';
      return;
    }

    if (!st.enabled) {
      box.innerHTML = '<div class="hint">每日签到暂未开启，敬请期待</div>';
      return;
    }

    if (st.done) {
      box.innerHTML = `<div style="color:var(--ink-dim);font-size:var(--fs-1, 11px);">今日已签到，获得 <b style="color:var(--primary);">¥${money(st.amount, 2)}</b>，明天再来吧～</div>
        <span class="badge ok">✓ 已签到</span>`;
      return;
    }

    if (st.penalty_blocked) {
      const until = st.penalty_permanent ? '永久' : ('至 ' + st.penalty_until);
      box.innerHTML = `<div style="color:var(--ink-dim);font-size:var(--fs-1, 11px);">签到请求异常，已限制签到 ${until}，如有疑问请联系管理员。</div>`;
      return;
    }

    const shownAt = Date.now();
    let ticketAt = Date.now();
    let moves = 0;
    let trailSeed = randomHex(16);
    function onAct(e) {
      moves++;
      if (moves <= 40 && typeof e.clientX === 'number') {
        trailSeed += ',' + Math.round(e.clientX) + ':' + Math.round(e.clientY);
      }
    }
    box.addEventListener('pointermove', onAct);
    box.addEventListener('pointerdown', onAct);
    box.addEventListener('touchmove', onAct, { passive: true });

    const [rmin, rmax] = st.range || [0, 0];
    box.innerHTML = `<div style="color:var(--ink-dim);font-size:var(--fs-1, 11px);">签到领随机余额（¥${money(rmin, 2)} ~ ¥${money(rmax, 2)}），每天一次</div>
      <button type="button" class="btn primary" id="checkin-go">立即签到</button>`;

    document.getElementById('checkin-go').addEventListener('click', async (e) => {
      const btn = e.currentTarget;
      btn.disabled = true;
      btn.textContent = '签到中…';
      try {
        // 票据过期后重新取一张，避免用户停留在页面过久无法签到
        let cur = st;
        const ttlMs = (Number(cur.ticket_ttl) || 120) * 1000;
        if (!cur.ticket || !cur.sign_key || Date.now() - ticketAt > ttlMs - 10000) {
          cur = await Api.call('/api/user?route=checkin_status');
          ticketAt = Date.now();
          if (cur.penalty_blocked) {
            const until = cur.penalty_permanent ? '永久' : ('至 ' + cur.penalty_until);
            box.innerHTML = `<div style="color:var(--ink-dim);font-size:var(--fs-1, 11px);">签到请求异常，已限制签到 ${until}，如有疑问请联系管理员。</div>`;
            return;
          }
        }
        const b = collectBehavior(shownAt, moves, trailSeed);
        const ts = String(Math.floor(Date.now() / 1000));
        const nonce = randomHex(32);
        const canonical = 'POST\n/api/user?route=checkin\n' + ts + '\n' + nonce + '\n' +
          cur.ticket + '\n' + b.dwell + '\n' + b.moves + '\n' + b.trail;
        const sig = CheckinCrypto.hmacSha256Hex(cur.sign_key, canonical);
        const r = await Api.call('/api/user?route=checkin', {
          method: 'POST',
          csrf: true,
          body: { ticket: cur.ticket, ts, nonce, sig, dwell: b.dwell, moves: b.moves, trail: b.trail },
        });
        App.flash('签到成功，到账 ¥' + money(r.amount, 2));
        if (typeof onDone === 'function') onDone();
      } catch (err) {
        btn.disabled = false;
        btn.textContent = '立即签到';
        apiErr(err);
        // 票据可能已失效：重新拉一张，用户再点一次即可
        try {
          st = await Api.call('/api/user?route=checkin_status');
          ticketAt = Date.now();
        } catch (e2) {}
      }
    });
  }

  return { mount };
})();
