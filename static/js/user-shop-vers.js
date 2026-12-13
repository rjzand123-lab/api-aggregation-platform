/* 用户端 · 同价卡内的版本切换（user-shop-vers.js）：点 [data-ver] 就把这张卡切成该版本的额度/信息/对比/购买按钮；分组与卡片 HTML 在 user-shop.js / user-shop-card.js，购买流程在 user-shop-buy.js（只认 data-buy 里的 id）。
   依赖：window.UserShopCard（bodyHTML / versionTag / money）、App.esc */
'use strict';

window.ShopVers = (() => {
  const C = window.UserShopCard;

  /**
   * 卡片当前选中哪个版本：只读 DOM（选中按钮的 data-id），不另存状态。
   * 切 TAB 会整块重绘面板，模块里那份会与页面脱节（显示 A、买到 B）。
   */
  function currentId(card) {
    const btn = card && card.querySelector('.shop-ver-btn.is-on');
    return btn ? +btn.dataset.id : 0;
  }

  /** 按 id 在商品全表里找商品（分组卡内只有 id 是稳定的） */
  function productOf(allItems, id) {
    for (let i = 0; i < (allItems || []).length; i++) {
      if (+allItems[i].id === +id) return allItems[i];
    }
    return null;
  }

  /** 价格槽与版本标签槽：两者都不随版本变（价格相同），只在需要时校正 */
  function paintChrome(card, p) {
    const slot = card.querySelector('.shop-ver-slot');
    if (slot) slot.innerHTML = C.versionTag(p);
    // 整卡置灰只看「当前选中的版本是否售罄」：组内还有货时不该整卡灰掉，
    // 但选中一个售罄版本时购买按钮必须是禁用的（bodyHTML 已按 stock 处理）。
    if ((+p.stock || 0) <= 0) card.classList.add('is-out');
    else card.classList.remove('is-out');
  }

  /** 把一张卡切成某个版本（旧内容先淡出再换新内容淡入，避免硬切） */
  function apply(card, p, animate) {
    if (!card || !p) return;
    const slot = card.querySelector('.shop-body-slot');
    if (!slot) return;
    const paint = () => {
      slot.innerHTML = C.bodyHTML(p);
      paintChrome(card, p);
    };
    if (!animate) { paint(); return; }
    // 过渡 260ms（淡出 130 + 淡入 130），缓动 ease-out，只动 opacity/transform
    // （ui-design/cards.md 第三节）。连点两个版本时旧定时器会晚一步把内容
    // 改回去，所以用递增 token 作废旧的那次。
    const gen = (slot.__gen = (slot.__gen || 0) + 1);
    slot.classList.add('is-swapping');
    window.setTimeout(() => {
      if (slot.__gen !== gen) return;
      paint();
      // 强制一次回流，保证下面的 remove 真的触发过渡而不是被合并掉
      void slot.offsetWidth;
      slot.classList.remove('is-swapping');
    }, 130);
  }

  /** 点击版本按钮（返回 true 表示这次点击被本模块消费） */
  function handleClick(ev, allItems) {
    const btn = ev.target.closest('[data-ver]');
    if (!btn || btn.disabled) return false;
    const card = btn.closest('.shop-card');
    if (!card) return false;
    const id = +btn.dataset.id;
    if (!id || id === currentId(card)) return false;
    const p = productOf(allItems, id);
    if (!p) return false;
    card.querySelectorAll('.shop-ver-btn').forEach(b => {
      const on = +b.dataset.id === id;
      b.classList.toggle('is-on', on);
      b.setAttribute('aria-pressed', String(on));
    });
    apply(card, p, true);
    return true;
  }

  return { handleClick: handleClick, currentId: currentId };
})();
