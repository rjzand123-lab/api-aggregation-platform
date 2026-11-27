/* ============================================================
   API聚合网站 · 前端公共工具（原生 JS，零依赖）
   ------------------------------------------------------------
   本文件从原 common.js 拆出（原文件 228 行 > 200 行硬上限）。
   本文件保留 App（转义/JSON/密钥/复制/提示/弹层/确认/思考档位/等级常量）；
   主题切换 Theme 已移到 common-theme.js（与 App 无依赖关系）。
   加载顺序：common.js → common-theme.js（两者互不依赖，顺序仅为习惯）。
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
    // 暴露弹窗根节点，供调用方把事件委托绑在「随弹窗一起销毁」的元素上。
    //
    // 为什么需要（2026-11-25 修监听器泄漏）：把 click 委托绑在 document 上
    // 的写法，每打开一次弹窗就多挂一个监听器，而 close 只 remove 遮罩、
    // 从不摘除 document 上的监听器 → 打开 N 次后一次点击触发 N 次处理。
    // 绑在 mask 上则随 mask.remove() 一起被回收，天然无泄漏。
    close.root = mask;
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
  // 等级（2026-11-27 压缩为四级）：后端 internal/app/levels.go 的 LevelName，
  // 原「赞助」是只影响折扣的空档、「特权」改为贡献者 flag（users.is_contributor）。
  const LEVELS = ['初级', '中级', '高级', '最高'];
  // 密钥类型（client_keys.key_type）：0-5 为档位组合的历史兼容值，6=反代。
  // 这里的文案仅用于「无 tier 掩码的旧数据」回退显示，新数据一律走 KeyTiers.describe。
  //
  // 2026-11-27：索引 4（掩码 8 = bit3）改叫「最高」——它对应的就是最高档位，
  // 原名「专享」会让人误以为是第五档特权。索引 6（反代）现在也等同最高档。
  const KEY_TYPES = ['初级', '中级', '高级', '通用', '最高', '全权限'];
  // 源「模型分类」（api_sources.tier）。索引即 tier 值。
  //
  // 2026-11-27 校准（需求：「只有初级，中级，高级，最高=反代，一共只有4个等级」）：
  //   0 初级 / 1 中级 / 2 高级 / 3 最高 / 4 最高（反代渠道）
  // 数值语义**完全不变**，只改展示名，因此无需数据迁移。
  //
  // 上一版把 3 叫「专享」是错位的：那让「源」出现第五档，而「专享」本该只属于
  // **密钥档位**（KeyTiers.TIERS）。源与密钥是两套名字，不要混用。
  // 与后端 internal/app/tiers.go 的 TierName 逐字一致。
  const TIERS = ['初级', '中级', '高级', '最高', '最高（反代）'];

  return { esc, arr, jsonObj, genKey, copyText, flash, modal, confirmDialog, effortOpts, LEVELS, KEY_TYPES, TIERS };
})();
