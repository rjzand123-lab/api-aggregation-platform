/* ============================================================
   个人中心 · 密钥管理 — 弹窗「密钥设置」与「消费封顶」
   ------------------------------------------------------------
   本文件从 user-keys-dialogs.js 拆出，原文件超 200 行硬上限。
   拆法（片段模块 + 主模块编排）：
     本文件        密钥设置面板（封顶/档位/DS/熔断/用途/启停入口）+ 消费封顶弹窗
     -create.js    创建密钥
     -tiers.js     改档位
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
    const { loadKeys, money, me } = window.UserKeysCtx;
    // 新后端未重启时（静态资源已更新），隐藏旧接口不会保存的项，
    // 避免「提示成功但值没变」。me.key_create_prefs 由新后端下发。
    const supportsNewPrefs = !!(me && me.key_create_prefs);
    // 切换类接口按「传入的目标值」写库，字段缺失时后端当 0 处理，必须显式传目标值
    const act = async (route, value, label) => {
      const body = { id: key.id };
      if (route === 'key_toggle') body.enabled = value;
      else body.value = value;
      try {
        await Api.call('/api/user?route=' + route, { method: 'POST', body, csrf: true });
        App.flash(label); loadKeys();
      } catch (e) { /* Api 已提示 */ }
    };
    const close = App.modal(`
      <div class="modal" style="max-width:480px;">
        <button class="modal-close" data-close>×</button>
        <h3>密钥设置 · ${App.esc(key.name || '')}</h3>
        <p class="key-settings-note">当前已消费 ${money(key.quota_used)} 元 · ${key.enabled ? '启用中' : '已停用'}</p>
        <div class="key-settings-grid">
          <button class="btn ghost" data-set="tiers">改档位</button>
          <button class="btn ghost" data-set="quota">${supportsNewPrefs ? '限额设置（消费 / 每日）' : '消费封顶'}</button>
          <button class="btn ghost" data-set="ds">${key.ds_opt ? '关闭' : '开启'} DeepSeek 优化</button>
          <button class="btn ghost" data-set="rep">${key.rep_detect ? '关闭' : '开启'} 复读熔断</button>
          <button class="btn ghost" data-set="prefer">改为${key.prefer === 'coding' ? '聊天' : '编程'}倾向</button>
          <button class="btn ghost" data-set="compat" title="上游不支持某参数时怎么办：仅转换 / 转换+保底 / 原样透传">字段兼容</button>
          <button class="btn ghost" data-set="trim" title="请求超过上游真实窗口时：关闭=直接报错并告知超了多少；开启=自动裁掉最早的历史后放行（回答会变浅）">${+key.trim_accept === 1 ? '关闭' : '开启'}接受降智（超长裁剪）</button>
          ${supportsNewPrefs ? `<button class="btn ghost" data-set="dshsession" title="用 dsh 客户端时不带会话标识会怎样：关闭=直接报错并教你怎么配；开启=接受随机分配账号（同一对话可能在多账号间切换）">${+key.dsh_session_accept === 1 ? '关闭' : '开启'}接受随机分配账号</button>` : ''}
          ${supportsNewPrefs ? `<button class="btn ghost" data-set="autogen" title="客户端未发送会话 ID 时，由平台按首条消息+时间戳生成会话 ID（上游接续依赖会话 ID）。风险提示：该功能存在缺陷，可能导致会话串/绘画串；客户端已发送会话 ID 时不会生成，仅在未发送且开启时生成">${+key.auto_gen_session_id === 1 ? '关闭' : '开启'}平台生成会话 ID</button>` : ''}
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
      if (what === 'dshsession') {
        // dsh 无会话头时的处置（2026-12-10）。关=拒绝并提示怎么配；开=接受随机分配。
        const next = +key.dsh_session_accept === 1 ? 0 : 1;
        try {
          await Api.call('/api/user?route=key_limit_update', {
            method: 'POST', csrf: true, body: { id: key.id, dsh_session_accept: next },
          });
          App.flash(next === 1
            ? '已开启：同一对话可能在多个账号间切换（接受随机分配）'
            : '已关闭：dsh 不带会话标识时会直接报错，并提示如何配置');
          loadKeys();
        } catch (e) { App.flash(e.message || '保存失败', true); }
        return;
      }
      if (what === 'autogen') {
        // 平台生成会话 ID（2026-12-25）。仅在客户端未发送会话 ID 时生效；
        // 该功能存在缺陷，可能导致会话串/绘画串。
        const next = +key.auto_gen_session_id === 1 ? 0 : 1;
        try {
          await Api.call('/api/user?route=key_limit_update', {
            method: 'POST', csrf: true, body: { id: key.id, auto_gen_session_id: next },
          });
          App.flash(next === 1
            ? '已开启：客户端未发送会话 ID 时由平台生成（可能导致会话串/绘画串，优先配置 X-Session-Id）'
            : '已关闭：客户端未发送会话 ID 时不再由平台生成');
          loadKeys();
        } catch (e) { App.flash(e.message || '保存失败', true); }
        return;
      }
      if (what === 'trim') {
        // 接受降智：密钥级开关（2026-11-30）。关=超长直接报错，开=裁掉最早的历史后放行。
        const next = +key.trim_accept === 1 ? 0 : 1;
        try {
          await Api.call('/api/user?route=key_limit_update', {
            method: 'POST', csrf: true, body: { id: key.id, trim_accept: next },
          });
          App.flash(next === 1 ? '已开启：超长会裁掉最早的对话' : '已关闭：超长会直接报错并提示怎么改');
          loadKeys();
        } catch (e) { App.flash(e.message || '保存失败', true); }
        return;
      }
      await act('key_toggle', key.enabled ? 0 : 1, '已切换状态');
    }));
  }

  function openQuota(key) {
    const { T, money, loadKeys, me } = window.UserKeysCtx;
    const supportsDaily = !!(me && me.key_create_prefs);
    const close = App.modal(`
      <div class="modal" style="max-width:460px;">
        <button class="modal-close" data-close>×</button>
        <h3>限额设置 · ${T(key.name)}</h3>
        <p class="modal-sub">该密钥已累计消费 <b>${money(key.quota_used)}</b> 元。两项限额相互独立：消费封顶管累计花多少钱，每日上限管每天能请求多少次；0 都表示不限。</p>
        <form id="quota-form">
          <div class="row">
            <div class="ff">
              <input type="number" step="0.01" min="0" id="quota-input" value="${key.quota_limit}" placeholder=" ">
              <label>消费封顶（元，0=不限）</label>
            </div>
            ${supportsDaily ? `<div class="ff">
              <input type="number" step="1" min="0" id="daily-input" value="${+key.daily_limit || 0}" placeholder=" ">
              <label>每日请求上限（0=不限）</label>
            </div>` : ''}
          </div>
          <button type="submit" hidden aria-hidden="true" tabindex="-1"></button>
        </form>
        <div class="modal-actions">
          <button type="button" class="btn ghost" data-close>取消</button>
          <button type="submit" form="quota-form" class="btn primary" id="quota-save">保存</button>
        </div>
      </div>`);
    document.getElementById('quota-form').addEventListener('submit', async ev => {
      ev.preventDefault();
      const v = +document.getElementById('quota-input').value;
      const dailyEl = document.getElementById('daily-input');
      const daily = dailyEl ? Math.max(0, Math.floor(+dailyEl.value || 0)) : 0;
      try {
        await Api.call('/api/user?route=key_quota', {
          method: 'POST', csrf: true,
          body: supportsDaily
          ? { id: key.id, quota_limit: v, daily_limit: daily }
          : { id: key.id, quota_limit: v },
        });
        App.flash('限额已更新');
        close();
        loadKeys();
      } catch (e) { App.flash(e.message || '保存失败', true); }
    });
  }

  return { openSettings, openQuota };
})();
