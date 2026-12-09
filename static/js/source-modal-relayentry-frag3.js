/* ============================================================
   反代渠道编辑弹窗 · 表单 HTML 片段（第 3 部分）
   ------------------------------------------------------------
   从 source-modal-relayentry.js 拆出（原文件 469 行，超 200 行硬上限）。
   本文件：第 5 节「高级选项」——反代渠道专用的高级开关集合。

   这一节是全表单最长的一段（81 行模板），内含三块：
     1. 额度耗尽识别（2026-11-24 补齐）
     2. 防风控与省额度（第 14 条：会话粘性 / 密钥独占）
     3. 隐藏字段：反代渠道不暴露、但保存时后端仍需要的既有值回传

   单独成文件的理由：改这三块中的任何一块，都不需要读其它四节。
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
          ${sec(5, '高级选项', '反代渠道专用，不填保持默认', `
          <div class="fgrid">

            <!-- 源级「上下文模式」（2026-12-09）：这一层以前只在库里、界面上没有入口，
                 于是「模型 &gt; 上游 &gt; 全局」这条优先级只能靠读代码才知道。 -->
            <div class="fld"><label>上下文模式 <span class="fld-tip">这条渠道的默认，模型可单独覆盖</span></label>
              <select name="context_mode">
                <option value="-1" ${!src || src.context_mode === null || src.context_mode === undefined ? 'selected' : ''}>跟随系统设置</option>
                <option value="0" ${src && +src.context_mode === 0 ? 'selected' : ''}>透明（超限按全局开关处置）</option>
                <option value="1" ${src && +src.context_mode === 1 ? 'selected' : ''}>平衡（预算同透明）</option>
                <option value="2" ${src && +src.context_mode === 2 ? 'selected' : ''}>保护（按窗口 60% 的更严预算）</option>
              </select>
              <p class="fld-hint">优先级：单个模型 &gt; 这条渠道 &gt; 系统设置。这里只管「预算怎么算」，
                超限是拒绝还是裁剪仍只看系统设置的「接受降智」。</p>
            </div>
            <div class="fld"><label>上下文预算 <span class="fld-tip">字符数，0 = 不裁剪</span></label>
              <!-- step="any"：step=1000 时非千位倍数会被原生校验静默拦下，
                   整个表单无法提交（2026-11-25 修复，与普通源弹窗同步） -->
              <input type="number" name="context_budget_chars" min="0" max="2000000" step="any" value="${App.esc(v(src?.context_budget_chars))}" placeholder=" ">
              <p class="fld-hint">留空 = 不裁剪</p>
              <p class="fld-hint">发往上游前把消息裁到该字符数以内。Trae 实测约 2.3 万字符可过、2.5 万起报 4026，建议 18000。</p>
            </div>
            <div class="fld"><label>限流状态码 <span class="fld-tip">留空 = 仅 429</span></label>
              <input type="text" name="rate_limit_codes" value="${App.esc(v(src?.rate_limit_codes))}" placeholder=" ">
              <p class="fld-hint">如 429,503</p>
            </div>
            <!-- 额度耗尽识别（2026-11-24 补齐）
                 反代渠道正是最容易撞「每日额度用完」的形态（WorkBuddy 一天有上限），
                 但原来只有普通 API 源弹窗有这三项、反代弹窗没有提交 →
                 保存时这三个字段被后端跳过，界面显示旧值，看起来像「改了没生效」。
                 现在两个弹窗的字段集合保持一致。 -->
            <div class="fld"><label>额度耗尽状态码 <span class="fld-tip">留空 = 仅 402</span></label>
              <input type="text" name="quota_exhausted_codes" value="${App.esc(v(src?.quota_exhausted_codes))}" placeholder=" ">
              <p class="fld-hint">如 402,403</p>
              <p class="fld-hint">每日额度用完时上游返回的状态码。命中后该密钥冷却到「额度刷新整点」，期间直接越过。</p>
            </div>
            <div class="fld"><label>额度耗尽关键词 <span class="fld-tip">留空 = 内置一组</span></label>
              <input type="text" name="quota_reset_keywords" value="${App.esc(v(src?.quota_reset_keywords))}" placeholder=" ">
              <p class="fld-hint">如 insufficient_quota,额度已用完</p>
              <p class="fld-hint">响应体命中这些词也判定为额度耗尽。各家文案不统一，建议按本渠道实际返回填写。</p>
            </div>
            <div class="fld"><label>额度刷新整点 <span class="fld-tip">0-23，默认 0 = 零点</span></label>
              <input type="number" name="quota_reset_hour" min="0" max="23" step="1"
                     value="${App.esc(v(src?.quota_reset_hour) === '' ? 0 : v(src?.quota_reset_hour))}" placeholder=" ">
              <p class="fld-hint">每日额度渠道在此填刷新时刻，额度耗尽后冷却到该时刻自动恢复。</p>
            </div>
            <label class="fcheck wide"><input type="checkbox" name="use_proxy" ${src?.use_proxy ? 'checked' : ''}> 走代理</label>
          </div>

          <!-- 防风控与省额度（第 14 条）
               这两项默认「跟随全局设置」，可在全局路由设置里统一打开，
               也可以只给某条渠道单独开关（WorkBuddy 这类每日限额渠道建议打开）。
               两者可同时生效：
                 · 会话粘性 → 同一段对话始终用同一账号（风控看到的是稳定账号）
                 · 密钥独占 → 某账号正在处理请求时，其它请求直接越过它（不并发打爆） -->
          <div class="fgrid" style="margin-top:10px;">
            <div class="fld">
              <label>会话粘性 <span class="fld-tip">同一对话固定用同一密钥</span></label>
              <select name="session_affinity">
                <option value="-1" ${!src || +(src.session_affinity ?? -1) === -1 ? 'selected' : ''}>跟随全局设置</option>
                <option value="1" ${src && +src.session_affinity === 1 ? 'selected' : ''}>开启</option>
                <option value="0" ${src && +src.session_affinity === 0 ? 'selected' : ''}>关闭</option>
              </select>
              <p class="fld-hint">按会话标识（X-Session-Id，或 system + 首条 user 的内容指纹）把同一段对话<b>钉死在同一账号</b>上：
                首次请求随机挑一把密钥，之后该对话只用它。它暂时不可用（限流/占用/额度）时本对话宁可返回 429
                让客户端重试，也<b>不会</b>换到别的账号——换账号正是上游风控要识别的特征。
                该密钥被停用/删除时才会重新挑一把。主源失败时也不会切备源换账号。</p>
            </div>
            <div class="fld">
              <label>密钥独占 <span class="fld-tip">忙的账号先不用</span></label>
              <select name="key_exclusive">
                <option value="-1" ${!src || +(src.key_exclusive ?? -1) === -1 ? 'selected' : ''}>跟随全局设置</option>
                <option value="1" ${src && +src.key_exclusive === 1 ? 'selected' : ''}>开启</option>
                <option value="0" ${src && +src.key_exclusive === 0 ? 'selected' : ''}>关闭</option>
              </select>
              <p class="fld-hint">某账号正在处理请求时，其它请求直接越过它改用别的账号。
                目的是不把单个账号的每日额度瞬间打满（每日限额渠道建议打开）。</p>
            </div>
          </div>

          <!-- 冷却时长（2026-11-27）
               三档按「跳过原因」分开配，互不影响。留空 = 跟随全局默认：
                 · 密钥限流   → 默认 60 秒（上游限流窗口通常就是这一分钟）
                 · 额度耗尽   → 默认 24 小时
                 · 积分用完   → 默认 24 小时；但已排定签到的账号按签到时刻恢复，
                                签到才是积分回来的真实途径，锁满 24 小时会抵消签到 -->
          <div class="fgrid" style="margin-top:10px;">
            <div class="fld">
              <label>密钥限流冷却 <span class="fld-tip">秒，留空=跟随全局</span></label>
              <input type="number" name="key_cooldown_sec" min="0" step="1"
                     value="${src && +src.key_cooldown_sec > 0 ? +src.key_cooldown_sec : ''}"
                     placeholder="默认 60">
              <p class="fld-hint">撞限流后该密钥多久内不再被选中。留空或 0 = 用全局默认值。</p>
            </div>
            <div class="fld">
              <label>额度耗尽冷却 <span class="fld-tip">秒，留空=跟随全局</span></label>
              <input type="number" name="quota_cooldown_sec" min="0" step="1"
                     value="${src && +src.quota_cooldown_sec > 0 ? +src.quota_cooldown_sec : ''}"
                     placeholder="默认 86400（24 小时）">
              <p class="fld-hint">账号今日额度用完后跳过多久。留空或 0 = 用全局默认值。</p>
            </div>
            <div class="fld">
              <label>额度冷却方式</label>
              <select name="quota_cooldown_follow_reset">
                <option value="0" ${!src || +src.quota_cooldown_follow_reset !== 1 ? 'selected' : ''}>按上面填的固定时长</option>
                <option value="1" ${src && +src.quota_cooldown_follow_reset === 1 ? 'selected' : ''}>锁到每日额度刷新整点</option>
              </select>
              <p class="fld-hint">每日额度到点自动重置的渠道，选「锁到刷新整点」比固定 24 小时更准。</p>
            </div>
            <div class="fld">
              <label>积分用完冷却 <span class="fld-tip">秒，留空=跟随全局</span></label>
              <input type="number" name="credit_cooldown_sec" min="0" step="1"
                     value="${src && +src.credit_cooldown_sec > 0 ? +src.credit_cooldown_sec : ''}"
                     placeholder="默认 86400（24 小时）">
              <p class="fld-hint">积分耗尽的账号跳过多久。已排定自动签到的账号按<b>签到时刻</b>恢复，不受此项影响。</p>
            </div>
          </div>`)}
    `;
  }

  /**
   * 表单收尾：隐藏字段 + 底部按钮
   *
   * 与 html() 分开是因为收尾结构固定、几乎不会变，
   * 而上面的高级选项区块会随功能增删。
   * @param {object} ctx { src }
   * @returns {string}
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
