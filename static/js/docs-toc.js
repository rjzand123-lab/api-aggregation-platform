/* ============================================================
   文档页 · 左目录 Scrollspy（pricing.html）
   ------------------------------------------------------------
   职责（三件，全部围绕「让长文档可定位」）：
     ① 滚动时高亮当前区块对应的目录项
     ② 窄屏下目录折叠成面板，由按钮开合（点空白不关闭——遵循
        ui-conventions 的「弹层必须靠按钮关闭」；这里虽是折叠面板，
        保持同一交互心智，避免误触）
     ③ 点击目录项平滑滚动，并同步更新地址栏 hash

   为什么用 IntersectionObserver 而不是 scroll 事件：
   本文档页要同时渲染模型清单与价格表，滚动期间还有动画。scroll 事件
   每帧触发，在里面做 getBoundingClientRect 会明显掉帧；IO 由浏览器
   在合成阶段批量回调，成本低一个量级。

   为什么高亮判定要「实时测量」而不是读 entry：
   一节内容可能比视口还高，此时它既是 entering 也是 exiting，单纯用
   isIntersecting 会出现「目录项闪动」。而 entry.boundingClientRect 是
   回调那一刻的快照，累积使用会拿到过期位置（详见 refresh 上方的要点①）。
   因此 IO 只当触发信号，位置一律在回调里实时测量。

   依赖：无（纯 DOM + IntersectionObserver）
   ============================================================ */
'use strict';

(function () {
  var toc = document.getElementById('doc-toc');
  if (!toc) return;

  var list = document.getElementById('doc-toc-list');
  var links = list ? Array.prototype.slice.call(list.querySelectorAll('a[href^="#"]')) : [];
  if (!links.length) return;

  /* ---------- ① 窄屏目录开合 ---------- */
  var toggle = document.getElementById('doc-toc-toggle');
  if (toggle) {
    toggle.addEventListener('click', function () {
      var open = toc.classList.toggle('open');
      toggle.setAttribute('aria-expanded', open ? 'true' : 'false');
    });
  }

  /* 窄屏点目录项后收起面板，否则跳转后目录还盖在正文上方 */
  links.forEach(function (a) {
    a.addEventListener('click', function () {
      if (toc.classList.contains('open')) {
        toc.classList.remove('open');
        if (toggle) toggle.setAttribute('aria-expanded', 'false');
      }
    });
  });

  /* ---------- ② 收集区块 ---------- */
  var sections = links.map(function (a) {
    var id = a.getAttribute('href').slice(1);
    return { link: a, el: document.getElementById(id) };
  }).filter(function (s) { return !!s.el; });

  if (!sections.length) return;

  var current = null;
  function setActive(target) {
    if (current === target) return;
    if (current) current.classList.remove('active');
    current = target;
    if (current) current.classList.add('active');
  }

  /* ---------- ③ Scrollspy ---------- */
  //
  // 实现要点（踩过坑，改动前先读这段）：
  //
  // ① **不要用 entry.boundingClientRect.top 判断位置。**
  //    IntersectionObserver 只在「进入/离开」状态翻转时回调，entry 里的
  //    rect 是**那一刻**的快照。把它存进 Map 累积使用，读到的是过期值：
  //    一节滚过去之后它的 top 永远停在最后一次回调的数值，于是
  //    「取最接近顶栏」会选到早已滚出屏幕的旧节（实测：读到 FAQ 时
  //    高亮还停在 pricing，甚至跳回 overview）。
  //    正确做法：IO 只当**触发信号**，回调里对全部 section 实时
  //    getBoundingClientRect() 重新测量。
  //
  // ② 判定方向：要 top **最大**且 ≤ 阈值 的那一节。
  //    top 越接近阈值（越小负数），说明它越靠近视口顶部，正是用户
  //    正在读的那一节。写成「取最小」是反的——那会永远停在最早一节。
  //
  // ③ 全都没越过阈值（页面在顶部 / 刚打开）时才回落到第一节；
  //    否则保持当前项不动，避免滚动到底部时高亮突然跳回首项。

  var TOP_LINE = 84; // 顶栏 62px + 余量

  function activeSection() {
    var best = null;
    var bestTop = -Infinity;
    for (var i = 0; i < sections.length; i++) {
      var top = sections[i].el.getBoundingClientRect().top;
      if (top <= TOP_LINE && top > bestTop) { bestTop = top; best = sections[i]; }
    }
    return best;
  }

  function refresh() {
    var hit = activeSection();
    if (hit) { setActive(hit.link); return; }
    // 没有任何一节越过顶栏：只有「还在页面顶部」时才回落到第一节
    if (window.scrollY < 120 && sections[0]) setActive(sections[0].link);
  }

  var io = new IntersectionObserver(function () {
    // 只用它当触发信号，位置一律实时测量（见上面要点①）
    refresh();
  }, {
    // 顶部留出顶栏高度，底部留 30%：视口底部那节不算「当前」
    rootMargin: '-84px 0px -30% 0px',
    threshold: 0
  });

  sections.forEach(function (s) { io.observe(s.el); });

  /* 首次进来先定位一次（IO 首次回调是异步的，先算一版避免闪空） */
  refresh();

  /* 页面打开时若地址栏已带 hash，直接高亮对应项 */
  if (location.hash) {
    var target = sections.filter(function (s) { return '#' + s.el.id === location.hash; })[0];
    if (target) setActive(target.link);
  }
})();
