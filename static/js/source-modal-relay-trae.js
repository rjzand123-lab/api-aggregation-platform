/* ============================================================
   API聚合网站 · API源弹窗「反代接口」面板 · Trae 协议
    职责：用户最关心的一步——「上传文件自动解析出凭据」：
      1) 选桌面端 storage.json（或已导出的 credential.json / models.json
         同目录文件），前端 FormData 上传 → trae_cred_parse 由服务端解密
         dGMF 信封并归一成最小凭据 JSON → 自动写进共享凭据框；
      2) 也支持把文件内容直接粘进文本框解析；
      3) 「获取模型列表」用凭据做只读探测，写回主弹窗模型列表；
      4) 凭据就绪后自动显示剩余积分（不等用户点「查询积分」）。
    说明：Trae token 是 JWT 且官方不自动续期，过期需重新登录并重新上传。
    安全：不回显 token 原文（只显示账号/用户ID/过期时间），文件不落盘。
    依赖：RelayTraeView（标记）、RelayTraeCredits（积分展示）、
          RelayTraeOps（操作区）、寄生面板 SourceRelayPanel、Api.getCsrf。
    ============================================================ */
'use strict';

const RelayTrae = (() => {
  const topHtml = () => (window.RelayTraePaths || '') + RelayTraeView.topHtml();
  const opsHtml = () => RelayTraeView.opsHtml();

  /** 从凭据 JSON 里取 userId（取不到返回空串） */
  function traeUserIdOf(json) {
    try {
      const o = JSON.parse(json || '{}');
      return String(o.userId || '').trim();
    } catch (e) {
      return '';
    }
  }

  /**
   * 按 userId 覆盖已有的同账号行。
   *
   * 做法：遍历账号行的凭据框，解析出各自的 userId，找到匹配的那一行，
   * 把新凭据写进去并同步备注。返回 true 表示覆盖成功。
   *
   * 为什么在前端做而不是后端：账号行的「新增/删除」判定本来就发生在提交时
   * （前端提交 id=0 即新增），覆盖同一行是同一层级的语义，放在这里最直接，
   * 也不必改动服务端既有的「未提交即删除」逻辑。
   */
  function overwriteByUserId(uid, json, note) {
    const list = document.getElementById('skey-list');
    if (!list) return false;
    const rows = list.querySelectorAll('.skey-row');
    for (const row of rows) {
      const valEl = row.querySelector('.skey-val');
      if (!valEl) continue;
      if (traeUserIdOf(valEl.value.trim()) !== uid) continue;
      // 命中：替换凭据（旧 token 已失效，没有保留价值）
      valEl.value = json;
      valEl.dispatchEvent(new Event('input', { bubbles: true }));
      // 备注只在空着时补，不覆盖管理员手写的内容
      const noteEl = row.querySelector('.skey-note');
      const name = String(note || '').trim();
      if (noteEl && name && !noteEl.value.trim()) noteEl.value = name;
      return true;
    }
    return false;
  }

  /**
   * @param {object} c
   * @param {Function} c.call         (route, body) => Promise
   * @param {Function} c.currentCred  () => 凭据框内容
   * @param {object}   c.ctx          面板上下文（onModels）
   * @param {Function} c.setCredential (json, tip) => void
   * @param {string}   c.apiBase      后台 API 基址
   */
  function bind(c) {
    const { call, currentCred, ctx, setCredential, apiBase } = c;
    const tipEl = () => document.getElementById('relay-trae-tip');
    const showTip = t => { const el = tipEl(); if (el) { el.style.display = 'block'; el.textContent = t; } };
    // 积分默认显示：打开已有账号面板或刚解析出新凭据都自动查一次
    const credits = typeof RelayTraeCredits !== 'undefined'
      ? RelayTraeCredits.create({ call, currentCred }) : null;
    const showCredits = () => { if (credits) credits.show(); };

    /** 把解析结果写进凭据框并给出账号摘要（绝不回显 token） */
    const apply = r => {
      // 第三个参数把账号名带下去：新增账号行时自动填进「备注」，
      // 多账号并存时管理员不用再手工比对哪个是哪个。
      // 优先 username（可读），退而用 userId（Trae 的 username 可能为空）。
      const accName = (r.username || r.userId || '').trim();
      setCredential(r.credential, r.message || 'Trae 凭据已解析，请点弹窗底部「保存」', accName);
      const bits = [];
      if (r.username) bits.push('账号 ' + r.username);
      if (r.userId) bits.push('UID ' + r.userId);
      if (r.hasDeviceId) bits.push('含设备号');
      bits.push(r.expired ? '⚠ token 已过期，请重新登录后重新上传' : 'token 有效');
      showTip('解析成功（' + (r.source || '凭据') + '）：' + bits.join(' · '));
      showCredits();
    };

    /** 上传文件：原生 fetch + FormData，CSRF 走 Api.getCsrf（Api.call 会 JSON.stringify，不适用） */
    const parseFile = async () => {
      const inp = document.getElementById('relay-trae-file');
      const btn = document.getElementById('relay-trae-parse');
      const f = inp && inp.files && inp.files[0];
      if (!f) { App.flash('请先选择 Trae 凭据文件（storage.json）', true); return; }
      if (f.size > 64 * 1024 * 1024) { App.flash('文件过大（上限 64MB）', true); return; }
      btn.disabled = true; btn.textContent = '解析中…';
      showTip('正在上传并解密 ' + f.name + ' …');
      try {
        const token = await Api.getCsrf();
        const fd = new FormData();
        fd.append('file', f);
        const resp = await fetch(apiBase + '?route=trae_cred_parse', {
          method: 'POST',
          headers: token ? { 'X-CSRF-Token': token, 'Accept': 'application/json' } : { 'Accept': 'application/json' },
          body: fd,
          credentials: 'same-origin',
        });
        const j = await resp.json().catch(() => ({}));
        if (!resp.ok || !j || j.ok !== true) {
          throw new Error((j && j.error) || ('解析失败（HTTP ' + resp.status + '）'));
        }
        apply(j.data || {});
        if (inp) inp.value = '';
      } catch (e) {
        showTip('解析失败：' + e.message);
      } finally {
        btn.disabled = false; btn.textContent = '① 上传并解析凭据';
      }
    };

    /** 解析粘贴内容（走 Api.call 的 JSON 通道） */
    const parsePaste = async () => {
      const ta = document.getElementById('relay-trae-raw');
      const btn = document.getElementById('relay-trae-paste');
      const raw = (ta && ta.value || '').trim();
      if (!raw) { App.flash('请先粘贴凭据内容', true); return; }
      btn.disabled = true; btn.textContent = '解析中…';
      try {
        const r = await call('trae_cred_parse', { raw });
        apply(r);
        if (ta) ta.value = '';
      } catch (e) {
        showTip('解析失败：' + e.message);
      } finally {
        btn.disabled = false; btn.textContent = '解析粘贴内容';
      }
    };

    /**
     * 上传 models.json / state.vscdb：拿到 IDE 里真实显示的模型 + 每模型档位声明。
     * FormData 上传（Api.call 会 JSON.stringify，不适用），CSRF 走 Api.getCsrf。
     */
    const importModels = async () => {
      const inp = document.getElementById('relay-trae-models-file');
      const btn = document.getElementById('relay-trae-models-import');
      const f = inp && inp.files && inp.files[0];
      if (!f) { App.flash('请先选择 state.vscdb 或 models.json', true); return; }
      if (f.size > 64 * 1024 * 1024) { App.flash('文件过大（上限 64MB）', true); return; }
      btn.disabled = true; btn.textContent = '导入中…';
      showTip('正在解析 ' + f.name + ' …');
      try {
        const token = await Api.getCsrf();
        const fd = new FormData();
        fd.append('file', f);
        const cred = currentCred();
        if (cred) fd.append('credential', cred);
        const resp = await fetch(apiBase + '?route=trae_models_import', {
          method: 'POST',
          headers: token ? { 'X-CSRF-Token': token, 'Accept': 'application/json' } : { 'Accept': 'application/json' },
          body: fd,
          credentials: 'same-origin',
        });
        const j = await resp.json().catch(() => ({}));
        if (!resp.ok || !j || j.ok !== true) {
          throw new Error((j && j.error) || ('导入失败（HTTP ' + resp.status + '）'));
        }
        const d = j.data || {};
        const list = d.models || [];
        if (ctx.onModels) ctx.onModels(list);
        // 诊断：让用户能对照 IDE，看清扫到了哪些分组、过滤了多少、实际模型名是什么
        const diag = d.diag || {};
        const names = list.slice(0, 8).map(m => (m.name && m.name !== m.id) ? (m.name + '〔' + m.id + '〕') : m.id).join('、'); // 显示名〔上游ID〕
        const lines = [d.message || '已导入'];
        lines.push('来源：' + (d.source || '-') + '；合计 ' + list.length + ' 个');
        if (Array.isArray(diag.groups_seen) && diag.groups_seen.length) {
          lines.push('扫到分组：' + diag.groups_seen.join(' / '));
        }
        if (diag.entries !== undefined) {
          lines.push('原始条目 ' + diag.entries + '，跳过（非预设）' + (diag.skipped_not_preset || 0)
            + '，跳过（无名）' + (diag.skipped_no_name || 0));
        }
        if (diag.relaxed) lines.push('⚠ 指定分组未命中，已放宽到全部条目');
        if (names) lines.push('模型：' + names + (list.length > 8 ? ' …' : ''));
        if (list.length === 0) lines.push('⚠ 一个模型都没解析到：可能上传的不是 Trae CN 的 state.vscdb，或该账号未在 IDE 里登录过');
        showTip(lines.join('\n'));
        if (inp) inp.value = '';
      } catch (e) {
        showTip('导入失败：' + e.message);
      } finally {
        btn.disabled = false; btn.textContent = '上传并导入模型列表（含档位）';
      }
    };

    document.getElementById('relay-trae-parse')?.addEventListener('click', parseFile);
    document.getElementById('relay-trae-paste')?.addEventListener('click', parsePaste);
    document.getElementById('relay-trae-models-import')?.addEventListener('click', importModels);

    // 扫码登录：由后端生成授权链接与设备身份，前端只负责展示与轮询。
    //
    // sourceId 在 ctx 里是个函数（见 SourceModalRelayInline 的 sourceId），
    // 新增渠道时为 0——此时不绑定源，仅用于「先登录、后保存」。
    document.getElementById('relay-trae-login')?.addEventListener('click', () => {
      if (typeof RelayTraeLogin === 'undefined') {
        // 明确点出是哪个文件没加载：这类失败发生在浏览器加载 <script> 阶段，
        // 前端代码根本捕获不到（只能在 F12 Console 看到一行 Failed to load
        // resource），只写「模块未加载」会让人无从下手——实测踩过：
        // 新文件权限是 600、服务以 www 运行读不到，返回 403，排查花了很久。
        App.flash('扫码登录模块未加载：source-modal-relay-trae-login.js 加载失败'
          + '（检查文件权限是否为 644、以及后台「调试日志」里的 403 记录）', true);
        return;
      }
      const sid = (typeof ctx.sourceId === 'function') ? ctx.sourceId() : 0;
      RelayTraeLogin.open({
        call,
        sourceId: sid,
        onCredential: (json, note) => {
          // 先尝试「按 userId 覆盖同名账号」（2026-11-25 需求）
          //
          // 场景：账号 token 过期后重新扫码，如果每次都新增一行，同一个
          // 账号会在列表里堆出多行且旧行全是失效凭据，反而更难管理。
          // 所以先按凭据里的 userId 找到已有行，直接替换其凭据与备注。
          //
          // 只在 userId 能解析且确实匹配上时覆盖；匹配不到才走新增。
          const uid = traeUserIdOf(json);
          if (uid && overwriteByUserId(uid, json, note)) {
            setCredential(json, 'Trae 扫码成功，已覆盖同一账号的旧凭据，请点弹窗底部「保存」', note);
            showTip('已覆盖账号 ' + uid + ' 的旧凭据（原凭据已失效，被替换）');
          } else {
            setCredential(json, 'Trae 扫码登录成功，请点弹窗底部「保存」', note);
          }
          showCredits();
        },
        onError: msg => showTip(msg),
      });
    });

    /** 需要凭据的操作统一前置检查 */
    const billTip = () => document.getElementById('relay-trae-bill-tip');
    const showBill = t => { const el = billTip(); if (el) { el.style.display = 'block'; el.textContent = t; } };
    const needCred = () => {
      const cred = currentCred();
      if (!cred) { App.flash('请先上传并解析 Trae 凭据', true); return null; }
      return cred;
    };

    // 积分/签到/倍率/模型列表四个操作拆到 RelayTraeOps
    RelayTraeOps.bind({ call, currentCred, ctx, needCred, showTip, showBill });

    // 延迟一拍：主弹窗在 bind 之后才把已保存凭据回填进文本框（见 SourceRelayPanel.bind）
    setTimeout(() => { if (currentCred()) showCredits(); }, 0);
  }

  return { topHtml, opsHtml, bind };
})();
