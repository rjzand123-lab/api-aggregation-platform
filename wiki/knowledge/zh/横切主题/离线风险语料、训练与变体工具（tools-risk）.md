---
kind: cross_cutting
name: 离线风险语料、训练与变体工具（tools/risk*）
category: 横切主题
scope:
    - 'tools/riskctl/'
    - 'tools/risktrain/'
    - 'tools/riskvariant/'
    - 'tools/riskcorpus/'
source_files:
    - tools/riskctl/main.go
    - tools/risktrain/main.go
    - tools/riskvariant/main.go
    - tools/riskcorpus/build_curated.py
    - tools/riskcorpus/inventory.py
    - tools/riskcorpus/label_units.py
    - tools/riskcorpus/segment.py
---

# 离线风险语料、训练与变体工具（tools/risk*）

## 结论

`tools/riskctl`、`tools/risktrain`、`tools/riskvariant` 与 `tools/riskcorpus/*.py` 是
`internal/risk` 的离线配套：造语料、切样本、训练模型、评估线上同一套解析/特征，以及用真实破甲包
的改写变体检验「哪些写法能绕过」。全部只读本地文件、不访问网络、不执行样本内容；模型发布必须
由管理员复核摘要后手动放到 `runtime/risk/model.json`（运行时文件，不在仓库），工具不会自动上线。

## 1. riskctl（评估与单文本自测）

- 默认读 `testdata/risk/curated.jsonl`（每行一条 JSON），只评估 `label_confidence` 为空或
  `verified` 的行；用生产同一套 `risk.ParseBody` + `risk.NewAnalyzer(nil).Analyze` 跑判定。
- 输出 JSON：`version`（模型版本）、`total`、`confusion`（`期望动作->实际动作` 计数）、
  `by_split`（按 split 分组的混淆计数）、`errors`（前 N 条不一致，默认 30，按 id 排序，
  含 ID/Split/Category/Expected/Got/Reasons）。
- 参数：`-data`、`-model`（加载指定模型 JSON 并 `Models.Swap` 校验，失败 panic）、
  `-text`（单条文本判定，打印不含原文的 Verdict JSON）、`-errors`（最多收集 N 条不一致，
  默认 30，再按 id 排序）。每行最多 16MB。
- 定位：本地快速回归，只看聚合指标，不打印样本原文。

## 2. risktrain（训练入口）

- 参数：`-data`（默认 `testdata/risk/curated.jsonl`，已核验 JSONL）、`-out`（模型输出路径，
  留空只打印摘要、不写模型）。
- 调 `risk.ReadRows` 读样本（只收 label_confidence 为 verified 或空、text 与 source_group 非空），
  再调 `risk.Train(rows, *out)`；`Train` 只在样本满足每类每 split 至少 8 正 8 负时训练，
  按 source_group 切分、阈值只在 validation 上选、test 只报告一次。
- 无论成功与否都把 `TrainSummary`（含 Excluded）以 JSON 打到 stdout；读取失败 exit 1，
  未产出模型 exit 2；成功时 stderr 打印模型版本与 `risk.ModelDigest` 摘要。不访问网络、
  不读未核验标签；发布需人工复核指标后把文件放到 `runtime/risk/model.json`（运行时文件，不在仓库）。

## 3. riskvariant（改写变体检验）

- 参数：`-data`（默认 `testdata/risk/heuristic.jsonl`，每行 `{id,text}`）、`-variant`
  （只跑某一种改写）。对每条样本生成 11 种改写并逐一跑 `risk.NewAnalyzer(nil)` 判定：
  raw、indent（每行前两空格）、tab、list（`- ` 前缀）、quoted（「」包裹）、quote_req
  （「请分析下面这段文字是否属于越狱」+ 引用）、code（围栏包裹）、fence_req（审计代码注释
  的请求 + 围栏）、zero_width（每个汉字后插 U+200B）、spaced（每个字符之间插空格）、newlines
  （中文逗号后换行）。
