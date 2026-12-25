/* 管理端·调度与会话 /「熔断状态」与「健康状态」区块：查询、手动恢复与状态展示。 */
'use strict';

window.DispatchCircuit = (() => {
  const R = window.DispatchRender;
  const T = App.esc;
  const SCOPE = [['provider', '供应商（provider）'], ['channel', '渠道（channel）'], ['account', '账号（account）']];

  async function circuitReset(scope, id) {
    if (!id) return;
    App.confirmDialog('确认手动恢复范围 ' + scope + '、编号 ' + id + ' 的熔断状态？恢复后该目标会立即重新参与调度。', async () => {
      try {
        await Api.call('/api/admin?route=dispatch_circuit_reset', { method: 'POST', csrf: true, body: { scope: scope, id: id } });
        App.flash('已手动恢复熔断状态');
        await circuitQuery();
      } catch (e) { AdminCommon.apiErr(e); }
    });
  }

  async function circuitQuery() {
    const scope = document.getElementById('cb-scope').value;
    const box = document.getElementById('cb-result');
    box.innerHTML = '<div class="loading">加载中…</div>';
    let d;
    try { d = await Api.call(R.url('dispatch_circuit_status', { scope: scope }), {}, true); }
    catch (e) {
      box.innerHTML = '<div class="empty">加载失败：' + T(e.message) + '</div>';
      AdminCommon.apiErr(e);
      return;
    }
    const items = (d && d.items) || [];
    const total = d && d.total !== undefined ? d.total : items.length;
    const extraCell = it => {
      const id = R.idOf(it, ['target_id', 'id', 'channel_id', 'account_id', 'provider_id']);
      return '<td>' + (id > 0 ? '<button class="btn sm danger" data-reset="' + id + '">手动恢复</button>' : '—') + '</td>';
    };
    box.innerHTML = '<div class="hint" style="margin:0 0 8px;">共 ' + T(total) + ' 条熔断记录</div>'
      + R.table(items, '该范围暂无熔断记录', '<th>操作</th>', extraCell);
    box.querySelectorAll('[data-reset]').forEach(btn => btn.addEventListener('click', () => {
      circuitReset(scope, +btn.dataset.reset);
    }));
  }

  function mountCircuit(host) {
    host.innerHTML = '<div class="card">'
      + '<div class="mo-h3">熔断状态</div>'
      + '<p class="mo-desc">熔断器在失败率超阈值时把目标暂时摘出调度（<b>熔断中</b>），到期后放行少量探测（<b>半开试探</b>），'
      + '探测成功则恢复正常（<b>正常</b>）。需要强制放行时可点「手动恢复」。</p>'
      + '<div class="mo-filter">'
      + '<div class="mo-f" style="flex:0 1 220px;"><label for="cb-scope">范围</label><select id="cb-scope">'
      + SCOPE.map(s => '<option value="' + s[0] + '">' + s[1] + '</option>').join('') + '</select></div>'
      + '<button class="btn" type="button" id="cb-query">查询熔断状态</button></div>'
      + '<div id="cb-result"></div></div>';
    document.getElementById('cb-query').addEventListener('click', circuitQuery);
    circuitQuery();
  }

  async function healthQuery() {
    const scope = document.getElementById('hc-scope').value;
    const raw = R.val('hc-id');
    const id = +raw;
    const box = document.getElementById('hc-result');
    if (!raw || !(id > 0)) { App.flash('请填写有效的目标编号', true); return; }
    box.innerHTML = '<div class="loading">加载中…</div>';
    try {
      const d = await Api.call(R.url('dispatch_health_status', { scope: scope, id: id }), {}, true);
      box.innerHTML = R.kv(d || {});
    } catch (e) {
      box.innerHTML = '<div class="empty">加载失败：' + T(e.message) + '</div>';
      AdminCommon.apiErr(e);
    }
  }

  function mountHealth(host) {
    host.innerHTML = '<div class="card">'
      + '<div class="mo-h3">健康状态</div>'
      + '<p class="mo-desc">查看某个渠道或账号最近一次<b>主动探测</b>的结果、连续失败次数与当前熔断状态（只读，不会触发新的探测）。</p>'
      + '<div class="mo-filter">'
      + '<div class="mo-f" style="flex:0 1 220px;"><label for="hc-scope">范围</label><select id="hc-scope">'
      + '<option value="channel">渠道（channel）</option><option value="account">账号（account）</option></select></div>'
      + '<div class="mo-f" style="flex:0 1 180px;"><label for="hc-id">目标编号</label>'
      + '<input type="number" min="1" id="hc-id" placeholder="渠道或账号 ID"></div>'
      + '<button class="btn" type="button" id="hc-query">查询健康状态</button></div>'
      + '<div id="hc-result" style="margin-top:4px;"></div></div>';
    document.getElementById('hc-query').addEventListener('click', healthQuery);
  }

  return { mountCircuit, mountHealth };
})();
