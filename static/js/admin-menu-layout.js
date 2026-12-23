/* 管理后台 · 菜单设置页：勾选常用项、改分组名、上下移动，保存到 settings 表（键 admin_menu_layout） */
(function () {
  'use strict';

  var view = document.getElementById('app-view');
  if (!view) return;

  var MAX_GROUPS = 4;
  var RARE_TITLE = (window.SidebarData && window.SidebarData.RARE_TITLE) || '不常用';

  var state = {
    items: [],       // [{href,label,icon,group,folded,rare,defaultGroup,defaultIndex}]
    groups: [],      // 组顺序与默认收起：[{name, folded}]
    loaded: false,
    loadError: ''
  };

  function esc(s) {
    return String(s == null ? '' : s)
      .replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;').replace(/'/g, '&#39;');
  }

  /* 用固定清单做骨架：配置里缺的项按默认分组补回，保证一个入口都不会凭空消失。
     同时记下每项的默认分组与组内默认位置，供取消「不常用」时归位。 */
  function buildFromDefaults(saved) {
    var cfg = window.SidebarData.SETS.admin;
    var defaults = window.SidebarRender.groupNav(cfg.nav);
    var defaultFold = {};
    var knownGroups = [];
    state.items = [];
    defaults.forEach(function (g) {
      defaultFold[g.title] = !!g.folded;
      if (knownGroups.indexOf(g.title) === -1) knownGroups.push(g.title);
      g.items.forEach(function (it, pos) {
        state.items.push({
          href: it.href, label: it.label, icon: it.icon,
          group: g.title, folded: !!g.folded, rare: !!it.rare,
          defaultGroup: g.title, defaultIndex: pos
        });
      });
    });
    state.groups = defaults.map(function (g) {
      return { name: g.title, folded: !!g.folded };
    });

    if (!saved || !saved.length) return;

    // 「不常用」是渲染收纳区，不是用户可选的真实分组；旧配置若把它存进 group 要纠正。
    saved.forEach(function (s) {
      if (s && s.group && s.group !== RARE_TITLE && knownGroups.indexOf(s.group) === -1) {
        knownGroups.push(s.group);
      }
    });

    var savedFold = {};
    var seen = {};
    var reordered = [];
    saved.forEach(function (s) {
      if (!s || !s.href || seen[s.href]) return;
      var found = state.items.filter(function (it) { return it.href === s.href; })[0];
      if (!found) return;   // 页面已下线，忽略
      seen[s.href] = 1;
      var group = s.group;
      if (!group || group === RARE_TITLE || knownGroups.indexOf(group) === -1) {
        group = found.defaultGroup;
      }
      found.group = group;
      // 旧配置没有 rare 字段时沿用默认标记，不要因为升级把收纳状态清空
      if (typeof s.rare === 'boolean') found.rare = s.rare;
      if (s.group && s.group !== RARE_TITLE && knownGroups.indexOf(s.group) !== -1) {
        savedFold[s.group] = !!s.folded;
      }
      reordered.push(found);
    });
    state.items.forEach(function (it) {
      if (reordered.indexOf(it) === -1) reordered.push(it);
    });
    state.items = reordered;
    // 保存的分组顺序优先，新出现的组追加到末尾；折叠状态用保存值，旧配置缺省时回退默认
    var savedGroups = [];
    state.items.forEach(function (it) {
      if (savedGroups.indexOf(it.group) === -1) savedGroups.push(it.group);
    });
    state.groups = savedGroups.map(function (name) {
      return {
        name: name,
        folded: Object.prototype.hasOwnProperty.call(savedFold, name)
          ? savedFold[name]
          : !!defaultFold[name]
      };
    });
  }

  /* 把入口放回默认分组，并插到默认顺序中的位置。只调整这一项，
     不重排用户已经调整过的其他项。 */
  function restoreDefaultPosition(it) {
    var targetGroup = it.defaultGroup;
    if (!state.groups.some(function (g) { return g.name === targetGroup; })) {
      targetGroup = state.groups.length ? state.groups[0].name : targetGroup;
    }
    it.group = targetGroup;
    var idx = state.items.indexOf(it);
    if (idx !== -1) state.items.splice(idx, 1);

    var insertAt = -1;
    for (var i = 0; i < state.items.length; i++) {
      var cur = state.items[i];
      if (cur.group === targetGroup && cur.defaultGroup === targetGroup && cur.defaultIndex > it.defaultIndex) {
        insertAt = i;
        break;
      }
    }
    if (insertAt === -1) {
      // 没有更靠后的同组默认项：放到该组最后一个默认项后面；组内没有默认项则放到组首
      for (var j = state.items.length - 1; j >= 0; j--) {
        var c = state.items[j];
        if (c.group === targetGroup && c.defaultGroup === targetGroup) { insertAt = j + 1; break; }
      }
    }
    if (insertAt === -1) {
      for (var k = 0; k < state.items.length; k++) {
        if (state.items[k].group === targetGroup) { insertAt = k; break; }
      }
    }
    if (insertAt === -1) insertAt = state.items.length;
    state.items.splice(insertAt, 0, it);
  }

  function releaseRare(it) {
    it.rare = false;
    restoreDefaultPosition(it);
  }

  /* 「不常用」收纳卡：列出当前被收进去的入口。取消勾选即放回它的默认分组与默认位置。 */
  function rareCardHtml() {
    var rare = state.items.filter(function (it) { return it.rare; });
    return '<div class="menu-rare-box">' +
      '<div class="menu-rare-head">不常用（默认收起，共 ' + rare.length + ' 项）</div>' +
      '<p class="muted menu-rare-tip">取消勾选即放回它默认所在的分组与位置，不用重新选分组。</p>' +
      (rare.length
        ? rare.map(function (it) {
            return '<label class="menu-rare-item">' +
              '<input type="checkbox" data-release="' + esc(it.href) + '" checked> ' +
              esc(it.label) + '<span class="menu-rare-grp">默认分组：' + esc(it.defaultGroup) + '</span></label>';
          }).join('')
        : '<p class="muted">暂无。在下面任一分组里勾「不常用」即可收进这里。</p>') +
    '</div>';
  }

  function render() {
    var notice = state.loadError
      ? '<div class="notice err menu-load-error" role="alert">' + esc(state.loadError) + '</div>'
      : '';
    var html = notice + '' +
      '<div class="card">' +
        '<h3 class="menu-title">菜单设置</h3>' +
        '<p class="muted menu-tip">调整顺序与分组，保存后立即生效。只改菜单的排列，不改动任何页面的访问权限，也不会删除入口。勾「不常用」的入口会收进侧栏底部的「不常用」组；取消勾选即回到它默认的分组与位置，不用重新选分组。</p>' +
        rareCardHtml() +
        '<div class="menu-editor">' +
          state.groups.map(function (g, gi) {
            var items = state.items.filter(function (it) { return it.group === g.name; });
            return '<div class="menu-group">' +
              '<div class="menu-group-head">' +
                '<input class="menu-group-name" data-g="' + gi + '" value="' + esc(g.name) + '" maxlength="12" aria-label="分组名">' +
                '<label class="menu-fold"><input type="checkbox" data-fold="' + gi + '"' + (g.folded ? ' checked' : '') + '> 默认收起</label>' +
                '<span class="muted">' + items.length + ' 项</span>' +
              '</div>' +
              items.map(function (it) {
                var idx = state.items.indexOf(it);
                return '<div class="menu-row">' +
                  '<span class="menu-row-name">' + esc(it.label) + '</span>' +
                  '<span class="menu-row-href">' + esc(it.href) + '</span>' +
                  '<span class="menu-row-acts">' +
                    '<label class="menu-rare"><input type="checkbox" data-rare="' + idx + '"' + (it.rare ? ' checked' : '') + '> 不常用</label>' +
                    '<button class="btn-mini" data-move="' + idx + '" data-dir="-1" title="上移">↑</button>' +
                    '<button class="btn-mini" data-move="' + idx + '" data-dir="1" title="下移">↓</button>' +
                    '<select class="menu-row-sel" data-item="' + idx + '">' +
                      state.groups.map(function (gg) {
                        return '<option value="' + esc(gg.name) + '"' + (gg.name === it.group ? ' selected' : '') + '>' + esc(gg.name) + '</option>';
                      }).join('') +
                    '</select>' +
                  '</span>' +
                '</div>';
              }).join('') +
            '</div>';
          }).join('') +
        '</div>' +
        '<div class="menu-foot">' +
          '<button class="btn primary" id="menu-save">保存</button>' +
          '<button class="btn" id="menu-reset">恢复默认</button>' +
          '<span class="muted" id="menu-msg"></span>' +
        '</div>' +
      '</div>';
    view.innerHTML = html;
    bind();
  }

  function bind() {
    view.querySelectorAll('[data-move]').forEach(function (btn) {
      btn.addEventListener('click', function () {
        var i = parseInt(btn.getAttribute('data-move'), 10);
        var dir = parseInt(btn.getAttribute('data-dir'), 10);
        var it = state.items[i];
        var sameGroup = state.items.filter(function (x) { return x.group === it.group; });
        var pos = sameGroup.indexOf(it);
        var target = sameGroup[pos + dir];
        if (!target) return;
        var ti = state.items.indexOf(target);
        state.items[i] = target;
        state.items[ti] = it;
        render();
      });
    });
    view.querySelectorAll('[data-item]').forEach(function (sel) {
      sel.addEventListener('change', function () {
        var i = parseInt(sel.getAttribute('data-item'), 10);
        state.items[i].group = sel.value;
        render();
      });
    });
    view.querySelectorAll('[data-g]').forEach(function (inp) {
      inp.addEventListener('change', function () {
        var gi = parseInt(inp.getAttribute('data-g'), 10);
        var oldName = state.groups[gi].name;
        var newName = inp.value.trim();
        if (!newName || newName === oldName) { inp.value = oldName; return; }
        if (newName === RARE_TITLE) {
          alert('「不常用」是系统收纳区名称，请换一个分组名');
          inp.value = oldName;
          return;
        }
        if (state.groups.some(function (g, k) { return k !== gi && g.name === newName; })) {
          alert('已经有同名分组了');
          inp.value = oldName;
          return;
        }
        state.groups[gi].name = newName;
        state.items.forEach(function (it) {
          if (it.group === oldName) it.group = newName;
          // 默认分组被改名后，取消「不常用」仍要能回到这个组
          if (it.defaultGroup === oldName) it.defaultGroup = newName;
        });
        render();
      });
    });
    view.querySelectorAll('[data-rare]').forEach(function (cb) {
      cb.addEventListener('change', function () {
        var it = state.items[parseInt(cb.getAttribute('data-rare'), 10)];
        if (cb.checked) it.rare = true;
        else releaseRare(it);
        render();
      });
    });
    view.querySelectorAll('[data-release]').forEach(function (cb) {
      cb.addEventListener('change', function () {
        var href = cb.getAttribute('data-release');
        var it = state.items.filter(function (x) { return x.href === href; })[0];
        if (!it) return;
        if (cb.checked) it.rare = true;
        else releaseRare(it);
        render();
      });
    });
    view.querySelectorAll('[data-fold]').forEach(function (cb) {
      cb.addEventListener('change', function () {
        state.groups[parseInt(cb.getAttribute('data-fold'), 10)].folded = cb.checked;
      });
    });
    document.getElementById('menu-save').addEventListener('click', save);
    document.getElementById('menu-reset').addEventListener('click', function () {
      if (!confirm('恢复成默认分组？保存后才生效。')) return;
      state.items = [];
      buildFromDefaults(null);
      render();
    });
  }

  async function save() {
    var msg = document.getElementById('menu-msg');
    var payload = state.items.map(function (it) {
      var g = state.groups.filter(function (x) { return x.name === it.group; })[0] || { folded: false };
      return { href: it.href, group: it.group, folded: !!g.folded, rare: !!it.rare };
    });
    try {
      await Api.call('/api/admin?route=menu_layout_set', { method: 'POST', body: { layout: payload }, csrf: true });
      state.loadError = '';
      var stale = view.querySelector('.menu-load-error');
      if (stale && stale.parentNode) stale.parentNode.removeChild(stale);
      var refreshed = false;
      if (typeof window.SidebarRefresh === 'function') {
        refreshed = window.SidebarRefresh(payload);
      }
      msg.textContent = refreshed ? '已保存，左侧菜单已更新' : '已保存，刷新页面后生效';
    } catch (e) {
      var reason = (e && e.status === 401)
        ? '登录已失效，请重新登录'
        : ((e && e.message) || '未知错误');
      msg.textContent = '保存失败：' + reason;
    }
  }

  async function load() {
    try {
      var d = await Api.call('/api/admin?route=menu_layout', {}, true);
      buildFromDefaults(d && d.layout);
    } catch (e) {
      state.loadError = (e && e.status === 401)
        ? '登录已失效，请重新登录。当前显示默认菜单，登录后刷新页面再修改。'
        : '读取菜单配置失败：' + ((e && e.message) || '未知错误') + '。当前显示默认菜单，可稍后重试。';
      buildFromDefaults(null);
    }
    render();
  }

  load();
})();
