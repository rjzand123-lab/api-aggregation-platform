/* ============================================================
   管理后台 · 系统设置 / 界面显示卡片（admin-settings-ui.js）
   职责：内容区字号 / 导航栏字号 / 标题字号 / 行距四组单选的渲染与保存。
   用法：admin-settings.js 用 AdminSettingsUI.card(u) 取 HTML，
        再由 admin-settings-forms.js 调 AdminSettingsUI.bind() 绑保存按钮。
   依赖：common.js（App.esc / App.flash）、api.js（Api.call）、admin-common.js

   为什么从 admin-settings-basics.js 拆出来：那张卡片原来只有一组单选，拆成四组
   后 basics.js 涨到 208 行（宽容区），而「字号/行距」与同文件里的会话、营销、
   调试开关不是同一件事——继续堆在同一个文件里，下次改字号得先翻过三张卡片。

   为什么四组各自独立而不是一个总开关：导航栏只有一行字，放大 1px 收益最明显；
   正文放大 1px 会连带换行位置、卡片高度全变。一个总开关无论放哪一档，总有一半人
   觉得不对（管理员原话：「导航栏可以放大一个字号，小过头了，之前那个导航栏看着又过大」）。

   为什么只留一个保存按钮：这四项属于同一件事（整站读起来舒不舒服），分四个按钮
   要连点四次、还得记住哪项没保存。后端逐字段独立校验，单个字段非法不会拖累其余三项。
   ============================================================ */
'use strict';

window.AdminSettingsUI = (() => {

  const T = App.esc;

  /** 四个字段名，与后端 ui_display_settings 返回的 key 一一对应 */
  const FIELDS = ['font_content', 'font_nav', 'font_heading', 'line_height'];

  /**
   * 一组单选。
   * 档位与 px 全部来自后端 options[field]，前端不硬编码：加档位或调 px 时只改
   * 后端一张表，否则两处漂移会显示「选了却没有这项」。
   */
  function group(u, field, title, note) {
    const opts = ((u.options || {})[field] || []).map(o => `
      <label style="display:flex;gap:8px;align-items:flex-start;padding:8px 12px;border:1px solid var(--line);border-radius:8px;cursor:pointer;">
        <input type="radio" name="ui_${T(field)}" value="${T(o.key)}" ${u[field] === o.key ? 'checked' : ''} style="margin-top:3px;">
        <span><b>${T(o.label)}</b><span style="display:block;color:var(--ink-dim);font-size:var(--fs-1, 11px);">${T((o.px || []).join(' / '))}</span></span>
      </label>`).join('');
    return `
      <div style="margin-top:16px;">
        <b style="font-size:var(--fs-1, 11px);">${T(title)}</b>
        <p style="margin:4px 0 10px;font-size:var(--fs-1, 11px);color:var(--ink-dim);">${note}</p>
        <div style="display:grid;grid-template-columns:repeat(auto-fit,minmax(160px,1fr));gap:8px;">${opts}</div>
      </div>`;
  }

  /** 界面字号卡片：四组小节 + 一个保存按钮 */
  function card(u) {
    return `
    <div class="card span-2" id="ui-scale-card">
      <b>界面字号</b>
      <p style="margin:8px 0 14px;font-size:var(--fs-1, 11px);color:var(--ink-dim);line-height:1.7;">
        四组各自独立调整，改完<b>刷新页面可见</b>。取值由后端 <code>/ui-scale.css</code>
        动态输出，所有页面共用同一个来源，不需要逐页调整；单页缩放（浏览器 Ctrl +/-）照常可用。
        行距<b>只作用于表格、日志、表单这类密集内容</b>，说明性文字仍用宽松行距，否则整页读起来更挤。
      </p>
      ${group(u, 'font_content', '内容区字号', '表格、列表、卡片正文的字号。')}
      ${group(u, 'font_nav', '导航栏字号', '侧边栏与顶部导航的字号；只有一行字，放大一号最明显。')}
      ${group(u, 'font_heading', '标题字号', '卡片标题与页面标题（三级同时缩放，保持层级差）。')}
      ${group(u, 'line_height', '行距', '只影响表格 / 日志 / 表单等密集内容；说明文字不受影响。')}
      <button class="btn primary" id="ui-scale-save" style="margin-top:16px;">保存界面字号</button>
    </div>`;
  }

  /**
   * 绑定保存按钮。
   *
   * 经**卡片节点**查询而不是 view：卡片打开弹窗时被移进弹窗 slot，已不在
   * #app-view 子树内，view.querySelector 会返回 null（见 admin-settings-forms.js
   * 文件头修复①），表现为「点保存完全没反应」。
   *
   * 四组一次提交，且不预先校验：后端逐字段独立校验、非法只拒那一个字段
   * （响应里的 rejected）。前端再写一份「哪项没选」的判断，等于把后端白名单
   * 复制成第二份规则，两边迟早漂移。未选中的组干脆不提交，后端保持原值。
   */
  function bind() {
    const cardEl = document.getElementById('ui-scale-card');
    const btn = document.getElementById('ui-scale-save');
    if (!cardEl || !btn) return;

    const save = async () => {
      const body = {};
      FIELDS.forEach(f => {
        const cur = cardEl.querySelector(`input[name="ui_${f}"]:checked`);
        if (cur) body[f] = cur.value;
      });
      if (!Object.keys(body).length) throw new Error('未选择任何档位');
      const res = await Api.call('/api/admin.php?route=ui_display_set', {
        method: 'POST', body, csrf: true,
      });
      // 存完不刷新页面：/ui-scale.css 是 no-cache，下次加载自然拿到新值；
      // 整页重载会把管理员其它未保存的改动冲掉。
      const bad = (res && res.data && res.data.rejected) || [];
      App.flash(bad.length
        ? '部分已保存，但 ' + bad.join(' / ') + ' 的取值不被接受（刷新页面生效）'
        : '界面字号已保存（刷新页面生效）');
    };

    btn.addEventListener('click', async () => {
      try { await save(); } catch (err) { AdminCommon.apiErr(err); }
    });
    // 弹窗底部的「保存本组全部」也走同一个函数，避免两份逻辑漂移
    cardEl.addEventListener('settings-save', e => {
      const p = save();
      if (e.detail && typeof e.detail.collect === 'function') e.detail.collect(p);
      e.stopPropagation();
    });
  }

  return { card, bind };
})();
