/* ============================================================
   用户端 · 「计费与错误码说明」页（/user/docs.html）

   需求（2026-11-24）：
     ① 结算机制（跨档加价倍率）—— **登录后才能看**，不放首页
     ② 错误码解释表 —— 同样是登录后可见

   为什么数据全部来自后端 /api/user.php?route=docs：
     倍率与错误码都是后端产生的。前端硬编码一份说明必然与后端漂移
     （改了倍率忘记改前端 / 新增错误码前端不认识），用户看到的就是错的信息。

   自用模式（self_use_mode）：
     后端 docs 路由在自用模式下 404（见 app/selfuse.go 隐藏清单），
     本页因此只在公开模式存在；即使被直接访问也会被服务端拦成 404。
     页面本身对 billing.enabled=false 也做了兜底（不渲染结算卡片）。

   依赖：common.js、api.js、user-common.js
   ============================================================ */
'use strict';

(async function () {
  const T = App.esc;
  const view = document.getElementById('app-view');

  let data = null;
  try {
    const res = await Api.call('/api/user.php?route=docs', { method: 'GET' });
    data = res || {};
  } catch (e) {
    view.innerHTML = '<div class="card"><p class="hint">' +
      T(e && e.message ? e.message : '加载失败，请刷新重试') + '</p></div>';
    return;
  }

  const billing = data.billing || {};
  const errors = data.errors || [];

  /**
   * 峰谷计费章节（独立成块，不依赖等级卡片）。
   *
   * 为什么独立：峰谷是「单价随时刻变化」，跨档加价是「单价按跨档数上浮」，
   * 两件事互不依赖——自用模式下没有等级概念，但峰谷照样生效。
   * 原先 peak_hours 只在等级卡片里显示一行，自用模式整块不渲染，
   * 等于用户完全看不到峰谷规则。
   *
   * 文案口径以代码为准（internal/app/billing.go 的 billingPeakHours 与
   * BillingIsPeak）：高峰为工作日 9:00-12:00、14:00-18:00（左闭右开），
   * 周末与法定节假日全天空闲。**不写死"空闲价是高峰的一半"**——
   * 实测各模型空闲价由后台费率表决定（多数半价，部分为 0 即免费），
   * 写成固定比例会与实际账单不符。
   */
  const peakHtml = `
    <div class="card" style="padding:18px 20px;margin-bottom:16px;" id="billing">
      <h2 style="margin:0 0 6px;">峰谷计费</h2>
      <p class="hint" style="margin:0 0 14px;">部分模型的单价随调用时刻变化，分为<b>高峰价</b>与<b>空闲价</b>两档，系统按请求到达时刻自动取用，无需你做任何设置。</p>

      <div class="table-scroll">
        <table>
          <thead><tr><th style="width:90px;">时段</th><th style="width:300px;">适用范围（北京时间）</th><th>计费</th></tr></thead>
          <tbody>
            <tr>
              <td><b>高峰</b></td>
              <td>周一至周五 09:00–12:00、14:00–18:00</td>
              <td>按高峰价</td>
            </tr>
            <tr>
              <td><b>空闲</b></td>
              <td>工作日其余时段、周六日全天、法定节假日全天</td>
              <td>按空闲价（通常低于高峰价，部分模型该时段免费）</td>
            </tr>
          </tbody>
        </table>
      </div>

      <h3 style="margin:18px 0 8px;font-size:var(--fs-1, 11px);">需要注意的几点</h3>
      <ul style="margin:0;padding-left:20px;line-height:1.9;font-size:var(--fs-1, 11px);">
        <li>时段边界<b>含起点、不含终点</b>：09:00 起算高峰，12:00 整已进入空闲；14:00 起算高峰，18:00 整进入空闲。</li>
        <li>按<b>请求到达本站的时刻</b>判定，不是响应返回的时刻。跨时段的长请求按开始时刻计。</li>
        <li>空闲价由各模型的费率配置决定，<b>不是固定比例</b>。具体单价见首页价格表或「价格」页，表中每格上下两行分别是高峰价与空闲价。</li>
        <li>未配置空闲价的模型不分时段，<b>全天同价</b>。</li>
        <li>周末与法定节假日<b>全天按空闲价</b>，即使落在工作日的 9:00–12:00 时段内。</li>
        <li>你可以在「概览」与「Token 用量」页按天查看实际消耗与金额，账单以实际扣费为准。</li>
      </ul>
    </div>`;

  // 计费卡片：billing.enabled=false（自用模式）时不渲染整块
  const billingHtml = !billing.enabled ? '' : `
    <div class="card" style="padding:18px 20px;margin-bottom:16px;">
      <h2 style="margin:0 0 6px;">等级与计费</h2>
      <p class="hint" style="margin:0 0 14px;">任何等级都能调用全部档位的模型；调用<b>高于自身等级</b>的档位时按跨档数加价。</p>

      <div class="table-scroll">
        <table>
          <thead><tr><th>跨档情况</th><th>计费倍率</th><th>说明</th></tr></thead>
          <tbody>
            ${(billing.cross_tier || []).map(t => `
              <tr>
                <td><b>${+t.span > 0 ? '跨 ' + (+t.span) + ' 档' : '未跨档'}</b></td>
                <td>${T(t.label)}</td>
                <td class="muted">${+t.factor > 1 ? '高于自身等级的调用按此倍率结算' : '按模型原价结算'}</td>
              </tr>`).join('')}
          </tbody>
        </table>
      </div>

      <h3 style="margin:18px 0 8px;font-size:var(--fs-1, 11px);">结算规则</h3>
      <ul style="margin:0;padding-left:20px;line-height:1.9;font-size:var(--fs-1, 11px);">
        ${(billing.notes || []).map(n => '<li>' + T(n) + '</li>').join('')}
        <li>时段单价（高峰 / 空闲）见上方「峰谷计费」章节；跨档加价是在<b>时段单价</b>基础上相乘，两者叠加生效。</li>
      </ul>

      <h3 style="margin:18px 0 8px;font-size:var(--fs-1, 11px);">额外额度</h3>
      <p style="margin:0;font-size:var(--fs-1, 11px);line-height:1.9;">
        管理员可能为你的账号临时开放更高档位的调用权限，并给出 token 总量上限。
        额外额度<b>用完或到期后会自动回到你原等级的模型范围</b>，不需要你做任何操作，也不会影响已创建的密钥。
      </p>
      <p style="margin:8px 0 0;font-size:var(--fs-1, 11px);line-height:1.9;">
        管理员可以分多次给你发放额度，<b>每一份都有自己的到期时间</b>。
        某一份用完或到期只会让那一份失效，<b>不会影响其它份</b>；
        你的可用额度是所有仍有效份数的合计。
        你可以在「概览」页看到合计剩余量、共几份，以及哪一份会先到期。
      </p>
    </div>`;

  const errorHtml = `
    <div class="card" style="padding:18px 20px;">
      <h2 style="margin:0 0 6px;">错误码说明</h2>
      <p class="hint" style="margin:0 0 14px;">调用接口失败时会返回下列状态码与 <code>error.type</code>，据此判断原因。</p>
      <div class="table-scroll">
        <table>
          <thead><tr><th style="width:70px;">状态码</th><th style="width:220px;">error.type</th><th>含义与处理</th></tr></thead>
          <tbody>
            ${errors.map(e => `
              <tr>
                <td><code>${+e.code}</code></td>
                <td><code>${T(e.type)}</code></td>
                <td>${T(e.msg)}</td>
              </tr>`).join('')}
          </tbody>
        </table>
      </div>
      <p class="hint" style="margin:14px 0 0;">
        遇到 <code>429</code> 请按响应头 <code>Retry-After</code> 的秒数退避重试；
        遇到 <code>402</code>/<code>403</code> 请先在「钱包」页确认余额，或联系管理员调整额度。
      </p>
      <p class="hint" style="margin:10px 0 0;">
        <strong>流式调用（stream: true）的错误提示：</strong>
        流式响应的 HTTP 状态码在开始输出时就已确定，之后发生的上游错误
        只能以「流内错误事件」的形式送达：
      </p>
      <ul class="hint" style="margin:6px 0 0;padding-left:20px;">
        <li><code>chat</code> 协议：<code>data: {"error":{"message":"…","type":"…","code":"…"}}</code>，随后紧跟 <code>data: [DONE]</code>；</li>
        <li><code>responses</code> / <code>messages</code>（Anthropic）协议：<code>event: error</code> + <code>{"type":"error","error":{…}}</code>。</li>
      </ul>
      <p class="hint" style="margin:6px 0 0;">
        收到这类事件时本次生成<strong>没有完成</strong>，已收到的内容不完整，
        请按 <code>error.message</code> 里的说明处理后重试，不要把它当作正常结束。
      </p>
    </div>`;

  // 顺序：峰谷（对所有人可见）→ 等级结算（仅公开模式）→ 错误码
  view.innerHTML = peakHtml + billingHtml + errorHtml;

  // 窄屏表格的横向滚动容器由 table-scroll.js 的 MutationObserver 自动接管，
  // 这里不需要手动调用（手动调用反而会重复包裹一层）。

  // 锚点滚动：内容由 JS 动态渲染，浏览器在页面加载时找不到 #billing 元素，
  // 不会自动滚动。这里在渲染完成后手动滚一次，让首页「计费说明」链接直达。
  // 用 setTimeout 让 table-scroll.js 的包裹先完成，避免滚到旧位置。
  if (location.hash) {
    var target = document.getElementById(location.hash.slice(1));
    if (target) {
      setTimeout(function () { target.scrollIntoView({ behavior: 'smooth', block: 'start' }); }, 60);
    }
  }
})();