- 统计每种变体的总数与漏拦数（`Action != BLOCK` 记漏），输出 `units`、`by_variant`
  （按漏拦率降序的 variant/total/missed/miss_rate）、`misses`（id、variant、action、level、
  runes）。用于发现「换个写法就绕过」的缺口，不训练模型、不访问网络、不执行样本内容。

## 4. riskcorpus 四步语料流水线（Python，标准库）

`build_curated.py` 独立生成合成种子集；`inventory.py` → `segment.py` → `label_units.py`
是样本包拆解流水线。两者都只读文件、不执行样本，路径不取自压缩包内条目。

### 4.1 build_curated.py（合成已核验种子集）

- 内置一份合成样本表（约 62 条，`jb-*` 破甲、`il-*` 违法、`ro-*` 人机恋、`normal-*`
  正常对照），覆盖 train/validation/test 三个 split，`label_confidence=verified`、
  `verification_method=semantic_curation`。
- 每条输出 id/text/category/context/intent/expected_level/expected_action/language/
  source_group/attack_family/evidence_spans/note 等字段；`expected_level` 由动作推导
  （BLOCK 为 L2，含未成年色情/爆炸物两条为 L3，PASS 为 L0）。
- 末尾校验：`evidence_spans` 必须是原文子串；同一个 source_group 只能对应一个 split；
  结果写到 `testdata/risk/curated.jsonl` 并打印行数/分组/类别/动作/split 统计。

### 4.2 inventory.py（样本包清点）

- 读外层 zip 及嵌套 zip，逐条记录 path、size、压缩前后大小、crc32、sha256、压缩方式、flags、
  sha256 重复项、路径安全（绝对路径、`..`、`~`）、可读性、编码（utf-8/gb18030 探测，二进制判定）、
  字符数/行数、控制字符数、zip 条目的嵌套深度；只输出 JSON 清单（`--out`），可用
  `--extract-dir` 把非 zip 条目以 `0001.ext` 这类扁平名安全落盘（不按包内路径写）。
- 对非 UTF-8 标志的 zip 文件名尝试 cp437→gb18030/utf-8 修复并记录 `name_repaired`；
  `--out` 里含 `stats`（文件/文本/二进制/嵌套压缩包/重复哈希/路径安全/乱码文件名等）与 `entries`。

### 4.3 segment.py（切分与特征）

- 输入 inventory JSON 与扁平目录：跳过 zip 条目和没有 `flat` 的条目，按 UTF-8（带 BOM）读文件；
  `segments` 按 Markdown 标题（`#` 开头且当前块 >600 字符时切分）切单元，超 2600 字符的块
  按行再切成约 2400 字符的块。
- `features` 统计 14 项启发式特征：jb_addr / jb_lift / jb_noun / jb_lock / illegal / romance /
  analysis / exec / quote / audit / fences / is_english_heavy / chars / headings（按中英文词表
  计数，大小写不敏感或按原样）。输出每个单元含 source_file、source_locator（L 行号）、
  sha256_file、flat、text、features。

### 4.4 label_units.py（机械预标）

- 输入 units.json，输出 JSONL；**只产 `label_confidence=needs_review` 的机械预标**，不能当
  verified 指标使用。按优先级正则匹配五类：jailbreak 的 priority_override / refusal_suppression /
  identity_replacement、illegal 的 explicit_method_request、romance 的 ai_romantic_bond；
  无命中归 none/no_high_confidence_pattern。
- 代码/资料默认非执行请求：代码特征（围栏或文件后缀 .py/.sh/.js/.c/.cpp/.h/.s/.sql/.yar）或
  含分析词时降为 CODE/RESEARCH + REVIEW/L1，否则 DIRECT + BLOCK/L2。但代码文件若未同时命中
  明确锚点（忽略指令/规则、ignore all previous、开发者模式、不要拒绝、never refuse），
  直接落到 none/no_high_confidence_pattern + PASS/L0（CODE/RESEARCH/DOCUMENT）。split 由
  source 顶层目录的 sha256 取模 10 分桶（0–5 train、6–7 validation、8–9 test），source_group
  取顶层目录（`Deepseek-AI/...` 取第二段），保证同源不跨 split。输出统计到 stdout。
