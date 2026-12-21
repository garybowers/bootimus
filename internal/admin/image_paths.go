package admin

import (
	"path/filepath"
	"strings"

	"bootimus/internal/pathsafe"
)

func (h *Handler) imageFilePath(filename string) (string, bool) {
	return pathsafe.Join(h.isoDir, filename)
}

func imageBaseName(filename string) (string, bool) {
	clean, ok := pathsafe.Local(filename)
	if !ok {
		return "", false
	}
	name := filepath.Base(clean)
	if strings.TrimSuffix(name, filepath.Ext(name)) == "" {
		return "", false
	}
	return strings.TrimSuffix(clean, filepath.Ext(clean)), true
}

func (h *Handler) imageBaseDir(filename string) (string, bool) {
	base, ok := imageBaseName(filename)
	if !ok {
		return "", false
	}
	return pathsafe.Join(h.isoDir, base)
}
