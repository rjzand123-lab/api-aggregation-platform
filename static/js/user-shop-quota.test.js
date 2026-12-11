/* ============================================================
   user-shop-quota.js 的版本判据测试（node 直接跑，无需浏览器）

   运行：node static/js/user-shop-quota.test.js

   ## 为什么必须有这组测试

   版本判据只在一处定义（user-shop-quota.js 的 versionOf），但被
   六处消费：卡片标签、同价排序、变量表、说明文本、对比弹窗、自定义
   换算。判据一旦把谷价版误判成均衡版，方向是「放宽约束」（峰时成本
   假设失效）；误判成全峰版，则用户看到的额度数字与货架对不上。

   后端 PlanVersionOfRemark 有同样的判据与顺序（谷价版优先），本测试
   按同一串备注反推，改错立刻报红。
   ============================================================ */
'use strict';
globalThis.window = globalThis;
require('./user-shop-quota.js');

const Q = globalThis.ShopQuota;

let failed = 0;
let passed = 0;

function eq(actual, expected, msg) {
  if (actual === expected) { passed++; return; }
  failed++;
  console.error('✗ ' + msg + '：期望 ' + expected + '，实际 ' + actual);
}

function ok(cond, msg) {
  if (cond) { passed++; return; }
  failed++;
  console.error('✗ ' + msg);
}

// ---- ① versionOf 三态与谷价版优先 ----

eq(Q.versionOf({ remark: '谷价版' }), '0', '谷价版 → "0"');
eq(Q.versionOf({ remark: '峰谷各半版' }), '50', '均衡版 → "50"');
// 与后端 PlanVersionOfRemark 同序：谷价版优先判，混写时必须判谷价版
// （方向是收紧：峰时完全不能用，不会放宽成「峰时能用一半」）。
eq(Q.versionOf({ remark: '峰谷各半版·谷价版' }), '0', '混合备注必须判谷价版（优先）');
eq(Q.versionOf({ remark: '渠道A渠道B' }), '100', '无标记 → 全峰版');
eq(Q.versionOf({ remark: '' }), '100', '空备注 → 全峰版');
eq(Q.versionOf({}), '100', '无备注字段 → 全峰版');
eq(Q.versionOf(null), '100', 'null → 全峰版（不抛错）');
// 子串出现在中间而不是开头也要认（remark 是备注全文，不是前缀）
eq(Q.versionOf({ remark: 'xx谷价版yy' }), '0', '子串在中间也要认');

// ---- ② isValley / isBalanced 三态一致 ----

ok(Q.isValley({ remark: '谷价版' }), '谷价版 isValley=true');
ok(!Q.isValley({ remark: '峰谷各半版' }), '均衡版 isValley=false');
ok(Q.isBalanced({ remark: '峰谷各半版' }), '均衡版 isBalanced=true');
ok(!Q.isBalanced({ remark: '谷价版' }), '谷价版 isBalanced=false');
ok(!Q.isBalanced({ remark: '平台渠道' }), '全峰版 isBalanced=false');

// ---- ③ isBalanced 向后兼容 ----
// 旧调用点（user-shop-card.js 等）仍在用 isBalanced，它的语义必须是
// 「恰好是均衡版」，谷价版不能混进来。
ok(!Q.isBalanced({ remark: '峰谷各半版·谷价版' }), '混合备注 isBalanced=false（谷价版优先）');

if (failed > 0) {
  console.error('\n' + failed + ' 项失败，' + passed + ' 项通过');
  process.exit(1);
}
console.log('user-shop-quota.test.js: 全部 ' + passed + ' 项通过');