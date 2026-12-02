/* ============================================================
   管理后台 · 系统设置 /「限速」卡片（admin-settings-rpm.js）

   职责：配置各级用户每分钟的默认请求上限（初级/中级/高级/最高）。
   后端：GET  /api/admin.php?route=rpm_settings → { rpm_level_0..3, level_names }
         POST /api/admin.php?route=rpm_set      → { saved:{…} }

   为什么单独一张卡而不是塞进「质量保障」：
   这是**限流**（保护本站），与质量保障的「观察/拦截」是两回事，
   且它直接影响用户能不能调通，运营需要一眼找到。
   ============================================================ */
'use strict';

const AdminSettingsRpm = (() => {

  /**
   * 生成卡片 HTML
   * @param {object} s rpm_settings 返回值
   */
  function card(s) {
    const names = s.level_names || ['初级', '中级', '高级', '最高'];
  // IP 维度阈值：未配置时留空，由后端回落常量（不在前端硬编码会漂移的值）
    const ipLimit = s.rpm_ip_limit === undefined ? '' : s.rpm_ip_limit;
    const rows = names.map((name, level) => {
      const key = 'rpm_level_' + level;
      const v = s[key];
      return `<div class="ff" style="margin-bottom:10px;">
        <input type="number" name="${key}" value="${v}" min="-1" step="1" placeholder=" ">
        <label>${name}（-1 = 不限）</label>
      </div>`;
    }).join('');

    return `<div class="card">
      <h3>每分钟限速</h3>
      <p class="modal-sub">
        每个用户每分钟最多能请求多少次。<strong>账号维度按等级取值</strong>：
        同一账号超限会被拦；同一 IP 换多个账号也会被拦（防多开绕过）。
        超限直接拒绝并告诉用户怎么改，不会静默丢弃。
      </p>
      <p class="modal-sub">
        这是「我们限用户」，与「上游嫌我们太快→自动换账号」是两套独立机制，
        互不替代。填 -1 表示该等级不限制。
      </p>
      ${rows}
      <div class="ff" style="margin:16px 0 10px;">
        <input type="number" name="rpm_ip_limit" value="${ipLimit}" min="-1" step="1" placeholder=" ">
        <label>IP 维度（-1 = 不限）</label>
      </div>
      <button class="btn" id="rpm-save">保存</button>
      <p class="modal-sub" style="margin-top:8px;">
        IP 维度<strong>不分等级</strong>：它管的是「同一个出口整体能打多少」，
        与上面的等级阈值各自独立判定，任一超限即拒绝。
        它也是等级填 -1（不限）时唯一还起作用的闸门，不要也填 -1。
      </p>
    </div>`;
  }

  /** 绑定保存事件 */
  function mount(view) {
    const btn = view.querySelector('#rpm-save');
    if (!btn) return;
    btn.addEventListener('click', async () => {
      const body = {};
      view.querySelectorAll('input[name^="rpm_level_"], input[name="rpm_ip_limit"]').forEach(el => {
        // 空值不提交：后端拒绝 0（0 在本处无意义），留空应表示「保持原值」，
        // 由后端回落默认常量，而不是被当成一次非法写入。
        if (el.value === '') return;
        body[el.name] = +el.value;
      });
      try {
        await Api.call('/api/admin.php?route=rpm_set', body);
        App.flash('已保存', 'ok');
      } catch (e) {
        App.flash(e.message || '保存失败', 'err');
      }
    });
  }

  return { card, mount };
})();
