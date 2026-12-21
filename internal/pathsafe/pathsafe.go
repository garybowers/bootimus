package pathsafe

import (
	"path/filepath"
	"strings"
)

func EntryName(name string) bool {
	if name == "." || strings.ContainsAny(name, "/\x00") {
		return false
	}
	return filepath.IsLocal(name) && filepath.Base(name) == name
}

func Segment(name string) bool {
	return EntryName(name) && !strings.Contains(name, `\`)
}

func Local(rel string) (string, bool) {
	if strings.ContainsRune(rel, 0) {
		return "", false
	}
	clean := filepath.Clean(filepath.FromSlash(rel))
	if clean == "." || !filepath.IsLocal(clean) {
		return "", false
	}
	return clean, true
}

func Join(root, rel string) (string, bool) {
	clean, ok := Local(rel)
	if !ok {
		return "", false
	}
	return filepath.Join(root, clean), true
}
