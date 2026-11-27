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
 *
 * 2026-11-27 改版（需求：「那个日期我希望是做成日期选择器呀，
 * 这个输入框的形式是真不习惯」）：日期表从「逗号分隔文本框」改成
 * **日期选择器 + 已选日期标签**。文本框要求管理员手打 YYYY-MM-DD，
 * 一个数字打错就整批被后端拒绝（后端是整批校验、不静默丢弃），
 * 而且完全看不出「这一年到底填了哪几天」。现在：
 *   · 原生 date input 选日期 → 点「添加」
 *   · 已选日期渲染成可删除的标签（chips），按日期升序
 *   · 提交时仍序列化成逗号分隔字符串，**后端契约不变**
 *
 * **关键修复（同日）**：旧版 mount 在事件回调里用 view.querySelector 取
 * 表单元素。设置页已改成「按钮宫格 → 弹窗」，卡片节点在打开弹窗时被
 * 移到弹窗 slot 里（不在 #app-view 子树内），view.querySelector 一律返回
 * null → 点保存抛异常、什么都不发生。现在统一用 mount 时缓存的节点引用。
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
          <label>节假日日期表 <span class="fld-tip">点日期后按「添加」</span></label>
          <div class="hd-picker">
            <input type="date" id="hd-date">
            <button type="button" class="btn ghost sm" id="hd-add">添加</button>
            <button type="button" class="btn ghost sm" id="hd-clear">清空</button>
          </div>
          <div id="hd-chips" class="hd-chips" data-init="${T(h.holidays || '')}"></div>
          <p class="hint">国庆（10-01~10-07）已内置识别，无需填写。春节按农历每年不同，<b>必须每年在此补填</b>；不填则该年春节不生效。</p>
        </div>

        <div class="modal-actions">
          <button type="button" class="btn primary" id="hd-save">保存</button>
        </div>
      </div>`;
  }

  /** 逗号分隔文本 → 日期数组（去空、去重、升序） */
  function parseDates(text) {
    const seen = new Set();
    String(text || '').split(/[\s,，]+/).forEach(d => {
      if (d) seen.add(d);
    });
    return [...seen].sort();
  }

  /** 日期数组 → 逗号分隔文本（后端契约） */
  function joinDates(list) {
    return list.join(',');
  }

  /** 渲染已选日期标签 */
  function renderChips(container, list) {
    if (!container) return;
    if (!list.length) {
      container.innerHTML = '<span class="hint" style="margin:0;">还没有添加任何日期</span>';
      return;
    }
    container.innerHTML = list.map(d =>
      `<span class="hd-chip">${T(d)}<button type="button" class="hd-chip-x" data-hd-del="${T(d)}" title="移除">×</button></span>`
    ).join('');
  }

  /** 绑定动作 */
  function mount(root) {
    const btn = root.querySelector('#hd-save');
    if (!btn) return;

    // 缓存节点引用（见文件头「关键修复」：弹窗打开后 view.querySelector 失效）
    const cardEl = root.querySelector('#card-holiday');
    if (!cardEl) return;
    const modeEl = cardEl.querySelector('#hd-mode');
    const dateEl = cardEl.querySelector('#hd-date');
    const chipsEl = cardEl.querySelector('#hd-chips');
    const addBtn = cardEl.querySelector('#hd-add');
    const clearBtn = cardEl.querySelector('#hd-clear');

    // 当前已选日期（唯一真相；提交时由此序列化）
    // 初始值来自 card() 写在 #hd-chips 上的 data-init（后端回显的 holidays 文本）
    let dates = parseDates(chipsEl ? chipsEl.dataset.init || '' : '');

    /** 把日期列表同步到标签区 + 内部状态 */
    const sync = () => renderChips(chipsEl, dates);

    sync();

    if (addBtn && dateEl) {
      addBtn.addEventListener('click', () => {
        const v = String(dateEl.value || '').trim();
        if (!v) { App.flash('请先选择日期', true); return; }
        // 格式由原生 date input 保证（YYYY-MM-DD），这里只防重复
        if (dates.includes(v)) { App.flash('该日期已在列表中', true); return; }
        dates.push(v);
        dates.sort();
        dateEl.value = '';
        sync();
      });
    }

    if (clearBtn) {
      clearBtn.addEventListener('click', () => {
        if (!dates.length) return;
        if (!confirm('清空全部节假日日期？春节将不再享受半价，直到重新填写。')) return;
        dates = [];
        sync();
      });
    }

    // 删除单个日期（事件委托，标签是动态生成的）
    if (chipsEl) {
      chipsEl.addEventListener('click', e => {
        const b = e.target.closest('[data-hd-del]');
        if (!b) return;
        const d = b.getAttribute('data-hd-del');
        dates = dates.filter(x => x !== d);
        sync();
      });
    }

    const save = async () => {
      await Api.call('/api/admin.php?route=holiday_set', {
        method: 'POST',
        body: { mode: modeEl ? modeEl.value : '', holidays: joinDates(dates) },
        csrf: true,
      });
      App.flash('已保存');
    };

    btn.addEventListener('click', async () => {
      btn.disabled = true;
      try {
        await save();
      } catch (e) {
        AdminCommon.apiErr(e);
      } finally {
        btn.disabled = false;
      }
    });

    // 「保存本组全部」（见 admin-settings-layout.js 的 settings-save 派发）
    cardEl.addEventListener('settings-save', e => {
      const p = save();
      if (e.detail && typeof e.detail.collect === 'function') e.detail.collect(p);
      e.stopPropagation();
    });
  }

  return { card, mount };
})();
