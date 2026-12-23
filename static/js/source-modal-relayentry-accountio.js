/* 反代渠道编辑弹窗 · 账号导入/导出（2026-12-23）。
   导出：把该源已保存账号导出成 JSON 文件（含有效凭据，按密码保管）。
   导入：选文件 → 先看脱敏预览 → 确认后写入数据库。 */
'use strict';

const SourceModalRelayAccountIO = (() => {
  function bind(ctx) {
    const { src, apiBase } = ctx || {};
    const call = (route, body) =>
      Api.call(apiBase + '?route=' + route, { method: 'POST', body, csrf: true });
    const tip = msg => { if (typeof App !== 'undefined' && App.flash) App.flash(msg, false); };
    const fail = msg => { if (typeof App !== 'undefined' && App.flash) App.flash(msg, true); };
    const sid = src && src.id ? src.id : 0;

    document.getElementById('relay-account-export')?.addEventListener('click', async () => {
      if (!sid) { fail('先保存该渠道，再导出账号'); return; }
      try {
        const r = await call('relay_account_export', { source_id: sid });
        const accounts = Array.isArray(r.accounts) ? r.accounts : [];
        if (!accounts.length) { fail('该渠道没有可导出的账号'); return; }
        const blob = new Blob([JSON.stringify(accounts, null, 2)], { type: 'application/json' });
        const a = document.createElement('a');
        a.href = URL.createObjectURL(blob);
        a.download = 'relay-accounts-' + sid + '.json';
        document.body.appendChild(a);
        a.click();
        a.remove();
        setTimeout(() => URL.revokeObjectURL(a.href), 1000);
        tip('已导出 ' + accounts.length + ' 个账号（文件含有效凭据，请按密码保管）');
      } catch (e) {
        fail('导出失败：' + e.message);
      }
    });

    const fileInput = document.getElementById('relay-account-file');
    document.getElementById('relay-account-import')?.addEventListener('click', () => {
      if (!sid) { fail('先保存该渠道，再导入账号'); return; }
      if (fileInput) fileInput.click();
    });
    fileInput?.addEventListener('change', async () => {
      const f = fileInput.files && fileInput.files[0];
      if (!f) return;
      fileInput.value = '';
      try {
        const content = await f.text();
        const preview = await call('relay_account_import', { source_id: sid, content, preview: 1 });
        const list = Array.isArray(preview.accounts) ? preview.accounts : [];
        const usable = list.filter(a => a && a.hasToken).length;
        const bad = list.length - usable;
        const ok = await new Promise(resolve => {
          if (typeof App !== 'undefined' && typeof App.confirmDialog === 'function') {
            App.confirmDialog('将导入 ' + usable + ' 个账号' + (bad ? '，跳过 ' + bad + ' 条缺令牌记录' : '') + '。继续？', () => resolve(true));
          } else {
            resolve(window.confirm('将导入 ' + usable + ' 个账号，继续？'));
          }
        });
        if (!ok) return;
        const r = await call('relay_account_import', { source_id: sid, content });
        tip('已导入 ' + (r.imported || 0) + ' 个，覆盖 ' + (r.overwritten || 0) + ' 个' + (r.skipped ? '，跳过 ' + r.skipped + ' 条' : '') + '；重新打开弹窗可看到');
      } catch (e) {
        fail('导入失败：' + e.message);
      }
    });
  }

  return { bind };
})();
