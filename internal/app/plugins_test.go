package app

import (
	"aiapigo/internal/ext"
	sdk "aiapigo/sdk/go"
	"os"
	"strings"
	"testing"
)

func TestPluginDB(t *testing.T) {
	if os.Getenv("MYSQL_DB") != "api_worker_test" {
		t.Skip("isolated DB")
	}
	a := newDeliverTestApp(t)
	a.Cfg.Root = t.TempDir()
	if err := os.Mkdir(a.Cfg.Root+"/.keys", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.Cfg.Root+"/.keys/enc.key", []byte(sdk.RandomID()), 0600); err != nil {
		t.Fatal(err)
	}
	for _, sql := range pluginDDL {
		if _, _, err := a.DB.Exec(sql); err != nil {
			t.Fatal(err)
		}
	}
	m := sdk.Manifest{API: "v1", Name: "demo", Version: "1.1.0", Minimum: "1.0.0", Capabilities: []sdk.Capability{{Type: "notifier", Actions: []string{"send"}, Path: "/send", Timeout: 500, Scopes: []string{"alert.send"}}}}
	p := PluginInput{Manifest: m, Endpoint: "https://plugin.example", Approved: []string{"alert.send"}}
	save, e := a.PluginChange("plugin_save", p)
	if e != nil {
		t.Fatal(e)
	}
	p.ID = save["id"].(int64)
	row, err := a.DB.QueryRow("SELECT secret_enc FROM plugins WHERE id=?", p.ID)
	if err != nil || !strings.HasPrefix(valStrRow(row, "secret_enc"), "v2:") {
		t.Fatal("plaintext")
	}
	if _, e = a.PluginInvoke(t.Context(), p.ID, "req", "notifier", "send", nil); e != ext.ErrPolicy {
		t.Fatal(e)
	}
	on := true
	p.Enabled = &on
	if _, e = a.PluginChange("plugin_toggle", p); e != nil {
		t.Fatal(e)
	}
	if _, e = a.PluginInvoke(t.Context(), p.ID, "req", "exporter", "export", nil); e != ext.ErrPolicy {
		t.Fatal("scope")
	}
	if _, e = a.PluginChange("plugin_uninstall", p); e == nil {
		t.Fatal("active uninstall")
	}
	rot, e := a.PluginChange("plugin_rotate_secret", p)
	if e != nil || rot["secret"] == save["secret"] {
		t.Fatal(e)
	}
	if _, _, e = a.loadPlugin(p.ID, true); e == nil {
		t.Fatal("rotation must disable")
	}
	if _, e = a.PluginChange("plugin_uninstall", p); e != nil {
		t.Fatal(e)
	}
	if _, _, e = a.loadPlugin(p.ID, false); e == nil {
		t.Fatal("secret retained")
	}
}

func TestPluginPriceBoundary(t *testing.T) {
	for bps, want := range map[int64]int64{-1: 100, 0: 100, 5000: 50, 50000: 500, 50001: 100} {
		if got := boundedQuote(100, bps); got != want {
			t.Fatal(got)
		}
	}
	if boundedQuote(1, 1) != 1 {
		t.Fatal("rounded to zero")
	}
}
