/* ============================================================
   管理后台 · 客户端密钥 / 新建密钥弹窗 + 创建结果展示
   本文件从 admin-keys.js 拆出（原文件 330 行 > 200 行硬上限）。
   职责：新建表单（用户下拉切换重算可勾档位）、提交创建、
        「密钥已创建」的一次性明文展示。
   用法：admin-keys.js 的「＋ 新建密钥」调 open({ users, reload, apiErr })。
   依赖：App.modal / App.flash / App.copyText、Api.call、key-tiers.js
   ============================================================ */
'use strict';

window.AdminKeysCreate = (() => {
  const T = App.esc;

  /** 四个模型档位的完整掩码（bit0-3）——全部可勾，见 syncTiers 注释 */
  const ALL_TIER_MASK = 15;

  /** 用户等级顶格值（0 初级 / 1 中级 / 2 高级 / 3 最高），与后端 app.LevelMax 一致 */
  function LevelMaxForUI() { return 3; }

  /** 新建弹窗入口 */
  function open(ctx) {
    const { users, reload, apiErr } = ctx;
    const lv = { 0: LevelMaxForUI() }; // 超级密钥（不绑定用户）视为顶格
    users.forEach(u => { lv[u.id] = +u.level || 0; });
    const close = App.modal(`
      <div class="modal">
        <button class="modal-close" data-close>×</button>
        <h3>新建密钥</h3>
        <div class="modal-sub">四个模型档位全部可勾；超出所属用户等级的档位按跨档倍率加价。不绑定用户=超级密钥（全权限）。</div>
        <form id="key-form">
          <div class="row">
            <div class="ff">
              <input type="text" name="name" placeholder=" " required>
              <label>备注名</label>
            </div>
            <div class="ff">
              <input type="number" name="daily_limit" value="0" min="0" placeholder=" ">
              <label>每日上限（0=不限）</label>
            </div>
          </div>
          <div class="row">
            <div class="ff">
              <input type="number" name="rpm_limit" value="0" min="0" placeholder=" ">
              <label>每分钟上限（0=按等级默认，-1=不限）</label>
            </div>
            <div class="ff">
              <select name="trim_accept">
                <option value="-1">跟随全站设置</option>
                <option value="0">内容超长时报错</option>
                <option value="1">内容超长时自动裁剪</option>
              </select>
              <label>内容超长怎么办</label>
            </div>
          </div>
          <div class="ff">
            <select name="user_id">
              <option value="0">— 超级密钥（全权限）—</option>
              ${users.map(u => '<option value="' + u.id + '">' + T(u.username) + '（' + KeyTiers.levelName(u.level) + '）</option>').join('')}
            </select>
            <label>所属用户</label>
          </div>
          <label>模型档位（可多选）</label>
          <div id="key-tier-box"></div>
          <label id="relay-wrap" style="margin-top:8px;"><input type="checkbox" name="relay" value="1"> 反代渠道（等同最高档；可与档位同时生效，只勾反代=纯反代密钥）</label>
          <div class="ff">
            <select name="prefer">
              <option value="chat">聊天/通用（默认排序：免费优先→速度快优先）</option>
              <option value="coding">编程倾向（模型按编程参考分从高到低）</option>
            </select>
            <label>使用倾向（影响模型列表排序）</label>
          </div>
          <label><input type="checkbox" name="ds_opt" value="1"> 启用 DeepSeek 优化（自动注入 thinking + temperature=0.1）</label>
          <label><input type="checkbox" name="rep_detect" value="1"> 启用复读熔断（检测到模型复读死循环时强制截断，防止烧额度；默认关=原样透传）</label>
          <p class="modal-sub" style="margin-top:10px;">密钥由系统自动生成，创建时只展示一次，之后无法找回。</p>
          <div class="modal-actions">
            <button type="button" class="btn ghost" data-close>取消</button>
            <button type="submit" class="btn primary">创建</button>
          </div>
        </form>
      </div>`);
    const form = document.getElementById('key-form');
    const box = document.getElementById('key-tier-box');
    const syncTiers = () => {
      const lvl = lv[+form.user_id.value] ?? 0;
      // 档位全部可勾（2026-11-27）：不再按用户等级置灰。
      //
      // 新口径是「超出等级的档位按跨档倍率加价」（后端 crosstier.go：
      // 跨 1 档 ×1.3 / 跨 2 档 ×1.6 / 跨 3 档 ×2.0），而不是「没权限就不能勾」。
      // 用户端建密钥早已按此放开（user-keys-dialogs-create.js 的 allowedMaskOf
      // 直接返回 15），管理端却还在按等级裁剪——同一个用户在两端能勾的档位
      // 不一致，且管理员无法替初级用户建一把「可用但加价」的最高档密钥。
      //
      // 默认只勾「等级自带档位」：勾选全部会让新建的密钥默认带上最高档，
      // 用户一调用最高档模型就按 ×2.0 计费——他并没有主动选择这个加价。
      // 想用更高档位必须显式勾选，这是「加价需知情」的最小要求。
      //
      // 安全边界不变：余额不足仍由 billing_enforce 在计费处拦截，
      // 不存在「白用最高档」。
      // 第 4 参：所选用户是否贡献者（决定「专享」是否显示为只读已勾）
      const contrib = !!(users.find(u => +u.id === +form.user_id.value) || {}).is_contributor;
      KeyTiers.render(box, ALL_TIER_MASK, KeyTiers.listOf(KeyTiers.allowedMask(lvl)), contrib);
      // 反代勾选框：**所有用户都可见**（2026-11-27）。
      //
      // 旧判断是 lvl >= 4，而等级已压缩成 0..3（最高=3），该条件**永远为假**
      // ——反代勾选框在管理端从来没出现过。
      //
      // 现在反代渠道等同最高档，能否访问由「勾了最高档 + 跨档倍率」决定，
      // 不再需要单独的等级门槛，因此勾选框对所有用户可见。
      // 后端 resolveKeyCreatePerms 也不再按等级拒绝（见 userapi_part5.go）。
      const rw = document.getElementById('relay-wrap');
      if (rw) { rw.style.display = ''; }
    };
    syncTiers();
    form.user_id.addEventListener('change', syncTiers);
    form.addEventListener('submit', e => submit(e, box, close, { reload, apiErr }));
  }

  // 提交新建：反代与档位并存（反代发 key_type=6，同时带上 tiers；纯反代可不勾档位）
  async function submit(e, box, close, ctx) {
    const { reload, apiErr } = ctx;
    e.preventDefault();
    const f = e.target;
    const relay = !!(f.relay && f.relay.checked);
    const body = {
      name: f.name.value.trim(),
      user_id: +f.user_id.value,
      daily_limit: +f.daily_limit.value,
      rpm_limit: +f.rpm_limit.value,
      trim_accept: +f.trim_accept.value,
      ds_opt: f.ds_opt && f.ds_opt.checked ? 1 : 0,
      rep_detect: f.rep_detect && f.rep_detect.checked ? 1 : 0,
      prefer: f.prefer ? f.prefer.value : 'chat',
    };
    const tiers = KeyTiers.read(box);
    if (relay) body.key_type = 6;
    if (tiers.length || !relay) {
      if (!tiers.length) { App.flash('请至少选择一个模型档位', true); return; }
      // 后端只认整数掩码 key_tiers；不传会被当成 0 而回退成 15（全档位），属越权放大
      body.key_tiers = KeyTiers.maskOf(tiers);
    }
    try {
      const r = await Api.call('/api/admin.php?route=key_create', { method: 'POST', body, csrf: true });
      close();
      showCreated(r);
      App.flash('已创建');
      reload();
    } catch (err) { apiErr(err); }
  }

  // 密钥只在创建时展示一次，之后无法找回
  function showCreated(r) {
    const plain = r.key || ''; // 后端明文字段名是 key（apiOK{"key": plain}）
    App.modal(
      '<div class="modal" style="max-width:520px;">' +
      '<button class="modal-close" data-close>×</button>' +
      '<h3>密钥已创建</h3>' +
      '<p class="modal-sub">请立即复制保存，关闭后无法再次查看。</p>' +
      '<div class="keygen-row"><code class="mono" id="adm-newkey-once" style="flex:1;padding:9px 12px;word-break:break-all;">' + T(plain) + '</code>' +
      '<button class="btn ghost" id="adm-newkey-copy">复制</button></div>' +
      '<div class="modal-actions"><button class="btn primary" data-close>我知道了</button></div>' +
      '</div>'
    );
    document.getElementById('adm-newkey-copy').addEventListener('click', () => App.copyText(plain));
  }

  return { open };
})();
