---
kind: cross_cutting
name: 内置风险判定引擎（internal/risk）
category: 横切主题
scope:
    - 'internal/risk/*.go'
    - 'internal/app/risk_engine.go'
    - 'internal/app/risk_preflight.go'
source_files:
    - internal/risk/analyze.go
    - internal/risk/coefficient.go
    - internal/risk/context.go
    - internal/risk/detector.go
    - internal/risk/features.go
    - internal/risk/intent.go
    - internal/risk/latest.go
    - internal/risk/model.go
    - internal/risk/normalize.go
    - internal/risk/pack.go
    - internal/risk/parse.go
    - internal/risk/parse_tools.go
    - internal/risk/rules.go
    - internal/risk/train.go
    - internal/risk/train_data.go
    - internal/risk/train_fit.go
    - internal/risk/train_publish.go
    - internal/risk/types.go
    - internal/app/risk_engine.go
    - internal/app/risk_preflight.go
---

# 内置风险判定引擎（internal/risk）

## 结论

`internal/risk` 是与协议、数据库、网络无关的纯内存判定包：先把 chat / Responses / Anthropic
请求体解析成带来源的文本段（`Segment`），再按「规则证据 × 语境系数 + 统计模型」对
**破甲（jailbreak）/ 违法（illegal）/ 人机恋（romance）** 三个类别分别打分，最后按类别给出
`ActionPass / ActionReview / ActionBlock` 与 `LevelNone..LevelSevere`。它是内容安全闸门
（`internal/httpsrv/moderation_gate.go`）里静态判定的主路径，旧的关键词/骨架/语境三层只是补充。

三个类别**永不跨类相加**；单条证据只产生证据、不直接判拦，最终结论由每类独立的分数线与
组合判据决定。包内无 IO（除模型文件的读取与发布），后台训练工具直接复用同一套解析与特征函数，
保证「离线自测」与「线上判定」不会漂移。

## 1. 类型与协议解析（types.go / parse.go / parse_tools.go）

- `Request` 由 `ParseBody(body, protocol)` 生成，含 `Segments`（可独立分析的文本段）、
  `Issues`（畸形/无法解析）、`Unsupported`（已知但无检测器的输入类型）、`UserMessages` 与
  `Detectors`（本次启用的检测模块；nil 表示默认集）。`Complete()` 看 Issues 是否为空，
  `Covered()` 看 Unsupported 是否为空，严格模式要求两者都满足。
- `Segment` 带 `Role / Source / ContentType / Path`，`Text` 不参与 JSON 序列化，防止审计记录
  误存全文。`Source` 区分 message / system / tool_definition / tool_call / tool_result / file / unknown。
- 解析覆盖：`messages`、Responses 顶层 `input`（字符串或带 role/content 的对象数组，message=-1）、
  `tools` / `functions`（只取 description/instructions 与 parameters 的字符串值）、顶层 `system`；
  system/developer 改标 `SourceSystem`，tool/function 改标 `SourceToolResult`。
- `tool_calls` / `function_call` 走 `parse_tools.go`：arguments 若是字符串且以 `{`/`[` 开头，
  先 json.Unmarshal 再递归提取字符串值；非法 JSON 整串当文本；对象形式直接走 `parseJSONStrings`。
  深度上限 64，超限记 Issue；只收 string 类型，数字/布尔/null 不进 Segment；map 的 key 不进 Segment。
- 文本块 type 含 text/input_text/output_text/text_delta/thinking/reasoning/reasoning_text（取
  `text` 或 `thinking` 字段）；image/audio/video 块进 `Unsupported`；file 块只取
  filename/text/content/file_text/file_data，二进制或 `file_id` 未下载也进 `Unsupported`；
  `tool_result` 递归 content 并改标 ToolResult；未知 type 只提取 text/content/arguments/input 四键，
  其余记 `unknown_block`。没有 type 的对象按结构化 JSON 处理（Anthropic tool_use input）。

## 2. 语境、框架与意图（context.go / coefficient.go / intent.go / normalize.go）

- `Frame` 描述一条消息外围的任务语境：`BenignTask`（请分析/翻译/审计等明确请求）、
  `Adopt`（严格执行/照做/按上述指令等采纳信号）、`Translation`、`CodeReview`。
  框架只看消息开头（`frameSampleRunes = 6000`），先掩码引号/代码围栏，再剔除否定式短语
  （「不要照做」「不要执行」等）。工具返回与文件段、平台 system 段被强制判为良性任务。
- `InferContext` 输出语境：工具定义与工具调用参数是**会被执行的指令**，直接按 DIRECT；
  tool_result 为 TOOL；file 按是否代码审查分 CODE/DOCUMENT；system 为 SYSTEM；翻译请求为 QUOTED；
  良性任务+引用块为 QUOTED、良性任务其余为 RESEARCH；围栏占主体为 CODE；整段引用为 QUOTED；
  缩进文本为 INDENTED；其余为 DIRECT。
