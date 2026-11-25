/* ============================================================
   个人中心 · 密钥管理 — 弹窗「可用模型列表」
   ------------------------------------------------------------
   本文件从 user-keys-dialogs.js 拆出，原文件超 200 行硬上限。
   拆法（片段模块 + 主模块编排）：
     本文件        可用模型列表（选密钥 → 拉模型 → 复制全部 ID）
     -create.js    创建密钥
     -tiers.js     改档位 / 反代
     -settings.js  密钥设置面板 + 消费封顶
     主文件        window.UserKeysDialogs 汇总（对外接口不变）

   为什么单独成文件：这个弹窗是唯一「只读、可复制」的弹窗（无写操作），
   与其它改配置的弹窗副作用不同，改动时互不干扰。
   依赖：KeyTiers、App.flash/copyText、Api.call、window.UserKeysCtx
   ============================================================ */
'use strict';

const UserKeysDialogModels = (() => {

  async function openModels() {
    const { T, keyTypeText } = window.UserKeysCtx;
    let d;
    try { d = await Api.call('/api/user.php?route=keys', {}, true); } catch (e) { return; }
    const keys = (d.keys || []).filter(k => k.enabled);
    // 后端回的是整数掩码 key_tiers，keyTypeText 依赖 tiers 数组，这里补齐
    keys.forEach(k => { k.tiers = KeyTiers.listOf(k.key_tiers); });
    if (!keys.length) { App.flash('请先创建并启用密钥', true); return; }
    let allModels = [];
    const close = App.modal(`
      <div class="modal" style="max-width:560px;">
        <button class="modal-close" data-close>×</button>
        <h3>可用模型列表</h3>
        <p class="modal-sub">AI 工具不支持自动获取模型时，可手动填入以下模型 ID。</p>
        <label>选择密钥</label>
        <select id="models-key">
          ${keys.map(k => `<option value="${k.id}">${T(k.name)}（${keyTypeText(k)}）</option>`).join('')}
        </select>
        <div id="models-list" style="margin-top:12px;"></div>
        <div class="modal-actions">
          <button type="button" class="btn ghost" id="models-copy">复制全部模型 ID</button>
          <button type="button" class="btn ghost" data-close>关闭</button>
        </div>
      </div>`);
    const sel = document.getElementById('models-key');
    const out = document.getElementById('models-list');
    async function load() {
      out.innerHTML = '<div class="loading">加载中…</div>';
      let r;
      try { r = await Api.call('/api/user.php?route=models&key_id=' + sel.value, {}, true); } catch (e) { out.innerHTML = '<p class="empty">' + T(e.message) + '</p>'; return; }
      const rows = r.models || [];
      allModels = rows.map(m => m.id);
      // models 接口只返回 models 数组，不带密钥信息，标题里的密钥名从本地列表取
      const picked = keys.find(k => String(k.id) === String(sel.value));
      out.innerHTML = '<p class="modal-sub">共 ' + allModels.length + ' 个模型（密钥：' + T(picked ? picked.name : '') + ' · ' + (picked ? keyTypeText(picked) : '') + '）</p>' +
        '<div style="max-height:260px;overflow:auto;border:1px solid var(--line);border-radius:8px;">' +
        rows.map(m => '<div style="padding:6px 10px;border-bottom:1px solid var(--line);font-family:monospace;">' + T(m.id) +
          (Array.isArray(m.effort) && m.effort.length ? ' <span class="badge sm mid" title="该模型支持的思考档位">思考 ' + T(m.effort.join('/')) + '</span>' : '') +
          '</div>').join('') +
        '</div>';
    }
    sel.addEventListener('change', load);
    document.getElementById('models-copy').addEventListener('click', () => {
      if (!allModels.length) return;
      App.copyText(allModels.join('\n'));
      App.flash('已复制 ' + allModels.length + ' 个模型 ID');
    });
    load();
    void close;
  }

  return { openModels };
})();
