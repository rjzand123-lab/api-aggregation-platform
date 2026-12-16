/* ============================================================
   管理后台 · API源 · 行内交互（admin-sources-actions.js）

   2026-12-07 从 admin-sources.js 拆出。拆的理由是**职责**，不是行数凑数：
   主文件负责「什么时候加载、渲染什么」，本文件负责「点了之后调哪个接口」。
   改按钮行为不必读渲染逻辑，改表格结构也不必读接口调用。

   覆盖的动作：
     编辑 / 克隆 / 测试 / 检查（健康度）/ 查余额 / 一键续期 / 删除
     启用停用徽标、折叠明细展开、账号块的签到与刷新积分

   依赖：common.js（App.confirmDialog / App.flash）、api.js、
         admin-common.js（apiErr）、admin-source-health.js、
         admin-relay-refresh.js（WorkBuddy 续期，可选）、
         admin-relay-accounts.js（账号签到交互，可选）、
         source-modal-picker.js（编辑弹窗，可选）
   ============================================================ */
'use strict';

window.AdminSourcesActions = (() => {
  // 账号浮层挂在 body：表格滚动容器有 overflow，挂在 td 里会被裁切。
  // 同一时刻只开一个；重新渲染列表时 bind() 会先关掉旧浮层。
  let accPop = null;
  let accAnchor = null;
  // 源级「测试」状态（按源 id 保存）：重绘后由 bind 恢复，不依赖一闪而过的提示
  const testState = {};
  let viewEl = null;

  function closeAccPop() {
    if (accPop) accPop.remove();
    if (accAnchor) {
      accAnchor.classList.remove('acc-pop-open');
      accAnchor.setAttribute('aria-expanded', 'false');
    }
    accPop = null;
    accAnchor = null;
  }

  /** 按账号格定位；下方空间不足时翻到上方，避免浮层超出屏幕 */
  function positionAccPop() {
    if (!accPop || !accAnchor) return;
    const r = accAnchor.getBoundingClientRect();
    const w = accPop.offsetWidth;
    const h = accPop.offsetHeight;
    const left = Math.max(8, Math.min(r.left, window.innerWidth - w - 8));
    let top = r.bottom + 4;
    if (top + h > window.innerHeight - 8 && r.top - h - 4 > 8) top = r.top - h - 4;
    else if (top + h > window.innerHeight - 8) top = Math.max(8, window.innerHeight - h - 8);
    accPop.style.left = left + 'px';
    accPop.style.top = top + 'px';
  }

  function toggleAccPop(td) {
    if (accAnchor === td && accPop) { closeAccPop(); return; }
    closeAccPop();
    const list = td.querySelector('.src-acc-list');
    if (!list) return;
    const pop = document.createElement('div');
    pop.className = 'src-acc-pop';
    pop.setAttribute('role', 'dialog');
    pop.setAttribute('aria-label', '账号与积分');
    // 克隆已经转义并渲染好的账号内容，不重新拼 HTML，也不另写积分口径。
    const body = list.cloneNode(true);
    body.classList.remove('src-clamp', 'src-acc-list');
    body.classList.add('src-acc-pop-list');
    pop.appendChild(body);
    document.body.appendChild(pop);
    accPop = pop;
    accAnchor = td;
    td.classList.add('acc-pop-open');
    td.setAttribute('aria-expanded', 'true');
    positionAccPop();
  }

  // 全局只注册一次：点外部 / Esc / 滚动或缩放时关闭。
  // 浮层内部自己的滚动不能当成页面滚动，否则账号多到出现滚动条时会立刻关掉。
  document.addEventListener('pointerdown', e => {
    if (!accPop) return;
    if (accPop.contains(e.target) || (accAnchor && accAnchor.contains(e.target))) return;
    closeAccPop();
  }, true);
  document.addEventListener('keydown', e => { if (e.key === 'Escape') closeAccPop(); });
  window.addEventListener('resize', closeAccPop);
  window.addEventListener('scroll', e => {
    if (accPop && e.target instanceof Node && accPop.contains(e.target)) return;
    closeAccPop();
  }, true);

  /** 绑定当前渲染出来的所有行内交互（view=页面容器，srcs=当前显示的行数据，reload=重新拉列表） */
  function bind(view, srcs, reload) {
    const { apiErr } = AdminCommon;
    const find = id => srcs.find(x => String(x.id) === String(id));
    viewEl = view;
    closeAccPop();

    // ---------- 单行截断格：点一下就地展开，再点收起（2026-12-11） ----------
    // 账号格例外：它开的是自动加宽浮层（见 toggleAccPop），不是把整行撑高。
    view.querySelectorAll('.src-fold').forEach(td => {
      const toggle = () => {
        if (td.classList.contains('src-acc-toggle')) { toggleAccPop(td); return; }
        const open = td.classList.toggle('is-open');
        td.setAttribute('aria-expanded', open ? 'true' : 'false');
      };
      td.addEventListener('click', toggle);
      // 键盘可达：可展开格有 tabindex=0，回车/空格等价于点击
      td.addEventListener('keydown', e => {
        if (e.key !== 'Enter' && e.key !== ' ') return;
        e.preventDefault();
        toggle();
      });
    });

    // ---------- 操作列：默认「编辑/明细/更多」，点更多展开全部 ----------
    // 按钮本身不触发展开（下面 [data-act] 的点击都 stopPropagation），
    // 否则点「编辑」会同时把操作列折叠，看起来像没反应。
    view.querySelectorAll('[data-ops-toggle]').forEach(btn => btn.addEventListener('click', e => {
      e.stopPropagation();
      const td = btn.closest('td');
      if (td) td.classList.add('ops-open');
    }));
    view.querySelectorAll('[data-ops-close]').forEach(btn => btn.addEventListener('click', e => {
      e.stopPropagation();
      const td = btn.closest('td');
      if (td) td.classList.remove('ops-open');
    }));

    // ---------- 反代明细行：改由「明细」按钮开关 ----------
    // 旧行为是点账号/积分/模型格切换下一行；这三格现在各自负责展开
    // 自己的溢出内容，一个点击做两件事会互相打架，也会让明细里的
    // 签到按钮更容易被误触。这里只认 data-detail-toggle。
    view.querySelectorAll('[data-detail-toggle]').forEach(btn => btn.addEventListener('click', e => {
      e.stopPropagation();
      const det = btn.closest('tr').nextElementSibling;
      if (!det || !det.hasAttribute('data-detail')) return;
      const show = det.style.display === 'none';
      det.style.display = show ? '' : 'none';
      btn.textContent = show ? '收起明细' : '明细';
    }));

    view.querySelectorAll('[data-act]').forEach(btn => btn.addEventListener('click', e => {
      // 按钮点击不得冒泡到单元格：否则展开操作列后点任一按钮，
      // 事件会同时命中单元格的折叠逻辑（表现是「点了按钮界面自己收起」）。
      e.stopPropagation();
      const act = btn.dataset.act, id = btn.dataset.id;
      const s = find(id);
      if (act === 'edit') openModal(s, reload);
      else if (act === 'test') runTest(id);
      else if (act === 'balance') checkBalance(id);
      else if (act === 'health') SourceHealth.open(id);
      // WorkBuddy 一键续期（2026-12-07 从反代渠道页迁来）：
      // 逐个账号用 refreshToken 换新 token，接口只返回状态不返回凭据。
      else if (act === 'refresh-all') {
        if (typeof RelayRefresh === 'undefined') { App.flash('续期模块未加载，请刷新页面', true); return; }
        RelayRefresh.open(id);
      }
      else if (act === 'clone') {
        App.confirmDialog('确认克隆该源？副本将停用，名称追加「(副本)」，密钥一并复制。', () => {
          Api.call('/api/admin?route=source_clone', { method: 'POST', body: { id }, csrf: true })
            .then(() => { App.flash('已克隆，副本默认停用'); reload(); }).catch(apiErr);
        });
      }
      else if (act === 'delete') {
        App.confirmDialog('确认删除该源？（其全部密钥一并删除，此操作不可恢复）', () => {
          Api.call('/api/admin?route=source_delete', { method: 'POST', body: { id }, csrf: true })
            .then(() => { App.flash('已删除'); reload(); }).catch(apiErr);
        });
      }
    }));

    // 状态徽标：点击直接切换启用/停用。
    // 后端按传入 status 写库，缺字段时 boolToIntVal 返回 0（永远停用），
    // 必须显式下发取反后的目标值。
    view.querySelectorAll('.src-status').forEach(b => b.addEventListener('click', e => {
      // 状态徽标在不可展开的格里，但同样不该冒泡到行级处理
      e.stopPropagation();
      const cur = find(b.dataset.id) || {};
      const next = +cur.status ? 0 : 1;
      Api.call('/api/admin?route=source_toggle', { method: 'POST', body: { id: b.dataset.id, status: next }, csrf: true })
        .then(() => { App.flash('已切换'); reload(); }).catch(apiErr);
    }));

    const addBtn = document.getElementById('src-add');
    if (addBtn) addBtn.addEventListener('click', () => openModal(null, reload));

    // 反代账号块的签到/刷新积分按钮（重绘后重新挂，事件委托在容器上）
    if (typeof RelayAccounts !== 'undefined') RelayAccounts.bind(view, reload);

    // 重绘后恢复仍在进行/已有结果的源级测试状态
    view.querySelectorAll('[data-src-test-row]').forEach(r => syncTestRow(r.dataset.srcTestRow));

    // 7 天内到期的额度包：点击查看该渠道的账号与额度包明细
    view.querySelectorAll('.relay-expiring-btn').forEach(btn => btn.addEventListener('click', e => {
      e.stopPropagation();
      if (typeof RelayExpiring === 'undefined') { App.flash('到期提醒模块未加载，请刷新页面', true); return; }
      const s = find(btn.dataset.expSrc);
      if (!s) return;
      RelayExpiring.openModal(RelayExpiring.forSource(s), '7 天内到期的额度包 · ' + (s.name || ''));
    }));
    const expAll = view.querySelector('#src-exp-all');
    if (expAll) expAll.addEventListener('click', e => {
      e.stopPropagation();
      if (typeof RelayExpiring === 'undefined') { App.flash('到期提醒模块未加载，请刷新页面', true); return; }
      const rows = RelayExpiring.allForSources(srcs.filter(s => s && s.is_relay));
      RelayExpiring.openModal(rows, '7 天内到期的额度包（本档全部反代渠道，共 ' + rows.length + ' 个）');
    });
  }

  /** 把某个源的测试状态同步到当前表格（按钮文案/禁用 + 结果行） */
  function syncTestRow(id) {
    if (!viewEl) return;
    const row = viewEl.querySelector('[data-src-test-row="' + id + '"]');
    const out = viewEl.querySelector('[data-src-test-out="' + id + '"]');
    const btn = viewEl.querySelector('[data-act="test"][data-id="' + id + '"]');
    const st = testState[id];
    if (row) row.style.display = st ? '' : 'none';
    if (out && st) {
      out.textContent = st.text || '';
      out.style.color = st.running ? 'var(--ink-dim)' : (st.ok ? 'var(--ok-text)' : 'var(--red-text)');
    }
    if (btn) {
      btn.disabled = !!(st && st.running);
      btn.textContent = st && st.running ? '测试中…' : '测试';
    }
  }

  /** 源级「测试」：真实发一次最小对话，结果留在该源下方 */
  function runTest(id) {
    const key = String(id);
    if (testState[key] && testState[key].running) return;
    testState[key] = { running: true, text: '正在测试…用该源第一把启用密钥真实发一次对话，最长约 3 分钟。' };
    syncTestRow(key);
    Api.call('/api/admin?route=source_test', { method: 'POST', body: { id }, csrf: true }, true)
      .then(d => {
        const r = (window.TestResult && TestResult.describe)
          ? TestResult.describe(d)
          : { text: d.message || (d.ok ? '测试完成' : '测试失败'), bad: !d.ok };
        testState[key] = { running: false, ok: !r.bad, text: r.text };
        syncTestRow(key);
      })
      .catch(e => {
        testState[key] = { running: false, ok: false, text: '✗ 测试失败 · ' + (e.message || e) };
        syncTestRow(key);
      });
  }

  /** 查余额：结果仍用提示条 */
  function checkBalance(id) {
    Api.call('/api/admin?route=balance', { method: 'POST', body: { id }, csrf: true })
      .then(d => App.flash(d.message || '连接正常'))
      .catch(e => App.flash(e.message, true));
  }

  /** 打开统一新增/编辑弹窗：src 为 null = 新增，有值 = 编辑（TAB 按源类型自动选中） */
  function openModal(src, reload) {
    if (typeof SourceModalPicker !== 'undefined') {
      SourceModalPicker.open({ src, isAdmin: true, onSaved: reload });
      return;
    }
    // 兜底：选择器未加载时按源类型直接开对应弹窗，保证仍能编辑
    if (src && src.is_relay && typeof SourceModalRelayEntry !== 'undefined') {
      SourceModalRelayEntry.open({ src, onSaved: reload });
    } else {
      SourceModalResource.open({ src, isAdmin: true, onSaved: reload });
    }
  }

  return { bind, closeAccPop };
})();
