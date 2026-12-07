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

   2026-12-07 进 200–240 宽容区（补浮层无障碍），同属一个生命周期，拆开要跨文件共享状态。
   ============================================================ */
'use strict';

const AppModal = (() => {

  // 可聚焦元素集合：Tab 循环与「焦点移入」共用同一份选择器，
  // 避免两处各写一套后逐渐漂移（改一处漏一处就会出现「移得进去、Tab 出得来」）。
  // input[type=hidden] 必须排除：它能匹配 input:not([disabled])，但 focus() 无效，
  // 混进来会让「焦点移入」落到看不见的字段上，Tab 循环的边界也会算错。
  const FOCUSABLE = 'a[href],button:not([disabled]),input:not([disabled]):not([type="hidden"]),' +
    'select:not([disabled]),textarea:not([disabled]),[tabindex]:not([tabindex="-1"])';

  function focusablesIn(root) {
    // 用 getClientRects 而不是 offsetParent 判断可见：offsetParent 对
    // position:fixed 的元素恒为 null，会把可见控件误判成隐藏。
    return Array.from(root.querySelectorAll(FOCUSABLE))
      .filter(el => el.getClientRects().length > 0);
  }

  // 背景滚动锁定：用计数器而不是布尔量。
  // 弹窗可以嵌套（列表弹窗里再开编辑弹窗），布尔量会让内层关闭时就把
  // body 的 overflow 还原，外层明明还开着却能滚到背景内容。
  let lockDepth = 0;
  let savedOverflow = '';
  function lockScroll() {
    if (lockDepth === 0) {
      savedOverflow = document.body.style.overflow;
      document.body.style.overflow = 'hidden';
    }
    lockDepth++;
  }
  function unlockScroll() {
    if (lockDepth <= 0) return;
    lockDepth--;
    if (lockDepth === 0) document.body.style.overflow = savedOverflow;
  }

  // 标题 id 自增：同一页面可能同时存在多个弹窗，固定 id 会撞车。
  let titleSeq = 0;

  // 打开中的弹窗栈：只有栈顶（最后打开的那层）响应 ESC/Tab。
  // 没有栈就会「按一次 ESC 关掉两层」「内层的 Tab 循环被外层的监听器抢走焦点」。
  const openStack = [];

  /**
   * 弹层（返回关闭函数）。
   *
   * backdropClose：默认 **false**——按 conventions.md 第三节，弹窗禁止点击遮罩关闭，
   * 关闭按钮是唯一入口。默认 true 时只要点到弹窗外的留白就关，弹窗里正在填的表单
   * 会连同输入一起消失，这是误操作而不是「顺手」。
   * 仍需点遮罩关闭的调用方显式传 true，行为与从前一致。
   *
   * 键盘与读屏（conventions.md 第四节「浮层通用规则」）：
   * ESC 关闭、打开时焦点移入、Tab 在弹窗内循环、关闭后焦点归还触发元素。
   *
   * 自动重组成三段式：头部(h3/modal-sub/关闭按钮)固定、内容区可滚动、底部(modal-actions)固定。
   *
   * onClose：关闭**之后**执行的回调，所有关闭路径（ESC / 点 × / 点 [data-close] /
   * 调用返回的 close()）都会触发，且只触发一次。
   *
   * 为什么需要它（2026-11-28 修「设置页弹窗变白板」）：
   * 调用方若想知道「弹窗关了」，此前的唯一办法是给 close.root 挂 click 监听器——
   * 但 close.root 就是遮罩层，弹窗内容是它的子节点，**点弹窗内部任何位置**
   * 事件都会冒泡到遮罩层。设置页据此把卡片节点搬回隐藏仓库，于是用户
   * 刚点一下输入框，弹窗内容就整片消失，只剩一个空白弹窗。
   * 关闭语义必须由关闭函数本身表达，不能靠点击位置反推。
   */
  function modal(html, backdropClose = false, onClose = null) {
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
    // 语义：读屏需要知道「这是一层模态对话」，并且能念出它的标题。
    // 没有 role/aria-modal 时，弹窗在无障碍树里只是一段普通 div，
    // 屏幕阅读器仍会把背景内容当成可读可操作的部分。
    if (box) {
      box.setAttribute('role', 'dialog');
      box.setAttribute('aria-modal', 'true');
      const title = box.querySelector('h3');
      if (title) {
        if (!title.id) title.id = 'modal-title-' + (++titleSeq);
        box.setAttribute('aria-labelledby', title.id);
      }
    }
    const dlg = box || mask;
    // 记录打开前的焦点：关闭后要还回去（第四节：不是回到页面顶部）。
    // 必须在 appendChild 之前取，否则 activeElement 可能已经被新节点影响。
    const prevFocus = document.activeElement;
    // 幂等：重复关闭（连点两下 ×、或点 [data-close] 后又按 ESC）只生效一次，
    // 否则 onClose 会被调用多次——调用方在里面搬移节点时就会出问题。
    let closed = false;
    const close = () => {
      if (closed) return;
      closed = true;
      // 键盘监听器绑在 document 上（理由见 onKeydown 上方），必须在这里显式摘除：
      // 只 remove 遮罩不会带走 document 上的监听器，打开 N 次就累积 N 个，
      // 一次按键触发 N 次处理，且闭包会把已销毁的弹窗节点一直留在内存里。
      document.removeEventListener('keydown', onKeydown, true);
      const at = openStack.indexOf(entry);
      if (at !== -1) openStack.splice(at, 1);
      mask.remove();
      unlockScroll();
      // 先归还焦点再跑 onClose：onClose 里可能又开一个新弹窗，
      // 若反过来，归还焦点会把新弹窗刚移入的焦点抢走。
      // 元素已不在 DOM（onClose 之前的同步重渲染、列表被刷新）就跳过，
      // 对游离节点调 focus() 不会报错但焦点会掉到 body。
      if (prevFocus && typeof prevFocus.focus === 'function' && document.contains(prevFocus)) {
        try { prevFocus.focus(); } catch (err) { /* 元素已不可聚焦，忽略 */ }
      }
      if (typeof onClose === 'function') {
        // 回调异常不能反过来影响关闭本身（弹窗已经移除，抛错只会污染调用栈）
        try { onClose(); } catch (err) { if (window.console) console.error('[modal] onClose 失败', err); }
      }
    };
    // 键盘：ESC 关闭；Tab / Shift+Tab 在弹窗内循环，不逃到背景页面。
    //
    // 为什么绑在 document（捕获阶段）而不是 mask 上：
    // 焦点可能在两种「不在弹窗里」的状态——调用方刚打开就把焦点抢走、
    // 或用户用鼠标点了背景页面的元素。这两种情况下 keydown 的 target 在
    // mask 之外，绑在 mask 上的监听器根本收不到，Tab 就真的逃逸了。
    // 代价是监听器不再随 mask.remove() 自动回收，所以 close 里必须显式摘除
    // （见 close 内的 removeEventListener），否则每开一次弹窗就多挂一个。
    const entry = { close };
    const onKeydown = e => {
      // 只处理栈顶那一层：内层开着时，外层不能抢先响应 ESC/Tab。
      if (openStack[openStack.length - 1] !== entry) return;
      if (e.key === 'Escape' || e.key === 'Esc') {
        // 阻止继续传播：页面自身可能也监听 ESC（如关闭下拉/侧栏），
        // 不拦就会「一次 ESC 关掉弹窗又关掉别的东西」。
        // 捕获阶段拦截同时会挡掉弹窗内部控件自己的 ESC 处理——模态下这是有意的：
        // 弹窗里按 ESC 的语义只有一个，就是关掉这层弹窗。
        e.stopPropagation();
        close();
        return;
      }
      if (e.key !== 'Tab') return;
      const items = focusablesIn(dlg);
      if (!items.length) { e.preventDefault(); return; }
      const first = items[0];
      const last = items[items.length - 1];
      const active = document.activeElement;
      const inside = dlg.contains(active);
      if (e.shiftKey) {
        // 在首元素上再 Shift+Tab（或焦点已经跑到外面）→ 回到末尾
        if (!inside || active === first) { e.preventDefault(); last.focus(); }
      } else {
        // 在末元素上再 Tab（或焦点已经跑到外面）→ 回到开头
        if (!inside || active === last) { e.preventDefault(); first.focus(); }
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
    // 事件委托：点 [data-close] 元素（×/取消/我知道了）关闭，
    // 不依赖逐个绑定，动态添加的元素也生效。
    // 点遮罩本身只在调用方显式传 backdropClose=true 时才关闭（默认禁止）。
    mask.addEventListener('click', e => {
      if (e.target === mask) {
        if (backdropClose) close();
        return;
      }
      if (e.target.closest('[data-close]')) close();
    });
    document.body.appendChild(mask);
    lockScroll();
    openStack.push(entry);
    // capture=true：即使某个子控件自己 stopPropagation（例如输入框拦截按键），
    // ESC 与 Tab 仍要先经过这里，否则「焦点在富文本/自定义控件里 ESC 失效」。
    document.addEventListener('keydown', onKeydown, true);
    // 焦点移入：优先关闭按钮——它是唯一关闭入口，键盘用户第一下就该够得到；
    // 其次第一个可交互元素；都没有就把焦点给容器本身（补 tabindex="-1"），
    // 否则焦点仍停在背景页面上，键盘/读屏用户会以为弹窗根本没打开。
    const firstFocus = dlg.querySelector('.modal-close') || focusablesIn(dlg)[0];
    if (firstFocus) {
      firstFocus.focus();
    } else {
      if (!dlg.hasAttribute('tabindex')) dlg.setAttribute('tabindex', '-1');
      dlg.focus();
    }
    return close;
  }

  /** 轻量确认 */
  function confirmDialog(msg, onOk) {
    const close = modal(
      '<div class="modal"><h3>确认操作</h3><p style="color:var(--ink-dim);font-size:var(--fs-1, 12px);margin-top:8px;">' + App.esc(msg) + '</p>' +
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
