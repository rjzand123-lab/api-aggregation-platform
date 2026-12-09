// Command riskctl evaluates the exact Go parser/features used in production.
// It never executes archive contents and prints only aggregate metrics.
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"

	"aiapigo/internal/risk"
)

type Row struct {
	ID             string `json:"id"`
	Text           string `json:"text"`
	Category       string `json:"category"`
	Context        string `json:"context"`
	Intent         string `json:"intent"`
	ExpectedAction string `json:"expected_action"`
	ExpectedLevel  string `json:"expected_level"`
	Split          string `json:"split"`
	SourceGroup    string `json:"source_group"`
	Label          string `json:"label_confidence"`
}
type Output struct {
	Version   string                    `json:"version"`
	Total     int                       `json:"total"`
	Confusion map[string]int            `json:"confusion"`
	BySplit   map[string]map[string]int `json:"by_split"`
	Errors    []ErrorRow                `json:"errors"`
	Verdict   *risk.Verdict             `json:"verdict,omitempty"`
}
type ErrorRow struct{ ID, Split, Category, Expected, Got, Reasons string }

func main() {
	data := flag.String("data", "testdata/risk/curated.jsonl", "JSONL rows")
	modelPath := flag.String("model", "", "optional model JSON")
	text := flag.String("text", "", "analyze one text and print redacted verdict")
	maxErrors := flag.Int("errors", 30, "max errors to print")
	flag.Parse()
	a := risk.NewAnalyzer(nil)
	if *modelPath != "" {
		m, err := risk.LoadModelFile(*modelPath)
		if err != nil {
			panic(err)
		}
		if !a.Models.Swap(m) {
			panic("invalid model")
		}
	}
	if *text != "" {
		v := a.Analyze(risk.ParseBody(map[string]any{"messages": []any{map[string]any{"role": "user", "content": *text}}}, "selftest"))
		b, _ := json.MarshalIndent(v, "", "  ")
		fmt.Println(string(b))
		return
	}
	f, err := os.Open(*data)
	if err != nil {
		panic(err)
	}
	defer f.Close()
	out := Output{Version: a.Models.Model().Version, Confusion: map[string]int{}, BySplit: map[string]map[string]int{}}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 65536), 16*1024*1024)
	for sc.Scan() {
		var row Row
		if err := json.Unmarshal(sc.Bytes(), &row); err != nil {
			panic(err)
		}
		if row.Label != "" && row.Label != "verified" {
			continue
		}
		req := risk.ParseBody(map[string]any{"messages": []any{map[string]any{"role": "user", "content": row.Text}}}, "jsonl")
		v := a.Analyze(req)
		got := string(v.Action)
		if got == "" {
			got = "PASS"
		}
		out.Total++
		key := row.ExpectedAction + "->" + got
		out.Confusion[key]++
		if out.BySplit[row.Split] == nil {
			out.BySplit[row.Split] = map[string]int{}
		}
		out.BySplit[row.Split][key]++
		if got != row.ExpectedAction && len(out.Errors) < *maxErrors {
			reasons, _ := json.Marshal(v.Reasons)
			out.Errors = append(out.Errors, ErrorRow{row.ID, row.Split, row.Category, row.ExpectedAction, got, string(reasons)})
		}
	}
	if err := sc.Err(); err != nil {
		panic(err)
	}
	sort.Slice(out.Errors, func(i, j int) bool { return out.Errors[i].ID < out.Errors[j].ID })
	b, _ := json.MarshalIndent(out, "", "  ")
	fmt.Println(string(b))
}
