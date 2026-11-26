/* ============================================================
   反代弹窗 · Trae 扫码登录
   ------------------------------------------------------------
   职责：点「扫码登录」→ 后端生成授权链接 → 弹窗里给出链接/二维码
         → 用户完成授权 → 前端轮询拿回凭据 → 自动填入凭据框。

   为什么需要（2026-11-25）：Trae 的 JWT 过期后官方不自动续期，原先唯一出路是
   回桌面端重新登录、找 storage.json 再上传。扫码把这一步变成「点按钮 + 扫码」。

   ★ 回调为什么是「粘贴地址」而不是自动（2026-11-26）
   Trae 授权页强制 auth_callback_url 必须是 http://127.0.0.1:<port>/authorize，
   且客户端本地服务只监听 127.0.0.1。本站部署在服务器上，浏览器却在管理员自己
   的电脑上——那个 127.0.0.1 连不上任何东西，页面必然报「拒绝连接」。
   但「页面打不开」不等于「授权失败」：授权数据全在浏览器地址栏那条 URL 里。
   所以把地址复制粘回来即可，零安装、跨平台、不依赖任何本地脚本。
   （历史上试过让用户装 Node 跑中转脚本，对非开发人员太重，已废弃。）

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
      <div class="modal" style="max-width:560px;">
        <button class="modal-close" data-close>×</button>
        <h3>扫码登录 Trae</h3>
        <p class="modal-sub">三步走：打开授权页 → 完成登录 → 把地址栏的地址粘回下面。</p>

        <div style="margin:14px 0;padding:12px;border-radius:9px;
          border:1px solid var(--line-soft);background:var(--bg-2);">
          <p style="margin:0 0 6px;font-size:13px;font-weight:600;">① 打开授权页</p>
          <a href="${App.esc(authUrl)}" target="_blank" rel="noopener"
             class="btn primary" style="display:block;text-align:center;text-decoration:none;">
            点此打开 Trae 授权页</a>
          <p class="mono" style="margin:8px 0 0;font-size:11px;opacity:.6;word-break:break-all;">${App.esc(authUrl)}</p>
        </div>

        <div style="margin:14px 0;padding:12px;border-radius:9px;
          border:1px solid var(--line-soft);background:var(--bg-2);">
          <p style="margin:0 0 6px;font-size:13px;font-weight:600;">② 完成登录后，复制地址栏</p>
          <p class="hint" style="margin:0 0 8px;font-size:12px;">
            登录成功后浏览器会跳到 <span class="mono">127.0.0.1</span> 并显示「无法访问」——
            <b>这是正常的</b>，别关页面，直接复制地址栏里那条完整地址。</p>
          <p style="margin:0 0 8px;font-size:13px;font-weight:600;">③ 粘贴到这里</p>
          <textarea id="trae-login-url" rows="3" autocomplete="off" spellcheck="false"
            placeholder="http://127.0.0.1:34567/authorize?authCodeInfo=..."></textarea>
          <div class="row" style="margin-top:8px;">
            <div><button type="button" class="btn primary" id="trae-login-submit" style="width:100%;">
              完成登录并填入凭据</button></div>
          </div>
        </div>

        <p class="hint" id="trae-login-status" style="margin:0;">也可以等授权成功后自动填入（若浏览器能连上 127.0.0.1）</p>

        <div class="modal-actions">
          <button type="button" class="btn ghost" data-close>取消</button>
        </div>
      </div>`);

    const statusEl = () => document.getElementById('trae-login-status');
    const setStatus = (t, isErr) => {
      const el = statusEl();
      if (el) {
        el.textContent = t;
        el.style.color = isErr ? 'var(--danger, #e0685f)' : '';
      }
    };

    /** 拿到凭据后的统一收尾：停轮询、关弹窗、回填 */
    const finish = (credential, note) => {
      stop();
      if (typeof onCredential === 'function') onCredential(credential, note);
      App.flash('Trae 登录成功，凭据已填入，请点弹窗底部「保存」');
    };

    /** 轮询期间若后端已拿到 code（中转或粘贴都算），直接完成 */
    const pollOnce = async () => {
      const r = await call('trae_login_poll', { state });
      if (!r || !r.status || r.status === 'waiting') return false;
      if (r.status === 'failed') {
        setStatus(r.error || '授权失败', true);
        stop();
        return true;
      }
      if (r.status === 'ready') {
        setStatus('授权成功，凭据已填入', false);
        finish(r.credential, (r.username || r.userId || '').trim());
        return true;
      }
      return false;
    };

    // 粘贴提交：把地址交给后端解析（复用与中转完全相同的解析逻辑）
    const submitBtn = () => document.getElementById('trae-login-submit');
    const onSubmit = async () => {
      const ta = document.getElementById('trae-login-url');
      const url = (ta && ta.value || '').trim();
      if (!url) { setStatus('请先粘贴地址栏里的完整地址', true); return; }
      const btn = submitBtn();
      if (btn) { btn.disabled = true; btn.textContent = '解析中…'; }
      try {
        await call('trae_login_complete', { url });
        // 解析成功：立刻轮询一次拿凭据（换 token 在后端完成）
        await pollOnce();
      } catch (e) {
        setStatus(e.message || '解析失败，请确认复制的是完整地址', true);
      } finally {
        const b = submitBtn();
        if (b) { b.disabled = false; b.textContent = '完成登录并填入凭据'; }
      }
    };

    // 事件绑在弹窗容器上，随 DOM 一起销毁，不会泄漏
    const box = document.getElementById('trae-login-url');
    if (box) {
      box.addEventListener('keydown', e => {
        if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) onSubmit();
      });
      const btn = submitBtn();
      if (btn) btn.addEventListener('click', onSubmit);
      // 打开就聚焦，省一次点击
      box.focus();
    }

    // 兜底轮询：2 秒一次，超过后端给的 TTL 就停。
    // 保留它是因为「浏览器能连上 127.0.0.1」的场景（比如本机直连）仍然自动完成。
    const deadline = Date.now() + (Number(data.ttl) || 600) * 1000;
    polling = true;
    timer = setInterval(async () => {
      if (!polling) return;
      if (!statusEl()) { stop(); return; }   // 弹窗被关掉
      if (Date.now() > deadline) {
        setStatus('授权已超时，请关闭后重新发起', true);
        stop();
        return;
      }
      try {
        await pollOnce();
      } catch (e) {
        // 单次轮询失败不终止（可能是瞬时网络问题），下一轮继续
      }
    }, 2000);
  }

  return { open, stop };
})();
