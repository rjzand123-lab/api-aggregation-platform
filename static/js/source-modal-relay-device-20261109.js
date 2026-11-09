/* ============================================================
   API聚合网站 · API源弹窗「反代接口」面板 · 设备码通用主体
   职责：OAuth 设备码（device code）类反代渠道的通用面板主体。
     1) 「生成设备码」→ POST startRoute（默认 qwencode_device_start），
        拿到 { verification_uri_complete, verification_url, user_code,
        device_code, interval, expires_in }；
     2) 显示可点击授权链接（优先 verification_uri_complete）+ 大字 user_code
        + 倒计时（expires_in）；
     3) 按上游给的 interval（默认 5s）自动轮询 pollRoute（默认
        qwencode_device_poll）：pending 继续、ok 把 credential JSON 写入
        凭据框并停止、error 停止并显示中文错误。
   复用：协议 id 与路由名解耦——将来 kiro 等渠道只要 bind 时传自己的
        startRoute / pollRoute 即可，无需改本文件。
   定时器：倒计时与轮询两个 setInterval 都由 stop() 统一清理；切协议由
        路由层调用 stop()，关闭弹窗由 alive() 探活后自停（App.modal 关闭
        时直接移除节点，无法回调），保证不泄漏轮询。
   依赖：面板注入的 call / setCredential（source-modal-relay-*.js）
   ============================================================ */
'use strict';

const RelayDevice = (() => {
  let cfg = null;          // { call, setCredential, startRoute, pollRoute }
  let pollTimer = null;    // 轮询定时器
  let tickTimer = null;    // 倒计时定时器
  let deviceCode = '';     // 本次设备码
  let deadline = 0;        // 设备码过期时间戳（ms）
  let busy = false;        // 防止轮询请求重叠

  const el = id => document.getElementById(id);

  /** 顶部：生成按钮 + 授权链接/用户码/倒计时/提示（初始隐藏） */
  const topHtml = () => `
    <div class="row" style="margin-top:10px;">
      <div>
        <button type="button" class="btn primary" id="relay-device-start" style="width:100%;">生成设备码</button>
      </div>
    </div>
    <div id="relay-device-box" style="display:none;">
      <p><a id="relay-device-link" href="#" target="_blank" rel="noopener" class="mono"
        style="word-break:break-all;">点击打开授权链接 →</a></p>
      <p class="hint">在浏览器打开上面的链接，输入下面的用户码完成授权：</p>
      <p id="relay-device-code"
        style="font-size:26px;font-weight:700;letter-spacing:5px;margin:6px 0;font-family:ui-monospace,Menlo,monospace;"></p>
      <p class="hint" id="relay-device-count"></p>
      <p class="hint" id="relay-device-tip"></p>
    </div>`;

  /** 设备码流程不需要额外操作区（凭据框在面板壳里共享） */
  const opsHtml = () => '';

  /** 停止全部定时器（切协议 / 授权完成 / 关闭弹窗 / 出错时都必须调用） */
  function stop() {
    if (pollTimer !== null) { clearInterval(pollTimer); pollTimer = null; }
    if (tickTimer !== null) { clearInterval(tickTimer); tickTimer = null; }
    busy = false;
  }

  /** 面板是否仍在页面上：App.modal 关闭是直接移除节点，只能靠探活自停 */
  const alive = () => !!el('relay-device-start');

  function setTip(text) {
    const t = el('relay-device-tip');
    if (t) t.textContent = text;
  }

  /** 倒计时：每秒刷新剩余秒数，到期自动停止轮询 */
  function renderCount() {
    if (!alive()) { stop(); return; }
    const left = Math.max(0, Math.ceil((deadline - Date.now()) / 1000));
    const c = el('relay-device-count');
    if (c) c.textContent = '设备码剩余有效期 ' + left + ' 秒';
    if (left <= 0) {
      stop();
      setTip('设备码已过期，请重新生成');
    }
  }

  /** 凭据既可能是对象也可能是字符串，统一成写进凭据框的 JSON 文本 */
  const credJson = v => (typeof v === 'string' ? v : JSON.stringify(v || {}));

  /** 轮询一次：pending 继续等，ok 写凭据并停，error 停并报中文错 */
  async function pollOnce() {
    if (busy || !deviceCode || !cfg) return;
    if (!alive()) { stop(); return; }
    busy = true;
    try {
      const r = await cfg.call(cfg.pollRoute, { device_code: deviceCode });
      if (!alive()) { stop(); return; }
      if (r.status === 'ok') {
        stop();
        cfg.setCredential(credJson(r.credential), '授权成功，保存后自动续期');
        setTip('授权成功，保存后自动续期');
        return;
      }
      if (r.status === 'error') {
        stop();
        setTip('授权失败：' + (r.error || '请重新生成设备码'));
        return;
      }
      setTip('等待授权…' + (r.slow_down ? '（上游要求放慢轮询）' : ''));
    } catch (e) {
      stop();
      setTip('轮询失败：' + e.message);
    } finally {
      busy = false;
    }
  }

  /** 申请设备码 → 展示链接/用户码/倒计时 → 启动轮询 */
  async function start() {
    if (!cfg) return;
    stop();
    deviceCode = '';
    const btn = el('relay-device-start');
    if (btn) { btn.disabled = true; btn.textContent = '申请中…'; }
    setTip('正在申请设备码…');
    try {
      const r = await cfg.call(cfg.startRoute, {});
      deviceCode = String(r.device_code || '');
      // 授权链接只接受 http(s)，避免把上游返回的 javascript: 之类塞进 href
      const raw = String(r.verification_uri_complete || r.verification_url || '');
      const safe = /^https?:\/\//i.test(raw) ? raw : '';
      const link = el('relay-device-link');
      if (link) {
        if (safe) { link.href = safe; link.textContent = safe; }
        else { link.removeAttribute('href'); link.textContent = '（上游未返回授权链接，请手动打开授权页）'; }
      }
      const code = el('relay-device-code');
      if (code) code.textContent = String(r.user_code || '');
      const box = el('relay-device-box');
      if (box) box.style.display = 'block';
      if (!deviceCode) {
        stop();
        setTip('上游未返回设备码，请重新生成');
        return;
      }
      // interval 上游可能返回很小/非法值，兜底下限 2s；expires_in 默认 10 分钟
      const interval = Math.max(2, Number(r.interval) || 5);
      deadline = Date.now() + Math.max(30, Number(r.expires_in) || 600) * 1000;
      renderCount();
      setTip('等待授权…（已生成链接，请在浏览器打开）');
      tickTimer = setInterval(renderCount, 1000);
      pollTimer = setInterval(pollOnce, interval * 1000);
    } catch (e) {
      stop();
      setTip('申请设备码失败：' + e.message);
    } finally {
      if (btn) { btn.disabled = false; btn.textContent = '生成设备码'; }
    }
  }

  /**
   * 绑定事件（每次主体重绘后重新绑定，旧 DOM 已丢弃）
   * @param {object} c { call, setCredential, startRoute?, pollRoute? }
   */
  function bind(c) {
    cfg = {
      call: c.call,
      setCredential: c.setCredential,
      startRoute: c.startRoute || 'qwencode_device_start',
      pollRoute: c.pollRoute || 'qwencode_device_poll',
    };
    stop();
    const btn = el('relay-device-start');
    if (btn) btn.addEventListener('click', start);
  }

  return { topHtml, opsHtml, bind, stop };
})();
