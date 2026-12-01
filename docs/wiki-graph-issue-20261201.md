# 缺陷报告：变更快照与覆盖率分母未复用索引侧的过滤口径

> 提交方：api.yiqion.cn（被索引的宿主项目）一侧
> 环境：Node v24.21.0，仓库 `/root/wiki-knowledge-graph`，systemd `wiki-web.service`，MCP 9112
> 复现时间：2026-12-01 22:20 前后

## 一句话

`kb_check_changes` 与 `kb_stats` 的源码集合走的是 `fg(["**/*"])` + `ignoreGlobs()`，
**没有**复用 `lib/vector-collect.mjs` 里的扩展名白名单与 `SENSITIVE_PATH_PATTERNS`。
结果是快照把 `runtime/.gocache` 这类非源码全部算进来，真实变更被淹没。

## 实测数据（本项目，8804 条快照条目）

| 分类 | 条数 |
|---|---|
| 命中敏感路径（`runtime/` 等） | 7869 |
| 扩展名不在 `TEXT_EXT` 白名单 | 53 |
| **合格源码** | **882** |

- 快照总条目 **8804**，真实源码 **882** → 覆盖率分母虚高 **10.0 倍**
- 污染主体：`runtime/.gocache` 的 Go 编译缓存 **7857** 个文件（无扩展名）

## 症状一：`kb_check_changes` 漏报真实变更

新基线建立后，工具报告：

```json
{ "total": 1, "changed": ["runtime/debug.log"] }
```

**实际**：知识产物最后修改于 `2026-11-28 21:00`（北京时间），此后有 **52 个 commit、
190 个非 wiki/docs 文件**变更（`internal/app` 70、`internal/httpsrv` 41、`static/js` 14）。全部被吞掉。

原因：基线里混进了 7857 个 gocache 文件，真实的 190 个变更占比约 2%，
在 `total/changed` 的汇总口径下完全不可见；同时 `runtime/debug.log` 被持续写入，
所以每次都报这**同一个噪音**，把真实变更挤在后面。

补充一个容易被忽略的点：**`buildSnapshot` 继承旧 hash**
（`lib/snapshot.mjs:33` 的 `oldSnap?.[f]?.hash ?? null`）。
本次快照从 357 条扩到 8804 条时，882 个真实源码里已有 hash 的那部分被直接继承，
`compareSnapshots` 只在 size/mtime 变化时才重算——所以「新增 8522 条」这个事件本身
没有被当作变更报出来，静默完成了基线重建。

## 症状二：`kb_stats` 覆盖率失真

```json
{ "source": { "total": 8804, "referenced": 77, "coverage": "0.9%" } }
```

真实分母应为 882，即覆盖率约 **8.7%**。0.9% 这个数字会让人误判「知识库基本没建」。

## 症状三：`kb_prepare` 的 `missingSources` 建议不可用

覆盖率分母含 7866 个 `runtime/` 条目，`gap.missingSources`（补卡建议）里
出现的是编译缓存路径，不是可补卡的源码。

## 根因定位

三处各自维护源码集合口径：

```
lib/vector-collect.mjs:13  TEXT_EXT 扩展名白名单        ← 有（正确）
lib/vector-collect.mjs:24  SENSITIVE_PATH_PATTERNS     ← 有（正确）
lib/snapshot.mjs:20        fg(["**/*"]) + ignoreGlobs() ← 无扩展名/敏感过滤
lib/products.mjs:139       collectSourceFiles 同上       ← 无扩展名/敏感过滤
```

`lib/ignore.mjs` 的头注释写的是「只放**按名字**忽略的目录」，
并把「扩展名白名单、敏感文件黑名单」明确划给使用方自己维护。
这条约定在 `vector-collect` 里落实了，在 `snapshot` 与 `products` 里没落实。

另外 `SENSITIVE_PATH_PATTERNS` 里**已经包含** `/(^|\/)runtime\//`，
说明「runtime 不是源码」这个判断在仓库里是存在的——只是没被快照与覆盖率分母用到。

## 建议修法（两种，倾向 A）

### A. 把「源码集合」收成单一来源（与 ignore.mjs 同一思路）

在 `lib/ignore.mjs` 或新模块里提供：

```js
// 源码文件判定：目录忽略 + 扩展名白名单 + 敏感路径
export function isSourceFile(relPath) { ... }
// 扫描源码文件集：snapshot / products / vector-collect 共用
export async function scanSourceFiles(targetPath, { extraIgnore } = {}) { ... }
```

让 `buildSnapshot`、`collectSourceFiles`、`collectFiles` 都调它。
这样「哪些算源码」只有一处定义，与 `ignore.mjs` 头注释的既有约定一致。

### B. 至少给快照补上敏感路径过滤

最小改动：`lib/snapshot.mjs` 的 `ignoreGlobs([...])` 里补 `"**/runtime/**"`。
但这只是打补丁，扩展名白名单的漂移仍在（本次 53 个文件）。

## 需要注意的两点

1. **修完必须重建基线**：现有 `wiki/.meta/file-snapshot.json` 已含 7866 条
   `runtime/` 记录，改过滤规则后要删掉重建（或写迁移），否则旧条目会一直留着。
2. **`runtime/` 在宿主的 `.gitignore` 里，但索引器不读 `.gitignore`**——
   这是设计选择（注释里写了「需独立维护」），那更需要在 `ignore.mjs` 里显式列出。

## 我们这边已做的规避（供参考，不是修法）

宿主项目侧改用「知识产物最新 mtime vs `git log --since`」自算增量集，
完成了 11-28 之后的增量（新增 6 张卡片、修正 6 张过期卡片、沉淀 4 条记忆）。
但这是绕过，工具本身的漏报还在。

## 顺带一条建议

`kb_check_changes` 的 `total/changed` 汇总口径下，一个高频写入的日志文件
（`runtime/debug.log`）能稳定压住所有真实变更。建议：
- 对「非源码」变更单独归类，不与源码变更混在同一个 `total` 里
- 或让 `changed` 按目录聚合输出，避免单个噪音条目占满视野
