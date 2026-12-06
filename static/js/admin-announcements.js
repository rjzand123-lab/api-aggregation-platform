/* ============================================================
   后台 · 站内公告管理（admin-announcements.js）

   后端：GET  /api/admin.php?route=announcement_list
         POST /api/admin.php?route=announcement_save
         POST /api/admin.php?route=announcement_delete

   ## 为什么列表要显示未生效的公告

   管理员排了「12 月 10 日生效」的公告后，需要确认它还在队列里。
   只显示生效中的会让定时公告在生效前完全不可见，管理员会以为没保存成功。
   ============================================================ */
'use strict';

window.AdminAnnouncements = (() => {
  const { T } = window.WalletCtx || {};
  let cache = [];

  function esc(s) {
    return typeof App !== 'undefined' && App.esc ? App.esc(s) : String(s || "");
  }

  function apiErr(e) {
    App.flash((e && e.message) || '操作失败', 'err');
  }

  /** 级别中文名 */
  function levelName(v) {
    return v === 'important' ? '重要' : v === 'warn' ? '警告' : '普通';
  }

  /** 状态文案：区分「生效中 / 未开始 / 已结束 / 已下架」 */
  function statusOf(a) {
    if (+a.enabled !== 1) return { text: '已下架', cls: 'off' };
    const now = Date.now();
    const st = a.start_at ? Date.parse(a.start_at.replace(' ', 'T')) : 0;
    const en = a.end_at ? Date.parse(a.end_at.replace(' ', 'T')) : 0;
    if (st && now < st) return { text: '未开始', cls: 'pending' };
    if (en && now > en) return { text: '已结束', cls: 'off' };
    return { text: '生效中', cls: 'on' };
  }

  /** 单行 HTML */
  function rowHTML(a) {
    const st = statusOf(a);
    return '<tr>'
      + '<td>' + (+a.id) + '</td>'
      + '<td><b>' + esc(a.title) + '</b>'
      + (+a.require_ack ? ' <span class="badge">需确认</span>' : '')
      + '<div class="muted">' + esc(levelName(a.level)) + '</div></td>'
      + '<td><span class="badge ' + st.cls + '">' + st.text + '</span></td>'
      + '<td class="muted">' + esc(a.start_at || '立即') + '</td>'
      + '<td class="muted">' + esc(a.end_at || '永久') + '</td>'
      + '<td><div class="row-actions">'
      + '<button class="btn sm ghost" data-act="edit" data-id="' + (+a.id) + '">编辑</button>'
      + '<button class="btn sm danger" data-act="del" data-id="' + (+a.id) + '">删除</button>'
      + '</div></td>'
      + '</tr>';
  }

  /** 列表 HTML */
  function listHTML() {
    const rows = cache.map(rowHTML).join('');
    return '<div class="card">'
      + '<div style="display:flex;justify-content:space-between;align-items:center;gap:10px;flex-wrap:wrap;">'
      + '<h3 style="margin:0;">站内公告</h3>'
      + '<button class="btn primary" id="ance-new">发布公告</button>'
      + '</div>'
      + '<p class="modal-sub">「需确认」的公告会在用户端弹窗，必须点「我知道了」才不再出现；'
      + '其余以顶部横幅展示，可关闭。</p>'
      + (cache.length
        ? '<div class="table-wrap"><table class="table"><thead><tr>'
          + '<th>ID</th><th>标题</th><th>状态</th><th>开始</th><th>结束</th><th>操作</th>'
          + '</tr></thead><tbody>' + rows + '</tbody></table></div>'
        : '<div class="empty">还没有公告。点右上角「发布公告」新建一条。</div>')
      + '</div>';
  }

  /** 编辑弹窗 */
  function openForm(a) {
    const d = a || { level: 'info', enabled: 1, require_ack: 0 };
    const close = App.modal(
      '<div class="modal" style="max-width:600px;">'
      + '<h3>' + (a ? '编辑公告' : '发布公告') + '</h3>'
      + '<div class="ff"><input type="text" id="ance-title" maxlength="200" value="'
      + esc(d.title || '') + '" placeholder=" "><label>标题</label></div>'
      + '<div class="ff"><textarea id="ance-content" rows="8" placeholder=" ">'
      + esc(d.content || '') + '</textarea><label>正文</label></div>'
      // 标记语法提示：不写出来管理员不知道能用，写太长又占地方
      + '<p class="modal-sub" style="margin:-4px 0 10px;">'
      + '支持划重点：<b>**加粗**</b>、<mark>==高亮==</mark>、行首 - 或 · 做项目符号。'
      + '换行会保留。</p>'
      + '<div style="display:flex;gap:10px;flex-wrap:wrap;margin:10px 0;">'
      + '<div class="ff" style="flex:1;min-width:140px;"><select id="ance-level">'
      + ['info', 'warn', 'important'].map(v =>
          '<option value="' + v + '"' + (d.level === v ? ' selected' : '') + '>'
          + levelName(v) + '</option>').join('')
      + '</select><label>级别</label></div>'
      + '<div class="ff" style="flex:1;min-width:140px;">'
      + '<input type="datetime-local" id="ance-start" value="' + dtLocal(d.start_at) + '" placeholder=" ">'
      + '<label>开始时间（留空=立即）</label></div>'
      + '<div class="ff" style="flex:1;min-width:140px;">'
      + '<input type="datetime-local" id="ance-end" value="' + dtLocal(d.end_at) + '" placeholder=" ">'
      + '<label>结束时间（留空=永久）</label></div>'
      + '</div>'
      + '<label style="display:flex;align-items:center;gap:8px;margin:6px 0;cursor:pointer;">'
      + '<input type="checkbox" id="ance-ack"' + (+d.require_ack ? ' checked' : '') + '>'
      + '<span>必须点「我知道了」才不再显示（弹窗形式）</span></label>'
      + '<label style="display:flex;align-items:center;gap:8px;margin:6px 0;cursor:pointer;">'
      + '<input type="checkbox" id="ance-enabled"' + (+d.enabled !== 0 ? ' checked' : '') + '>'
      + '<span>启用</span></label>'
      + '<div class="modal-actions">'
      + '<button type="button" class="btn ghost" data-close>取消</button>'
      + '<button type="button" class="btn primary" id="ance-save">保存</button>'
      + '</div></div>'
    );
    document.getElementById('ance-save').addEventListener('click', async () => {
      const body = {
        title: document.getElementById('ance-title').value.trim(),
        content: document.getElementById('ance-content').value.trim(),
        level: document.getElementById('ance-level').value,
        enabled: document.getElementById('ance-enabled').checked ? 1 : 0,
        require_ack: document.getElementById('ance-ack').checked ? 1 : 0,
        start_at: document.getElementById('ance-start').value,
        end_at: document.getElementById('ance-end').value,
      };
      if (a && a.id) body.id = +a.id;
      if (!body.title) { App.flash('标题不能为空', 'err'); return; }
      if (!body.content) { App.flash('正文不能为空', 'err'); return; }
      try {
        await Api.call('/api/admin.php?route=announcement_save', {
          method: 'POST', body, csrf: true,
        });
        App.flash('已保存');
        if (typeof close === 'function') close();
        load();
      } catch (e) { apiErr(e); }
    });
  }

  /** datetime 字符串 → datetime-local 需要的格式 */
  function dtLocal(v) {
    if (!v) return '';
    return String(v).replace(' ', 'T').slice(0, 16);
  }

  /** 拉取列表并渲染 */
  async function load() {
    const view = document.getElementById('announce-view');
    if (!view) return;
    try {
      const d = await Api.call('/api/admin.php?route=announcement_list');
      cache = (d && Array.isArray(d.items)) ? d.items : [];
    } catch (e) {
      cache = [];
      apiErr(e);
    }
    view.innerHTML = listHTML();
    bind(view);
  }

  /** 绑定列表事件 */
  function bind(view) {
    const nw = view.querySelector('#ance-new');
    if (nw) nw.addEventListener('click', () => openForm(null));
    view.querySelectorAll('[data-act]').forEach(b => {
      b.addEventListener('click', async () => {
        const id = +b.dataset.id;
        const a = cache.find(x => +x.id === id);
        if (b.dataset.act === 'edit') { openForm(a); return; }
        if (b.dataset.act === 'del') {
          App.confirmDialog('删除后不可恢复，确定删除这条公告？', async () => {
            try {
              await Api.call('/api/admin.php?route=announcement_delete', {
                method: 'POST', body: { id }, csrf: true,
              });
              App.flash('已删除');
              load();
            } catch (e) { apiErr(e); }
          });
        }
      });
    });
  }

  return { load };
})();
