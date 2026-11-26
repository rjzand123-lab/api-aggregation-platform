/* ============================================================
   管理后台 · 反代渠道 · 单账号可用性测试
   ------------------------------------------------------------
   职责：点账号块里的「测试」按钮 → 从该渠道已勾选的模型里挑一个 →
         真实发一次最小对话 → 把结果（成功/失败都算）显示出来。

   为什么需要：渠道页上的「积分有余额」「模型列表能拉到」都不等于可用。
   账号被上游风控、token 半失效、appId 不配套时，读接口照样 200，
   只有真跑一次对话才暴露。所以这个按钮会**消耗极少量额度**，按钮上标注。

   模型怎么挑（2026-11-26 需求）：用渠道已勾选的模型列表（source.models，
   也就是源弹窗里打了勾的那些）。勾了多个就随机挑一个；只勾了一个就用它；
   一个都没勾则提示先去勾选，不替用户猜。

   依赖：Api.call、App.flash、App.esc
   ============================================================ */
'use strict';

const RelayTraeTest = (() => {

  /** 从已勾选模型里挑一个：多个随机，单个直接用，零个返回空串 */
  function pickModel(models) {
    const list = Array.isArray(models) ? models.filter(m => m && m.id) : [];
    if (!list.length) return '';
    return list[Math.floor(Math.random() * list.length)].id;
  }

  /** 结果文案：成功说清模型/耗时/回复，失败说清原因（含上游错误码） */
  function describe(r) {
    if (!r) return { text: '测试没有返回结果', bad: true };
    const model = r.model || '—';
    const ms = (r.ms === null || r.ms === undefined) ? '—' : r.ms + 'ms';
    if (r.ok) {
      const reply = (r.reply || '').trim();
      return {
        text: '✓ 可用 · ' + model + ' · ' + ms + (reply ? ' · 回复「' + reply + '」' : ''),
        bad: false
      };
    }
    let why = r.reason || '未知原因';
    if (r.error_code) why += '（code ' + r.error_code + '）';
    if (r.http && r.http !== 200) why += '（HTTP ' + r.http + '）';
    return { text: '✗ 不可用 · ' + model + ' · ' + ms + ' · ' + why, bad: true };
  }

  /**
   * 执行一次测试。
   *
   * @param {Element} btn    被点的按钮（从中取 data-src / data-acc）
   * @param {Function} reload 完成后刷新列表
   */
  async function run(btn, reload) {
    const srcId = Number(btn.dataset.src || 0);
    const accKey = btn.dataset.acc || '';
    if (!srcId) { App.flash('找不到该渠道的 ID，请刷新页面重试', true); return; }

    // 模型从同一条明细行里取：detailBody 渲染时把已勾选模型挂在 data-models 上
    const box = btn.closest('[data-detail]');
    let models = [];
    try {
      models = JSON.parse((box && box.dataset.models) || '[]');
    } catch (e) {
      models = [];
    }
    const model = pickModel(models);
    if (!model) {
      App.flash('该渠道没有勾选任何模型：请先在源弹窗的模型列表里勾选后再测', true);
      return;
    }

    const label = btn.textContent;
    btn.disabled = true;
    btn.textContent = '测试中…';
    const out = box ? box.querySelector('[data-test-out="' + accKey + '"]') : null;
    if (out) { out.textContent = '正在用 ' + model + ' 发起真实对话…'; out.style.color = ''; }

    try {
      const r = await Api.call('/api/admin.php?route=trae_test_account', {
        method: 'POST',
        body: { source_id: srcId, account_key: accKey, model },
        csrf: true
      });
      const d = describe(r);
      if (out) {
        out.textContent = d.text;
        out.style.color = d.bad ? 'var(--danger, #e0685f)' : 'var(--ok, #4caf7d)';
      }
      App.flash(d.text, d.bad);
    } catch (e) {
      const msg = '测试失败：' + (e.message || e);
      if (out) { out.textContent = msg; out.style.color = 'var(--danger, #e0685f)'; }
      App.flash(msg, true);
    } finally {
      btn.disabled = false;
      btn.textContent = label;
    }
  }

  return { run, pickModel, describe };
})();
