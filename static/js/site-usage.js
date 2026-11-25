/* ============================================================
   公开页 · 「三分钟接入」代码示例区块
   ------------------------------------------------------------
   为什么抽成 JS：首页与自用版首页的这块内容**完全相同**（55 行），
   各自内联等于同一段代码维护两份，改一处示例要改两处。

   抽成模块后两个页面共用同一份示例，也顺带把两个 HTML 各减 55 行。

   用法：<script>SiteUsage.render()</script>（在需要的位置调用）
   ============================================================ */
'use strict';

const SiteUsage = (() => {

  /** 渲染「三分钟接入」区块（含 OpenAI / Python SDK / Anthropic 三种示例） */
  function render() {
    document.write(`<section class="section" id="usage">
  <div class="sec-head">
    <div class="sec-kicker">Quick Start</div>
    <h2 class="sec-title">三分钟接入</h2>
    <p class="sec-desc">登录 → 创建密钥 → 填入你的工具。接口地址是 <code style="font-family:var(--mono);color:var(--amber);">https://你的域名/v1</code>；
      讲 Anthropic 协议的工具（如 Claude Code）填站点根地址即可，不要带 <code style="font-family:var(--mono);">/v1</code>。</p>
  </div>
  <div class="code-wrap">
    <div class="code-card">
      <div class="code-bar"><i></i><i></i><i></i><span class="code-tab">OpenAI 格式 · curl</span></div>
      <div class="code-body"><pre>curl https://你的域名/v1/chat/completions \\
  <span class="cm">-H</span> <span class="st">"Content-Type: application/json"</span> \\
  <span class="cm">-H</span> <span class="st">"Authorization: Bearer &lt;你的密钥&gt;"</span> \\
  <span class="cm">-d</span> <span class="st">'{
    "model": "deepseek-flash",
    "messages": [{"role": "user",
                  "content": "你好"}],
    "stream": true
  }'</span></pre></div>
    </div>
    <div class="code-card">
      <div class="code-bar"><i></i><i></i><i></i><span class="code-tab">OpenAI SDK · Python</span></div>
      <div class="code-body"><pre><span class="kw">from</span> openai <span class="kw">import</span> OpenAI

client = OpenAI(
    base_url=<span class="st">"https://你的域名/v1"</span>,
    api_key=<span class="st">"&lt;你的密钥&gt;"</span>,
)
r = client.chat.completions.create(
    model=<span class="st">"deepseek-flash"</span>,
    messages=[{<span class="st">"role"</span>: <span class="st">"user"</span>,
               <span class="st">"content"</span>: <span class="st">"你好"</span>}],
)
<span class="kw">print</span>(r.choices[<span class="st">0</span>].message.content)</pre></div>
    </div>
    <div class="code-card" style="grid-column:1/-1;">
      <div class="code-bar"><i></i><i></i><i></i><span class="code-tab">Anthropic 格式 · Claude Code 直连</span></div>
      <div class="code-body"><pre><span class="cm"># 同一套密钥，x-api-key 或 Authorization: Bearer 都认</span>
curl https://你的域名/v1/messages \\
  <span class="cm">-H</span> <span class="st">"content-type: application/json"</span> \\
  <span class="cm">-H</span> <span class="st">"x-api-key: &lt;你的密钥&gt;"</span> \\
  <span class="cm">-H</span> <span class="st">"anthropic-version: 2023-06-01"</span> \\
  <span class="cm">-d</span> <span class="st">'{
    "model": "deepseek-flash", "max_tokens": 128,
    "messages": [{"role": "user", "content": "你好"}]
  }'</span>

<span class="cm"># Claude Code 只需四个环境变量（地址不带 /v1）</span>
<span class="kw">export</span> ANTHROPIC_BASE_URL=https://你的域名
<span class="kw">export</span> ANTHROPIC_API_KEY=&lt;你的密钥&gt;
<span class="kw">export</span> ANTHROPIC_MODEL=deepseek-flash
<span class="kw">export</span> ANTHROPIC_SMALL_FAST_MODEL=deepseek-flash</pre></div>
    </div>
  </div>
</section>`);
  }

  return { render };
})();
