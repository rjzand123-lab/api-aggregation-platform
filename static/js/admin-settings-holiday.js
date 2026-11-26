/* 管理端 · 系统设置 · 节假日空闲时段半价卡片
 *
 * 后端：GET /api/admin.php?route=holiday_settings
 *        → { mode, options:[{v,label}], holidays, note }
 *       POST /api/admin.php?route=holiday_set { mode, holidays }
 *
 * 需求（2026-11-27）：仅国庆与春节两个假期的**空闲时段**，单价在源自己
 * 配置的谷价基础上再乘 0.5。开关三态：仅 DeepSeek（默认）/ 全站 / 关闭。
 *
 * 为什么默认「仅 DeepSeek」：这个折扣本质是对齐 DeepSeek 官方的节假日
 * 优惠，其他厂商没有对应政策，全站默认会直接吃掉平台利润。
 */
'use strict';

const AdminSettingsHoliday = (() => {
  const T = App.esc;

  /** 卡片骨架 */
  function card(h) {
    const opts = (h.options || []).map(o =>
      `<option value="${T(o.v)}"${h.mode === o.v ? ' selected' : ''}>${T(o.label)}</option>`
    ).join('');
    return `
      <div class="card" id="card-holiday">
        <div class="card-h"><div class="card-t">节假日半价</div></div>
        <p class="card-note">${T(h.note || '')}</p>

        <div class="fld">
          <label>生效范围</label>
          <select id="hd-mode">${opts}</select>
          <p class="hint">空闲时段单价在「源配置的谷价」基础上再乘 0.5；高峰时段不适用。</p>
        </div>

        <div class="fld">
          <label>节假日日期表 <span class="fld-tip">YYYY-MM-DD，逗号分隔</span></label>
          <textarea id="hd-holidays" rows="4" placeholder="2026-10-01,2026-10-02,2026-02-17,2026-02-18">${T(h.holidays || '')}</textarea>
          <p class="hint">国庆（10-01~10-07）已内置识别，无需填写。春节按农历每年不同，<b>必须每年在此补填</b>；不填则该年春节不生效。</p>
        </div>

        <div class="modal-actions">
          <button type="button" class="btn primary" id="hd-save">保存</button>
        </div>
      </div>`;
  }

  /** 绑定保存动作 */
  function mount(root) {
    const btn = root.querySelector('#hd-save');
    if (!btn) return;
    btn.addEventListener('click', async () => {
      const mode = root.querySelector('#hd-mode').value;
      const holidays = root.querySelector('#hd-holidays').value;
      btn.disabled = true;
      try {
        await Api.call('/api/admin.php?route=holiday_set', {
          method: 'POST',
          body: { mode, holidays },
          csrf: true,
        });
        App.flash('已保存');
      } catch (e) {
        AdminCommon.apiErr(e);
      } finally {
        btn.disabled = false;
      }
    });
  }

  return { card, mount };
})();
