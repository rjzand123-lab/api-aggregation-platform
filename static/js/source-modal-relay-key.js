/* ============================================================
   API聚合网站 · API源弹窗「反代接口」面板 · API Key 通用主体
   职责：只用一个 API Key 认证的反代渠道（首个是 iflow）的通用面板主体：
     1) 密码框输入 Key（type=password，不回显明文）；
     2) 「验证并获取模型列表」→ POST probeRoute（默认 iflow_probe），
        body 为 { credential: JSON.stringify({ apiKey }) }；
     3) 成功：模型列表交给主弹窗既有合并路径（ctx.onModels → mergeModels，
        保留已勾选、写入倍率），并把 {apiKey} 凭据 JSON 填进共享凭据框；
        状态行显示「已验证 N 个模型」，初始为「未验证」。
   复用：将来别的纯 Key 渠道只要 bind 时传自己的 probeRoute 即可。
   依赖：面板注入的 call / setCredential / ctx（含 onModels）
   ============================================================ */
'use strict';

const RelayKey = (() => {
  let cfg = null;   // { call, setCredential, ctx, probeRoute }

  const el = id => document.getElementById(id);
  const setStatus = text => { const s = el('relay-key-status'); if (s) s.textContent = text; };

  /** 顶部：API Key 输入 + 验证按钮 + 验证状态 */
  const topHtml = () => `
    <div class="ff">
      <input type="password" id="relay-apikey" autocomplete="off" spellcheck="false" placeholder=" ">
      <label>API Key</label>
    </div>
    <p class="ff-hint">粘贴该服务商控制台生成的 API Key</p>
    <div class="row" style="margin-top:10px;">
      <div>
        <button type="button" class="btn primary" id="relay-key-probe" style="width:100%;">验证并获取模型列表</button>
      </div>
    </div>
    <p class="hint" id="relay-key-status">未验证</p>`;

  /** 纯 Key 渠道不需要额外操作区：占位实现来自 RelayOps.emptyOps */
  const opsHtml = RelayOps.emptyOps;

  /** 验证 Key 并拉模型：成功写模型 + 写凭据 + 记状态 */
  async function probe() {
    if (!cfg) return;
    const inp = el('relay-apikey');
    const btn = el('relay-key-probe');
    const apiKey = (inp ? inp.value : '').trim();
    if (!apiKey) { App.flash('请先填写 API Key', true); return; }
    if (btn) { btn.disabled = true; btn.textContent = '验证中…'; }
    setStatus('正在验证并拉取模型列表…');
    try {
      // 后端只认凭据 JSON（与其它反代渠道统一的 credential 形状）
      const body = { credential: JSON.stringify({ apiKey }) };
      const r = await cfg.call(cfg.probeRoute, body);
      const list = r.models || [];
      if (cfg.ctx && cfg.ctx.onModels) cfg.ctx.onModels(list);
      cfg.setCredential(JSON.stringify({ apiKey }), '验证通过，保存后生效');
      setStatus('已验证 ' + list.length + ' 个模型');
    } catch (e) {
      // 不显示「已验证」：失败时保持未验证语义
      setStatus('未验证：' + e.message);
    } finally {
      if (btn) { btn.disabled = false; btn.textContent = '验证并获取模型列表'; }
    }
  }

  /**
   * 绑定事件（每次主体重绘后重新绑定，旧 DOM 已丢弃）
   * @param {object} c { call, setCredential, ctx, probeRoute? }
   */
  function bind(c) {
    cfg = {
      call: c.call,
      setCredential: c.setCredential,
      ctx: c.ctx,
      probeRoute: c.probeRoute || 'iflow_probe',
    };
    const btn = el('relay-key-probe');
    if (btn) btn.addEventListener('click', probe);
  }

  return { topHtml, opsHtml, bind };
})();
