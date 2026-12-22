/* WorkBuddy 付费能力弹窗：文生图 / 文生视频 / 联网搜索（显式点击，按次扣积分）。 */
'use strict';

const RelayWbMedia = (() => {
  let c = null;

  const modal = (title, tip, body) => `<div class="modal" style="max-width:560px;">
    <h3>${title} <span class="badge sm mid">消耗积分</span></h3>
    <p class="hint">${tip}</p>
    ${body}
    <div id="rwm-out" class="hint" style="display:none;margin-top:8px;"></div>
    <div class="modal-actions"><button type="button" class="btn ghost" data-close>关闭</button>
    <button type="button" class="btn primary" id="rwm-go">执行（消耗积分）</button></div></div>`;

  function tip(msg, bad) {
    const el = document.getElementById('rwm-out');
    if (!el) return;
    el.style.display = 'block';
    el.style.color = bad ? 'var(--red, #d33)' : '';
    el.textContent = msg;
  }

  function open(kind) {
    if (!c) return;
    const cred = c.currentCred ? c.currentCred() : '';
    if (!cred) { App.flash('请先登录获取凭据，或手动粘贴凭据 JSON', true); return; }
    let body = '';
    if (kind === 'draw') {
      body = `<label>图片描述</label><textarea id="rwm-prompt" rows="3"></textarea>
        <label>模型</label><input id="rwm-model" value="hunyuan-image-alpha">
        <label>尺寸（可空）</label><input id="rwm-size" placeholder="如 1024x1024">`;
    } else if (kind === 'video') {
      body = `<label>视频描述</label><textarea id="rwm-prompt" rows="3"></textarea>
        <label>模型</label><input id="rwm-model" value="kling-video-v3">
        <label>时长（秒）</label><input id="rwm-seconds" type="number" min="1" max="15" value="5">
        <label>分辨率（可空）</label><input id="rwm-resolution" placeholder="如 720p">`;
    } else {
      body = `<label>搜索关键词</label><input id="rwm-prompt" placeholder="输入要搜索的内容">
        <label>返回条数</label><input id="rwm-max" type="number" min="1" max="20" value="8">`;
    }
    const close = App.modal(modal(kind === 'draw' ? 'WorkBuddy 文生图' : kind === 'video' ? 'WorkBuddy 文生视频' : 'WorkBuddy 联网搜索',
      kind === 'search' ? '搜索走 WorkBuddy 账号的 agenttool 接口，可能消耗少量积分。' : '生成成功即扣该账号积分，请勿重复点击。', body));
    document.getElementById('rwm-go')?.addEventListener('click', async () => {
      const prompt = (document.getElementById('rwm-prompt')?.value || '').trim();
      if (!prompt) { tip('请填写内容', true); return; }
      const btn = document.getElementById('rwm-go');
      btn.disabled = true;
      tip('请求中…请勿重复点击');
      try {
        if (kind === 'draw') {
          const r = await c.call('wb_draw_image', {
            credential: cred, prompt,
            model: (document.getElementById('rwm-model')?.value || '').trim(),
            size: (document.getElementById('rwm-size')?.value || '').trim(),
          });
          const urls = r.urls || [];
          tip(urls.length ? '已生成 ' + urls.length + ' 张，实扣积分：' + (r.credit ?? '未知') : '上游未返回图片地址');
          if (urls.length) {
            const box = document.getElementById('rwm-out');
            if (box) box.innerHTML = urls.map(u => '<img alt="WorkBuddy 生图" style="max-width:100%;border-radius:8px;margin-top:6px;" src="' + u + '">').join('');
          }
        } else if (kind === 'video') {
          const r = await c.call('wb_video_submit', {
            credential: cred, prompt,
            model: (document.getElementById('rwm-model')?.value || '').trim(),
            resolution: (document.getElementById('rwm-resolution')?.value || '').trim(),
            seconds: Number(document.getElementById('rwm-seconds')?.value || 5),
          });
          tip('已提交任务：' + (r.task_id || '') + '（视频生成较慢，稍后可在轮询中查看）');
        } else {
          const r = await c.call('wb_web_search', {
            credential: cred, query: prompt,
            max_results: Number(document.getElementById('rwm-max')?.value || 8),
          });
          const items = r.results || [];
          tip(items.length ? items.map((it, i) => (i + 1) + '. ' + (it.title || it.url) + ' ' + it.url).join('\n') : '未搜索到结果');
        }
      } catch (e) {
        tip('失败：' + e.message, true);
      } finally {
        btn.disabled = false;
        btn.textContent = '执行（消耗积分）';
      }
    });
    return close;
  }

  function create(ctx) { c = ctx; return { open }; }
  return { create, open };
})();
