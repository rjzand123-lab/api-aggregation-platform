/* 个人中心 · 概览首次进入的新手引导（高亮真实控件 + 分步说明，看过后记在浏览器本地）。 */
(function () {
  'use strict';
  var KEY = 'apigw-tour-v1';
  var STEPS = [
    { sel: '.dx-hero', title: '这是你的概览', text: '余额、今日消费和用量都在这张页面上，每天打开先看这里。' },
    { sel: '.side-link[href="/user/wallet.html"]', optional: true, title: '余额不够就去钱包', text: '在「钱包」里充值；免费额度也会显示在那里。' },
    { sel: '.side-link[href="/user/keys.html"]', title: '创建一把密钥', text: '到「密钥管理」新建密钥，客户端调用接口时填的就是它。' },
    { sel: '.side-link[href="/user/guide.html"]', optional: true, title: '照着接入指南填', text: '第一次接入不知道填什么，打开「接入指南」，按五步上手做。' },
    { sel: '.side-link[href="/user/logs.html"]', title: '查看调用情况', text: '每次调用成功还是失败，在「请求日志」里都能看到。' }
  ];
  var layer, parts, ring, card, steps = [], idx = 0, prevFocus = null, openedDrawer = false, addedDrawer = false;

  function seen() { try { return localStorage.getItem(KEY) === '1'; } catch (e) { return false; } }
  function markSeen() { try { localStorage.setItem(KEY, '1'); } catch (e) {} }
  function replayWanted() { return /[?&]tour=1(&|$)/.test(location.search); }
  function clamp(v, lo, hi) { return Math.max(lo, Math.min(hi, v)); }

  function build() {
    layer = document.createElement('div');
    layer.className = 'tour-layer';
    parts = ['top', 'bottom', 'left', 'right'].map(function () {
      var p = document.createElement('div');
      p.className = 'tour-part';
      layer.appendChild(p);
      return p;
    });
    ring = document.createElement('div');
    ring.className = 'tour-ring';
    layer.appendChild(ring);
    card = document.createElement('div');
    card.className = 'tour-card';
    card.setAttribute('role', 'dialog');
    card.setAttribute('aria-modal', 'true');
    card.setAttribute('aria-labelledby', 'tour-title');
    card.innerHTML = '<button type="button" class="tour-close" aria-label="关闭引导">×</button>' +
      '<div class="tour-progress"></div>' +
      '<h3 id="tour-title"></h3>' +
      '<p class="tour-text"></p>' +
      '<div class="tour-actions">' +
      '<button type="button" class="btn ghost sm" data-tour="skip">跳过引导</button>' +
      '<button type="button" class="btn primary sm" data-tour="next">下一步</button>' +
      '</div>';
    layer.appendChild(card);
    card.querySelector('.tour-close').addEventListener('click', finish);
    card.querySelector('[data-tour="skip"]').addEventListener('click', finish);
    card.querySelector('[data-tour="next"]').addEventListener('click', function () {
      if (idx >= steps.length - 1) return finish();
      idx++; showStep();
    });
    document.body.appendChild(layer);
    document.addEventListener('keydown', onKey, true);
    window.addEventListener('resize', onReflow);
    window.addEventListener('scroll', onReflow, true);
  }

  function onReflow() { showStep(false); }

  function onKey(e) {
    if (e.key === 'Escape') { e.preventDefault(); return finish(); }
    if (e.key !== 'Tab') return;
    var f = card.querySelectorAll('button');
    if (!f.length) return;
    var first = f[0], last = f[f.length - 1];
    if (e.shiftKey && document.activeElement === first) { e.preventDefault(); last.focus(); }
    else if (!e.shiftKey && document.activeElement === last) { e.preventDefault(); first.focus(); }
  }

  function place(rect) {
    var vw = window.innerWidth, vh = window.innerHeight;
    if (!rect) {
      parts[0].style.cssText = 'left:0;top:0;width:' + vw + 'px;height:' + vh + 'px;';
      parts[1].style.cssText = parts[2].style.cssText = parts[3].style.cssText = 'left:0;top:0;width:0;height:0;';
      ring.style.display = 'none';
    } else {
      parts[0].style.cssText = 'left:0;top:0;width:' + vw + 'px;height:' + Math.max(0, rect.top) + 'px;';
      parts[1].style.cssText = 'left:0;top:' + rect.bottom + 'px;width:' + vw + 'px;height:' + Math.max(0, vh - rect.bottom) + 'px;';
      parts[2].style.cssText = 'left:0;top:' + rect.top + 'px;width:' + Math.max(0, rect.left) + 'px;height:' + rect.height + 'px;';
      parts[3].style.cssText = 'left:' + rect.right + 'px;top:' + rect.top + 'px;width:' + Math.max(0, vw - rect.right) + 'px;height:' + rect.height + 'px;';
      ring.style.display = '';
      ring.style.cssText = 'left:' + (rect.left - 4) + 'px;top:' + (rect.top - 4) + 'px;width:' + (rect.width + 8) + 'px;height:' + (rect.height + 8) + 'px;';
    }
    card.style.visibility = 'hidden';
    var cw = card.offsetWidth, ch = card.offsetHeight;
    var x, y;
    if (rect && vw <= 900) {
      // 手机：侧栏抽屉占满左侧，卡片统一放屏幕底部，不遮挡高亮项
      x = (vw - cw) / 2;
      y = rect.bottom + 14;
      if (y + ch > vh - 12) y = rect.top - ch - 14;
    } else if (rect && rect.left < vw * 0.35) {
      x = rect.right + 20; y = rect.top;
      if (x + cw > vw - 12) x = clamp(rect.left, 12, vw - cw - 12);
    } else if (rect) {
      x = clamp(rect.left, 12, Math.max(12, vw - cw - 12));
      y = rect.bottom + 14;
      if (y + ch > vh - 12) y = rect.top - ch - 14;
    } else {
      x = (vw - cw) / 2; y = (vh - ch) / 2;
    }
    card.style.left = clamp(x, 12, Math.max(12, vw - cw - 12)) + 'px';
    card.style.top = clamp(y, 12, Math.max(12, vh - ch - 12)) + 'px';
    card.style.visibility = '';
  }

  function showStep(focus) {
    var s = steps[idx];
    if (!s) return finish();
    var target = document.querySelector(s.sel);
    var inSidebar = !!(target && target.closest && target.closest('.sidebar'));
    var narrow = window.innerWidth <= 900;
    var waitDrawer = false;
    if (narrow && inSidebar) {
      if (!document.body.classList.contains('nav-open')) {
        document.body.classList.add('nav-open'); addedDrawer = true; waitDrawer = true;
      }
      openedDrawer = true;
    } else if (openedDrawer) {
      if (addedDrawer) document.body.classList.remove('nav-open');
      openedDrawer = false; addedDrawer = false;
    }
    var rect = null;
    if (target) {
      var r = target.getBoundingClientRect();
      var vw = window.innerWidth, vh = window.innerHeight;
      if (r.width > 0 && r.height > 0 && r.right > 0 && r.left < vw && r.bottom > 0 && r.top < vh) rect = r;
    }
    card.querySelector('.tour-progress').textContent = '第 ' + (idx + 1) + ' / ' + steps.length + ' 步';
    card.querySelector('h3').textContent = s.title;
    card.querySelector('.tour-text').textContent = s.text;
    card.querySelector('[data-tour="next"]').textContent = idx === steps.length - 1 ? '完成' : '下一步';
    place(rect);
    var next = card.querySelector('[data-tour="next"]');
    if (focus !== false) { try { next.focus(); } catch (e) {} }
    if (waitDrawer) {
      var at = idx;
      setTimeout(function () { if (layer && idx === at) showStep(false); }, 320);
    }
  }

  function finish() {
    if (!layer) return;
    document.removeEventListener('keydown', onKey, true);
    window.removeEventListener('resize', onReflow);
    window.removeEventListener('scroll', onReflow, true);
    layer.remove();
    layer = null;
    if (openedDrawer && addedDrawer) { document.body.classList.remove('nav-open'); }
    openedDrawer = false; addedDrawer = false;
    markSeen();
    if (prevFocus && document.contains(prevFocus)) { try { prevFocus.focus(); } catch (e) {} }
  }

  function start() {
    if (layer) return;
    steps = STEPS.filter(function (s) { return !s.optional || document.querySelector(s.sel); });
    if (!steps.length) return;
    idx = 0;
    prevFocus = document.activeElement;
    if (replayWanted()) { try { history.replaceState(null, '', location.pathname); } catch (e) {} }
    build();
    showStep();
  }

  function waitFor(selector, timeoutMs) {
    return new Promise(function (resolve) {
      var t0 = Date.now();
      (function check() {
        if (document.querySelector(selector)) return resolve(true);
        if (Date.now() - t0 > timeoutMs) return resolve(false);
        setTimeout(check, 120);
      })();
    });
  }

  function waitNoModal(timeoutMs) {
    return new Promise(function (resolve) {
      var t0 = Date.now();
      (function check() {
        if (!document.querySelector('.modal-mask')) return resolve(true);
        if (Date.now() - t0 > timeoutMs) return resolve(false);
        setTimeout(check, 200);
      })();
    });
  }

  window.UserTour = { start: start };
  if (replayWanted() || !seen()) {
    waitFor('.dx-hero', 4000).then(function (ok) {
      if (!ok) return;
      return waitFor('.side-link[href="/user/keys.html"]', 2500).then(function () {
        return waitNoModal(8000);
      }).then(function (clear) {
        if (clear) start();
      });
    });
  }
})();
