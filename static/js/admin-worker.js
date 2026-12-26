'use strict';
(async () => {
  if (!await AdminCommon.requireLogin()) return;
  AdminCommon.bindLogout();
  const view = document.getElementById('app-view');
  view.classList.add('worker');
  const esc = x => App.esc(String(x ?? '—'));
  const api = (name, body) => Api.call('/api/admin?route=' + name, body ? {method:'POST', csrf:true, body} : {});
  let access;
  try { access = new Set((await api('me&modules=1')).modules.flatMap(m => m.routes)); }
  catch (e) { view.textContent = e.message; return; }
  const tabs = [['worker_jobs','任务'],['worker_runs','执行记录'],['dashboard_metrics','仪表盘'],
    ['alerts_list','告警'],['audit_ops','操作审计'],['config_schema','配置']].filter(([key]) => access.has(key));
  if (!tabs.length) { view.textContent = '当前角色没有可查看的模块'; return; }
  let tab = tabs[0][0], job = '', status = '', offset = 0, revision = 0;
  const btn = (action, label, value = '') => `<button type="button" class="btn" data-action="${action}" data-value="${esc(value)}">${esc(label)}</button>`;
  const grid = (labels, rows) => `<div class="grid"><table><thead><tr>${labels.map(k=>'<th>'+esc(k)+'</th>').join('')}</tr></thead><tbody>${rows.length ? rows.join('') : '<tr><td colspan="'+labels.length+'">暂无记录</td></tr>'}</tbody></table></div>`;
  const row = (...cells) => '<tr>' + cells.map(v=>'<td>'+v+'</td>').join('') + '</tr>';
  const facts = items => '<div class="facts">' + Object.entries(items).map(([k,v])=>`<div><small>${esc(k)}</small><strong>${esc(v)}</strong></div>`).join('') + '</div>';
  const states = {pending:'待执行',running:'执行中',succeeded:'成功',dead:'死信',failed:'失败',canceled:'取消'};
  const tools = html => '<div class="tools">'+html+'</div>';
  view.innerHTML = '<nav></nav><div role="status"></div><section></section><dialog></dialog>';
  const nav = view.querySelector('nav'), note = view.querySelector('[role=status]'), section = view.querySelector('section'), modal = view.querySelector('dialog');
  let jobs = [], specs = [], values = {};
  function show(title, html) {
    modal.innerHTML = '<h3>'+esc(title)+'</h3>'+html+tools(btn('close','关闭'));
    modal.showModal();
  }
  async function draw() {
    const seq = ++revision;
    nav.innerHTML = tabs.map(([k,t])=>btn('tab',t,k)).join('') + btn('refresh','刷新');
    nav.querySelector('[data-value="'+tab+'"]').classList.add('primary');
    note.textContent = '加载中…';
    section.innerHTML = '';
    try {
      const params = new URLSearchParams({job_code:job,status,offset,limit:30});
      const d = await api(tab + (tab==='worker_runs'?'&'+params:tab==='dashboard_metrics'?'&hours=24':''));
      if (seq!==revision) return;
      note.textContent = '';
      if (tab==='worker_jobs') {
        jobs=d.jobs||[];
        const sum=k=>jobs.reduce((n,j)=>n+Number(j[k]||0),0);
        section.innerHTML=facts({'启用任务':sum('enabled')+' / '+jobs.length,'24 小时执行':sum('total'),'失败或待重试':sum('failed'),'死信':sum('dead')})+
          tools(btn('dead','查看全部死信')+'<small>停用后停止定时入队，已入队记录继续执行。</small>')+
          grid(['任务 / 分组','周期','下次触发','成功率 / 24h','死信','策略','操作'],jobs.map(j=>row(
            esc(j.name)+'<small>'+esc(j.group_name)+' · '+esc(j.code)+'</small>',esc(j.schedule),
            +j.enabled?esc(j.next_run_at):'已停用',j.success_rate==null?'—':esc(j.success_rate)+'%',esc(j.dead||0),
            esc(j.timeout_sec)+' 秒 / '+esc(j.max_attempts)+' 次',
            btn('history','记录',j.code)+(access.has('worker_job_save')?btn('edit','策略',j.code)+btn('toggle',+j.enabled?'停用':'启用',j.code)+btn('now','立即执行',j.code):''))));
      } else if (tab==='worker_runs') {
        const list=d.runs||[];
        section.innerHTML=tools('<b>'+esc(job||'全部任务')+'</b>'+btn('all','全部任务')+'<select aria-label="状态"><option value="">所有状态</option>'+
          Object.entries(states).map(([k,v])=>`<option value="${k}" ${status===k?'selected':''}>${v}</option>`).join('')+'</select>')+
          grid(['编号','任务','状态','尝试','计划时间','耗时','操作'],list.map(x=>row(esc(x.id),esc(x.job_code)+'<small>'+esc(x.trigger_type)+'</small>',
            esc(states[x.status])+'<small class="wrap">'+esc(x.error_summary||'')+'</small>',esc(x.attempt)+' / '+esc(x.max_attempts),
            esc(x.scheduled_at),esc(x.duration_ms)+' ms',btn('detail','详情',x.id)+(['dead','failed'].includes(x.status)&&access.has('worker_run_retry')?btn('retry','重跑',x.id):''))))+
          tools((offset?btn('prev','上一页'):'')+(list.length===30?btn('next','下一页'):''));
      } else if (tab==='dashboard_metrics') {
        const m=d.summary||{};
        section.innerHTML=facts({'24 小时请求':m.total,'成功率':m.success_rate+'%','P95 (ms)':m.p95_ms,'费用（元）':m.cost})+
          grid(['模型','请求','失败','平均耗时 (ms)','费用（元）'],(d.by_model||[]).map(x=>row(...[x.key,x.total,x.fail,x.avg_ms,x.cost].map(esc))));
      } else if (tab==='alerts_list') {
        section.innerHTML=grid(['触发时间','告警摘要','状态','操作'],(d.alerts||[]).map(x=>row(esc(x.fired_at),'<div class="wrap">'+esc(x.summary)+'</div>',
          esc(['触发','已确认','恢复'][x.status]),+x.status===0&&access.has('alert_ack')?btn('ack','确认',x.id):'')));
      } else if (tab==='audit_ops') {
        section.innerHTML=grid(['时间','管理员','操作','目标','结果','请求 ID'],(d.logs||[]).map(x=>row(...[x.created_at,x.admin_username,x.route,x.target_id,['失败','成功','请求'][x.result],x.request_id].map(esc))));
      } else {
        specs=d.specs; values=d.values;
        section.innerHTML=grid(['分组','配置项','当前值','生效','操作'],specs.map(x=>row(esc(x.group),esc(x.key)+'<small class="wrap">'+esc(x.title)+'</small>',
          '<div class="wrap">'+esc(values[x.key])+'</div>',x.hot_reload?'热更新':'重启后',!x.dedicated_editor&&access.has('config_set')?btn('setting','修改',x.key):'')));
      }
    } catch(e){if(seq===revision)note.textContent=e.message;}
  }
  section.onchange=e=>{if(tab==='worker_runs'){status=e.target.value;offset=0;draw();}};
  view.onclick=async e=>{
    const b=e.target.closest('[data-action]'); if(!b||b.disabled)return;
    const {action:k,value:v}=b.dataset;
    const j=jobs.find(x=>x.code===v);
    b.disabled=true;
    try {
      if(k==='close')return modal.close();
      if(k==='tab'){tab=v;offset=0;}
      if(['history','dead','all'].includes(k)){tab='worker_runs';job=v;offset=0;status=k==='dead'?'dead':'';}
      if(k==='prev'||k==='next')offset+=k==='next'?30:-30;
      if(k==='detail'){
        const x=(await api('worker_run_detail&id='+encodeURIComponent(v))).run;
        return show('执行记录 #'+v,'<pre>'+esc(JSON.stringify(x,null,2))+'</pre>');
      }
      if(k==='edit')return show(j.name,`<label>超时秒数<input type="number" min="1" name="timeout_sec" value="${esc(j.timeout_sec)}"></label><label>最大尝试次数<input type="number" min="1" max="3" name="max_attempts" value="${esc(j.max_attempts)}"></label>`+btn('save','保存',v));
      if(k==='setting'){
        const s=specs.find(x=>x.key===v), choices=s.enum||(s.kind==='bool'?['0','1']:null);
        const field=choices?'<select name="value">'+choices.map(c=>`<option ${c===values[v]?'selected':''}>${esc(c)}</option>`).join('')+'</select>':`<input name="value" value="${esc(values[v])}">`;
        return show(s.key,'<p>'+esc(s.title)+'</p>'+tools(field+btn('set','保存',v)));
      }
      if(['set','save','now','retry','ack','toggle'].includes(k)){
        if(!confirm('确定'+b.textContent+' '+v+'？'))return;
        const field=name=>modal.querySelector('[name="'+name+'"]').value;
        if(k==='set')await api('config_set',{key:v,value:field('value')});
        if(k==='save')await api('worker_job_save',{code:v,timeout_sec:+field('timeout_sec'),max_attempts:+field('max_attempts')});
        if(k==='toggle')await api('worker_job_toggle',{code:v,enabled:+j.enabled?0:1});
        if(k==='ack')await api('alert_ack',{id:+v});
        if(k==='now'||k==='retry'){
          await api(k==='now'?'worker_run_now':'worker_run_retry',k==='now'?{code:v}:{id:v});
          tab='worker_runs';if(k==='now')job=v;status='';offset=0;
        }
        modal.close();
      }
      await draw();
    }catch(err){if(modal.open)alert(err.message);else note.textContent=err.message;}
    finally{b.disabled=false;}
  };
  await draw();
})();
