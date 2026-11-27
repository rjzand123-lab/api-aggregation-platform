/* ============================================================
   公开页 · 「平台特性」六宫格
   ------------------------------------------------------------
   为什么抽成 JS：这份内容在**两个页面**上完全一致——
     · pricing.html（文档中心）的「平台特性」一节
     · static/selfuse/index.html（自用版首页）的 features 一节
   各自内联等于同一段 HTML 维护两份，改一处文案要改两处。

   与 site-usage.js / site-header.js 同一套做法（同步 document.write）：
   区块要参与首屏布局，异步注入会导致页面先塌一下再撑开。

   用法：在需要的位置
     <script src="/static/js/doc-features.js"></script>
     <script>DocFeatures.render();</script>

   注意：本模块**不**接受参数——两处内容本来就该完全一样。
   若将来某一处要差异化，用参数而不是复制整份文件。
   ============================================================ */
'use strict';

const DocFeatures = (() => {

  /* 六个特性：图标 + 标题 + 说明。
     图标统一 17×17 线性描边，与文档页正文比例匹配
     （首页用 20×20，是因为那边的卡片更宽）。 */
  const ICON = {
    protocol: '<path d="M3 12h4l3-8 4 16 3-8h4"/>',
    auto: '<rect x="4" y="4" width="16" height="16" rx="3"/><path d="M9 12h6M12 9v6"/>',
    usage: '<path d="M12 3v3M12 18v3M3 12h3M18 12h3M5.6 5.6l2.1 2.1M16.3 16.3l2.1 2.1M5.6 18.4l2.1-2.1M16.3 7.7l2.1-2.1"/><circle cx="12" cy="12" r="3.2"/>',
    failover: '<path d="M4 6h16M4 12h10M4 18h13"/><circle cx="17" cy="6" r="2.2"/><circle cx="14" cy="12" r="2.2"/><circle cx="20" cy="18" r="2.2"/>',
    tier: '<path d="M12 2l2.4 6.2L21 9l-5 4.4 1.6 6.6-5.6-3.6L6.4 20 8 13.4 3 9l6.6-.8z"/>',
    audit: '<path d="M12 22s8-3.5 8-10V5l-8-3-8 3v7c0 6.5 8 10 8 10z"/><path d="M9 12l2 2 4-4"/>'
  };

  const ITEMS = [
    { ico: 'protocol', t: '三协议互通',
      d: 'OpenAI 的 chat/completions、responses 与 Anthropic 的 messages 相互转换，上游是哪种协议都能接。' },
    { ico: 'auto', t: '自动选模型',
      d: '不传 model（或传 auto）时，在你密钥可用的档位内自动分配模型，失败自动换下一个。' },
    { ico: 'usage', t: '用量与成本可见',
      d: '逐请求记录输入 / 输出 / 缓存命中 token，个人中心可按天、按模型查看消耗与金额。' },
    { ico: 'failover', t: '多上游容灾',
      d: '优先渠道失败、限流或超时，自动切到同档位备用渠道；同平台多账号按密钥轮换分摊压力。' },
    { ico: 'tier', t: '密钥档位隔离',
      d: '密钥按档位（初级 / 中级 / 高级 / 最高）授权。任何等级都能调用任意档位的模型，超出自身等级的部分按跨档倍率加价：跨 1 档 ×1.3、跨 2 档 ×1.6、跨 3 档 ×2.0。反代渠道等同最高档。' },
    { ico: 'audit', t: '限流与审计',
      d: '密钥级日限额、账号与 IP 维度的每分钟限速；每个请求留痕，可按密钥、模型、状态追溯。' }
  ];

  function svg(name) {
    return '<svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" ' +
      'stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round">' + ICON[name] + '</svg>';
  }

  /**
   * 渲染「平台特性」区块
   * @param {object} [o]
   * @param {string} [o.id]          区块 id，默认 features
   * @param {string} [o.lead]        标题下的一句话说明（传空串则不渲染）
   * @param {string} [o.sectionClass] 区块容器类名，默认 doc-sec（文档页版式）；
   *                                  自用版首页传 'section'（营销页版式）。
   *                                  只换容器类，卡片本身一律用 doc-feat*，
   *                                  否则两页各有一套卡片样式，又回到两份维护。
   */
  function render(o) {
    const opts = o || {};
    const id = opts.id || 'features';
    const secClass = opts.sectionClass || 'doc-sec';
    const lead = opts.lead === undefined
      ? '为「聚合」而设计的几个关键能力。'
      : opts.lead;
    const cards = ITEMS.map(it =>
      `      <div class="doc-feat">
        <div class="doc-feat-ico">${svg(it.ico)}</div>
        <div><h3>${it.t}</h3><p>${it.d}</p></div>
      </div>`).join('\n');

    document.write(`<section class="${secClass}" id="${id}">
    <h2>平台特性<a class="anchor" href="#${id}" aria-label="本节链接">#</a></h2>
    ${lead ? `<p class="doc-lead">${lead}</p>` : ''}
    <div class="doc-feats">
${cards}
    </div>
  </section>`);
  }

  return { render };
})();
