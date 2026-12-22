/* Trae 文生图面板：显式点击才生图，上游按张扣积分（约 8.8 积分/张 1920x1920）。 */
'use strict';

const RelayTraeImage = (() => {
  let c = null;

  function html() {
    return `<div class="modal" style="max-width:520px;">
      <h3>Trae 文生图 <span class="badge sm mid">按张扣积分</span></h3>
      <p class="hint">每张图片真实消耗当前账号积分（实测 1920x1920 约 8.8，以上游扣费为准）。</p>
      <label>图片描述</label>
      <textarea id="rti-prompt" rows="3" placeholder="例如：一只在草地上奔跑的柴犬，阳光午后"></textarea>
      <label>尺寸</label>
      <select id="rti-size">
        <option value="1920x1920">1920x1920（约 8.8 积分）</option>
        <option value="2048x2048">2048x2048</option>
        <option value="2k">2k 预设</option>
        <option value="3k">3k 预设</option>
        <option value="4k">4k 预设</option>
      </select>
      <div id="rti-tip" class="hint" style="display:none;"></div>
      <div id="rti-preview" style="margin-top:10px;"></div>
      <div class="modal-actions">
        <button type="button" class="btn ghost" data-close>关闭</button>
        <button type="button" class="btn primary" id="rti-go">生成图片（消耗积分）</button>
      </div></div>`;
  }

  function open(opts) {
    c = opts || {};
    const close = App.modal(html());
    const tipEl = document.getElementById('rti-tip');
    const showTip = (t, bad) => { if (tipEl) { tipEl.style.display = 'block'; tipEl.style.color = bad ? 'var(--red, #d33)' : ''; tipEl.textContent = t; } };
    document.getElementById('rti-go')?.addEventListener('click', async () => {
      const prompt = (document.getElementById('rti-prompt')?.value || '').trim();
      const size = document.getElementById('rti-size')?.value || '';
      if (!prompt) { showTip('请填写图片描述', true); return; }
      const btn = document.getElementById('rti-go');
      btn.disabled = true; btn.textContent = '生成中…（可能较慢）';
      showTip('正在调用 Trae 生图，成功即扣费，请勿重复点击…');
      try {
        const cred = c.currentCred ? c.currentCred() : '';
        if (!cred) { showTip('请先填写或登录 Trae 凭据', true); return; }
        const r = await c.call('trae_draw_image', { credential: cred, prompt, size });
        if (r.warning) showTip(r.warning, true);
        else showTip('已生成（uri: ' + (r.uri || '') + '）');
        if (r.image) {
          const box = document.getElementById('rti-preview');
          if (box) box.innerHTML = '<img alt="Trae 文生图" style="max-width:100%;border-radius:8px;" src="' + r.image + '">';
        }
      } catch (e) {
        showTip('生成失败：' + e.message, true);
      } finally {
        btn.disabled = false; btn.textContent = '生成图片（消耗积分）';
      }
    });
    return close;
  }

  return { open };
})();
