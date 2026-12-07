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
      el.style.cssText = 'position:fixed;top:16px;left:50%;transform:translateX(-50%);z-index:200;padding:10px 18px;border-radius:9px;font-size:var(--fs-1, 12px);font-family:-apple-system,"PingFang SC","Microsoft YaHei",sans-serif;box-shadow:0 10px 30px rgba(0,0,0,.4);transition:opacity .25s;';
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

  /**
   * 「一句话错误提示」：把异常压成提示条文案，不弹详情。
   *
   * 为什么要有它：管理端内容/公告、用户端购买三处都写着同一行
   * `App.flash((e && e.message) || '操作失败', true)`（2026-12-07 重复代码自查）。
   * 这三处的语义就是「操作失败，告诉用户原因」——不需要 admin-common.js 那个
   * 带调试详情的 apiErr（它要打控制台、要弹可展开的详情框）。
   */
  function quietErr(e) {
    flash((e && e.message) || '操作失败', true);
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
  // 用户等级：两级（2026-12-04）。与后端 internal/app/levels.go 的 LevelName 一致。
  // 注意与下面的 TIERS（模型档位，仍是四档）区分：那是「模型贵不贵」，这是「用户付没付钱」。
  const LEVELS = ['免费', '付费'];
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

  /**
   * 公告级别 → 中文名与样式类。
   *
   * 为什么放这里：用户端「通知铃铛」与「公告横幅」是同一份数据的两处展示，
   * 各自抄了一份逐字相同的 switch（2026-12-07 重复代码自查）。两处若漂移，
   * 同一条公告在铃铛里叫「重要」、在横幅里叫「通知」——用户会以为看到两条。
   * 两个消费者都由 common-theme.js 注入，而注入前 common.js 必然已加载。
   */
  function levelMeta(level) {
    switch (level) {
      case 'important': return { name: '重要', cls: 'is-important' };
      case 'warn':      return { name: '警告', cls: 'is-warn' };
      default:          return { name: '通知', cls: 'is-info' };
    }
  }

  // 弹层组件已拆到 common-modal.js（2026-11-28）。
  //
  // 这里先给占位实现，是为了让「common.js 之后、common-modal.js 之前」
  // 就调用 App.modal 的脚本不会拿到 undefined 直接崩（历史上曾因加载顺序
  // 问题出现过「点了没反应」，见 wiki「前端『点了没反应』根因」）。
  // 真正实现由 common-modal.js 用 App.mountModal 覆盖。
  let modalImpl = function () {
    if (window.console) console.error('[App.modal] common-modal.js 未加载，请检查页面脚本顺序');
    return { root: document.createElement('div') };
  };
  let confirmImpl = function () { modalImpl(''); };

  /** 由 common-modal.js 注入真实实现（外部不要调用） */
  function mountModal(impl) {
    if (impl && typeof impl.modal === 'function') modalImpl = impl.modal;
    if (impl && typeof impl.confirmDialog === 'function') confirmImpl = impl.confirmDialog;
  }

  return {
    esc, arr, jsonObj, genKey, copyText, flash, quietErr, effortOpts, levelMeta, LEVELS, KEY_TYPES, TIERS,
    mountModal,
    // 用 getter 包一层：调用时取当时已注入的实现，保证加载顺序不影响行为
    get modal() { return modalImpl; },
    get confirmDialog() { return confirmImpl; },
  };
})();
