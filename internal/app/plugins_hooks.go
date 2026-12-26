package app

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strconv"
	"time"
)

func deploymentPlugin(key string) int64 {
	v, _ := strconv.ParseInt(os.Getenv(key), 10, 64)
	return v
}

// Risk can only add a rejection, never reverse the existing gateway verdict.
func (a *App) PluginDeny(ctx context.Context, rid string, tier int, stream bool) bool {
	id := deploymentPlugin("AIAPIGO_RISK_PLUGIN")
	if id < 1 {
		return false
	}
	raw, e := a.PluginInvoke(ctx, id, rid, "risk", "augment", map[string]any{"tier": tier, "stream": stream})
	var v struct {
		Deny *bool `json:"deny"`
	}
	if e != nil || json.Unmarshal(raw, &v) != nil || v.Deny == nil {
		return os.Getenv("AIAPIGO_RISK_FAIL_CLOSED") == "1"
	}
	return *v.Deny
}
func boundedQuote(base int64, bps int64) int64 {
	if base <= 0 || bps <= 0 || bps > 50000 || base > (math.MaxInt64-5000)/bps {
		return base
	}
	n := (base*bps + 5000) / 10000
	if n <= 0 {
		return base
	}
	return n
}

// Freeze the first approved quote before placing a hold. Replays use that amount.
// The ledger remains exclusively owned by the host.
func (a *App) pluginQuote(logID, base int64, tokens Usage) int64 {
	id := deploymentPlugin("AIAPIGO_PRICING_PLUGIN")
	if id < 1 || logID < 1 || base <= 0 {
		return base
	}
	lookup := func() int64 {
		row, err := a.DB.QueryRow("SELECT final_u FROM plugin_quotes WHERE log_id=?", logID)
		if err != nil {
			return 0
		}
		return valIntRow(row, "final_u")
	}
	if prior := lookup(); prior > 0 {
		return prior
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	raw, e := a.PluginInvoke(ctx, id, fmt.Sprintf("log-%d", logID), "billing", "pricing", map[string]any{"base_u": base, "prompt": tokens.Prompt, "completion": tokens.Completion, "cached": tokens.Cached})
	var v struct {
		BPS int64 `json:"multiplier_bps"`
	}
	final := base
	if e == nil && json.Unmarshal(raw, &v) == nil {
		final = boundedQuote(base, v.BPS)
	}
	if _, _, e = a.DB.Exec("INSERT IGNORE INTO plugin_quotes(log_id,plugin_id,base_u,final_u) VALUES(?,?,?,?)", logID, id, base, final); e != nil {
		return base
	}
	if frozen := lookup(); frozen > 0 {
		return frozen
	}
	return base
}
