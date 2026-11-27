/* ============================================================
   管理后台 · 系统设置 / 页面骨架（admin-settings-layout.js）
   职责：把设置页从「左侧锚点 + 长滚动 8 张卡」改成「按钮宫格 → 点击弹窗」。

   2026-11-27 重构（需求：「现在这个实在是太烂了，又烂又乱」）：
   旧形态是左导航 + 右侧全部卡片纵向平铺，要找一个开关得滚很久，
   分组之间的边界也看不出来。现在每张分组只留一个按钮，点开才看内容。

   **关键技术约束（改之前务必读）**：
   admin-settings-routing / cdn / logretention / quality / holiday 等模块的
   mount(view) 都用 view.querySelector 绑定卡片内部元素。若卡片在「点开弹窗
   的那一刻」才被创建，这些绑定会全部落空（弹窗里点了没反应）。
   因此卡片必须**常驻 DOM**（放进 .settings-store 隐藏容器），打开弹窗时
   把真实节点移进去，关闭时移回原容器——节点的引用与事件监听器全程不变。

   降级：JS 未执行时 .settings-store 带 hidden，页面上只剩按钮宫格，
        但仍可读到分组标题，不会出现「整页空白且无提示」。
   依赖：common.js（App.esc / App.modal）
   ============================================================ */
'use strict';

const AdminSettingsLayout = (() => {

  /**
   * 页面骨架：按钮宫格 + 隐藏的卡片仓库。
   * @param {Array<{id:string, title:string, note?:string, cards:string[]}>} groups 分组定义（顺序即展示顺序）
   * @returns {string} 设置页 body 的完整 HTML
   */
  function shell(groups) {
    const tiles = groups.map(g => `
      <button type="button" class="settings-tile" data-settings-group="${g.id}">
        <span class="settings-tile-title">${App.esc(g.title)}</span>
        ${g.note ? `<span class="settings-tile-note">${App.esc(g.note)}</span>` : ''}
      </button>`).join('');

    // 卡片仓库：每分组一个 pane，常驻 DOM 但隐藏（见文件头「关键技术约束」）
    const panes = groups.map(g => {
      const list = (g.cards || []).filter(Boolean);
      return `<div class="settings-pane" id="pane-${g.id}">${list.join('')}</div>`;
    }).join('');

    return `
      <div class="settings-shell">
        <div class="settings-tiles">${tiles}</div>
        <div class="settings-store" hidden>${panes}</div>
      </div>`;
  }

  /** 取分组的可读标题（按钮上的标题即弹窗标题） */
  function tileTitle(btn) {
    const el = btn.querySelector('.settings-tile-title');
    return el ? el.textContent : '设置';
  }

  /**
   * 绑定按钮 → 弹窗。
   *
   * 弹窗内容不是 HTML 字符串而是**真实节点**：复制字符串会重建节点，
   * 事件监听器（由各模块 mount 绑上）会随之丢失。
   * @param {HTMLElement} view 设置页容器（#app-view）
   */
  function mount(view) {
    view.querySelectorAll('[data-settings-group]').forEach(btn => {
      btn.addEventListener('click', () => openGroup(view, btn));
    });
  }

  /** 打开某分组的弹窗 */
  function openGroup(view, btn) {
    const id = btn.getAttribute('data-settings-group');
    const pane = view.querySelector('#pane-' + id);
    if (!pane) { return; }

    const nodes = [...pane.children];
    if (!nodes.length) {
      App.flash('该分组暂无可配置项', true);
      return;
    }

    const close = App.modal(
      `<div class="modal">
         <h3>${App.esc(tileTitle(btn))}</h3>
         <p class="modal-sub">改动后按各项自己的「保存」按钮生效。</p>
         <div class="settings-modal-slot"></div>
       </div>`
    );
    const slot = close.root.querySelector('.settings-modal-slot');
    if (!slot) { close(); return; }
    nodes.forEach(n => slot.appendChild(n));

    // 关闭后把节点移回仓库：不回收的话下一次点开该分组会是空的。
    // 用 setTimeout(0) 是因为 App.modal 的内部关闭逻辑（点遮罩/×）先执行
    // mask.remove()，节点此刻仍在（只是脱离文档），移回完全安全。
    close.root.addEventListener('click', () => {
      setTimeout(() => {
        nodes.forEach(n => pane.appendChild(n));
      }, 0);
    });
  }

  return { shell, mount };
})();