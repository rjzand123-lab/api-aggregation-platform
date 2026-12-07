/* ============================================================
   API聚合网站 · API源弹窗「反代接口」面板 · Trae 模型列表导入
   职责：上传 models.json / state.vscdb，交给后端 trae_models_import
         读出 IDE 里真实显示的模型与每模型档位声明，写回主弹窗模型列表；
         并把诊断信息（扫到哪些分组、跳过多少、实际模型名）拼成提示。
   关联：从 source-modal-relay-trae.js 拆出（原文件 259 行超死线，按职责拆）。
        依赖由 RelayTrae.bind 注入（currentCred / ctx / apiBase / showTip），
        本文件不自己取全局。凭据解析见 source-modal-relay-trae-cred.js。
   ============================================================ */
'use strict';

const RelayTraeModels = (() => {
  /** 依赖注入：与 RelayTraeCred / RelayTraeOps 同一套做法 */
  function create(deps) {
    const { currentCred, ctx, apiBase, showTip } = deps;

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

    return { importModels };
  }

  return { create };
})();
