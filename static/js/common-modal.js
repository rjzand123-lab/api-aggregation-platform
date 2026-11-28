/* ============================================================
   API聚合网站 · 弹层组件（原生 JS，零依赖）
   ------------------------------------------------------------
   从 common.js 拆出（2026-11-28，拆完后 common.js 回到 200 行目标线内）。
   拆出的理由是职责：common.js 是「转义/JSON/密钥/复制/提示」这类无状态工具，
   而弹层是有生命周期与 DOM 副作用的组件，两者混在一起会让 common.js
   既是工具箱又是组件库。

   对外契约不变：App.modal / App.confirmDialog 仍由 common.js 挂回 App，
   调用方无需改动（见 common.js 末尾的挂载）。

   加载顺序：common.js 定义 App 壳 → 本文件补充弹层实现 → 其它页面脚本。
   因此本文件必须在 common.js **之后**、任何使用 App.modal 的脚本之前加载。
   ============================================================ */
'use strict';

const AppModal = (() => {

  /**
   * 弹层（返回关闭函数）；backdropClose=false 时仅可通过按钮(data-close)关闭，点击空白无效。
   * 自动重组成三段式：头部(h3/modal-sub/关闭按钮)固定、内容区可滚动、底部(modal-actions)固定。
   *
   * onClose：关闭**之后**执行的回调，三种关闭路径（点遮罩 / 点 × / 点 [data-close]）
   * 都会触发，且只触发一次。
   *
   * 为什么需要它（2026-11-28 修「设置页弹窗变白板」）：
   * 调用方若想知道「弹窗关了」，此前的唯一办法是给 close.root 挂 click 监听器——
   * 但 close.root 就是遮罩层，弹窗内容是它的子节点，**点弹窗内部任何位置**
   * 事件都会冒泡到遮罩层。设置页据此把卡片节点搬回隐藏仓库，于是用户
   * 刚点一下输入框，弹窗内容就整片消失，只剩一个空白弹窗。
   * 关闭语义必须由关闭函数本身表达，不能靠点击位置反推。
   */
  function modal(html, backdropClose = true, onClose = null) {
    const mask = document.createElement('div');
    mask.className = 'modal-mask';
    mask.innerHTML = html;
    // 三段式重组：只处理未标记过的 .modal，避免重复包装及 confirmDialog 等
    const box = mask.querySelector('.modal');
    if (box && !box.dataset.modalStructured) {
      box.dataset.modalStructured = '1';
      const head = document.createElement('div'); head.className = 'modal-head';
      const body = document.createElement('div'); body.className = 'modal-body';
      const foot = document.createElement('div'); foot.className = 'modal-foot';
      Array.from(box.children).forEach(el => {
        if (el.classList.contains('modal-close')) { head.appendChild(el); }
        else if (el.tagName === 'H3' || el.classList.contains('modal-sub')) { head.appendChild(el); }
        else if (el.classList.contains('modal-actions')) { foot.appendChild(el); }
        else { body.appendChild(el); }
      });
      box.appendChild(head);
      box.appendChild(body);
      box.appendChild(foot);
    }
    // 幂等：重复关闭（连点两下 ×、或点 [data-close] 后又触发遮罩）只生效一次，
    // 否则 onClose 会被调用多次——调用方在里面搬移节点时就会出问题。
    let closed = false;
    const close = () => {
      if (closed) return;
      closed = true;
      mask.remove();
      if (typeof onClose === 'function') {
        // 回调异常不能反过来影响关闭本身（弹窗已经移除，抛错只会污染调用栈）
        try { onClose(); } catch (err) { if (window.console) console.error('[modal] onClose 失败', err); }
      }
    };
    // 暴露弹窗根节点，供调用方把事件委托绑在「随弹窗一起销毁」的元素上。
    //
    // 为什么需要（2026-11-25 修监听器泄漏）：把 click 委托绑在 document 上
    // 的写法，每打开一次弹窗就多挂一个监听器，而 close 只 remove 遮罩、
    // 从不摘除 document 上的监听器 → 打开 N 次后一次点击触发 N 次处理。
    // 绑在 mask 上则随 mask.remove() 一起被回收，天然无泄漏。
    //
    // 注意：close.root 是**遮罩层**，点击它内部的任何元素都会冒泡到这里。
    // 要判断「弹窗是否关闭」请用 onClose 回调，不要给 root 挂 click 监听器。
    close.root = mask;
    // 事件委托：点遮罩本身或任何 [data-close] 元素（×/取消/我知道了）都关闭，
    // 不依赖逐个绑定，动态添加的元素也生效
    mask.addEventListener('click', e => {
      if (e.target === mask) {
        if (backdropClose) close();
        return;
      }
      if (e.target.closest('[data-close]')) close();
    });
    document.body.appendChild(mask);
    return close;
  }

  /** 轻量确认 */
  function confirmDialog(msg, onOk) {
    const close = modal(
      '<div class="modal"><h3>确认操作</h3><p style="color:var(--ink-dim);font-size:13.5px;margin-top:8px;">' + App.esc(msg) + '</p>' +
      '<div class="modal-actions">' +
      '<button class="btn ghost" data-close>取消</button>' +
      '<button class="btn danger" id="cfm-ok">确认</button></div></div>'
    );
    document.getElementById('cfm-ok').addEventListener('click', () => { close(); onOk(); });
  }

  return { modal, confirmDialog };
})();

// 挂回 App：调用方一直用 App.modal / App.confirmDialog，无需感知拆分。
// 必须在本文件加载后立即执行，否则 common.js 的占位实现会一直生效。
if (typeof App !== 'undefined' && typeof App.mountModal === 'function') {
  App.mountModal(AppModal);
}
