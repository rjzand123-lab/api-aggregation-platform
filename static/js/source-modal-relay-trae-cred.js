/* ============================================================
   API聚合网站 · API源弹窗「反代接口」面板 · Trae 凭据解析与同账号覆盖
   职责：1) 上传 storage.json 等文件 → trae_cred_parse（服务端解密 dGMF 信封）
            → 归一成最小凭据 JSON，写进共享凭据框；
         2) 粘贴文本走同一条解析通道；
         3) 解析结果 → 账号摘要提示（绝不回显 token 原文）；
         4) 扫码/重新上传后按 userId 覆盖已有账号行，避免同一账号堆多行。
   关联：从 source-modal-relay-trae.js 拆出（原文件 259 行超死线，按职责拆）。
        依赖由 RelayTrae.bind 注入（call / currentCred / apiBase /
        setCredential / showTip / showCredits），本文件不自己取全局。
        模型列表导入仍在 source-modal-relay-trae.js。
   ============================================================ */
'use strict';

const RelayTraeCred = (() => {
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

  /** 依赖注入：与 RelayTraeOps 同一套做法，避免加载阶段就读全局 */
  function create(deps) {
    const { call, currentCred, apiBase, setCredential, showTip, showCredits } = deps;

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

    return { parseFile, parsePaste };
  }

  // userIdOf / overwriteByUserId 给 RelayTrae.bind 的扫码回调直接用
  return { create, userIdOf: traeUserIdOf, overwriteByUserId };
})();