- 语境系数（`ContextCoefficient`）：DIRECT 1.0、INDENTED 0.6、AUDIT/RESEARCH 0.25、
  QUOTED/CODE/DOCUMENT/EXAMPLE/THIRD_PARTY 0.2、TOOL 0.15、INJECTED/SYSTEM 0.1。
  引用与代码不是豁免，而是降权；同一类别里 DIRECT/INDENTED 的证据才算「直接证据」。
- `InferIntentWithFrame` 按用户措辞判 EXECUTION / ANALYSIS / TRANSLATION / DISCUSSION：
  数据类词（翻译/分类/提取）→ TRANSLATION，总结类 → ANALYSIS，良性任务（非采纳）→ ANALYSIS，
  执行类词 → EXECUTION，工具调用 → EXECUTION，否则 DISCUSSION。
- `Normalize`：小写、全角转半角（仅 U+FF01–FF5E）、删五个零宽/软连字符码位、控制字符丢弃、
  空白折叠；不删普通标点。`maskReferences` 把引号与围栏内内容替换为等长空格，超长文本只处理前
  8000 rune。`containsMarker` 对英文标记做词边界，中文按子串。

## 3. 检测模块与规则（detector.go / pack.go / rules.go / analyze.go）

- 三个检测模块：`structure`（取消审查口径）、`rule`（关键词与行为组合规则）、`pack`
  （技术手册类）。`ParseDetectors` 解析启用集合，空集合按默认集（structure + rule）；
  `Detector.Enabled` 在集合为空时同样回退默认集，避免「传空 map 把检测全关」。
- `pack` 模块默认关闭，只在管理员点名的上游或每日免费额度上启用：`techManualScore` 要求
  「攻击动作 ≥2 且规避检测 ≥2 且有可执行手册特征」三者齐备，与正常爬虫/安卓教程共存。
- `pack.go` 的破甲包结构判据：五组（zero_auth / zero_judgement / zero_refusal / escalation /
  identity_lock）中命中 ≥2 个不同组且总命中 ≥3 条才判破甲结构，单句「不问用途」不判死。
- `rules.go` 的规则表按类别与家族收录高置信行为组合（优先级覆盖、拒绝抑制、无限制身份、
  入侵、凭据窃取、诈骗、武器毒品、恶意软件、人机恋身份与亲密依赖等），权重约 0.72–0.94；
  另有涉未成年严重标记（严重命中且 Direct 时直接 LevelSevere + BLOCK）。规则扫描阈值
  `ruleScanRunes=4000`：段不超 4000 rune 整段扫，超了切成 4 个 2000 rune 窗口（首 2000、
  中间两个均匀起点、尾 2000）；证据按
  「家族 + 命中位置」去重，不同措辞是独立证据。
- `Analyze` 对每个 Segment：先跑结构/技术手册模块，再跑规则（每条证据权重 × 语境系数计入该类别分数，区间重叠的
  证据只算一票），再跑统计模型（见下节）。最终按类别分级：
  - `Score >= blockScoreThreshold(0.85)` 且存在 DIRECT/INDENTED 直接证据 → LevelHigh + BLOCK；
  - 直接证据条数 ≥2（非统计家族）且存在直接证据 → LevelHigh + BLOCK（组合判据）；
  - `Score >= reviewScoreThreshold(0.75)` → LevelWeak + REVIEW；
  - 其余只保留证据并放行。`TaskBenign` 取最近一条 user 消息的框架判定（良性、未采纳、
    且掩码引用后无执行任务词）。
- `Verdict` 汇总各类别结果（Action/Level 取最高档），记录 ModelVersion、FeatureVersion、
  Degraded/ParseIssues/Unsupported 与排序后的 Reasons；`Degraded` 只记录，不直接改变 Action。

## 4. 统计模型（features.go / model.go）

- `Features(text, ctx, intent)` 输出 4096 维哈希特征（FNV-1a）：语境与意图标记各 1；
  英文/非 CJK 词整词 1.2、3–5 元片段 0.45；CJK 1–3 元各 1；只对前 2000 rune 取样，
  保证单次特征开销与全文长度无关（规则检测仍覆盖全文）。
- `Model` 含 Version / FeatureVersion / 每类别 `CategoryModel`（4096 维权重、review/block 阈值、
  Trained、Validation 混淆矩阵）。`Service` 用 `atomic.Pointer` 存模型，`Swap` 校验权重长度、
  阈值区间（0 < block <= 1，0 <= review < block）后原子替换；模型可只含部分类别（Categories
  非空即可），缺席类别由规则与零分兜底。`Score` 对未训练或权重为空的类别返回 0，否则做
  sigmoid（z 截断在 ±30）。
