#!/usr/bin/env node
/* ============================================================
   前端接口 URL 体检：找「route=xxx?yyy」这类双问号拼接（2026-12-09）

   ## 为什么需要它

   URL 里出现第二个 '?' 时，它后面的全部内容都会变成 route 的值：

       /api/admin.php?route=contrib_list?status=0
       → 后端收到 route = "contrib_list?status=0"
       → 路由表查不到 → 「未知接口: contrib_list?status=0」

   2026-12-09 实际就是这个现象：贡献页一片空，F12 里一条 404，
   而路由表里 contrib_list 明明登记着。人看代码很难发现——
   因为 '?status=' 那行单独看完全正常。

   正确写法是追加参数用 '&'。

   ## 判据

   源码里出现 `route=<标识符>` 紧跟一个字符串拼接，而拼接内容以 '?' 开头。
   只认「同一个表达式内」的情况，避免把相邻两行误判。

   ## 用法

       node scripts/check-api-urls.js [站点根]

   退出码 0 = 通过；1 = 有问题。
   ============================================================ */
'use strict';

const fs = require('fs');
const path = require('path');

const root = process.argv[2] || '.';
const jsDir = path.join(root, 'static', 'js');

if (!fs.existsSync(jsDir)) {
  console.error('找不到目录：' + jsDir);
  process.exit(1);
}

const files = fs.readdirSync(jsDir)
  .filter(f => f.endsWith('.js') && !f.endsWith('.test.js'))
  .map(f => path.join(jsDir, f));

const problems = [];

for (const f of files) {
  const lines = fs.readFileSync(f, 'utf8').split('\n');
  lines.forEach((line, i) => {
    // 跳过注释行
    const code = line.replace(/^\s*\/\/.*$/, '').replace(/^\s*\*.*$/, '');
    if (!code.trim()) return;

    // 模式 1：'route=xxx' + '?yyy' —— 直接拼双问号
    if (/route=[A-Za-z0-9_]+['"`]?\s*\+\s*['"`]\?/.test(code)) {
      problems.push({ file: f, line: i + 1, text: line.trim(), why: "route 后面直接拼了 '?'" });
      return;
    }
    // 模式 2：拼接一个查询串变量（如 + q）——要回溯该变量的定义，
    // 看它究竟以 '?' 还是 '&' 开头。
    //
    // 只报「以 '?' 开头」的：那才是真 bug。以 '&' 开头是正确的追加写法，
    // 不能报——报假阳性会让这个检查失去可信度（和 check-window-modules
    // 剥注释是同一个理由）。
    const m = code.match(/route=[A-Za-z0-9_]+['"`]\s*\+\s*([A-Za-z_$][A-Za-z0-9_$]*)\b/);
    if (m) {
      const v = m[1];
      // 在同一个文件里找该变量的定义：const/let/var v = ... ? / &
      const defRe = new RegExp('(?:const|let|var)\\s+' + v + '\\s*=\\s*[^;]*?([\'"\`])\\?');
      const defLine = lines.slice(0, i + 1).reverse().find(l => defRe.test(l));
      if (defLine) {
        const dm = defLine.match(/=\s*[^;]*?(['"\`])(\?|&)/);
        if (dm && dm[2] === '?') {
          problems.push({
            file: f, line: i + 1, text: line.trim(),
            why: "拼接的变量 " + v + " 以 '?' 开头（定义在第 " +
              (lines.indexOf(defLine) + 1) + " 行），会变成 route 的一部分",
          });
        }
      }
    }
  });
}

if (!problems.length) {
  console.log('✓ 未发现 route 后面拼双问号的写法');
  process.exit(0);
}

for (const p of problems) {
  console.log('[可疑 URL 拼接] ' + path.relative(root, p.file) + ':' + p.line);
  console.log('    ' + p.text);
  console.log('    原因：' + p.why);
  console.log("    正确写法：追加参数用 '&'，例如 route=xxx&status=0");
}
console.log('');
console.log('URL 里出现第二个 ? 时，后面的内容会变成 route 的值，');
console.log('后端查不到该路由，回「未知接口: xxx?yyy」，页面一片空。');
process.exit(1);
