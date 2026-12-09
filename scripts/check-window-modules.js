#!/usr/bin/env node
/* ============================================================
   静态 JS 模块「定义了但没挂到 window」的体检（2026-12-09）

   ## 为什么需要它

   浏览器里顶层 `const Foo = ...` **不会**变成 window.Foo。而调用方普遍写：

       html: window.Foo ? Foo.card(x) : ''

   这种写法在 Foo 没挂上时**不报错**：三元走 else 分支，渲染成空字符串。
   结果就是「标签页点开一片空白，F12 没有错误，调试模式也没有错误」。

   2026-12-09 实测同时中了三处：日志页「保留期与清理」、商品页「额度包用尽」、
   支付页配置卡。三处都是同一种写法，靠人眼 review 很难发现——
   因为每个文件单独看都是对的。

   ## 判据

   文件用顶层 `const Name = (() => {...})()` 定义模块，
   且**其它文件**（非注释处）用 `window.Name` 引用它，
   但定义文件里没有 `window.Name =`，就是问题。

   注释必须先剥掉：common-theme.js 的注释里就写着「不能用 window.Api」，
   user-announcements.js 文件头写着「依赖：window.App」——那是说明这条坑，
   不是使用它。不剥注释会报假阳性，检查本身失去可信度。

   ## 用法

       node scripts/check-window-modules.js [站点根]

   退出码 0 = 通过；1 = 有模块没挂到 window。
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

/** 剥掉 // 行注释与 /* *\/ 块注释（保留字符串内容，够用即可） */
function stripComments(src) {
  let out = '';
  let i = 0;
  let inBlock = false;
  let inLine = false;
  let quote = null;
  const n = src.length;
  while (i < n) {
    const c = src[i];
    const next = src[i + 1];
    if (inLine) {
      if (c === '\n') { inLine = false; out += c; }
      i++;
      continue;
    }
    if (inBlock) {
      if (c === '*' && next === '/') { inBlock = false; i += 2; continue; }
      if (c === '\n') out += c; // 保留换行，行号不乱
      i++;
      continue;
    }
    if (quote) {
      out += c;
      if (c === '\\') { out += next || ''; i += 2; continue; }
      if (c === quote) quote = null;
      i++;
      continue;
    }
    if (c === '"' || c === "'" || c === '`') { quote = c; out += c; i++; continue; }
    if (c === '/' && next === '/') { inLine = true; i += 2; continue; }
    if (c === '/' && next === '*') { inBlock = true; i += 2; continue; }
    out += c;
    i++;
  }
  return out;
}

const files = fs.readdirSync(jsDir)
  .filter(f => f.endsWith('.js') && !f.endsWith('.test.js'))
  .map(f => path.join(jsDir, f));

// 先读一遍并剥注释：后续所有匹配都基于剥离后的代码，避免注释干扰
const code = new Map();
for (const f of files) {
  code.set(f, stripComments(fs.readFileSync(f, 'utf8')));
}

// 每个文件定义的顶层 const 模块名
const definedIn = new Map(); // name -> [file]
for (const f of files) {
  const re = /^const ([A-Za-z0-9_]+)\s*=/gm;
  let m;
  while ((m = re.exec(code.get(f))) !== null) {
    if (!definedIn.has(m[1])) definedIn.set(m[1], []);
    definedIn.get(m[1]).push(f);
  }
}

const problems = [];
for (const [name, defs] of definedIn) {
  // 定义文件里有没有挂到 window
  const attached = defs.some(f =>
    new RegExp('window\\.' + name + '\\s*=').test(code.get(f)));
  if (attached) continue;
  // 其它文件（非注释处）有没有用 window.Name
  const users = files.filter(f =>
    !defs.includes(f) &&
    new RegExp('window\\.' + name + '[^A-Za-z0-9_]').test(code.get(f)));
  if (users.length) {
    problems.push({ name, defs, users });
  }
}

if (!problems.length) {
  console.log('✓ 所有被 window.X 引用的模块都已挂到 window');
  process.exit(0);
}

for (const p of problems) {
  console.log('[未挂到 window] ' + p.name + '  （定义于 ' +
    p.defs.map(f => path.relative(root, f)).join(', ') + '）');
  console.log('    被引用：' + p.users.map(f => path.relative(root, f)).join(' '));
  console.log('    修法：在定义文件末尾加一行 window.' + p.name + ' = ' + p.name + ';');
}
console.log('');
console.log('有模块定义了却没挂到 window：调用方的 window.X 判断恒为假，');
console.log('表现为「页面空白、控制台无错误」。');
process.exit(1);
