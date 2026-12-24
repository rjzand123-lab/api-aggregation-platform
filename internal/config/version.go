// 对外接口版本与兼容性基线常量。
package config

// APIVersion 当前对外公共接口版本
const APIVersion = "v1"

// CompatPolicy 兼容性承诺：新增表/列只增不删；公共接口变更保留过渡期并在 ADR 记录
const CompatPolicy = "N-1 兼容：新增表/列只增不删；公共接口变更保留过渡期并在 ADR 记录"
