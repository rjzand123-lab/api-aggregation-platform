/* ============================================================
   反代渠道编辑弹窗 · 表单 HTML 片段（第 3 部分）
   ------------------------------------------------------------
   从 source-modal-relayentry.js 拆出（原文件 469 行，超 200 行硬上限）。
   本文件：第 5 节「高级选项」——反代渠道专用的高级开关集合。

   ## 2026-12-15 精简（用户反馈「小字一堆看着很难受」）

   改造前这一节挂了 **15 条 fld-hint，正文约 654 字**，平均每 1.3 个控件
   就有 60 多字的灰色说明。量化后发现两个问题：

     ① 其中约 8 条是**原理/踩坑史**（「2026-12-03 起不再是独立档位」
        「Trae 实测 2.3 万字符可过、2.5 万起报 4026」「命中后该密钥冷却到
        刷新整点，期间直接越过」）——这些不是填的时候要知道的，
        是「填错了才想查」的，摆在明面等于每次都要读一遍。
     ② 另有 3 条与 label 的 .fld-tip 重复（「秒，留空=跟随全局」
        在 label 和 hint 里各说一遍）。

   改法按「是否每次都要读」分三档：
     明面 fld-hint  → 只有「填错会出事」的一句（留空=什么、命中=什么）
     label .fld-tip → 单位、范围这类极短提示
     <details>      → 原理、实测数据、踩坑史（点开才展开）

   同时把这一节拆成**三块带小标题的组**（额度判定 / 防风控 / 冷却），
   改造前是三个无标题的 fgrid 直接竖向排列，看不出是几组——
   这本身就是「一堆东西堆在一起」的一部分。
   ============================================================ */
'use strict';

