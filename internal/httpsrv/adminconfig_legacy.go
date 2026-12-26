package httpsrv

import (
	"aiapigo/internal/settings"
	"strconv"
)

// Import the original UI tables instead of duplicating ranges and choices.
func init() {
	for _, s := range qualitySpec {
		def := 0
		if s.Key == "context_guard_warn_tokens" {
			def = 200000
		}
		settings.Register(settings.Spec{Key: s.Key, Group: "quality", Title: s.Label, Kind: "int", Min: s.Min, Max: s.Max, Default: strconv.Itoa(def), HotReload: true})
	}
	for _, s := range repSpec {
		settings.Register(settings.Spec{Key: s.Key, Group: "repetition", Title: s.Label, Kind: "int", Min: s.Min, Max: s.Max, Default: strconv.Itoa(s.Default), HotReload: true})
	}
	for i, key := range rpmLevelKeys {
		settings.Register(settings.Spec{Key: key, Group: "rpm", Title: "每分钟请求数", Kind: "int", Min: -1, Max: 100000, Default: strconv.Itoa([]int{10, 20, 30, 45}[i]), HotReload: true})
	}
	for _, g := range uiScaleGroups {
		var opts []string
		for _, o := range g.Opts {
			opts = append(opts, o.Key)
		}
		settings.Register(settings.Spec{Key: g.Key, Title: g.Name, Group: "ui", Kind: "enum", Enum: opts, Default: g.Default, HotReload: true})
	}
}
