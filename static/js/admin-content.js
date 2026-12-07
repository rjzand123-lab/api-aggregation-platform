/* ============================================================
   后台 · 页面内容管理（admin-content.js）

   后端：GET  /api/admin.php?route=content_list
         GET  /api/admin.php?route=content_get&key=page:xxx
         POST /api/admin.php?route=content_save
         POST /api/admin.php?route=content_toggle

   ## 为什么列表不带正文
   39 个页面正文合计约 160KB，列表全量带回会让每次打开本页都传一遍。
   列表只给键/标题/版本/大小，点开某条再走 content_get 拉正文。

   ## 下架 = 回退到文件版本
   不是删除。管理员改坏了可以下架止损，文件始终是那份能打开的兜底。
   ============================================================ */
'use strict';

window.AdminContent = (() => {
  let list = [];
  let current = null; // 当前编辑中的内容块

  // 转义与「一句话错误提示」都用 common.js 的公共实现（2026-12-07 重复代码自查）：
  // 本文件原有一份 esc 包装与一份 apiErr，与 admin-announcements.js 逐字相同。
  const esc = App.esc;
  const apiErr = App.quietErr;

  function kb(n) {
    n = +n || 0;
    return n < 1024 ? n + ' B' : (n / 1024).toFixed(1) + ' KB';
  }

  /** 列表表格 */
  function listHTML() {
    if (!list.length) {
      return '<div class="card"><p class="hint">还没有任何内容块。'
        + '页面首次访问时会自动从文件导入，也可以在命令行跑一次导入。</p></div>';
    }
    const rows = list.map(it => {
      const on = +it.enabled === 1;
      return '<tr>'
        + '<td><b>' + esc(it.title || it.key) + '</b>'
        + '<div class="muted" style="font-size:var(--fs-1, 12px);">' + esc(it.key) + '</div></td>'
        + '<td>' + (on ? '<span class="badge">已启用</span>' : '<span class="muted">已下架</span>') + '</td>'
        + '<td class="muted">v' + (+it.version) + '</td>'
        + '<td class="muted">' + kb(it.bytes) + '</td>'
        + '<td class="muted">' + esc(it.updated_at || '') + '</td>'
        + '<td>'
        + '<button type="button" class="btn btn-sm" data-edit="' + esc(it.key) + '">编辑</button> '
        + '<button type="button" class="btn btn-sm btn-ghost" data-toggle="' + esc(it.key) + '" data-on="' + (on ? 1 : 0) + '">'
        + (on ? '下架' : '启用') + '</button>'
        + '</td></tr>';
    }).join('');
    return '<div class="card"><div class="table-scroll"><table>'
      + '<thead><tr><th>页面</th><th>状态</th><th>版本</th><th>大小</th><th>更新时间</th><th>操作</th></tr></thead>'
      + '<tbody>' + rows + '</tbody></table></div></div>';
  }

  /** 编辑面板 */
  function editHTML(it) {
    return '<div class="card">'
      + '<h2 style="margin:0 0 6px;">编辑：' + esc(it.title || it.key) + '</h2>'
      + '<p class="hint" style="margin:0 0 12px;">' + esc(it.key)
      + ' · 版本 v' + (+it.version) + '</p>'
      + '<p class="hint" style="margin:0 0 10px;">'
      + '这里改的是整页 HTML 正文。保存后立即对所有访问者生效，无需重启、无需部署。'
      + '格式选 text 时前台会转义输出（不会当 HTML 渲染），选 html 时按原样输出——'
      + '<b>html 模式下请只粘贴你自己信任的内容</b>。</p>'
      + '<textarea id="content-body" spellcheck="false" style="width:100%;height:420px;'
      + 'font-family:ui-monospace,Menlo,Consolas,monospace;font-size:var(--fs-1, 12px);line-height:1.6;'
      + 'padding:12px;border-radius:8px;resize:vertical;">' + esc(it.body || '') + '</textarea>'
      + '<div style="margin-top:12px;display:flex;gap:10px;align-items:center;flex-wrap:wrap;">'
      + '<button type="button" class="btn btn-primary" id="content-save">保存</button>'
      + '<button type="button" class="btn btn-ghost" id="content-cancel">返回列表</button>'
      + '<span class="hint" id="content-stat" style="margin:0;"></span>'
      + '</div></div>';
  }

  function render() {
    const view = document.getElementById('content-view');
    if (current) {
      view.innerHTML = editHTML(current);
      const ta = document.getElementById('content-body');
      const stat = document.getElementById('content-stat');
      const upd = () => { stat.textContent = ta.value.length + ' 字符'; };
      ta.addEventListener('input', upd);
      upd();
      document.getElementById('content-save').addEventListener('click', save);
      document.getElementById('content-cancel').addEventListener('click', () => {
        current = null;
        render();
      });
      return;
    }
    view.innerHTML = listHTML();
    view.querySelectorAll('[data-edit]').forEach(btn => {
      btn.addEventListener('click', () => open(btn.getAttribute('data-edit')));
    });
    view.querySelectorAll('[data-toggle]').forEach(btn => {
      btn.addEventListener('click', () => toggle(btn.getAttribute('data-toggle'), btn.getAttribute('data-on') === '1'));
    });
  }

  async function load() {
    try {
      const res = await Api.call('/api/admin.php?route=content_list', { method: 'GET' });
      list = (res && res.list) || [];
      render();
    } catch (e) {
      apiErr(e);
      document.getElementById('content-view').innerHTML =
        '<div class="card"><p class="hint">' + esc(e && e.message ? e.message : '加载失败') + '</p></div>';
    }
  }

  async function open(key) {
    try {
      const it = await Api.call('/api/admin.php?route=content_get&key=' + encodeURIComponent(key), { method: 'GET' });
      current = it;
      render();
    } catch (e) {
      apiErr(e);
    }
  }

  async function save() {
    if (!current) return;
    const body = document.getElementById('content-body').value;
    try {
      const res = await Api.call('/api/admin.php?route=content_save', {
        method: 'POST',
        body: {
          key: current.key,
          title: current.title,
          body: body,
          format: current.format || 'html',
        },
        csrf: true,
      });
      App.flash('已保存（v' + (res && res.version) + '），访问者刷新即可看到', 'ok');
      current = null;
      await load();
    } catch (e) {
      apiErr(e);
    }
  }

  async function toggle(key, on) {
    try {
      await Api.call('/api/admin.php?route=content_toggle', {
        method: 'POST',
        body: { key: key, enabled: on ? 0 : 1 },
        csrf: true,
      });
      App.flash(on ? '已下架，页面回退到文件版本' : '已启用', 'ok');
      await load();
    } catch (e) {
      apiErr(e);
    }
  }

  return { load };
})();
