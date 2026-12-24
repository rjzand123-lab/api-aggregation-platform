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

  /** 页面骨架：按钮宫格 + 隐藏卡片仓库；groups 顺序即展示顺序。 */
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

  /** 绑定按钮 → 弹窗：搬真实节点而非重建 HTML，保住各模块绑的事件。 */
  function mount(view) {
    view.querySelectorAll('[data-settings-group]').forEach(btn => {
      btn.addEventListener('click', () => openGroup(view, btn));
    });
  }

  /** 打开某分组的弹窗；底部「保存本组全部」向每张卡派发 settings-save 事件。
   *  同一时刻只允许一个分组弹窗，再开新分组会先关闭旧弹窗把节点搬回仓库。 */
  let activeClose = null;
  function closeActiveGroup() {
    if (!activeClose) return;
    const prev = activeClose;
    activeClose = null;
    try { prev(); } catch (e) { /* 旧弹窗已移除，忽略 */ }
  }
  function openGroup(view, btn) {
    closeActiveGroup();
    const id = btn.getAttribute('data-settings-group');
    const pane = view.querySelector('#pane-' + id);
    if (!pane) { return; }

    const nodes = [...pane.children];
    if (!nodes.length) {
      App.flash('该分组暂无可配置项', true);
      return;
    }

    // 仅在关闭时（onClose）把卡片搬回仓库；勿监听遮罩点击（冒泡会搬空弹窗）。
    const close = App.modal(
      `<div class="modal">
         <h3>${App.esc(tileTitle(btn))}</h3>
         <p class="modal-sub">改完直接点下方「保存本组全部」即可一次性提交本组所有项；各项自己的「保存」按钮也可以单独提交。</p>
         <div class="settings-modal-slot"></div>
         <div class="modal-actions">
           <button type="button" class="btn ghost" data-close>关闭</button>
           <button type="button" class="btn primary" data-save-group>保存本组全部</button>
         </div>
       </div>`,
      // 遮罩不响应点击关闭（conventions：默认禁止点遮罩关闭），避免点到弹窗
      // 外的留白就把整层关掉、用户以为弹窗被清空；关闭只走 ×/关闭/ESC。
      false,
      () => {
        if (activeClose === close) activeClose = null;
        // 只搬回仍属于本弹窗的节点：若节点已被后续打开的弹窗搬进新 slot，
        // 这里再搬会把新弹窗的卡片抢回隐藏仓库，新弹窗就变空了。
        nodes.forEach(n => { if (close.root.contains(n)) pane.appendChild(n); });
      }
    );
    activeClose = close;
    const slot = close.root.querySelector('.settings-modal-slot');
    if (!slot) { close(); return; }
    nodes.forEach(n => slot.appendChild(n));

    // 统一保存：向组内每张卡派发事件，收集各自的 Promise 后一起等
    const saveAll = close.root.querySelector('[data-save-group]');
    if (saveAll) {
      saveAll.addEventListener('click', async () => {
        saveAll.disabled = true;
        const pending = [];
        nodes.forEach(n => {
          // dispatchEvent 同步执行；单元 saver 抛同步异常会中断后续
          // 卡片，包 try 收进 pending 保证逐卡隔离。
          try {
            n.dispatchEvent(new CustomEvent('settings-save', {
              bubbles: true,
              detail: { collect: p => pending.push(p) },
            }));
          } catch (err) {
            pending.push(Promise.reject(err));
          }
        });
        if (!pending.length) {
          // 兜底：没有任何卡片接收 settings-save 时，逐个点击卡片自带的
          // 保存按钮，避免底部按钮无反应。
          const itemBtns = [];
          nodes.forEach(n => n.querySelectorAll('button[id$="-save"],button[data-item-save]')
            .forEach(b => itemBtns.push(b)));
          saveAll.disabled = false;
          if (!itemBtns.length) {
            App.flash('本组没有需要手动保存的项（开关类改动已即时生效）');
            return;
          }
          // 点击只能同步派发、保存是异步的，各卡片自己弹提示。
          itemBtns.forEach(b => b.click());
          App.flash('已逐个触发本组各项的保存，请看各自的提示');
          return;
        }
        // allSettled：单张卡失败不阻止其余卡片提交。
        const results = await Promise.allSettled(pending);
        const failed = results.filter(r => r.status === 'rejected').length;
        saveAll.disabled = false;
        if (failed) {
          App.flash(`有 ${failed} 项保存失败，请查看具体提示`, true);
        } else {
          App.flash('本组已全部保存');
        }
      });
    }
  }

  /** 把卡片的保存函数接入「保存本组全部」：与卡片自带按钮同一份逻辑。
   *  saver 失败要 reject 出去，底部按钮才统计得出「几项失败」。 */
  function wireSave(host, saver) {
    if (!host || typeof saver !== 'function') return;
    host.addEventListener('settings-save', e => {
      const p = saver();
      if (e.detail && typeof e.detail.collect === 'function') e.detail.collect(p);
      // 已有人接管：阻止继续冒泡，避免祖先节点重复收集同一个 Promise
      e.stopPropagation();
    });
  }

  return { shell, mount, wireSave };
})();
