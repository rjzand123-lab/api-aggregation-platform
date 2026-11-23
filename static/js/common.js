/* ============================================================
   API聚合网站 · 前端公共工具（原生 JS，零依赖）
   ============================================================ */
'use strict';

const App = (() => {

  /** HTML 转义 */
  function esc(s) {
    return String(s ?? '').replace(/[&<>"']/g, c => ({
      '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;'
    }[c]));
  }

  /** 解析 JSON 数组字符串（接口返回 models/vision_models 均为 JSON 串），失败返回 [] */
  function arr(raw) {
    try {
      const v = JSON.parse(raw || '[]');
      return Array.isArray(v) ? v : [];
    } catch (e) { return []; }
  }

  /** 生成 sk- 密钥（24 字节随机 hex） */
  function genKey() {
    const arr = new Uint8Array(24);
    crypto.getRandomValues(arr);
    return 'sk-' + Array.from(arr, b => b.toString(16).padStart(2, '0')).join('');
  }

  /** 复制文本（Clipboard API → 降级 execCommand → prompt） */
  function copyText(text) {
    if (navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(text).then(() => flash('已复制'), () => legacyCopy(text));
    } else {
      legacyCopy(text);
    }
  }
  function legacyCopy(text) {
    const ta = document.createElement('textarea');
    ta.value = text;
    ta.style.position = 'fixed';
    ta.style.opacity = '0';
    document.body.appendChild(ta);
    ta.select();
    try { document.execCommand('copy'); flash('已复制'); }
    catch (e) { prompt('请手动复制：', text); }
    document.body.removeChild(ta);
  }

  /** 轻提示 */
  let flashTimer = null;
  function flash(msg, isErr = false) {
    let el = document.getElementById('app-flash');
    if (!el) {
      el = document.createElement('div');
      el.id = 'app-flash';
      el.style.cssText = 'position:fixed;top:16px;left:50%;transform:translateX(-50%);z-index:200;padding:10px 18px;border-radius:9px;font-size:13px;font-family:-apple-system,"PingFang SC","Microsoft YaHei",sans-serif;box-shadow:0 10px 30px rgba(0,0,0,.4);transition:opacity .25s;';
      document.body.appendChild(el);
    }
    // 兜底：调用方可能把对象（如后端的 {message,type,code}）直接传进来，
    // 直接赋给 textContent 会显示成 "[object Object]"，先抽成可读文本。
    el.textContent = (msg && typeof msg === 'object')
      ? (msg.message || msg.error || (() => { try { return JSON.stringify(msg); } catch (e) { return '未知错误'; } })())
      : String(msg ?? '');
    el.style.background = isErr ? 'rgba(224,104,95,.14)' : 'rgba(79,214,154,.12)';
    el.style.color = isErr ? '#e0685f' : '#4fd69a';
    el.style.border = isErr ? '1px solid rgba(224,104,95,.3)' : '1px solid rgba(79,214,154,.3)';
    el.style.opacity = '1';
    clearTimeout(flashTimer);
    flashTimer = setTimeout(() => { el.style.opacity = '0'; }, 2200);
  }

  /** 弹层（返回关闭函数）；backdropClose=false 时仅可通过按钮(data-close)关闭，点击空白无效。
   *  自动重组成三段式：头部(h3/modal-sub/关闭按钮)固定、内容区可滚动、底部(modal-actions)固定。 */
  function modal(html, backdropClose = true) {
    const mask = document.createElement('div');
    mask.className = 'modal-mask';
    mask.innerHTML = html;
    // 三段式重组：只处理未标记过的 .modal，避免重复包装及 confirmDialog 等
    const box = mask.querySelector('.modal');
    if (box && !box.dataset.modalStructured) {
      box.dataset.modalStructured = '1';
      const head = document.createElement('div'); head.className = 'modal-head';
      const body = document.createElement('div'); body.className = 'modal-body';
      const foot = document.createElement('div'); foot.className = 'modal-foot';
      Array.from(box.children).forEach(el => {
        if (el.classList.contains('modal-close')) { head.appendChild(el); }
        else if (el.tagName === 'H3' || el.classList.contains('modal-sub')) { head.appendChild(el); }
        else if (el.classList.contains('modal-actions')) { foot.appendChild(el); }
        else { body.appendChild(el); }
      });
      box.appendChild(head);
      box.appendChild(body);
      box.appendChild(foot);
    }
    const close = () => mask.remove();
    // 事件委托：点遮罩本身或任何 [data-close] 元素（×/取消/我知道了）都关闭，
    // 不依赖逐个绑定，动态添加的元素也生效
    mask.addEventListener('click', e => {
      if (e.target === mask) {
        if (backdropClose) close();
        return;
      }
      if (e.target.closest('[data-close]')) close();
    });
    document.body.appendChild(mask);
    return close;
  }

  /** 轻量确认 */
  function confirmDialog(msg, onOk) {
    const close = modal(
      '<div class="modal"><h3>确认操作</h3><p style="color:var(--ink-dim);font-size:13.5px;margin-top:8px;">' + esc(msg) + '</p>' +
      '<div class="modal-actions">' +
      '<button class="btn ghost" data-close>取消</button>' +
      '<button class="btn danger" id="cfm-ok">确认</button></div></div>'
    );
    document.getElementById('cfm-ok').addEventListener('click', () => { close(); onOk(); });
  }


  /**
   * 从 model_meta.effort_json（或已解析对象）取出该模型支持的思考档位（原生写法）。
   * 返回 [] 表示未声明/不支持思考；后台与用户端共用同一套展示口径。
   */
  function effortOpts(raw) {
    let d = raw;
    if (typeof d === 'string') {
      if (!d) return [];
      try { d = JSON.parse(d); } catch (e) { return []; }
    }
    if (!d || typeof d !== 'object') return [];
    const out = new Set();
    const byFn = (d.by_function && typeof d.by_function === 'object') ? d.by_function : {};
    Object.keys(byFn).forEach(fn => {
      const c = byFn[fn];
      if (c && c.support_thinking === true && Array.isArray(c.options)) {
        c.options.forEach(o => { const v = String(o || '').trim(); if (v) out.add(v); });
      }
    });
    if (Array.isArray(d.options)) d.options.forEach(o => { const v = String(o || '').trim(); if (v) out.add(v); });
    return Array.from(out);
  }

  /**
   * 把「后端以 JSON 文本下发的对象」解析成普通对象（解析失败/空值返回 {}）。
   * 用于 model_aliases / model_map 这类 text 列：后端原样返回字符串，
   * 前端每处各写一遍 try/JSON.parse 容易漏掉 null 与非法 JSON 两个分支。
   */
  function jsonObj(raw) {
    if (raw && typeof raw === 'object') return raw;
    if (typeof raw !== 'string' || !raw.trim()) return {};
    try {
      const v = JSON.parse(raw);
      return (v && typeof v === 'object' && !Array.isArray(v)) ? v : {};
    } catch (e) { return {}; }
  }

  /** 等级/类型/分类名称映射 */
  const LEVELS = ['初级', '中级', '高级', '赞助', '特权'];
  const KEY_TYPES = ['免费', '中等', '高级', '通用', '付费', '全权限'];
  // 源「模型分类」（api_sources.tier）。索引即 tier 值：
  // 0 免费 / 1 中等 / 2 高级 / 3 付费 / 4 反代（2026-11-23 新增，仅反代密钥可调）
  //
  // 注意与 KeyTiers.TIERS 区分：那个是「密钥可勾选的档位」（位掩码 bit0-3），
  // 反代不是位掩码档位（它是 key_type=6），所以只在源分类这一份里加。
  const TIERS = ['免费', '中等', '高级', '付费', '反代'];

  return { esc, arr, jsonObj, genKey, copyText, flash, modal, confirmDialog, effortOpts, LEVELS, KEY_TYPES, TIERS };
})();