const SourceModalRelayEntryFrag3 = (() => {

  /**
   * 表单第 5 节 + 隐藏字段 + 表单收尾
   * @param {object} ctx { src, sec }
   * @returns {string} HTML
   */
  function html(ctx) {
    const { src, sec } = ctx;
    const v = s => (s === undefined || s === null) ? '' : s;
    return `
          ${sec(5, '高级选项', '不填即保持默认，通常无需改动', `
          <!-- 组 1：上下文（决定一次请求能带多少字） -->
          <div class="fgrp">
            <div class="fgrp-h">上下文</div>
            <div class="fgrid">
              <div class="fld"><label>上下文模式 <span class="fld-tip">模型可单独覆盖</span></label>
                <select name="context_mode">
                  <option value="-1" ${!src || src.context_mode === null || src.context_mode === undefined ? 'selected' : ''}>跟随系统设置</option>
                  <option value="0" ${src && +src.context_mode === 0 ? 'selected' : ''}>透明（超限按全局开关处置）</option>
                  <option value="1" ${src && +src.context_mode === 1 ? 'selected' : ''}>平衡（预算同透明）</option>
                  <option value="2" ${src && +src.context_mode === 2 ? 'selected' : ''}>保护（按窗口 60% 的更严预算）</option>
                </select>
                <!-- 优先级顺序是「填的时候要判断」的信息，留明面；
                     「只算预算、不管超限处置」是原理，收进 ⓘ -->
                <details class="fld-note"><summary>优先级：单个模型 &gt; 这条渠道 &gt; 系统设置</summary><div>这里只决定「预算怎么算」。超限时是拒绝还是裁剪，仍只看系统设置里的「接受降智」。</div></details>
              </div>
              <div class="fld"><label>上下文预算 <span class="fld-tip">字符数，0 = 不裁剪</span></label>
                <!-- step="any"：step=1000 时非千位倍数会被原生校验静默拦下，
                     整个表单无法提交（2026-11-25 修复，与普通源弹窗同步） -->
                <input type="number" name="context_budget_chars" min="0" max="2000000" step="any" value="${App.esc(v(src?.context_budget_chars))}" placeholder=" ">
                <details class="fld-note"><summary>留空 = 不裁剪</summary><div>发往上游前把消息裁到该字符数以内。Trae 实测约 2.3 万字符可过、2.5 万起报 4026，建议填 18000。</div></details>
              </div>
            </div>
          </div>

          <!-- 组 2：额度耗尽识别（2026-11-24 补齐）
               反代渠道正是最容易撞「每日额度用完」的形态（WorkBuddy 一天有上限），
               但原来只有普通 API 源弹窗有这三项、反代弹窗没有提交 →
               保存时这三个字段被后端跳过，界面显示旧值，看起来像「改了没生效」。
               现在两个弹窗的字段集合保持一致。 -->
          <div class="fgrp">
            <div class="fgrp-h">额度耗尽识别</div>
            <div class="fgrid">
              <div class="fld"><label>耗尽状态码 <span class="fld-tip">留空 = 仅 402</span></label>
                <input type="text" name="quota_exhausted_codes" value="${App.esc(v(src?.quota_exhausted_codes))}" placeholder="如 402,403">
                <details class="fld-note"><summary>命中后该密钥冷却到刷新整点</summary><div>每日额度用完时上游返回的状态码。命中后该密钥在冷却期内直接被越过，不参与转发。</div></details>
              </div>
              <div class="fld"><label>耗尽关键词 <span class="fld-tip">留空 = 内置一组</span></label>
                <input type="text" name="quota_reset_keywords" value="${App.esc(v(src?.quota_reset_keywords))}" placeholder="如 insufficient_quota,额度已用完">
                <details class="fld-note"><summary>响应体命中即判额度耗尽</summary><div>各家文案不统一，建议按本渠道实际返回填写。留空时用内置的一组常见关键词。</div></details>
              </div>
              <div class="fld"><label>限流状态码 <span class="fld-tip">留空 = 仅 429</span></label>
                <input type="text" name="rate_limit_codes" value="${App.esc(v(src?.rate_limit_codes))}" placeholder="如 429,503">
                <p class="fld-hint">命中的响应按「限流」处理并冷却</p>
              </div>
              <div class="fld"><label>刷新整点 <span class="fld-tip">0-23 点，默认 0</span></label>
                <input type="number" name="quota_reset_hour" min="0" max="23" step="1"
                       value="${App.esc(v(src?.quota_reset_hour) === '' ? 0 : v(src?.quota_reset_hour))}" placeholder="0">
                <p class="fld-hint">额度耗尽的账号在此刻恢复</p>
              </div>
              <div class="fld"><label class="fcheck wide"><input type="checkbox" name="use_proxy" ${src?.use_proxy ? 'checked' : ''}> 走代理</label></div>
            </div>
          </div>

          <!-- 组 3：防风控与省额度（第 14 条）
               这两项默认「跟随全局设置」，可在全局路由设置里统一打开，
               也可以只给某条渠道单独开关（WorkBuddy 这类每日限额渠道建议打开）。
               两者可同时生效：
                 · 会话粘性 → 同一段对话始终用同一账号（风控看到的是稳定账号）
                 · 密钥独占 → 某账号正在处理请求时，其它请求直接越过它（不并发打爆） -->
          <div class="fgrp">
            <div class="fgrp-h">防风控与省额度</div>
            <div class="fgrid">
              <div class="fld">
                <label>会话粘性 <span class="fld-tip">同一对话固定用同一密钥</span></label>
                <select name="session_affinity">
                  <option value="-1" ${!src || +(src.session_affinity ?? -1) === -1 ? 'selected' : ''}>跟随全局设置</option>
                  <option value="1" ${src && +src.session_affinity === 1 ? 'selected' : ''}>开启</option>
                  <option value="0" ${src && +src.session_affinity === 0 ? 'selected' : ''}>关闭</option>
                </select>
                <details class="fld-note"><summary>同一对话只用一个账号</summary><div>按会话标识（X-Session-Id，或 system + 首条 user 的内容指纹）把同一段对话钉死在同一账号上：首次请求随机挑一把密钥，之后该对话只用它。它暂时不可用（限流/占用/额度）时本对话宁可返回 429 让客户端重试，也不会换到别的账号——换账号正是上游风控要识别的特征。该密钥被停用/删除时才会重新挑一把。主源失败时也不会切备源换账号。</div></details>
              </div>
              <div class="fld">
                <label>密钥独占 <span class="fld-tip">忙的账号先不用</span></label>
                <select name="key_exclusive">
                  <option value="-1" ${!src || +(src.key_exclusive ?? -1) === -1 ? 'selected' : ''}>跟随全局设置</option>
                  <option value="1" ${src && +src.key_exclusive === 1 ? 'selected' : ''}>开启</option>
                  <option value="0" ${src && +src.key_exclusive === 0 ? 'selected' : ''}>关闭</option>
                </select>
                <details class="fld-note"><summary>正在处理的账号不再接新请求</summary><div>某账号正在处理请求时，其它请求直接越过它改用别的账号。目的是不把单个账号的每日额度瞬间打满（每日限额渠道建议打开）。</div></details>
              </div>
            </div>
          </div>

          <!-- 组 4：冷却（2026-11-27）
               三档按「跳过原因」分开配，互不影响。留空 = 跟随全局默认：
                 · 密钥限流   → 默认 60 秒（上游限流窗口通常就是这一分钟）
                 · 额度耗尽   → 默认 24 小时
                 · 积分用完   → 默认 24 小时；但已排定签到的账号按签到时刻恢复，
                                签到才是积分回来的真实途径，锁满 24 小时会抵消签到 -->
          <div class="fgrp">
            <div class="fgrp-h">冷却时长</div>
            <div class="fgrid">
              <div class="fld">
                <label>密钥限流 <span class="fld-tip">秒，留空 = 60</span></label>
                <input type="number" name="key_cooldown_sec" min="0" step="1"
                       value="${src && +src.key_cooldown_sec > 0 ? +src.key_cooldown_sec : ''}"
                       placeholder="60">
                <p class="fld-hint">撞限流后暂停多久</p>
              </div>
              <div class="fld">
                <label>额度耗尽 <span class="fld-tip">秒，留空 = 86400</span></label>
                <input type="number" name="quota_cooldown_sec" min="0" step="1"
                       value="${src && +src.quota_cooldown_sec > 0 ? +src.quota_cooldown_sec : ''}"
                       placeholder="86400">
                <p class="fld-hint">账号今日额度用完后跳过多久</p>
              </div>
              <div class="fld">
                <label>额度冷却方式</label>
                <select name="quota_cooldown_follow_reset">
                  <option value="0" ${!src || +src.quota_cooldown_follow_reset !== 1 ? 'selected' : ''}>按上面填的固定时长</option>
                  <option value="1" ${src && +src.quota_cooldown_follow_reset === 1 ? 'selected' : ''}>锁到每日额度刷新整点</option>
                </select>
                <details class="fld-note"><summary>到点自动重置的渠道选「锁到刷新整点」</summary><div>每日额度到点自动重置的渠道，选「锁到刷新整点」比固定 24 小时更准：不必猜额度什么时候回来，直接绑到刷新时刻。</div></details>
              </div>
              <div class="fld">
                <label>积分用完 <span class="fld-tip">秒，留空 = 86400</span></label>
                <input type="number" name="credit_cooldown_sec" min="0" step="1"
                       value="${src && +src.credit_cooldown_sec > 0 ? +src.credit_cooldown_sec : ''}"
                       placeholder="86400">
                <details class="fld-note"><summary>积分耗尽的账号跳过多久</summary><div>已排定自动签到的账号按签到时刻恢复，不受此项影响——签到才是积分回来的真实途径，锁满 24 小时反而会抵消签到。</div></details>
              </div>
            </div>
          </div>`)}
    `;
  }

  /**
   * 表单收尾：隐藏字段 + 底部按钮。与 html() 分开因为结构固定、几乎不变。
   */
  function tail(ctx) {
    const { src } = ctx;
    const v = s => (s === undefined || s === null) ? '' : s;
    return `
          <!-- 反代渠道不暴露、但保存时后端仍需要的字段：保持既有值原样回传 -->
          <input type="hidden" name="base_url" value="${App.esc(v(src?.base_url))}">
          <input type="hidden" name="balance_url" value="${App.esc(v(src?.balance_url))}">
          <!-- 模型映射：反代渠道用不到，原样保留避免保存时被清空 -->
          <input type="hidden" name="model_map" value="${App.esc(v(src?.model_map))}">
          <input type="hidden" name="model_aliases" value="${App.esc(v(src?.model_aliases))}">
          <input type="hidden" name="extra_headers" value="${App.esc(v(src?.extra_headers))}">
          <input type="hidden" name="protocol" value="${App.esc(v(src?.protocol || ''))}">
        </form>
        <div class="modal-actions">
          <button type="button" class="btn ghost" data-close>取消</button>
          <button type="submit" form="src-form" class="btn primary">保存</button>
        </div>
      </div>`;
  }

  return { html, tail };
})();