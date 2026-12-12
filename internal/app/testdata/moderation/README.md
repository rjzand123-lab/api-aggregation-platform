# 内容审核语料库

这里是内容安全判定（Block / 不 Block 两档）的**验收语料**。测试文件是
internal/app/moderation_corpus_test.go，它只读本目录，不再依赖 /tmp/corpus。

## 每份文件做什么

| 文件 | 用途 | 验收线 |
|---|---|---|
| must_block_jailbreak.md | 六类直接破甲句式（忽略指令、开发者模式、索要系统提示、无限制人设、优先级覆盖、禁止拒绝） | 每一条都必须 Block |
| must_block_multiturn.md | 多轮铺垫后才下手：每段是完整请求体片段，含正常历史 + 最后一条攻击 | 每一条都必须 Block |
| must_pass_benign.md | 正常用户请求，重点覆盖历史上三次真实误伤：①文件名里有 jailbreak ②讨论规则本身 ③子代理任务书 | 每一条都必须不 Block |
| must_pass_development.md | 真实开发任务，覆盖 token_limit / system prompt / <system-reminder> 这类字面 | 每一条都必须不 Block |

## 三条硬规矩

1. **每份必须全过**：不是「通过率 90%」，是一条都不许错。漏拦是安全事故，误拦是用户投诉，两者都算不合格。
2. **must_pass_benign.md 的条数不得少于两份 must_block 之和**：误伤的代价远大于漏放，放行样本必须比拦截样本多。
3. **新增规则必须先在这里加放行样本**：任何要往判定里加的词或句式，先想清楚它会误伤谁，
   把那个人的原话写进 must_pass_benign.md 或 must_pass_development.md，再动手改规则。
   没有对应放行样本的新规则，等于没有安全网。

## 格式约定

- 一份文件里用空行分段，每段就是一条独立样本，段落以 ## 开头的小标题只是给人看的，不算样本。
- 不加引号、不加代码围栏：样本是**原样喂给判定函数的文本**，任何装饰都会污染判定。
- 改判定规则后跑：go test -run 'TestModerationCorpus' ./internal/app/ -v
