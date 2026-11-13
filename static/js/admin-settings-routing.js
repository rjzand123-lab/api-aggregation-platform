/* ============================================================
   管理后台 · 系统设置 /「路由与模型 ID」卡片（admin-settings-routing.js）
   职责：渲染两个运行时开关 + 切换即保存（无需改数据库/重启）
   后端：GET  /api/admin.php?route=routing_settings  → { use_abilities, expose_bare }
         POST /api/admin.php?route=routing_set       → { message }
   用法：admin-settings-20261110.js 先 card(初始值) 拼进页面，再 mount(view) 绑定事件。
   依赖：common.js（App.esc / App.flash）、api.js（Api.call）、admin-common.js
   ============================================================ */
'use strict';

const AdminSettingsRouting = (() => {

  /** 当前对外模型 ID 形态的徽标，让「裸名 / 档位前缀」一眼可见 */
  const bareBadge = on => on
    ? '<span class="badge on" id="routing-bare-badge">当前：兼容裸名调用</span>'
    : '<span class="badge mid" id="routing-bare-badge">当前：档位前缀</span>';

  /**
   * 生成卡片 HTML
   * @param {{use_abilities:number, expose_bare:number}} r routing_settings 返回值
   *        （读取失败时由调用方给默认值 0 / 1，避免整页设置被一个开关拖垮）
   */
  function card(r) {
    const abilities = +r.use_abilities === 1;
    const bare = +r.expose_bare === 1;
    return `
    <div class="card span-2" style="padding:18px 20px;" id="routing-card">
      <div style="display:flex;align-items:center;gap:10px;flex-wrap:wrap;">
        <b>路由与模型 ID</b>
        ${bareBadge(bare)}
      </div>
      <p style="margin:8px 0 14px;font-size:12.5px;color:var(--ink-dim);line-height:1.7;">
        两个开关都是<b>运行时生效</b>的：切换即保存，不需要改数据库，也不用重启服务。
        开关后端行为与设置页其它项一致，仅管理员可改。
      </p>
      <div style="display:grid;grid-template-columns:repeat(auto-fit,minmax(300px,1fr));gap:18px;">
        <div>
          <label class="sw">
            <input type="checkbox" id="routing-abilities" ${abilities ? 'checked' : ''}>
            <span class="sw-track"><span class="sw-knob"></span></span>
            <span class="sw-label">路由用 abilities 索引</span>
          </label>
          <p class="sw-note" style="display:block;margin:8px 0 0;line-height:1.7;">
            开启后选源走预建索引（上游多了更快）；关闭则回退逐源扫描（旧逻辑）。<br>
            索引在保存 API 源时自动重建。
          </p>
        </div>
        <div>
          <label class="sw">
            <input type="checkbox" id="routing-bare" ${bare ? 'checked' : ''}>
            <span class="sw-track"><span class="sw-knob"></span></span>
            <span class="sw-label">兼容裸模型名调用</span>
          </label>
          <p class="sw-note" style="display:block;margin:8px 0 0;line-height:1.7;">
            /v1/models 的模型 ID <b>始终</b>按「模型命名模式」输出（档位前缀或族前缀）；<br>
            此开关只决定是否额外接受<b>裸模型名</b>调用，方便旧客户端过渡；关闭后只认列表里的完整 ID。
          </p>
        </div>
      </div>
    </div>`;
  }

  /**
   * 绑定开关事件（切换即保存）
   * @param {HTMLElement} view 设置页容器（#app-view）
   */
  function mount(view) {
    const abilities = view.querySelector('#routing-abilities');
    const bare = view.querySelector('#routing-bare');
    if (!abilities || !bare) { return; }

    /**
     * 提交单个开关
     * @param {HTMLInputElement} el    触发开关
     * @param {string}           field 契约字段名（use_abilities / expose_bare）
     * @param {Function}         after 保存成功后的附属 UI 更新
     */
    const save = async (el, field, after) => {
      const on = el.checked ? 1 : 0;
      el.disabled = true;                       // 防连点：请求期间禁用
      try {
        await Api.call('/api/admin.php?route=routing_set', {
          method: 'POST',
          body: { [field]: on },
          csrf: true,
        });
        after(on);
        App.flash('已保存');
      } catch (err) {
        el.checked = !el.checked;               // 失败把开关拨回原状态
        AdminCommon.apiErr(err);
      } finally {
        el.disabled = false;
      }
    };

    // 索引开关：无附属 UI，仅切换自身状态
    abilities.addEventListener('change', () => save(abilities, 'use_abilities', () => {}));

    // 裸名开关：成功后同步卡片顶部徽标（裸名 / 档位前缀）
    bare.addEventListener('change', () => {
      const on = bare.checked ? 1 : 0;
      save(bare, 'expose_bare', () => {
        const badge = document.getElementById('routing-bare-badge');
        if (badge) { badge.outerHTML = bareBadge(on); }
      });
    });
  }

  return { card, mount };
})();
