/* ============================================================
   安装向导页交互（步骤切换 / 环境检查渲染 / 提交安装）
   ------------------------------------------------------------
   从 static/install.html 的内联 <script> 抽出
   （原文件 311 行，超 200 行硬上限）。

   依赖：无外部库，仅原生 fetch 与 DOM。
   后端接口：/install（GET 取状态、POST 提交）、/install/env（环境检查）。
   ============================================================ */
'use strict';

/* 转义用 base-util.js 的公共实现（2026-12-07 重复代码自查）。
   本页只加载本文件，不加载 common.js，因此不能依赖 App.esc；
   base-util.js 必须排在 install.js 之前（见 static/install.html）。
   声明放在文件最前：下面几个函数在事件回调里用 esc，别让它们读到 TDZ。 */
const esc = BaseUtil.esc;

const $ = id => document.getElementById(id);
const show = (el, on) => el.classList.toggle('hide', !on);
const msg = (el, text, kind) => {
  el.className = 'msg' + (kind ? ' ' + kind : '');
  el.textContent = text || '';
};

async function api(action, body) {
  const r = await fetch('/install?action=' + action, {
    method: body ? 'POST' : 'GET',
    headers: body ? { 'Content-Type': 'application/json' } : {},
    body: body ? JSON.stringify(body) : undefined,
    credentials: 'same-origin',
  });
  let j = null;
  try { j = await r.json(); } catch (e) {}
  if (!j) throw new Error('服务端返回了非 JSON 响应（HTTP ' + r.status + '）');
  if (!j.ok) throw new Error(j.error || ('请求失败 HTTP ' + r.status));
  return j.data || {};
}

function formParams() {
  return {
    host: $('f-host').value.trim(),
    port: +$('f-port').value || 3306,
    name: $('f-name').value.trim(),
    user: $('f-user').value.trim(),
    pass: $('f-pass').value,
    redis_host: $('f-redis-host').value.trim(),
    redis_port: +$('f-redis-port').value || 6379,
    redis_prefix: $('f-redis-prefix').value.trim(),
    admin_user: $('f-admin-user').value.trim(),
    admin_pass: $('f-admin-pass').value,
  };
}

// 步骤 1 → 2：先校验必填，再进环境检查
$('btn-check').addEventListener('click', async () => {
  const p = formParams();
  if (!p.name) { msg($('db-msg'), '请填写数据库名', 'err'); return; }
  if (!p.user) { msg($('db-msg'), '请填写数据库用户名', 'err'); return; }
  msg($('db-msg'), '');

  show($('stepDB'), false); show($('stepEnv'), true);
  $('s1').className = 'done'; $('s2').className = 'on';

  const box = $('env-checks');
  box.innerHTML = '<p class="sub" style="margin:0">正在检查…</p>';
  msg($('env-msg'), '');
  show($('btn-install'), false);
  try {
    const d = await api('check', p);
    box.innerHTML = '<ul class="checks">' + d.checks.map(c => `
      <li class="${c.ok ? 'ok' : 'bad'}">
        <span class="icon">${c.ok ? '✓' : '✕'}</span>
        <div>
          <div>${esc(c.name)}${c.required ? '' : ' <span style="color:var(--muted)">（可选）</span>'}</div>
          ${c.detail ? '<div class="detail">' + esc(c.detail) + '</div>' : ''}
        </div>
      </li>`).join('') + '</ul>';

    if (d.can_install) {
      msg($('env-msg'), '环境检查通过，可以开始安装。', 'ok');
      show($('btn-install'), true);
    } else {
      msg($('env-msg'), '存在未通过的必需项，请修复后返回上一步重试。', 'err');
    }
  } catch (e) {
    msg($('env-msg'), e.message, 'err');
    box.innerHTML = '';
  }
});

$('btn-back1').addEventListener('click', () => {
  show($('stepEnv'), false); show($('stepDB'), true);
  $('s1').className = 'on'; $('s2').className = '';
});

// 步骤 2 → 3：执行安装
$('btn-install').addEventListener('click', async () => {
  const btn = $('btn-install');
  btn.disabled = true; btn.textContent = '安装中…';
  msg($('env-msg'), '');
  try {
    const d = await api('run', formParams());
    show($('stepEnv'), false); show($('step3'), true);
    $('s2').className = 'done'; $('s3').className = 'on';

    msg($('done-msg'), '安装成功！');
    let html = '<ul class="checks">' +
      row('数据库', d.database_created ? '已新建' : '已存在（复用）') +
      row('数据表', '新建 ' + d.tables_created + ' 张' + (d.tables_existed ? '，已存在 ' + d.tables_existed + ' 张' : '')) +
      row('配置文件', d.config_path) +
      '</ul>';

    if (d.admin_created) {
      /* 初始密码不再随响应返回（2026-12-09 安全修复）：该接口匿名可达，
         明文密码走网络会让「先到者即拿到管理员」。现在与 CLI 安装一致，
         密码只写进服务器上的 0600 一次性文件，页面只告诉用户去哪儿取。 */
      html += '<p class="sub" style="margin:14px 0 0">管理员账号：<b>' + esc(d.admin_user) + '</b></p>';
      if (d.admin_password_file) {
        html += '<p class="sub" style="margin:6px 0 0">初始密码已写入服务器文件（<b>权限 0600，只含该密码</b>）：</p>' +
                '<code class="k">' + esc(d.admin_password_file) + '</code>' +
                '<p class="sub" style="margin:6px 0 0">请在服务器上查看该文件，登录后立即在「系统设置 → 修改我的密码」改掉，并删除该文件。</p>';
      } else {
        html += '<p class="sub" style="margin:6px 0 0">初始密码写入文件失败。请用命令行 <b>aiapigo -maintenance hash-password</b> 生成哈希后更新 admins 表重置。</p>';
      }
    } else {
      html += '<p class="sub" style="margin:14px 0 0">管理员已存在，未改动。</p>';
    }
    $('done-detail').innerHTML = html;
    if (d.login_url) $('btn-login').href = d.login_url;
  } catch (e) {
    msg($('env-msg'), e.message, 'err');
    btn.disabled = false; btn.textContent = '开始安装';
  }
});

function row(k, v) {
  return '<li class="ok"><span class="icon">✓</span><div><div>' + esc(k) +
         '</div><div class="detail">' + esc(v) + '</div></div></li>';
}

