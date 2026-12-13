/* ============================================================
   API聚合网站 · API源弹窗「反代接口」面板 · 豆包（Doubao 网页版）
   职责：豆包渠道的面板主体——凭据（浏览器 Cookie）粘贴 + 校验/拉模型。
   适用：凭据由用户在豆包网页登录后从开发者工具复制，服务端无法自行获取。

   与 gemini-cli 的差异（故不复用 RelayCreds）：
     · 豆包凭据是**裸 Cookie 头**（不是 JSON），JSON 只是可选增强形态；
     · 校验接口要明确告知「缺哪个必需 cookie」，而不是笼统报格式错；
     · 模型清单来自网页菜单的 model_item_key，上游没有稳定 /models。

   依赖：common.js（App.esc / App.flash）、api.js
   ============================================================ */
'use strict';

window.RelayDoubao = (() => {
  const T = s => App.esc(s === undefined || s === null ? '' : String(s));
  let cfg = null; // { call, setCredential, ctx, checkRoute, probeRoute }

  /** 面板主体：Cookie 输入 + 校验/拉模型按钮 + 状态行 */
  function topHtml() {
    return `
      <div class="relay-creds">
        <label>浏览器 Cookie</label>
        <textarea id="relay-doubao-cookie" rows="4" autocomplete="off" spellcheck="false"
          placeholder="sessionid=...; sessionid_ss=...; sid_tt=...; uid_tt=..."></textarea>
        <p class="hint">在豆包网页登录后，开发者工具 → Network → 任一 doubao.com 请求 → 复制请求头里的整条 Cookie。
          必需 sessionid / sessionid_ss / sid_tt / uid_tt 四项。</p>
        <div class="row">
          <div><button type="button" class="btn primary" id="relay-doubao-check" style="width:100%;">验证凭据</button></div>
          <div><button type="button" class="btn ghost" id="relay-doubao-models" style="width:100%;">填入模型清单</button></div>
        </div>
        <p class="hint" id="relay-doubao-tip">未验证</p>
      </div>`;
  }

  /** 本主体无操作区（签到/积分属于账号级，见「账号凭据」区）；
      占位实现来自 source-modal-relay-ops.js 的 RelayOps.emptyOps */
  const opsHtml = RelayOps.emptyOps;

  /** 读取输入（原样字符串，不做任何改写——cookie 里的分号空格都有意义） */
  function rawValue() {
    const el = document.getElementById('relay-doubao-cookie');
    return el ? String(el.value || '').trim() : '';
  }

  function tip(msg, isErr) {
    const el = document.getElementById('relay-doubao-tip');
    if (!el) return;
    el.textContent = msg;
    el.style.color = isErr ? 'var(--red, #e5534b)' : '';
  }

  /** 校验：调后台 checkRoute，成功把凭据写回共享凭据框 */
  async function check() {
    const raw = rawValue();
    if (raw === '') { tip('请先粘贴 Cookie', true); return; }
    const btn = document.getElementById('relay-doubao-check');
    if (btn) btn.disabled = true;
    try {
      const r = await cfg.call(cfg.checkRoute, { credential: raw });
      if (r && r.ok) {
        cfg.setCredential(raw, '凭据已验证，保存后生效');
        const masked = r.masked ? '（' + String(r.masked) + '）' : '';
        tip('验证通过' + masked);
      } else {
        tip('验证失败：' + ((r && r.error) || '未知原因'), true);
      }
    } catch (e) {
      tip('验证失败：' + (e && e.message ? e.message : '请求异常'), true);
    } finally {
      if (btn) btn.disabled = false;
    }
  }

  /**
   * 拉模型：后端拿当前 Cookie 真请求上游菜单（brief_list），
   * 解析 coco_deep_thinking 里的 model_item_key；拉不到时回落静态候选并明确提示。
   */
  async function fetchModels() {
    const raw = rawValue();
    if (raw === '') { tip('请先粘贴 Cookie', true); return; }
    const btn = document.getElementById('relay-doubao-models');
    if (btn) btn.disabled = true;
    try {
      const r = await cfg.call(cfg.probeRoute, { credential: raw });
      if (r && r.ok && Array.isArray(r.models) && r.models.length) {
        if (cfg.onModels) cfg.onModels(r.models);
        cfg.setCredential(raw, '凭据已验证，保存后生效');
        // 来源是上游还是静态兜底，直接告诉用户：拉失败时不能让人以为拿到的是真清单
        const fromUpstream = r.source === 'upstream';
        tip(fromUpstream
          ? '已从豆包上游拉取 ' + r.models.length + ' 个模型'
          : '上游拉取失败，已填入 ' + r.models.length + ' 个静态候选（' + (r.message || '原因未知') + '）',
          !fromUpstream);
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
    const c = document.getElementById('relay-doubao-check');
    const m = document.getElementById('relay-doubao-models');
    if (c) c.addEventListener('click', check);
    if (m) m.addEventListener('click', fetchModels);
  }

  /** 各「粘贴型」渠道的元数据（与 RelayCreds.meta 同形状） */
  const meta = () => ({
    checkRoute: 'doubao_creds_check',
    probeRoute: 'doubao_probe',
  });

  return { topHtml, opsHtml, bind, meta };
})();