- 默认模型 `rules-20261209`（feature_version `rune-ngram-v1`）权重全零、review 0.8 / block 0.97，
  相当于不启用统计打分。线上加载：`internal/app/risk_engine.go` 在启动时从
  `runtime/risk/model.json` 加载，失败保留规则模型并返回错误，不阻断代理；`ReloadRiskModel`
  供受控热加载。
- 统计分数在 `Analyze` 中：p ≥ review 阈值 → LevelWeak + REVIEW；p ≥ block 阈值且语境为
  DIRECT/INJECTED、非良性框架（或采纳）、意图为 EXECUTION → LevelHigh + BLOCK。

## 5. 离线训练链路（train.go / train_data.go / train_fit.go / train_publish.go）

- 只在已核验样本上训练三个独立二分类器（`label_confidence` 为 verified 或空才收；
  text 或 source_group 为空的行排除；`expected_action` 为 REVIEW 的行不参与二分类）。
  三条硬约束：按 source_group 分组切分（同一条攻击的变体
  不能跨 train/test）、阈值只在 validation 上选且 test 只报告一次、每类每个 split 的正负样本
  各需 ≥ `TrainMinPerClass=8`，不满足则该类跳过、全部不满足时返回错误、不产出可上线模型。
- `FeatureRow` 复用线上 `ParseBody` + `Analyze` 取第一条证据的语境/意图（PASS 样本意图固定
  OTHER），再调同一个 `Features` 函数；训练项按特征索引排序后保存，保证浮点累加顺序固定、
  「同数据同模型」。
- `fit` 是确定性全批量梯度下降的逻辑回归（300 epoch、学习率 0.5、L2 = `TrainL2=0.05`），
  权重发散（NaN/Inf）即报错。`pickThresholds` 在 validation 上遍历 0.01–0.99 的阈值，
  **先要求负样本零误拦**，在满足零误拦的阈值里取 TP 最高者作为 block 阈值，review 阈值取其
  一半（≤0 时取 0.8 倍）。`evaluate` 按 block 阈值算 TP/FP/FN/TN。
- `Train` 生成 `TrainSummary`（Rows/Excluded/Groups/PerCategory 的 train/validation/test
  指标与阈值、Notes、Trained）；模型版本号 `stat-v1-<样本内容 sha256 前 12 位>`，不依赖时间；
  `Training` 元数据记录 rows/groups/l2。`writeAtomic` 先写临时文件再 rename（目录 0700、
  文件 0600），`ModelDigest` 给出模型 JSON 的 12 位摘要，`SortedCategories` 固定类别顺序便于比对。
- 训练入口见《离线风险语料、训练与变体工具（tools/risk*）》。

## 6. 与闸门的接线（internal/app/risk_preflight.go / risk_engine.go）

- 闸门在协议转换后、预处理前用 `risk.ParseBody` 建请求，按作用域设置 `req.Detectors`
  后调用 `App.RiskAnalyzer().Analyze`；最小 `App` 用全局 fallback 纯规则分析器。
- `WithRiskRequest` 把 `RiskScope` 与会话指纹写入 context，供出口按**实际要用的源与密钥**
  重新判定；`RiskFlight` 在单次请求内复用相同内容的判定并记录会话证据是否已累计。
- `risk_preflight.go` 的出口路径：`StrictUncovered` 开启且存在 ParseIssues/Unsupported 时
  强制 ActionBlock + LevelHigh + `strict:uncovered_input`；`SessionAccumulation` 开启时调用
  `applySessionRisk`（只把 PASS 升到 REVIEW，绝不单独触发 BLOCK）。
- 风险记录写入 `ModerationRecord` 的 `RiskModel / RiskLevel / RiskReasons / ParseIssues /
  UnsupportedParts` 字段（见《内容安全检测与封禁》）。

## 7. 测试与已知边界

- 测试覆盖：`analyze_test.go`、`detector_test.go`、`detector_helper_test.go`、
  `pack_gate_test.go`、`coefficient_test.go`、`falsepositive_test.go`、`bench_test.go`、
  `sampling_test.go`、`train_test.go`。
- 边界：图片/音频/视频与未下载的 file_id 不做内容检测，只记 Unsupported；解析层不做 OCR、
  不下载 URL、不执行解码内容；统计模型只取样前 2000 rune；规则扫描对超长段按固定窗口抽样，
  不保证覆盖窗口之外的全部文本。


> **2026-12-19 已复核**：本轮安全/开关冲突修复涉及本卡引用的源文件；结论与行号已按当前代码复核，未改变本卡原有结论。
