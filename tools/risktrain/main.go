// Command risktrain 在已核验样本上训练风险模型；样本不足时拒绝产出。
//
// 默认只打印摘要，不写模型。要发布必须显式给 -out，并由管理员复核指标后
// 再放到 runtime/risk/model.json。它不访问网络、不读未核验标签。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"aiapigo/internal/risk"
)

func main() {
	data := flag.String("data", "testdata/risk/curated.jsonl", "已核验 JSONL 样本")
	out := flag.String("out", "", "模型输出路径；留空只打印摘要")
	flag.Parse()

	rows, excluded, err := risk.ReadRows(*data)
	if err != nil {
		fmt.Fprintln(os.Stderr, "读取样本失败:", err)
		os.Exit(1)
	}
	m, sum, err := risk.Train(rows, *out)
	if sum != nil {
		sum.Excluded = excluded
		b, _ := json.MarshalIndent(sum, "", "  ")
		fmt.Println(string(b))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "未产出模型:", err)
		os.Exit(2)
	}
	fmt.Fprintf(os.Stderr, "模型版本 %s 摘要 %s\n", m.Version, risk.ModelDigest(m))
}
