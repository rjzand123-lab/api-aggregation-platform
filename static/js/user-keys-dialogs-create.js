/* ============================================================
   个人中心 · 密钥管理 — 弹窗「创建密钥」
   ------------------------------------------------------------
   本文件从 user-keys-dialogs.js 拆出，原文件超 200 行硬上限。
   拆法（片段模块 + 主模块编排）：
     本文件        创建密钥（表单 HTML + 提交 + 只显示一次的密钥弹窗）
     -tiers.js     改档位 / 反代（含可勾档位的权限口径）
     -settings.js  密钥设置面板 + 消费封顶
     -models.js    可用模型列表
     主文件        window.UserKeysDialogs 汇总（对外接口不变）

   2026-11-10 版：密钥类型下拉改为「模型档位」多选复选框，复用 KeyTiers
   公共组件；反代密钥（key_type=6）改为独立勾选框，与公共档位互斥。
   依赖：KeyTiers、App.esc/modal/flash/copyText、Api.call、window.UserKeysCtx
   ============================================================ */
'use strict';

const UserKeysDialogCreate = (() => {
  /** 创建密钥表单 HTML（档位复选框由 KeyTiers.render 填充） */
  function createFormHtml(me) {
    const esc = App.esc;
    return `
      <div class="modal" style="max-width:460px;">
        <button class="modal-close" data-close>×</button>
        <h3>创建密钥</h3>
        <p class="modal-sub">密钥由系统自动生成，创建时只展示一次，之后无法找回。</p>
        <form id="create-form">
          <div class="row">
            <div class="ff">
              <input type="text" name="name" placeholder=" " required>
              <label>备注名</label>
            </div>
            <div class="ff">
              <input type="number" name="daily_limit" value="0" min="0" placeholder=" ">
              <label>每日请求上限（0=不限）</label>
            </div>
          </div>
          <div class="row">
            <div class="ff">
              <input type="number" name="rpm_limit" value="0" min="0" placeholder=" ">
              <label>每分钟上限（0=按等级默认）</label>
            </div>
            <div class="ff">
              <select name="trim_accept">
                <option value="-1">跟随全站设置（推荐）</option>
                <option value="0">内容超长时报错，不要裁剪</option>
                <option value="1">内容超长时自动裁剪历史</option>
              </select>
              <label>内容超长怎么办</label>
            </div>
          </div>
          <p class="modal-sub" style="margin:-2px 0 10px;">
            每分钟上限：0 = 按你的等级自动取值。超过后会直接拒绝并提示。
            内容超长：选「报错」会明确告诉你超了多少、怎么改；选「裁剪」会自动删掉最早的对话，但回答可能变浅。
          </p>
          <label>模型档位</label>
          <div id="key-tier-checks"></div>
          <p class="modal-sub" style="margin:-2px 0 10px;">可勾选多个模型档位（受账号等级限制），当前等级：${esc(KeyTiers.levelName(me.level))}</p>
          <label><input type="checkbox" id="key-relay"> 反代渠道（等同最高档；可与上面档位同时生效，只勾反代=纯反代密钥）</label>
          <div class="ff">
            <select name="prefer">
              <option value="chat">聊天/通用（默认排序：免费优先→速度快优先）</option>
              <option value="coding">编程倾向（模型按编程参考分从高到低）</option>
            </select>
            <label>使用倾向（影响模型列表排序）</label>
          </div>
          <label><input type="checkbox" name="ds_opt" value="1"> 启用 DeepSeek 优化（自动注入 thinking + temperature=0.1）</label>
          <label><input type="checkbox" name="rep_detect" value="1"> 启用复读熔断（检测到模型复读死循环时强制截断，防止烧额度；默认关=原样透传）</label>
          <div class="modal-actions">
            <button type="button" class="btn ghost" data-close>取消</button>
            <button type="submit" class="btn primary">创建</button>
          </div>
        </form>
      </div>`;
  }

  /** 创建成功弹窗：仅展示一次密钥并支持复制 */
  function showNewKey(keyValue) {
    App.modal(
      '<div class="modal" style="max-width:520px;">' +
      '<button class="modal-close" data-close>×</button>' +
      '<h3>密钥已创建</h3>' +
      '<p class="modal-sub">请立即复制保存，关闭后无法再次查看。</p>' +
      '<div class="keygen-row"><code class="mono" id="newkey-once" style="flex:1;padding:9px 12px;word-break:break-all;">' + App.esc(keyValue) + '</code>' +
      '<button class="btn ghost" id="newkey-copy">复制</button></div>' +
      '<div class="modal-actions"><button class="btn primary" data-close>我知道了</button></div>' +
      '</div>'
    );
    document.getElementById('newkey-copy').addEventListener('click', () => App.copyText(keyValue));
  }

  /** 提交创建：反代传 key_type=6 且不传 tiers；普通密钥传 tiers 数组 */
  async function submitCreate(f, tierBox, close, loadKeys) {
    const relay = f.querySelector('#key-relay');
    const isRelay = !!(relay && relay.checked);
    const tiers = KeyTiers.read(tierBox);
    if (!isRelay && !tiers.length) { App.flash('请至少勾选一个模型档位', true); return; }
    const body = {
      name: f.name.value.trim(),
      daily_limit: +f.daily_limit.value,
      rpm_limit: +f.rpm_limit.value,
      trim_accept: +f.trim_accept.value,
      ds_opt: f.ds_opt && f.ds_opt.checked ? 1 : 0,
      rep_detect: f.rep_detect && f.rep_detect.checked ? 1 : 0,
      prefer: f.prefer ? f.prefer.value : 'chat',
    };
    // 反代与档位并存：反代决定能否走反代源，key_tiers 掩码决定能走哪些公共档位（纯反代时为空）
    // 后端只认整数掩码 key_tiers，不认 tiers 数组，这里必须转换后再发
    if (isRelay) body.key_type = 6;
    if (tiers.length || !isRelay) body.key_tiers = KeyTiers.maskOf(tiers);
    try {
      const r = await Api.call('/api/user.php?route=key_create', { method: 'POST', body, csrf: true });
      close();
      // 后端创建接口的明文字段名是 key（apiOK{"key": plain}），不是 key_value
      showNewKey(r.key || '');
      App.flash('已创建');
      loadKeys();
    } catch (err) { /* Api 已提示 */ }
  }

  /**
   * 可勾档位：优先用后端下发的 tier_mask（等级 ∪ 有效额外额度），
   * 没有该字段时回落到纯等级掩码（兼容旧后端/缓存）。
   *
   * 为什么不能只用 KeyTiers.allowedMask(level)：那只是等级口径，
   * 用户持有额外额度时后端会放行更高档位，前端不显示勾选框就等于
   * 「有权限但界面看不到」，功能不可用。
   */
  function allowedMaskOf(me) {
    // 2026-11-27：档位不再按等级限制勾选。
    //
    // 新的收费口径是「超出等级的档位按跨档倍率加价」（后端 crosstier.go：
    // 跨 1 档 ×1.3、跨 2 档 ×1.6、跨 3 档 ×2.0），而不是「没权限就不能勾」。
    // 因此这里直接放开四个模型档位（bit0-3 = 15）；反代档不走这里，
    // 仍由 key_type=6 与反代权限单独控制。
    //
    // 之所以不再回落 me.tier_mask：那只是「等级 ∪ 额度」的口径，
    // 用户看到灰掉的档位就无法使用跨档付费能力，功能等于不可见。
    return 15;
  }

  function openCreate() {
    const { me, loadKeys } = window.UserKeysCtx;
    const allowed = allowedMaskOf(me);
    const close = App.modal(createFormHtml(me));
    const tierBox = document.getElementById('key-tier-checks');
    // 默认只勾「等级自带档位」，不默认全选。
    //
    // 四个档位都可勾之后，picked=[] 会让组件把**全部档位**默认勾上
    // （render 的 `!picked.length && ok` 分支），于是新建的密钥默认带上
    // 最高档，用户一调用最高档模型就按 ×2.0 计费——他并没有主动选择加价。
    // 想用更高档位必须显式勾选。
    // 第 4 参 exclusive：贡献者时把「专享」渲染成只读已勾（后端按身份自动叠加）。
    KeyTiers.render(tierBox, allowed, KeyTiers.listOf(KeyTiers.allowedMask(+me.level || 0)), !!me.is_contributor);
    document.getElementById('create-form').addEventListener('submit', e => {
      e.preventDefault();
      submitCreate(e.target, tierBox, close, loadKeys);
    });
  }

  return { openCreate, allowedMaskOf };
})();
