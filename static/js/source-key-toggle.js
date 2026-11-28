/* ============================================================
   反代渠道 / 普通源 · 账号（上游密钥）启停
   ------------------------------------------------------------
   需求（2026-11-28）：可以给具体某把密钥或某个反代渠道账号禁用，
   禁用后「相当于它不存在」——但数据保留，可随时恢复。

   底层语义早就是对的：source_keys.enabled=0 的密钥不会进入选源候选
   （见 internal/app/sources_part2.go 的 SourceKeysEnabled）。
   缺的是「不用整弹窗保存就能单独切换」的入口。

   为什么必须有独立入口：
     弹窗保存是「全量提交」——提交的 keys 里没出现的行会被删除
     （见 sourcemanage_part3.go 的 saveSourceKeys）。为了禁一个账号
     而走保存流程，风险远大于收益。
   ============================================================ */
'use strict';

const SourceKeyToggle = (() => {

  /**
   * 绑定账号行上的启停按钮
   *
   * @param {Function} adminCall (route, body) => Promise
   *        由调用方注入，复用其 apiBase 与 csrf 处理
   * @param {Function} onChanged 切换成功后回调（通常用来刷新健康徽标）
   */
  function bind(adminCall, onChanged) {
    document.querySelectorAll('.skey-row').forEach(el => bindRow(el, adminCall, onChanged));
  }

  /** 单行绑定（新增账号行时也要调一次） */
  function bindRow(el, adminCall, onChanged) {
    const btn = el.querySelector('.skey-toggle');
    if (!btn || btn.dataset.bound === '1') return;
    btn.dataset.bound = '1';
    btn.addEventListener('click', async () => {
      const keyId = +(el.dataset.keyId || 0);
      if (keyId <= 0) {
        // 尚未保存过的新行：它还没有库内 id，只能通过「不勾启用」表达
        App.flash('该账号尚未保存，请先保存后再单独启停', true);
        return;
      }
      const cur = btn.dataset.enabled === '1';
      const next = !cur;
      btn.disabled = true;
      try {
        await adminCall('source_key_toggle', { id: keyId, enabled: next });
        applyState(el, next);
        App.flash(next ? '已启用该账号' : '已禁用该账号（数据保留，可随时恢复）');
        if (typeof onChanged === 'function') onChanged();
      } catch (e) {
        // Api.call 已提示错误，这里只恢复按钮可用性
      } finally {
        btn.disabled = false;
      }
    });
  }

  /**
   * 把启用状态同步到行内（按钮文案 + 行整体变灰）
   *
   * 为什么要在前端改样式：禁用后该账号「相当于不存在」，
   * 列表里必须一眼看得出来，否则管理员会以为它还在参与转发。
   */
  function applyState(el, enabled) {
    const btn = el.querySelector('.skey-toggle');
    if (btn) {
      btn.dataset.enabled = enabled ? '1' : '0';
      btn.textContent = enabled ? '禁用' : '启用';
      btn.title = enabled
        ? '禁用后该账号不参与转发（数据保留，可随时恢复）'
        : '重新启用该账号，立即恢复参与转发';
    }
    // 复选框与按钮保持一致：两个控件表达同一个状态，不能各说各话
    const onEl = el.querySelector('.skey-on');
    if (onEl) onEl.checked = enabled;
    el.dataset.enabled = enabled ? '1' : '0';
    el.classList.toggle('is-disabled', !enabled);
  }

  /** 按后端返回的 enabled 初始化每一行 */
  function initAll() {
    document.querySelectorAll('.skey-row').forEach(el => {
      const onEl = el.querySelector('.skey-on');
      const enabled = onEl ? onEl.checked : true;
      applyState(el, enabled);
    });
  }

  return { bind, bindRow, applyState, initAll };
})();
