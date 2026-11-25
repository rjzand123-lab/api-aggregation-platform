/* ============================================================
   文档页 · 「接入方式」章节
   ------------------------------------------------------------
   为什么单独一份而不是复用 site-usage.js：
   那个模块输出的是**营销页版式**（sec-head / sec-kicker / code-wrap 两列网格），
   直接塞进文档页会重演「文档页长得像首页」这个原始问题。
   两份的内容必须一致（三种协议示例），但容器版式不同：

     营销页：sec-head 大标题 + 两列代码卡片网格
     文档页：doc-sec 小节 + 单栏代码卡片（正文栏本来就窄）

   因此这里只复用「代码示例的内容」，版式用 doc-* 类。
   改动示例内容时要同步改 site-usage.js（两处都在文件头标注了对方）。

   依赖：home-theme.css（主题变量）+ docs-content*.css（.doc-code* 样式）
   ============================================================ */
'use strict';

const DocUsage = (() => {

  /* 代码卡片：单栏，顶部标题条 + 可横向滚动的代码体。
     不用两列网格：文档正文栏宽度有限，两列会把代码挤到需要横向滚动。 */
  function card(title, code) {
    return `<div class="doc-code">
      <div class="doc-code-bar"><span>${title}</span></div>
      <div class="doc-code-body"><pre>${code}</pre></div>
    </div>`;
  }

  function render(o) {
    const opts = o || {};
    const id = opts.id || 'usage';

    document.write(`<section class="doc-sec" id="${id}">
    <h2>接入方式<a class="anchor" href="#${id}" aria-label="本节链接">#</a></h2>
    <p class="doc-lead">登录 → 创建密钥 → 填入你的工具。接口地址是 <code>https://你的域名/v1</code>；
      讲 Anthropic 协议的工具（如 Claude Code）填站点根地址即可，不要带 <code>/v1</code>。</p>

    ${card('OpenAI 格式 · curl', `curl https://你的域名/v1/chat/completions \\
  <span class="cm">-H</span> <span class="st">"Content-Type: application/json"</span> \\
  <span class="cm">-H</span> <span class="st">"Authorization: Bearer &lt;你的密钥&gt;"</span> \\
  <span class="cm">-d</span> <span class="st">'{
    "model": "deepseek-flash",
    "messages": [{"role": "user",
                  "content": "你好"}],
    "stream": true
  }'</span>`)}

    ${card('OpenAI SDK · Python', `<span class="kw">from</span> openai <span class="kw">import</span> OpenAI

client = OpenAI(
    base_url=<span class="st">"https://你的域名/v1"</span>,
    api_key=<span class="st">"&lt;你的密钥&gt;"</span>,
)
r = client.chat.completions.create(
    model=<span class="st">"deepseek-flash"</span>,
    messages=[{<span class="st">"role"</span>: <span class="st">"user"</span>,
               <span class="st">"content"</span>: <span class="st">"你好"</span>}],
)
<span class="kw">print</span>(r.choices[<span class="st">0</span>].message.content)`)}

    ${card('Anthropic 格式 · Claude Code 直连', `<span class="cm"># 同一套密钥，x-api-key 或 Authorization: Bearer 都认</span>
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
<span class="kw">export</span> ANTHROPIC_SMALL_FAST_MODEL=deepseek-flash`)}
  </section>`);
  }

  return { render };
})();
