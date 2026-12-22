/* Qoder 付费能力弹窗：联网搜索 / 图片搜索 / 生图 / 生视频（显式点击）。 */
'use strict';

const RelayQoderMedia = (() => {
  let c = null;

  function tipEl(msg, bad) {
    const el = document.getElementById('rqm-out');
    if (!el) return;
    el.style.display = 'block';
    el.style.color = bad ? 'var(--red, #d33)' : '';
    el.textContent = msg;
  }

  const TITLES = { search: 'Qoder 联网搜索', image_search: 'Qoder 图片搜索', draw: 'Qoder 生图', video: 'Qoder 生视频' };

  function bodyFor(kind) {
    if (kind === 'draw') {
      return '<label>图片描述</label><textarea id="rqm-prompt" rows="3"></textarea><label>尺寸</label><input id="rqm-size" value="1024x1024">';
    }
    if (kind === 'video') {
      return '<label>视频描述</label><textarea id="rqm-prompt" rows="3"></textarea><label>时长（秒）</label><input id="rqm-seconds" type="number" min="1" max="30" value="5">';
    }
    return '<label>关键词</label><input id="rqm-prompt" placeholder="输入搜索内容">';
  }

  function open(kind) {
    if (!c) return;
    const cred = c.currentCred ? c.currentCred() : '';
    if (!cred) { App.flash('请先 PAT 登录获取凭据，或在凭据框粘贴凭据 JSON', true); return; }
    const modalHtml = '<div class="modal" style="max-width:560px;">' +
      '<h3>' + (TITLES[kind] || 'Qoder 能力') + ' <span class="badge sm mid">消耗额度</span></h3>' +
      '<p class="hint">会使用当前 Qoder 账号额度，请勿重复点击。</p>' +
      bodyFor(kind) +
      '<div id="rqm-out" class="hint" style="display:none;margin-top:8px;"></div>' +
      '<div class="modal-actions"><button type="button" class="btn ghost" data-close>关闭</button>' +
      '<button type="button" class="btn primary" id="rqm-go">执行</button></div></div>';
    const close = App.modal(modalHtml);
    document.getElementById('rqm-go')?.addEventListener('click', async () => {
      const prompt = (document.getElementById('rqm-prompt')?.value || '').trim();
      if (!prompt) { tipEl('请填写内容', true); return; }
      const btn = document.getElementById('rqm-go');
      btn.disabled = true;
      tipEl('请求中…请勿重复点击');
      try {
        if (kind === 'draw') {
          const size = (document.getElementById('rqm-size')?.value || '').trim();
          const r = await c.call('qoder_draw_image', { credential: cred, prompt, size });
          tipEl(r.url ? '图片已生成' : '未返回图片地址');
        } else if (kind === 'video') {
          const seconds = Number(document.getElementById('rqm-seconds')?.value || 5);
          const r = await c.call('qoder_video_submit', { credential: cred, prompt, seconds });
          tipEl('已提交任务：' + (r.task_id || ''));
        } else if (kind === 'image_search') {
          const r = await c.call('qoder_image_search', { credential: cred, query: prompt });
          const items = r.results || [];
          tipEl(items.length ? items.map((it, i) => (i + 1) + '. ' + it.url).join('\n') : '未搜索到图片');
        } else {
          const r = await c.call('qoder_web_search', { credential: cred, query: prompt });
          const items = r.results || [];
          tipEl(items.length ? items.map((it, i) => (i + 1) + '. ' + (it.title || it.url) + ' ' + it.url).join('\n') : '未搜索到结果');
        }
      } catch (e) {
        tipEl('失败：' + e.message, true);
      } finally {
        btn.disabled = false;
        btn.textContent = '执行';
      }
    });
    return close;
  }

  function create(ctx) { c = ctx; return { open }; }
  return { create, open };
})();
