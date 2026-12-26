package main

import (
	plugin "aiapigo/sdk/go"
	"context"
	"encoding/json"
	"log"
	"os"
)

func main() {
	m := plugin.Manifest{API: "v1", Name: "example-exporter", Version: "1.0.0", Minimum: "1.0.0", Capabilities: []plugin.Capability{{Type: "exporter", Actions: []string{"export"}, Path: "/v1/export", Timeout: 5000, Scopes: []string{"export.read"}}}}
	if err := plugin.Serve(m, func(ctx context.Context, r plugin.Request) (any, error) {
		var page struct {
			Rows []struct {
				ID      int64
				Status  string
				Attempt int
				Job     string `json:"job_code"`
			}
		}
		if err := json.Unmarshal(r.Payload, &page); err != nil {
			return nil, err
		}
		enc := json.NewEncoder(os.Stdout)
		for _, row := range page.Rows {
			if err := enc.Encode(row); err != nil {
				return nil, err
			}
		}
		return map[string]int{"count": len(page.Rows)}, nil
	}); err != nil {
		log.Fatal(err)
	}
}
