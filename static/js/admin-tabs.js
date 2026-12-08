/* ============================================================
   管理后台 · 页内标签栏（admin-tabs.js）
   职责：把一个页面里的多个业务块组织成顶部标签，默认显示第一个。

   ## 用法（三行）
     const tabs = AdminTabs.build([
       { id: 'orders', label: '订单', html: R.sumHTML(sum) + R.tableHTML(items) },
       { id: 'refunds', label: '退款', html: '<div id="refund-host"></div>' },
       { id: 'pay', label: '支付配置', html: AdminSettingsPay.card(pay) },
     ]);
     view.innerHTML = head + tabs.html;
     tabs.bind();               // 绑切换
     // 各面板内部的内容自己挂载（如 AdminRefunds.mount(...)）

   ## 为什么面板常驻 DOM，只切 hidden

   与系统设置页的分组弹窗同一个理由（见 admin-settings-layout.js 文件头）：
   面板里的模块在 mount 时用 querySelector 绑定元素，若面板在切换时才创建，
   那些绑定会落空（点了没反应）。所以三块内容一次性渲染进 DOM，
   切换只改 hidden —— 节点的引用与事件监听器全程不变。

   代价是首屏会多渲染两块内容。这里的块都不大（一个表单 / 一个列表），
   而且它们本来也要在一次点击内出现，提前渲染换来的是「切过去立刻有内容」。

   ## 为什么用事件委托而不是逐按钮绑定

   面板内部可能整块重绘（如退款列表刷新后重建了表格），
   逐按钮绑定会在重绘后失效。委托挂在容器上，容器本身不重绘。
   ============================================================ */
'use strict';

window.AdminTabs = (() => {

  /**
   * 生成标签 + 面板 HTML
   * @param {Array<{id:string,label:string,html:string}>} items 标签定义（顺序即展示顺序）
   * @returns {{html:string, bind:Function}} html 拼进页面；bind() 绑定切换
   */
  function build(items) {
    const list = (items || []).filter(x => x && x.id);
    if (!list.length) return { html: '', bind: () => {} };

    const bar = list.map((it, i) =>
      '<button type="button" class="atab' + (i === 0 ? ' is-on' : '') + '"'
      + ' data-atab="' + App.esc(it.id) + '" role="tab"'
      + ' aria-selected="' + (i === 0 ? 'true' : 'false') + '">'
      + App.esc(it.label) + '</button>').join('');

    const panels = list.map((it, i) =>
      '<div class="apanel" id="apanel-' + App.esc(it.id) + '" role="tabpanel"'
      + (i === 0 ? '' : ' hidden') + '>' + (it.html || '') + '</div>').join('');

    return {
      html: '<div class="atabs" role="tablist">' + bar + '</div>' + panels,
      bind: () => bindBar(list),
    };
  }

  /** 绑定标签切换（事件委托，面板重绘不影响） */
  function bindBar(list) {
    const bar = document.querySelector('.atabs');
    if (!bar) return;
    const ids = list.map(x => x.id);
    bar.addEventListener('click', ev => {
      const btn = ev.target.closest('[data-atab]');
      if (!btn || !bar.contains(btn)) return;
      const id = btn.getAttribute('data-atab');
      if (ids.indexOf(id) === -1) return;
      activate(id, ids);
    });
    // 键盘左右切换：标签是 role=tab，按无障碍惯例要能用方向键移动
    bar.addEventListener('keydown', ev => {
      if (ev.key !== 'ArrowRight' && ev.key !== 'ArrowLeft') return;
      const cur = bar.querySelector('.atab.is-on');
      if (!cur) return;
      const i = ids.indexOf(cur.getAttribute('data-atab'));
      if (i === -1) return;
      const next = ids[(i + (ev.key === 'ArrowRight' ? 1 : ids.length - 1)) % ids.length];
      ev.preventDefault();
      activate(next, ids);
      const nb = bar.querySelector('[data-atab="' + next + '"]');
      if (nb) nb.focus();
    });
  }

  /** 切到某个标签：改按钮态 + 切面板 hidden */
  function activate(id, ids) {
    document.querySelectorAll('.atabs [data-atab]').forEach(b => {
      const on = b.getAttribute('data-atab') === id;
      b.classList.toggle('is-on', on);
      b.setAttribute('aria-selected', on ? 'true' : 'false');
    });
    (ids || []).forEach(pid => {
      const p = document.getElementById('apanel-' + pid);
      if (p) p.hidden = pid !== id;
    });
    // 切换后把视口拉回标签栏：长列表切过去时若停在页面底部，
    // 用户会以为「点了没反应」（内容在视口上方）。
    const bar = document.querySelector('.atabs');
    if (bar && bar.getBoundingClientRect().top < 0) {
      bar.scrollIntoView({ block: 'start', behavior: 'smooth' });
    }
  }

  /** 当前选中的标签 id（供需要按标签决定是否加载数据的页面使用） */
  function current() {
    const on = document.querySelector('.atabs .atab.is-on');
    return on ? on.getAttribute('data-atab') : '';
  }

  return { build, activate, current };
})();
