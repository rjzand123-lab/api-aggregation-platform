/* ============================================================
   管理后台 · 系统设置 /「限速」卡片（admin-settings-rpm.js）

   职责：配置各**档位**每分钟的默认请求上限（初级/中级/高级/最高）。

   2026-12-08：口径从「按用户等级」改为「按生效档位」。用户等级已恒定
   为一，限速改由密钥档位决定（10 / 20 / 30 / 45），买高档包才拿到更宽
   的限速。键名仍是 rpm_level_N（库里已有历史值，改名会作废配置）。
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
    // 兜底用四档名：后端正常情况下会下发 level_names（见 rpmTierNames）。
    const names = s.level_names || ['初级', '中级', '高级', '最高'];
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
        每个<strong>档位</strong>每分钟最多能请求多少次（按用户手上密钥的档位算，
        不是按账号）。<strong>账号与 IP 用同一套阈值</strong>：
        同一账号超限会被拦；同一 IP 换多个账号也会被拦（防多开绕过）。
        超限直接拒绝并告诉用户怎么改，不会静默丢弃。
      </p>
      <p class="modal-sub">
        这是「我们限用户」，与「上游嫌我们太快→自动换账号」是两套独立机制，
        互不替代。填 -1 表示该等级不限制。
      </p>
      ${rows}
      <button class="btn" id="rpm-save">保存</button>
      <p class="modal-sub" style="margin-top:8px;">
        IP 维度与账号维度<strong>共用同一套等级阈值</strong>：同一 IP 上多开
        账号无法突破单账号的配额上限。等级填 -1（不限）时两个维度同时放行。
      </p>
    </div>`;
  }

  /**
   * 把保存接口返回的实际值回填到输入框
   *
   * 后端返回形如 { rpm_level_0: 10, rpm_level_1: 50 }（只含本次提交的键）。
   * 只回填返回里有的键：没提交的键保持原样，不能拿空值覆盖。
   */
  function applySaved(inputs, res) {
    if (!res || typeof res !== 'object') return;
    inputs.forEach(el => {
      const v = res[el.name];
      if (typeof v === 'number' && isFinite(v)) el.value = v;
    });
  }

  /**
   * 提交保存（按钮与「保存本组全部」共用这一份）
   *
   * 出错时**往外抛**：卡片自己的按钮负责 catch 并提示，
   * 弹窗底部的「保存本组全部」靠 reject 统计「有几项失败」。
   */
  async function save(inputs) {
    const body = {};
    inputs.forEach(el => {
      // 空值不提交：后端拒绝 0（0 在本处无意义），留空应表示「保持原值」，
      // 而不是被当成一次非法写入。
      if (el.value === '') return;
      body[el.name] = +el.value;
    });
    // method/body/csrf 缺一不可：Api.call 默认 GET，而 rpm_set 未登记
    // ro，requireWriteMethodRO 会回 405「该接口仅支持 POST」。
    const res = await Api.call('/api/admin.php?route=rpm_set', {
      method: 'POST', body, csrf: true,
    });
    // 把后端实际落库的值回填到输入框（2026-12-06 加）：
    // 保存若因任何原因没写进去，回填能让「保存了什么」当场可见。
    applySaved(inputs, res);
    App.flash('已保存', 'ok');
  }

  /** 绑定保存事件（本卡按钮 + 本组一键保存） */
  function mount(view) {
    const btn = view.querySelector('#rpm-save');
    if (!btn) return;
    // 缓存输入框引用：打开弹窗后卡片被搬出 #app-view，view.querySelectorAll
    // 会返回空列表 → 保存变成一个空 body 的请求（2026-12-08 修）
    const inputs = Array.from(view.querySelectorAll('input[name^="rpm_level_"]'));
    btn.addEventListener('click', async () => {
      try {
        await save(inputs);
      } catch (e) {
        App.flash(e.message || '保存失败', 'err');
      }
    });
    // 2026-12-08：让「保存本组全部」也提交这张卡（此前完全没反应）
    AdminSettingsLayout.wireSave(btn.closest('.card'), () => save(inputs));
  }

  return { card, mount };
})();
