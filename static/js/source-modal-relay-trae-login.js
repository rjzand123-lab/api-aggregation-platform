/* ============================================================
   反代弹窗 · Trae 扫码登录
   ------------------------------------------------------------
   职责：点「扫码登录」→ 后端生成授权链接 → 弹窗里给出链接/二维码
         → 用户用手机或浏览器完成授权 → 前端轮询拿回凭据 → 自动填入凭据框。

   为什么需要（2026-11-25）：Trae 的 JWT 过期后官方不自动续期，原先唯一出路是
   回桌面端重新登录、找 storage.json 再上传。扫码把这一步变成「点按钮 + 扫码」。

   设备身份：由**后端**生成并持久化（device_id / machine_id / ECDSA 密钥对），
   前端不参与——因为 refreshToken 绑定签发时的设备，只有让服务端在发起授权时
   就把自己的设备信息带上去，后续才能长期自动续期。

   安全：后端从不回显 token 原文；本文件只把 credential JSON 塞进凭据框，
   由现有保存流程加密落库。

   依赖：common.js（App.modal/App.flash）、api.js（Api.call）
   ============================================================ */
'use strict';

const RelayTraeLogin = (() => {
  let timer = null;      // 轮询定时器
  let polling = false;   // 防止重复轮询
  let closeFn = null;    // 当前弹窗的关闭函数

  /** 清掉轮询与弹窗（关闭/成功后都要调） */
  function stop() {
    if (timer) { clearInterval(timer); timer = null; }
    polling = false;
    if (closeFn) { const c = closeFn; closeFn = null; c(); }
  }

  /**
   * 打开扫码登录弹窗。
   *
   * @param {object} c
   * @param {Function} c.call          (route, body) => Promise
   * @param {number}   c.sourceId      源 id（新增渠道时为 0）
   * @param {Function} c.onCredential  (json, note) => void 拿到凭据后的回调
   * @param {Function} c.onError       (msg) => void 可选
   */
  async function open(c) {
    const { call, sourceId, onCredential, onError } = c;
    const fail = msg => {
      if (onError) onError(msg); else App.flash(msg, true);
    };

    let data;
    try {
      data = await call('trae_login_start', { source_id: +sourceId || 0 });
    } catch (e) {
      fail('发起登录失败：' + e.message);
      return;
    }
    if (!data || !data.authUrl || !data.state) {
      fail('发起登录失败：后端未返回授权链接');
      return;
    }

    const state = data.state;
    const authUrl = data.authUrl;

    closeFn = App.modal(`
      <div class="modal" style="max-width:520px;">
        <button class="modal-close" data-close>×</button>
        <h3>扫码登录 Trae</h3>
        <p class="modal-sub">用手机或浏览器打开下面的链接完成授权，成功后本窗口会自动填入凭据。</p>

        <div style="margin:14px 0;padding:12px;border-radius:9px;
          border:1px solid var(--line-soft);background:var(--bg-2);word-break:break-all;">
          <a href="${App.esc(authUrl)}" target="_blank" rel="noopener"
             style="font-size:13px;color:var(--accent);">在浏览器中打开授权页</a>
          <p class="hint" style="margin:8px 0 0;font-size:12px;">授权页地址：</p>
          <p class="mono" style="margin:4px 0 0;font-size:11px;opacity:.7;word-break:break-all;">${App.esc(authUrl)}</p>
        </div>

        <p class="hint" id="trae-login-status" style="margin:0;">等待授权中…</p>

        <div class="modal-actions">
          <button type="button" class="btn ghost" data-close>取消</button>
        </div>
      </div>`);

    // 用户手动关掉弹窗（× / 取消 / 遮罩）：一并停掉轮询
    // 注意：App.modal 的关闭由它自己处理 DOM，这里只需感知「弹窗没了」
    const statusEl = () => document.getElementById('trae-login-status');
    const setStatus = (t, isErr) => {
      const el = statusEl();
      if (el) {
        el.textContent = t;
        el.style.color = isErr ? 'var(--danger, #e0685f)' : '';
      }
    };

    // 轮询：2 秒一次，超过后端给的 TTL 就停
    const deadline = Date.now() + (Number(data.ttl) || 600) * 1000;
    polling = true;
    timer = setInterval(async () => {
      if (!polling) return;
      // 弹窗被用户关掉了（DOM 已移除）：停止轮询
      if (!statusEl()) { stop(); return; }
      if (Date.now() > deadline) {
        setStatus('授权已超时，请关闭后重新发起', true);
        stop();
        return;
      }
      try {
        const r = await call('trae_login_poll', { state });
        if (!r || !r.status) return;
        if (r.status === 'waiting') return;
        if (r.status === 'failed') {
          setStatus(r.error || '授权失败', true);
          stop();
          return;
        }
        if (r.status === 'ready') {
          setStatus('授权成功，凭据已填入', false);
          stop();
          // 交给调用方填进凭据框（会顺带把账号名写进备注）
          const note = (r.username || r.userId || '').trim();
          if (typeof onCredential === 'function') onCredential(r.credential, note);
          App.flash('Trae 登录成功，凭据已填入，请点弹窗底部「保存」');
        }
      } catch (e) {
        // 单次轮询失败不终止（可能是瞬时网络问题），下一轮继续
      }
    }, 2000);
  }

  return { open, stop };
})();
