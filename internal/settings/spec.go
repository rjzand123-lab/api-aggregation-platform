// Package settings describes settings that can be safely managed via the typed admin API.
package settings

import (
	"aiapigo/internal/config"
	"encoding/json"
	"errors"
	"math"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Spec struct {
	Key        string   `json:"key"`
	Group      string   `json:"group"`
	Title      string   `json:"title"`
	Kind       string   `json:"kind"`
	Default    string   `json:"default"`
	Min        int      `json:"min"`
	Max        int      `json:"max"`
	Enum       []string `json:"enum,omitempty"`
	Secret     bool     `json:"secret"`
	HotReload  bool     `json:"hot_reload"`
	Restricted bool     `json:"dedicated_editor"`
}

var specs = map[string]Spec{}

func Register(s Spec) {
	if _, ok := specs[s.Key]; ok || s.Key == "" {
		panic("duplicate setting: " + s.Key)
	}
	if _, err := Validate(s, s.Default); err != nil {
		panic("invalid default: " + s.Key)
	}
	specs[s.Key] = s
}
func Get(key string) (Spec, bool) {
	if strings.HasPrefix(key, "relay_probe_") {
		return Spec{Key: key, Group: "relay", Title: "账号探测结果", Kind: "string", Restricted: true, Secret: true}, true
	}
	s, ok := specs[key]
	s.Enum = slices.Clone(s.Enum)
	return s, ok
}
func All() []Spec {
	list := make([]Spec, 0, len(specs))
	for k := range specs {
		s, _ := Get(k)
		list = append(list, s)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Key < list[j].Key })
	return list
}

var ErrInvalid = errors.New("配置值类型、格式或范围不合法")

func Validate(s Spec, v string) (string, error) {
	if len(v) > 65535 || strings.ContainsRune(v, 0) {
		return "", ErrInvalid
	}
	if s.Kind != "string" {
		v = strings.TrimSpace(v)
	}
	switch s.Kind {
	case "int":
		n, err := strconv.Atoi(v)
		if err != nil || n < s.Min || n > s.Max {
			return "", ErrInvalid
		}
		return strconv.Itoa(n), nil
	case "duration":
		d, err := time.ParseDuration(v)
		if err != nil || d < time.Duration(s.Min)*time.Second || d > time.Duration(s.Max)*time.Second {
			return "", ErrInvalid
		}
	case "bool":
		switch strings.ToLower(v) {
		case "1", "true", "on", "yes":
			return "1", nil
		case "0", "false", "off", "no":
			return "0", nil
		}
		return "", ErrInvalid
	case "enum":
		if !slices.Contains(s.Enum, v) {
			return "", ErrInvalid
		}
	case "ratio":
		f, e := strconv.ParseFloat(v, 64)
		if e != nil || math.IsNaN(f) || f < 0 || f > 1 {
			return "", ErrInvalid
		}
	case "json":
		if v == "" && s.Default == "" {
			return "", nil
		}
		if !json.Valid([]byte(v)) {
			return "", ErrInvalid
		}
		if s.Key == "log_retention_days" {
			var days map[string]int
			if json.Unmarshal([]byte(v), &days) != nil || len(days) == 0 {
				return "", ErrInvalid
			}
			for k, n := range days {
				if !slices.Contains([]string{"request_logs", "payload", "debug_log", "structured_log"}, k) || n < 1 || n > 3650 {
					return "", ErrInvalid
				}
			}
		}
	case "string":
		if s.Key == "log_archive_dir" && (!filepath.IsLocal(v) || strings.ContainsAny(v, "\\:") || filepath.Clean(v) == ".") {
			return "", ErrInvalid
		}
	default:
		return "", ErrInvalid
	}
	return v, nil
}
func init() {
	enums := map[string][]string{
		"dispatch_engine":        {"legacy", "enabled"},
		"dispatch_strategy":      {"weighted", "round_robin", "least_concurrency", "lowest_latency", "success_rate", "cost"},
		"dispatch_weight_source": {"channel_then_account", "channel", "account"},
		"structured_log_level":   {"debug", "info", "warn", "error"},
		"model_bindings_source":  {"new", "legacy", "both"},
	}
	for _, v := range config.AllSpecs() {
		group, _, _ := strings.Cut(v.Key, "_")
		s := Spec{Key: v.Key, Group: group, Title: v.Desc, Kind: v.Kind, Min: v.Min, Max: v.Max, Default: v.Default, HotReload: true}
		if options, ok := enums[s.Key]; ok {
			s.Kind = "enum"
			s.Enum = options
		}
		switch s.Key {
		case "cb_fail_rate":
			s.Kind = "ratio"
		case "random_assign_scope", "log_retention_days":
			s.Kind = "json"
		}
		Register(s)
	}
	Register(Spec{Key: "worker_max_parallel", Group: "worker", Title: "并发名额（含订单专用名额）", Kind: "int", Min: 2, Max: 64, Default: "8"})
	Register(Spec{Key: "worker_drain_timeout", Group: "worker", Title: "停机等待秒数", Kind: "int", Min: 1, Max: 120, Default: "15", HotReload: true})
	for _, k := range []string{"pay_api_key", "user_auth_remote_key", "user_auth_mail_api_key"} {
		Register(Spec{Key: k, Title: "凭据（在对应专用页面更换）", Group: "security", Kind: "string", Secret: true, Restricted: true})
	}
}
