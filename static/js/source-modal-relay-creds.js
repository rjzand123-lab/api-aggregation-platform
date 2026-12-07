/* ============================================================
   反代面板 · 「凭据 JSON 粘贴」通用主体（gemini-cli 等）
   职责：粘贴一段服务端凭据 JSON（如 ~/.gemini/oauth_creds.json），
         调后台校验接口验证可用性，并可顺带拉取模型目录。
   适用：凭据由用户在桌面端登录后导出、服务端无法自行获取的反代渠道。
   依赖：common.js（App.esc / App.flash）、api.js
   由 source-modal-relay.js 在协议匹配时调用。
   ============================================================ */
'use strict';

window.RelayCreds = (() => {
  const T = s => App.esc(s === undefined || s === null ? '' : String(s));
  let cfg = null; // { call, setCredential, ctx, checkRoute, probeRoute, placeholder, hint }

  /** 各「粘贴型」反代协议的默认元数据（新增一家只在这里加一项） */
  const META = {
    'gemini-cli': {
      checkRoute: 'geminicli_creds_check',
      probeRoute: 'geminicli_probe',
      placeholder: '{"access_token":"ya29...","refresh_token":"1//...","expiry_date":1234567890000}',
      hint: '在你电脑上登录 Gemini CLI 后，把 ~/.gemini/oauth_creds.json 的内容整段粘贴到这里',
    },
  };
  const meta = protocol => META[protocol] || {};

  /** 面板主体：一个 JSON 文本框 + 验证/拉模型按钮 + 状态行 */
  function topHtml() {
    const ph = T(cfg && cfg.placeholder ? cfg.placeholder : '{"access_token":"...","refresh_token":"..."}');
    const hint = T(cfg && cfg.hint ? cfg.hint : '在你自己电脑上登录官方客户端后，把凭据文件内容整段粘贴到这里');
    return `
      <div class="relay-creds">
        <label>凭据 JSON</label>
        <textarea id="relay-creds-json" rows="4" placeholder='${ph}'></textarea>
        <p class="hint">${hint}</p>
        <div class="row">
          <div><button type="button" class="btn primary" id="relay-creds-check" style="width:100%;">验证凭据</button></div>
          <div><button type="button" class="btn ghost" id="relay-creds-models" style="width:100%;">获取模型列表</button></div>
        </div>
        <p class="hint" id="relay-creds-tip">未验证</p>
      </div>`;
  }

  /** 反代面板的第二段（本主体无操作区）：占位实现来自 RelayOps.emptyOps */
  const opsHtml = RelayOps.emptyOps;

  /** 读取文本框内容（原样字符串，避免 JSON 重新序列化破坏字段） */
  function rawValue() {
    const el = document.getElementById('relay-creds-json');
    return el ? String(el.value || '').trim() : '';
  }

  function tip(msg, isErr) {
    const el = document.getElementById('relay-creds-tip');
    if (!el) return;
    el.textContent = msg;
    el.style.color = isErr ? 'var(--red, #e5534b)' : '';
  }

  /** 校验：调后台 checkRoute，成功把凭据写回凭据框 */
  async function check() {
    const raw = rawValue();
    if (raw === '') { tip('请先粘贴凭据 JSON', true); return; }
    try { JSON.parse(raw); } catch (e) { tip('不是合法 JSON，请整段重新复制', true); return; }
    const btn = document.getElementById('relay-creds-check');
    if (btn) btn.disabled = true;
    try {
      const r = await cfg.call(cfg.checkRoute, { credential: raw });
      if (r && r.ok) {
        cfg.setCredential(raw, '凭据已验证，保存后自动续期');
        const proj = r.project ? '（项目 ' + String(r.project).slice(0, 12) + '）' : '';
        tip('验证通过' + proj);
      } else {
        tip('验证失败：' + ((r && r.error) || '未知原因'), true);
      }
    } catch (e) {
      tip('验证失败：' + (e && e.message ? e.message : '请求异常'), true);
    } finally {
      if (btn) btn.disabled = false;
    }
  }

  /** 拉模型：调后台 probeRoute，结果交回主弹窗写入模型列表 */
  async function fetchModels() {
    const raw = rawValue();
    if (raw === '') { tip('请先粘贴凭据 JSON', true); return; }
    const btn = document.getElementById('relay-creds-models');
    if (btn) btn.disabled = true;
    try {
      const r = await cfg.call(cfg.probeRoute, { credential: raw });
      if (r && r.ok && Array.isArray(r.models) && r.models.length) {
        if (cfg.onModels) cfg.onModels(r.models);
        cfg.setCredential(raw, '凭据已验证，保存后自动续期');
        tip('已获取 ' + r.models.length + ' 个模型');
      } else {
        tip('获取失败：' + ((r && r.error) || '上游未返回模型'), true);
      }
    } catch (e) {
      tip('获取失败：' + (e && e.message ? e.message : '请求异常'), true);
    } finally {
      if (btn) btn.disabled = false;
    }
  }

  /** 绑定事件；由路由层在协议匹配时调用 */
  function bind(options) {
    cfg = options || {};
    const c = document.getElementById('relay-creds-check');
    const m = document.getElementById('relay-creds-models');
    if (c) c.addEventListener('click', check);
    if (m) m.addEventListener('click', fetchModels);
  }

  return { topHtml, opsHtml, bind, meta };
})();
