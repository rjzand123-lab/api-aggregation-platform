/* ============================================================
   管理后台 · 「普通接口」源编辑弹窗 · 表单 HTML
   ------------------------------------------------------------
   本文件从 source-modal-resource.js 拆出，原文件超 200 行硬上限。
   拆法（片段模块 + 主模块编排）：本文件只负责「表单长什么样」——
   密钥行 HTML + 弹窗整表 HTML；打开流程与提交逻辑见
   source-modal-resource-submit.js 与主文件。

   为什么按「渲染 / 提交」拆而不是按分节拆：这几节的字段与提交 payload
   是一一对应的（连接配置 → 限流/额度字段、高级选项 → model_meta 等），
   改字段时两边必须一起改，放在同一对文件里比切成 5 个片段更好对照。

   安全：所有回显值都过 App.esc；模型映射/附加请求头是 JSON 文本，原样放进
   textarea，由后端二次校验。
   依赖：common.js（App.esc）、model-capability-ui.js（能力字段由模型区渲染）
   ============================================================ */
'use strict';

const SourceModalResourceForm = (() => {

  /** 普通源的密钥行（不需要反代那种账号/积分/查余额控件） */
  function keyRowHtml(k, i, isAdmin) {
    const v = s => (s === undefined || s === null) ? '' : s;
    const ph = isAdmin ? '该服务商的 API Key' : '该服务商给你的 API Key';
    return `
      <div class="skey-row" data-idx="${i}" data-key-id="${+(k.id || 0)}">
        <input type="text" class="skey-note" placeholder="备注（主账号/备用）" value="${App.esc(v(k.note))}">
        <input type="text" class="skey-val" placeholder="${App.esc(ph)}" value="${App.esc(v(k.key_value))}">
        <label class="skey-en"><input type="checkbox" class="skey-on" ${k.enabled === false ? '' : 'checked'}>启用</label>
        <!-- 共享号（2026-12-11）：勾上后该账号排在自己固定账号之前先消耗 -->
        <label class="skey-shared" title="共享号：勾上后只要它还能用就优先消耗，用来尽快烧掉接码平台买的临时号"><input type="checkbox" class="skey-sh" ${k.shared ? 'checked' : ''}>共享号</label>
        <!-- 可用性测试：用本行 Key 真实发一次最小对话。
             普通源没有余额接口可查，唯一能判断「这把 Key 还能不能用」的办法
             就是真跑一次请求（消耗极少量额度，不扣任何用户余额）。 -->
        <button type="button" class="btn sm ghost skey-test-btn" data-test-btn
                title="用本行 Key 真实发一次最小对话，验证能否产出内容（消耗极少量额度，不计入任何用户账单）">测试</button>
        <button type="button" class="btn sm danger skey-del">删除</button>
      </div>`;
  }

  /** 弹窗 HTML（普通源专属，无 Tab、无反代字段） */
  function buildHtml(p) {
    const { src, isEdit, isAdmin, rowHtml, protocol, models } = p;
    const v = s => (s === undefined || s === null) ? '' : s;
    const sec = (n, title, desc, body) => `
      <section class="fsec">
        <div class="fsec-h">
          <span class="fsec-n">${n}</span>
          <div class="fsec-t"><b>${title}</b>${desc ? `<span>${desc}</span>` : ''}</div>
        </div>
        ${body}
      </section>`;
    // 模型分类（源档位）下拉：**只有 4 档**，与后端 app.TierName 逐字一致。
    //
    // 2026-12-03：反代不再是第五档，tier 只有 0..3。
    // 存量 tier=4 由启动迁移改写成 3，后端保存时也会把 4 夹紧成 3，
    // 所以这里不再需要「存量 4 的兜底选项」。
    const tierField = `
      <div class="fld"><label>模型分类 <span class="fld-tip">决定哪个档位的密钥可调用</span></label>
        <select name="tier">
          <option value="0" ${!src || +src.tier === 0 ? 'selected' : ''}>初级模型（初级密钥可调）</option>
          <option value="1" ${src && +src.tier === 1 ? 'selected' : ''}>中级模型（中级密钥可调）</option>
          <option value="2" ${src && +src.tier === 2 ? 'selected' : ''}>高级模型（高级密钥可调）</option>
          <option value="3" ${!src || +src.tier >= 3 ? 'selected' : ''}>最高模型（最高级密钥可调）</option>
        </select>
      </div>`;

    let alipayModels = {};
    try { alipayModels = (JSON.parse(src?.alipay_json || '{}').models) || {}; } catch (e) {}
    const alipaySel = id => Array.isArray(alipayModels[id]) ? alipayModels[id] : [];
    const alipayModelsHtml = (models || []).map(m => {
      const providers = Array.isArray(m.providers) ? m.providers : [];
      if (!providers.length) return `
        <div class="alipay-model-item" data-model="${App.esc(m.id)}">
          <b>${App.esc(m.id)}</b> <span class="fld-hint">（先获取模型列表拿到可用厂商）</span>
        </div>`;
      const sel = alipaySel(String(m.id));
      return `
        <div class="alipay-model-item" data-model="${App.esc(m.id)}">
          <div style="margin-bottom:4px;"><b>${App.esc(m.id)}</b> <span class="fld-hint">${m.on ? '' : '（未启用该模型，不生效）'}</span></div>
          <div class="alipay-providers" style="display:flex;flex-wrap:wrap;gap:10px;">
            ${providers.map(p => `<label class="fcheck" style="margin:0;"><input type="checkbox" class="alipay-provider-cb" data-model="${App.esc(m.id)}" data-provider="${App.esc(p)}" ${sel.includes(String(p)) ? 'checked' : ''}> ${App.esc(p)}</label>`).join('')}
          </div>
        </div>`;
    }).join('');


    return `
      <div class="modal modal-src">
        <button class="modal-close" data-close>×</button>
        <h3>${isEdit ? '编辑 API 源' : '新增 API 源'}</h3>
        <div class="modal-sub">普通上游接口：一个源可配多个密钥，请求时随机起始、失败自动切换下一个。</div>
        <form id="src-form">

          ${sec(1, '基本信息', '用于在列表中识别这个源', `
          <div class="fgrid">
            <div class="fld"><label>名称</label><input type="text" name="name" value="${App.esc(v(src?.name))}" placeholder=" " required>
              <p class="fld-hint">如：日日新 / DeepSeek 官方</p></div>
            <div class="fld"><label>优先级 <span class="fld-tip">数字越小越先用</span></label><input type="number" name="priority" value="${v(src?.priority) || 100}" placeholder=" "></div>
            ${isAdmin ? tierField : ''}
            <div class="fld"><label>上游协议</label>
              <select name="protocol">
                <option value="openai" ${((protocol || src?.protocol || 'openai') === 'openai' && !((src?.base_url || '').includes('maas-api.antdigital.com'))) ? 'selected' : ''}>OpenAI 兼容（/chat/completions）</option>
                <option value="anthropic" ${(protocol || src?.protocol) === 'anthropic' ? 'selected' : ''}>Anthropic Messages（/v1/messages）</option>
                <option value="alipay" ${((protocol || src?.protocol) === 'alipay' || ((protocol || src?.protocol) === 'openai' && (src?.base_url || '').includes('maas-api.antdigital.com'))) ? 'selected' : ''}>支付宝 MaaS（/v1/chat/completions，支持指定厂商）</option>
              </select>
            </div>
            <label class="fcheck"><input type="checkbox" name="status" ${!src || +src.status ? 'checked' : ''}> 启用该源</label>
          </div>`)}

          ${sec(2, '连接配置', '上游地址与网络选项', `
          <div class="fgrid">
            <div class="fld wide"><label>上游 URL <span class="fld-tip">末尾接口路径可省略</span></label>
              <input type="text" name="base_url" value="${App.esc(v(src?.base_url))}" placeholder=" " required>
              <p class="fld-hint">如 https://api.deepseek.com/v1 —— 保存时自动补全为 /chat/completions（重复的路径会自动去重）</p>
            </div>
            <div class="fld"><label>余额查询 URL <span class="fld-tip">可选</span></label>
              <input type="text" name="balance_url" value="${App.esc(v(src?.balance_url))}" placeholder=" ">
              <p class="fld-hint">如 https://api.deepseek.com/user/balance</p>
            </div>
            <div class="fld"><label>限流状态码 <span class="fld-tip">留空 = 仅 429</span></label>
              <input type="text" name="rate_limit_codes" value="${App.esc(v(src?.rate_limit_codes))}" placeholder=" ">
              <p class="fld-hint">如 429,503。该源返回这些状态码时视为「限流」：该密钥冷却 60 秒并自动换下一个密钥重试。</p>
            </div>
            <div class="fld"><label>额度耗尽状态码 <span class="fld-tip">留空 = 仅 402</span></label>
              <input type="text" name="quota_exhausted_codes" value="${App.esc(v(src?.quota_exhausted_codes))}" placeholder=" ">
              <p class="fld-hint">如 402,403。每日额度用完时上游返回的状态码。命中后该密钥冷却到下面的「额度刷新整点」，
                期间直接越过；所有密钥都不可用时对客户端返回 429。</p>
            </div>
            <div class="fld"><label>额度耗尽关键词 <span class="fld-tip">留空 = 内置一组</span></label>
              <input type="text" name="quota_reset_keywords" value="${App.esc(v(src?.quota_reset_keywords))}" placeholder=" ">
              <p class="fld-hint">如 insufficient_quota,额度已用完。响应体命中这些词（逗号分隔）也判定为额度耗尽。各家文案不统一，
                建议按本渠道实际返回填写；留空用内置清单。</p>
            </div>
            <div class="fld"><label>额度刷新整点 <span class="fld-tip">0-23，默认 0 = 零点</span></label>
              <input type="number" name="quota_reset_hour" min="0" max="23" step="1"
                     value="${App.esc(v(src?.quota_reset_hour) === '' ? 0 : v(src?.quota_reset_hour))}" placeholder=" ">
              <p class="fld-hint">魔塔社区这类「每日额度」渠道在此填刷新时刻。额度耗尽后冷却到该时刻自动恢复；
                各渠道刷新时间不同，所以按源单独设置。</p>
            </div>
            <label class="fcheck wide"><input type="checkbox" name="use_proxy" ${src?.use_proxy ? 'checked' : ''}> 走代理 <span class="fld-hint" style="margin:0">该源国内无法直连时，经全局代理转发</span></label>
          </div>`)}

          ${sec(3, '上游密钥', '可配多个，按顺序主备自动切换；查看时脱敏，编辑弹窗显示原文，保存时按原文加密入库', `
          <div id="skey-list">${rowHtml}</div>
          <button type="button" class="btn ghost sm" id="skey-add">＋ 添加密钥</button>`)}

          ${sec(4, '支持模型', '勾选 = 启用该模型；填「别名」= 多个源合成一个对外名', `
          <div class="mtool">
            <input type="text" id="models-input" placeholder="输入关键词过滤下方列表，或输入模型名（逗号分隔）后回车添加">
            <button type="button" class="btn ghost sm" id="models-add">添加</button>
            <button type="button" class="btn ghost sm" id="models-fetch">获取模型列表</button>
            <button type="button" class="btn ghost sm" id="models-speed">一键测速</button>
          </div>
          <p class="fld-hint">别名（可选）：给模型起一个对外统一的名字。多个源填<strong>同一个别名</strong>就自动组成故障转移组——
            客户端只用这个别名请求，某一条的密钥被限流/额度用满时，自动切到另一条。留空则按原名请求，行为不变。</p>
          ${isEdit ? '' : '<p class="fld-hint">为安全起见，需先保存该源，再重新打开编辑弹窗，才能从 API 获取模型列表。</p>'}
          <div id="models-tip" class="hint" style="display:none;"></div>
          <div class="models-box" id="models-box"></div>`)}

          ${sec(5, '高级选项', '不填保持默认', `
          <div class="fgrid">
            <div class="fld"><label>模型映射 <span class="fld-tip">JSON 对象，可选</span></label>
              <textarea name="model_map" placeholder=" ">${App.esc(v(src?.model_map))}</textarea>
              <p class="fld-hint">如 {"glm-4":"glm-4.7-flash"}</p>
            </div>
            <div class="fld"><label>附加请求头 <span class="fld-tip">JSON 对象，可选</span></label>
              <textarea name="extra_headers" placeholder=" ">${App.esc(v(src?.extra_headers))}</textarea>
              <p class="fld-hint">如 {"X-Api-Key":"sk-xxx"}</p>
            </div>
            <!-- 源级「上下文模式」（2026-12-09）：这一层以前只在库里、界面上没有入口，
                 于是「源级覆盖模型级」这条优先级只能靠读代码才知道。放在这里与
                 「上下文预算」相邻——两者都是「这条上游怎么处理上下文」。 -->
            <div class="fld"><label>上下文模式 <span class="fld-tip">这条上游的默认，模型可单独覆盖</span></label>
              <select name="context_mode">
                <option value="-1" ${!src || src.context_mode === null || src.context_mode === undefined ? 'selected' : ''}>跟随系统设置</option>
                <option value="0" ${src && +src.context_mode === 0 ? 'selected' : ''}>透明（超限按全局开关处置）</option>
                <option value="1" ${src && +src.context_mode === 1 ? 'selected' : ''}>平衡（预算同透明）</option>
                <option value="2" ${src && +src.context_mode === 2 ? 'selected' : ''}>保护（按窗口 60% 的更严预算）</option>
              </select>
              <p class="fld-hint">优先级：单个模型 &gt; 这条上游 &gt; 系统设置。这里只管「预算怎么算」，
                超限是拒绝还是裁剪仍只看系统设置的「接受降智」。</p>
            </div>
            <div class="fld"><label>上下文预算 <span class="fld-tip">字符数，留空 = 自动</span></label>
              <!-- step="any" 而不是 step="1000"（2026-11-25 修复「无法保存」）：
                   step=1000 时填 500、12345 这类非千位倍数的值，浏览器原生校验
                   会判定 stepMismatch 并**静默阻止整个表单提交**，提示还是英文的
                   "Constraints not satisfied"，管理员完全不知道哪里错了。
                   预算本来就是任意字符数，没有「必须整千」的语义，
                   因此放开 step，由后端做范围钳制。 -->
              <input type="number" name="context_budget_chars" min="0" max="2000000" step="any" value="${App.esc(v(src?.context_budget_chars))}" placeholder=" ">
              <p class="fld-hint">留空 = 自动学习真实上限；填数字 = 手动指定（优先）</p>
            </div>
            <div class="fld"><label>会话粘性 <span class="fld-tip">同一对话固定用同一密钥</span></label>
              <select name="session_affinity">
                <option value="-1" ${!src || +(src.session_affinity ?? -1) === -1 ? 'selected' : ''}>跟随全局设置</option>
                <option value="1" ${src && +src.session_affinity === 1 ? 'selected' : ''}>开启</option>
                <option value="0" ${src && +src.session_affinity === 0 ? 'selected' : ''}>关闭</option>
              </select>
              <p class="fld-hint">把同一段对话<b>钉死在同一把密钥</b>上：首次请求随机挑一把，之后该对话只用它；
                它暂时不可用时宁可让客户端重试，也不换账号（换账号是上游风控要识别的特征）。</p>
            </div>
            <div class="fld"><label>密钥独占 <span class="fld-tip">忙的密钥先不用</span></label>
              <select name="key_exclusive">
                <option value="-1" ${!src || +(src.key_exclusive ?? -1) === -1 ? 'selected' : ''}>跟随全局设置</option>
                <option value="1" ${src && +src.key_exclusive === 1 ? 'selected' : ''}>开启</option>
                <option value="0" ${src && +src.key_exclusive === 0 ? 'selected' : ''}>关闭</option>
              </select>
              <p class="fld-hint">某密钥正在处理请求时，其它请求越过它改用别的密钥（避免单账号额度被瞬间打满）。</p>
            </div>
          </div>`)}

          ${sec(6, '支付宝设置', '仅协议为支付宝 MaaS 时生效；按模型勾选默认使用的厂商', `
          <div id="alipay-settings" class="alipay-settings">
            <div class="mtool"><button type="button" class="btn ghost sm" id="alipay-fetch-catalog">获取支付宝模型与厂商</button><span id="alipay-catalog-tip" class="hint"></span></div>
            <div id="alipay-catalog-box">${alipayModelsHtml || '<p class="fld-hint">点上方按钮拉取支付宝模型与厂商目录，再为每个模型勾选允许使用的厂商。</p>'}</div>
            <p class="fld-hint">勾选顺序即厂商优先顺序；不勾=由客户端指定；请求体显式携带 provider 时仍以客户端为准。</p>
          </div>`)} 

        </form>
        <div class="modal-actions">
          <button type="button" class="btn ghost" data-close>取消</button>
          <button type="submit" form="src-form" class="btn primary">保存</button>
        </div>
      </div>`;
  }

  return { keyRowHtml, buildHtml };
})();
