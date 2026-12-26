package main

import (
	plugin "aiapigo/sdk/go"
	"context"
	"encoding/json"
	"log"
)

func main() {
	m := plugin.Manifest{API: "v1", Name: "example-notifier", Version: "1.0.0", Minimum: "1.0.0", Capabilities: []plugin.Capability{{Type: "notifier", Actions: []string{"send"}, Path: "/v1/send", Timeout: 3000, Scopes: []string{"alert.send"}}}}
	if err := plugin.Serve(m, func(ctx context.Context, r plugin.Request) (any, error) {
		var event struct {
			ID       int64
			Severity int
		}
		if err := json.Unmarshal(r.Payload, &event); err != nil {
			return nil, err
		}
		log.Printf("alert id=%d severity=%d", event.ID, event.Severity)
		return map[string]bool{"accepted": true}, nil
	}); err != nil {
		log.Fatal(err)
	}
}
