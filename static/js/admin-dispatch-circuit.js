/* 管理端·调度与会话 /「熔断状态」与「健康状态」区块：查询、手动恢复与状态展示。 */
'use strict';

window.DispatchCircuit = (() => {
  const R = window.DispatchRender;
  const T = App.esc;

  async function circuitReset(scope, id) {
    if (!id) return;
    if (!confirm('确认手动恢复 scope=' + scope + ' id=' + id + ' 的熔断状态？')) return;
    try {
      await Api.call('/api/admin?route=dispatch_circuit_reset', { method: 'POST', csrf: true, body: { scope: scope, id: id } });
      App.flash('已手动恢复熔断状态');
      await circuitQuery();
    } catch (e) { AdminCommon.apiErr(e); }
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
    box.innerHTML = '<div class="hint" style="margin:0 0 6px;">共 ' + T(total) + ' 条</div>'
      + R.table(items, '该范围暂无熔断记录', '<th>操作</th>', extraCell);
    box.querySelectorAll('[data-reset]').forEach(btn => btn.addEventListener('click', () => {
      circuitReset(scope, +btn.dataset.reset);
    }));
  }

  function mountCircuit(host) {
    host.innerHTML = '<div class="card"><h3>熔断状态</h3>'
      + '<div style="display:flex;gap:10px;align-items:flex-end;flex-wrap:wrap;">'
      + '<div style="min-width:180px;"><label for="cb-scope">范围</label><select id="cb-scope">'
      + '<option value="provider">provider（供应商）</option>'
      + '<option value="channel">channel（渠道）</option>'
      + '<option value="account">account（账号）</option></select></div>'
      + '<button class="btn" type="button" id="cb-query">查询熔断状态</button></div>'
      + '<div id="cb-result" style="margin-top:10px;"></div></div>';
    document.getElementById('cb-query').addEventListener('click', circuitQuery);
    circuitQuery();
  }

  async function healthQuery() {
    const scope = document.getElementById('hc-scope').value;
    const raw = R.val('hc-id');
    const id = +raw;
    const box = document.getElementById('hc-result');
    if (!raw || !(id > 0)) { App.flash('请填写有效的目标 id', true); return; }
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
    host.innerHTML = '<div class="card"><h3>健康状态</h3>'
      + '<div style="display:flex;gap:10px;align-items:flex-end;flex-wrap:wrap;">'
      + '<div style="min-width:180px;"><label for="hc-scope">范围</label><select id="hc-scope">'
      + '<option value="channel">channel（渠道）</option>'
      + '<option value="account">account（账号）</option></select></div>'
      + '<div style="min-width:160px;"><label for="hc-id">目标 ID</label>'
      + '<input type="number" min="1" id="hc-id" placeholder="目标 ID"></div>'
      + '<button class="btn" type="button" id="hc-query">查询健康状态</button></div>'
      + '<div id="hc-result" style="margin-top:10px;"></div></div>';
    document.getElementById('hc-query').addEventListener('click', healthQuery);
  }

  return { mountCircuit, mountHealth };
})();
