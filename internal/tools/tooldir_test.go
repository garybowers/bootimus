package tools

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestToolDirAcceptsOnlyPlainNames(t *testing.T) {
	e := newManagerEnv(t)
	dir, err := e.manager.ToolDir("rescue")
	if err != nil || dir != filepath.Join(e.dataDir, "tools", "rescue") {
		t.Fatalf("ToolDir(rescue) = %q, %v", dir, err)
	}
	for _, name := range []string{"", ".", "..", "../outside", "a/b", `a\b`, "/abs", "rescue/.."} {
		if dir, err := e.manager.ToolDir(name); !errors.Is(err, ErrInvalidName) || dir != "" {
			t.Errorf("ToolDir(%q) = %q, %v, want ErrInvalidName", name, dir, err)
		}
	}
}
