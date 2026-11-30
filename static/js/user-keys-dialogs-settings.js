/* ============================================================
   个人中心 · 密钥管理 — 弹窗「密钥设置」与「消费封顶」
   ------------------------------------------------------------
   本文件从 user-keys-dialogs.js 拆出，原文件超 200 行硬上限。
   拆法（片段模块 + 主模块编排）：
     本文件        密钥设置面板（封顶/档位/DS/熔断/用途/启停入口）+ 消费封顶弹窗
     -create.js    创建密钥
     -tiers.js     改档位 / 反代
     -models.js    可用模型列表
     主文件        window.UserKeysDialogs 汇总（对外接口不变）

   为什么单独成文件：设置面板是「一堆入口按钮」的分发中心，真正的动作在
   其它弹窗里；把它与具体弹窗拆开，改按钮清单时不必读档位/封顶的实现。
   依赖：App.esc/modal/flash、Api.call、KeyTiers、window.UserKeysCtx、
        window.UserKeyCompat（字段兼容弹窗，可选）
   ============================================================ */
'use strict';

const UserKeysDialogSettings = (() => {

  /** 密钥设置：把封顶/档位/DS/熔断/用途/启停收进一个弹窗，行内只留「设置 + 删除」 */
  function openSettings(key) {
    const { loadKeys, money } = window.UserKeysCtx;
    // 切换类接口按「传入的目标值」写库，字段缺失时后端当 0 处理，必须显式传目标值
    const act = async (route, value, label) => {
      const body = { id: key.id };
      if (route === 'key_toggle') body.enabled = value;
      else body.value = value;
      try {
        await Api.call('/api/user.php?route=' + route, { method: 'POST', body, csrf: true });
        App.flash(label); loadKeys();
      } catch (e) { /* Api 已提示 */ }
    };
    const close = App.modal(`
      <div class="modal" style="max-width:480px;">
        <button class="modal-close" data-close>×</button>
        <h3>密钥设置 · ${App.esc(key.name || '')}</h3>
        <p class="key-settings-note">当前已消费 ${money(key.quota_used)} 元 · ${key.enabled ? '启用中' : '已停用'}${+key.key_type === 6 ? ' · 反代渠道' : ''}</p>
        <div class="key-settings-grid">
          <button class="btn ghost" data-set="tiers">改档位 / 反代</button>
          <button class="btn ghost" data-set="quota">消费封顶</button>
          <button class="btn ghost" data-set="ds">${key.ds_opt ? '关闭' : '开启'} DeepSeek 优化</button>
          <button class="btn ghost" data-set="rep">${key.rep_detect ? '关闭' : '开启'} 复读熔断</button>
          <button class="btn ghost" data-set="prefer">改为${key.prefer === 'coding' ? '聊天' : '编程'}倾向</button>
          <button class="btn ghost" data-set="compat" title="上游不支持某参数时怎么办：仅转换 / 转换+保底 / 原样透传">字段兼容</button>
          <button class="btn ghost" data-set="limit" title="每分钟请求上限 + 内容超长时怎么办">限速与超长处理</button>
          <button class="btn ghost" data-set="toggle">${key.enabled ? '停用' : '启用'}密钥</button>
        </div>
        <div class="modal-actions">
          <button type="button" class="btn ghost" data-close>关闭</button>
        </div>
      </div>`);
    document.querySelectorAll('[data-set]').forEach(btn => btn.addEventListener('click', async () => {
      const what = btn.dataset.set;
      close();
      if (what === 'tiers') { UserKeysDialogTiers.openTiers(key); return; }
      if (what === 'quota') { openQuota(key); return; }
      if (what === 'ds') { await act('key_ds_toggle', key.ds_opt ? 0 : 1, '已切换 DeepSeek 优化'); return; }
      if (what === 'rep') { await act('key_rep_toggle', key.rep_detect ? 0 : 1, '已切换复读熔断'); return; }
      if (what === 'prefer') { await act('key_prefer_toggle', key.prefer === 'coding' ? 'chat' : 'coding', '已切换用途'); return; }
      if (what === 'compat') { window.UserKeyCompat.open(key); return; }
      if (what === 'limit') { openLimit(key); return; }
      await act('key_toggle', key.enabled ? 0 : 1, '已切换状态');
    }));
  }

  function openQuota(key) {
    const { T, money, loadKeys } = window.UserKeysCtx;
    const close = App.modal(`
      <div class="modal" style="max-width:420px;">
        <button class="modal-close" data-close>×</button>
        <h3>消费封顶 · ${T(key.name)}</h3>
        <p class="modal-sub">该密钥已累计消费 <b>${money(key.quota_used)}</b> 元；封顶指单密钥累计消费上限，0=不限，扣费仍从本人余额走。</p>
        <label>封顶金额（元，0=不限）</label>
        <input type="number" step="0.01" min="0" id="quota-input" value="${key.quota_limit}" style="padding:8px 12px;width:100%;">
        <div class="modal-actions">
          <button type="button" class="btn ghost" data-close>取消</button>
          <button type="button" class="btn primary" id="quota-save">保存</button>
        </div>
      </div>`);
    document.getElementById('quota-save').addEventListener('click', async () => {
      const v = +document.getElementById('quota-input').value;
      try {
        await Api.call('/api/user.php?route=key_quota', {
          method: 'POST', csrf: true, body: { id: key.id, quota_limit: v },
        });
        App.flash('已更新封顶');
        close();
        loadKeys();
      } catch (e) { App.flash(e.message || '保存失败', true); }
    });
  }

  // openLimit 限速与超长处理（每分钟上限 + 内容超长时怎么办）
  //
  // 为什么放在密钥级而不是全局：内容超长是否允许裁剪，直接决定
  // 「我的历史会不会被悄悄删掉」，这是用户自己的偏好，不该由管理员一刀切。
  // 三态取值与后端 client_keys.trim_accept 完全一致。
  function openLimit(key) {
    const { T, loadKeys } = window.UserKeysCtx;
    const cur = +key.trim_accept;
    const curTrim = cur === 0 ? '0' : (cur === 1 ? '1' : '-1');
    const curRpm = +(key.rpm_limit || 0);
    const rpmText = curRpm < 0 ? '不限' : (curRpm > 0 ? curRpm + ' 次/分' : '按等级默认');
    const close = App.modal(`
      <div class="modal" style="max-width:460px;">
        <button class="modal-close" data-close>×</button>
        <h3>限速与超长处理 · ${T(key.name)}</h3>
        <p class="modal-sub">当前：每分钟 ${rpmText}</p>

        <label>内容超长时怎么办</label>
        <select id="lim-trim" style="padding:8px 12px;width:100%;margin-bottom:6px;">
          <option value="-1" ${curTrim === '-1' ? 'selected' : ''}>跟随站点默认（推荐）</option>
          <option value="0" ${curTrim === '0' ? 'selected' : ''}>直接报错，不要删我的历史</option>
          <option value="1" ${curTrim === '1' ? 'selected' : ''}>允许自动删掉最早的对话</option>
        </select>
        <p class="modal-sub" style="margin-top:0;">
          选「直接报错」：内容超过模型能吃的量时，你会收到明确的错误提示，
          告诉你超了多少、该怎么改。<b>历史一条都不会被删。</b><br>
          选「允许删掉」：网关会从最早的对话开始删除，直到能塞进去为止。
          好处是请求能成功，代价是模型会忘记前面说过什么。
        </p>

        <label>每分钟请求上限（0 = 按等级默认，-1 = 不限）</label>
        <input type="number" id="lim-rpm" min="-1" value="${curRpm}" style="padding:8px 12px;width:100%;">
        <p class="modal-sub" style="margin-top:0;">
          账号与 IP 用同一套阈值：同一账号超限会被拦，同一 IP 换多个账号也会被拦。
          你自己设的值不能超过所在等级的上限。
        </p>

        <div class="modal-actions">
          <button type="button" class="btn ghost" data-close>取消</button>
          <button type="button" class="btn primary" id="lim-save">保存</button>
        </div>
      </div>`);
    document.getElementById('lim-save').addEventListener('click', async () => {
      const trim = +document.getElementById('lim-trim').value;
      const rpm = +document.getElementById('lim-rpm').value;
      try {
        await Api.call('/api/user.php?route=key_limit_update', {
          method: 'POST', csrf: true,
          body: { id: key.id, trim_accept: trim, rpm_limit: rpm },
        });
        App.flash('已保存');
        close();
        loadKeys();
      } catch (e) { App.flash(e.message || '保存失败', true); }
    });
  }

  return { openSettings, openQuota };
})();
