/* ============================================================
   管理后台 · 系统设置 /「CDN 真实 IP」卡片（admin-settings-cdn-20261115.js）
   职责：渲染模式/可信网段/透传头/信任任意来源四项配置 + 展示当前识别到的客户端 IP
   后端：GET  /api/admin.php?route=cdn_settings
         → { cdn_mode, cdn_trusted_cidrs, cdn_ip_header, cdn_trust_all, detected_ip }
         POST /api/admin.php?route=cdn_set（CSRF）
   用法：admin-settings-20261115.js 先 card(初始值) 拼进页面，再 mount(view) 绑定事件。
   安全：所有动态文案均经 App.esc 转义后再拼 HTML；读接口失败时按「关闭」默认值渲染。
   依赖：common.js（App.esc / App.flash）、api.js（Api.call）、admin-common.js
   ============================================================ */
'use strict';

const AdminSettingsCdn = (() => {

  const T = App.esc;
  const MODES = [['off', '关闭（只认直连地址）'], ['cloudflare', 'Cloudflare'], ['proxy', '反向代理']];
  const HEADERS = [['x-forwarded-for', 'X-Forwarded-For'], ['x-real-ip', 'X-Real-IP'], ['cf-connecting-ip', 'CF-Connecting-IP']];

  /** 下拉选项（value/label 均为脚本内固定白名单，无需转义） */
  const options = (list, cur) => list
    .map(([v, label]) => `<option value="${v}"${v === cur ? ' selected' : ''}>${label}</option>`)
    .join('');

  /**
   * 生成卡片 HTML
   * @param {{cdn_mode:string,cdn_trusted_cidrs:string,cdn_ip_header:string,cdn_trust_all:number,detected_ip:string}} c
   */
  function card(c) {
    const mode = MODES.some(m => m[0] === c.cdn_mode) ? c.cdn_mode : 'off';
    const header = HEADERS.some(h => h[0] === c.cdn_ip_header) ? c.cdn_ip_header : 'x-forwarded-for';
    return `
    <div class="card span-2" id="cdn-card">
      <b>CDN 真实 IP</b>
      <p style="margin:8px 0 14px;font-size:var(--fs-1, 11px);color:var(--ink-dim);line-height:1.7;">
        套了 CDN/反向代理后，源站看到的 REMOTE_ADDR 是边缘节点地址，按 IP 限速与日志审计会全部失效。
        此处配置后网关从透传头解析真实客户端 IP；<b>只有来源落在受信网段内才采信透传头</b>，
        攻击者直连源站伪造 X-Forwarded-For 不会被接受。
      </p>
      <form id="cdn-form" style="display:grid;gap:12px;">
        <div style="display:flex;gap:12px;flex-wrap:wrap;">
          <div class="ff" style="flex:1;min-width:220px;">
            <select id="cdn-mode" name="mode">${options(MODES, mode)}</select>
            <label for="cdn-mode">模式</label>
          </div>
          <div class="ff" style="flex:1;min-width:220px;">
            <select id="cdn-header" name="ip_header">${options(HEADERS, header)}</select>
            <label for="cdn-header">透传头（反向代理模式读取）</label>
          </div>
        </div>
        <div>
          <div class="ff">
            <textarea id="cdn-cidrs" name="trusted_cidrs" rows="3" placeholder=" ">${T(c.cdn_trusted_cidrs || '')}</textarea>
            <label for="cdn-cidrs">可信网段（逗号分隔 IP / CIDR）</label>
          </div>
          <p class="ff-hint">例如：104.16.0.0/13, 2606:4700::/32, 192.168.1.0/24</p>
          <p class="sw-note" style="display:block;margin:6px 0 0;line-height:1.7;">
            Cloudflare 模式留空时自动使用内置官方网段；反向代理模式留空则不采信透传头。
            每项必须是合法 IP 或 CIDR，最多 2000 字符。
          </p>
        </div>
        <label style="display:flex;align-items:center;gap:6px;margin:0;">
          <input type="checkbox" id="cdn-trust-all" ${+c.cdn_trust_all ? 'checked' : ''}>
          信任任意来源（跳过网段校验，不推荐）
        </label>
        <div style="display:flex;align-items:center;gap:12px;flex-wrap:wrap;">
          <button class="btn primary" type="submit" id="cdn-save">保存 CDN 设置</button>
          <span style="font-size:var(--fs-1, 11px);color:var(--ink-dim);">当前识别到：
            <code class="mono" id="cdn-detected-ip">${T(c.detected_ip || '—')}</code></span>
        </div>
      </form>
    </div>`;
  }

  /**
   * 绑定保存事件（保存成功后重新拉取一次配置，刷新「当前识别到」的 IP）
   * @param {HTMLElement} view 设置页容器（#app-view）
   *
   * 注意：卡片节点在打开弹窗时会被移进弹窗 slot（不在 view 子树内），
   * 所以这里只在 mount 时取一次节点引用，后续一律用缓存引用，
   * 不再用 view.querySelector（否则弹窗内保存会拿到 null）。
   */
  function mount(view) {
    const form = view.querySelector('#cdn-form');
    if (!form) { return; }
    const mode = form.querySelector('#cdn-mode');
    const header = form.querySelector('#cdn-header');
    const cidrs = form.querySelector('#cdn-cidrs');
    const trust = form.querySelector('#cdn-trust-all');
    const btn = form.querySelector('#cdn-save');
    const ipEl = form.querySelector('#cdn-detected-ip');

    /** 保存（供按钮与「保存本组全部」共用） */
    const save = async () => {
      const d = await Api.call('/api/admin.php?route=cdn_set', {
        method: 'POST',
        body: {
          mode: mode.value,
          trusted_cidrs: cidrs.value,
          ip_header: header.value,
          trust_all: trust.checked ? 1 : 0,
        },
        csrf: true,
      });
      // 配置已改变，重读一次让展示位反映新的解析结果；失败不影响「保存成功」提示
      try {
        const fresh = await Api.call('/api/admin.php?route=cdn_settings', {}, true);
        if (ipEl) ipEl.textContent = fresh.detected_ip || '—';
      } catch (e2) { /* 刷新失败忽略 */ }
      App.flash(d.message || '已保存');
    };

    form.addEventListener('submit', async e => {
      e.preventDefault();
      btn.disabled = true;
      try {
        await save();
      } catch (err) {
        AdminCommon.apiErr(err);
      } finally {
        btn.disabled = false;
      }
    });

    // 「保存本组全部」（见 admin-settings-layout.js 的 settings-save 派发）
    const cardEl = form.closest('.card');
    if (cardEl) {
      cardEl.addEventListener('settings-save', e => {
        const p = save();
        if (e.detail && typeof e.detail.collect === 'function') e.detail.collect(p);
        e.stopPropagation();
      });
    }
  }

  return { card, mount };
})();
