package risk

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
)

// 模型发布：原子写入 + 可引用的摘要。

// writeAtomic 先写临时文件再 rename，避免读到半个模型。
func writeAtomic(path string, m *Model) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ModelDigest 供发布记录引用，避免只靠版本号区分模型。
func ModelDigest(m *Model) string {
	b, err := json.Marshal(m)
	if err != nil {
		return ""
	}
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])[:12]
}

// SortedCategories 固定顺序，便于比对两次训练结果。
func SortedCategories(m *Model) []string {
	out := make([]string, 0, len(m.Categories))
	for k := range m.Categories {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
