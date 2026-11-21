package install

import (
	"os"
	"path/filepath"
	"testing"
)

// 关键回归：历史站点（有 config.php、无 .installed）必须判定为已安装，
// 否则升级后重启会误入安装向导，把生产站点挡在门外。
func TestDetectLegacySiteIsInstalled(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "common"), 0o755)
	os.MkdirAll(filepath.Join(dir, "install"), 0o755)
	// 只有配置文件，没有安装锁
	os.WriteFile(filepath.Join(dir, "common", "config.php"), []byte("<?php return [];"), 0o600)

	st := Detect(dir)
	if !st.Installed {
		t.Fatal("有 config.php 却判定为未安装 —— 重启会误入安装向导")
	}
	if !st.ConfigExists {
		t.Error("ConfigExists 应为 true")
	}
}

// 全新空目录必须判定为未安装
func TestDetectFreshIsNotInstalled(t *testing.T) {
	dir := t.TempDir()
	st := Detect(dir)
	if st.Installed {
		t.Fatal("空目录不应判定为已安装")
	}
}

// 只有安装锁也算已安装
func TestDetectLockOnly(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "install"), 0o755)
	os.WriteFile(filepath.Join(dir, "install", lockFile), []byte("x"), 0o600)
	if !Detect(dir).Installed {
		t.Fatal("有安装锁应判定为已安装")
	}
}
