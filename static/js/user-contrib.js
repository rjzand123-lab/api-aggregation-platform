/* ============================================================
   用户中心 · 我的贡献（yqapi/contrib.html）
   职责：提交贡献申请、查看贡献记录。
   依赖：common.js、api.js、user-common.js
   安全：密钥入库即加密，接口永不回显明文。
   ============================================================ */
'use strict';

(async () => {
  let me;
  try { me = await UserCommon.getMe(); } catch (e) { return; }
  UserCommon.bindLogout();
  document.getElementById('top-user').textContent = me.nickname || me.username;

  const view = document.getElementById('app-view');
  const T = App.esc;
  const { apiErr } = UserCommon;

  // 贡献状态
  const STATUS = [
    { v: 0, label: '待审核', cls: 'mid' },
    { v: 1, label: '已通过', cls: 'ok' },
    { v: 2, label: '已拒绝', cls: 'err' },
  ];

  // 回报方案
  const REWARD_PLAN = [
    { v: 0, label: '方案 A：免费调用 + 小额包' },
    { v: 1, label: '方案 B：大额额度包' },
  ];

  let contribItems = [];

  async function loadContribs() {
    try {
      const d = await Api.call('/api/user?route=contrib_list', {}, true);
      contribItems = d.items || [];
    } catch (e) { contribItems = []; }
  }

  function render() {
    const rows = (contribItems && contribItems.length)
      ? contribItems.map(it => {
        const status = STATUS.find(s => s.v === it.status) || STATUS[0];
        const reward = REWARD_PLAN.find(r => r.v === it.reward_plan) || REWARD_PLAN[0];
        return `
          <tr>
            <td class="mono">${it.id}</td>
            <td class="mono" style="max-width:260px;word-break:break-all;">${T(it.base_url)}</td>
            <td>${T(it.protocol)}</td>
            <td class="mono">${T(it.key_mask)}</td>
            <td>${T(reward.label)}</td>
            <td>${statusBadge(it.status)}</td>
            <td class="muted" style="max-width:200px;">${T(it.review_note || '—')}</td>
            <td class="muted">${T(it.created_at || '')}</td>
          </tr>`;
      }).join('')
      : '<tr><td colspan="8" class="empty">暂无贡献记录</td></tr>';

    view.innerHTML = `
      <div class="view-head">
        <h2>我的贡献</h2>
      </div>
      <div class="card" style="margin-bottom:16px;">
        <div class="card-h"><div class="card-t">提交贡献</div></div>
        <p class="muted" style="font-size:var(--fs-1, 11px);line-height:1.7;margin-bottom:12px;">
          贡献你的免费/限量上游渠道，可获得免费调用自己账号的权益，或额外额度包。
          <b>只接受免费或限量渠道，不接受按量付费渠道。</b>
        </p>
        <form id="contrib-form">
          <div class="fld wide"><label>上游 API 地址 <span class="fld-tip">填到域名或 /v1 即可，接口路径会按协议自动补全</span></label>
            <input type="text" name="base_url" placeholder="如 https://api.deepseek.com/v1" required>
          </div>
          <div class="fld wide"><label>上游 API 密钥</label>
            <input type="text" name="key_value" placeholder="sk-xxxxxx" required>
          </div>
          <div class="fld">
            <label>上游协议</label>
            <select name="protocol">
              <option value="openai">OpenAI 兼容</option>
              <option value="anthropic">Anthropic Messages</option>
              <option value="trae">Trae</option>
              <option value="kiro">Kiro</option>
              <option value="workbuddy">WorkBuddy</option>
              <option value="qoder">Qoder</option>
              <option value="qwen-code">Qwen-Code</option>
              <option value="iflow">iFlow</option>
              <option value="gemini-cli">Gemini-CLI</option>
            </select>
          </div>
          <div class="fld">
            <label>上游类型</label>
            <select name="upstream_kind">
              <option value="free">免费/限量渠道（推荐）</option>
              <option value="paid">按量付费渠道（不接受）</option>
            </select>
          </div>
          <div class="fld">
            <label>回报方案</label>
            <select name="reward_plan">
              <option value="0">方案 A：免费调用自己账号 + 小额度包</option>
              <option value="1">方案 B：大额度包</option>
            </select>
          </div>
          <div class="modal-actions">
            <button type="submit" class="btn primary">提交</button>
          </div>
        </form>
      </div>

      <div class="card">
        <div class="card-h"><div class="card-t">我的贡献记录</div></div>
        <table>
          <tr><th>ID</th><th>上游地址</th><th>协议</th><th>密钥掩码</th><th>回报方案</th><th>状态</th><th>审核备注</th><th>提交时间</th></tr>
          <tbody>${rows}</tbody>
        </table>
      </div>
    `;
    bind();
  }

  function bind() {
    // 提交
    document.getElementById('contrib-form').addEventListener('submit', async e => {
      e.preventDefault();
      const form = e.target;
      const body = {
        base_url: form.base_url.value,
        key_value: form.key_value.value,
        protocol: form.protocol.value,
        upstream_kind: form.upstream_kind.value,
        reward_plan: +form.reward_plan.value,
      };
      try {
        const d = await Api.call('/api/user?route=contrib_submit', {
          method: 'POST', body, csrf: true,
        });
        App.flash(d.message || '提交成功');
        form.reset();
        await loadContribs(); render();
      } catch (e) { apiErr(e); }
    });
  }

  function statusBadge(st) {
    const map = {
      0: ['warn', '待审核'],
      1: ['ok', '已通过'],
      2: ['off', '已拒绝'],
    };
    const [cls, name] = map[+st] || ['off', '未知'];
    return `<span class="badge ${cls}">${T(name)}</span>`;
  }

  await loadContribs();
  render();
})();