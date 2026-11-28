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

  /**
   * 打开某分组的弹窗
   *
   * 2026-11-27 新增「保存本组全部」：需求原话「所有的设置之后，居然没办法
   * 一键保存，只能一个一个改」。旧版每组弹窗里每张卡都有自己的保存按钮，
   * 改三项就要点三次、看三条 toast，还容易漏掉其中一张。
   *
   * 实现方式：底部按钮向组内**每张卡**派发一个 `settings-save` 冒泡事件，
   * 各卡片模块自己监听并执行自己的保存（它们最清楚自己的接口契约）。
   * 用事件而不是「注册 saver 函数表」的理由：模块不需要知道自己被分到哪个
   * 组，也不需要在 mount 顺序上依赖 layout——卡片在哪一组由骨架决定，
   * 派发到卡片本身即可，新增/挪动分组时不用改模块代码。
   *
   * 只对「填完要按保存」的卡片有意义；切换即保存的开关（路由、质量保障）
   * 不监听这个事件，也就不会被重复提交。
   */
  function openGroup(view, btn) {
    const id = btn.getAttribute('data-settings-group');
    const pane = view.querySelector('#pane-' + id);
    if (!pane) { return; }

    const nodes = [...pane.children];
    if (!nodes.length) {
      App.flash('该分组暂无可配置项', true);
      return;
    }

    // 节点必须**在弹窗真正关闭时**才搬回仓库。
    //
    // 2026-11-28 修「点弹窗内部就整片变白」：此前用
    // `close.root.addEventListener('click', ...)` 判断关闭，而 close.root 就是
    // 遮罩层、弹窗内容全是它的子节点——用户点输入框/点空白处，事件冒泡到
    // 遮罩层即触发，卡片被搬回隐藏仓库，弹窗里瞬间什么都不剩。
    // 关闭语义改由 App.modal 的 onClose 回调表达（点遮罩/点×/点[data-close]
    // 三条路径都会触发，且只触发一次）。
    const close = App.modal(
      `<div class="modal">
         <h3>${App.esc(tileTitle(btn))}</h3>
         <p class="modal-sub">改动后按各项自己的「保存」按钮生效，也可以直接点下方「保存本组全部」。</p>
         <div class="settings-modal-slot"></div>
         <div class="modal-actions">
           <button type="button" class="btn ghost" data-close>关闭</button>
           <button type="button" class="btn primary" data-save-group>保存本组全部</button>
         </div>
       </div>`,
      true,
      () => { nodes.forEach(n => pane.appendChild(n)); }
    );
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
          // dispatchEvent 是**同步**的：若某张卡的 saver 抛的是同步异常
          // （而不是返回 rejected Promise），异常会从这里直接抛出，
          // 后面所有卡片的保存就都被跳过了。包一层 try 保证逐卡隔离。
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
          saveAll.disabled = false;
          App.flash('本组没有需要手动保存的项（开关类改动已即时生效）');
          return;
        }
        // allSettled：某一张卡保存失败不应阻止其余卡片提交，
        // 否则「一键保存」在出现一个坏值时会把其它项也一起卡住。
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

  return { shell, mount };
})();