/* ============================================================
   Theme — 日间/夜间主题切换（localStorage 持久化）
   - 夜间（默认）：近黑蓝 + 信号琥珀
   - 日间：樱花粉（html[data-theme="light"]）
   防闪烁：各页面 <head> 内联脚本先行写入 data-theme，
   此模块负责按钮注入与点击切换。
   ============================================================ */
const Theme = (() => {
  const KEY = 'apigw-theme';
  const LIGHT = 'light', DARK = 'dark';
  const ICONS = {
    [DARK]: '<svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="4"/><path d="M12 2v2M12 20v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2 12h2M20 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4"/></svg>',
    [LIGHT]: '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M21 12.8A9 9 0 1 1 11.2 3 7 7 0 0 0 21 12.8z"/></svg>'
  };

  /** 读取用户上次选择（失效兜底为夜间） */
  function current() {
    return document.documentElement.getAttribute('data-theme') === LIGHT ? LIGHT : DARK;
  }

  function apply(theme) {
    document.documentElement.setAttribute('data-theme', theme);
    try { localStorage.setItem(KEY, theme); } catch (e) { /* 隐私模式忽略 */ }
    const btn = document.getElementById('theme-toggle');
    // 图标 = 点击后可切换到的目标主题
    if (btn) btn.innerHTML = theme === DARK ? ICONS[LIGHT] : ICONS[DARK];
  }

  function toggle() {
    apply(current() === DARK ? LIGHT : DARK);
  }

  function boot() {
    // 与 <head> 内联脚本一致：恢复用户选择
    let saved = null;
    try { saved = localStorage.getItem(KEY); } catch (e) {}
    if (saved === LIGHT || saved === DARK) apply(saved);
    else apply(DARK);

    // 注入切换按钮：优先 maintop-right，其次登录页（固定右上角）
    let host = document.querySelector('.maintop-right');
    if (!host) host = document.querySelector('.login-wrap');
    if (!host || document.getElementById('theme-toggle')) return;
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.id = 'theme-toggle';
    btn.className = 'theme-toggle' + (host.classList.contains('login-wrap') ? ' theme-toggle-fixed' : '');
    btn.setAttribute('aria-label', current() === DARK ? '切换到日间模式' : '切换到夜间模式');
    btn.title = '切换主题';
    btn.innerHTML = current() === DARK ? ICONS[LIGHT] : ICONS[DARK];
    btn.addEventListener('click', toggle);
    host.insertBefore(btn, host.firstChild);
  }

  document.addEventListener('DOMContentLoaded', boot);
  return { current, apply, toggle };
})();
