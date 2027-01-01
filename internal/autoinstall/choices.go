package autoinstall

import (
	"fmt"
	"strings"
)

const maxChoices = 32

func CheckChoices(choices []string) error {
	if len(choices) > maxChoices {
		return fmt.Errorf("select at most %d Windows answer files", maxChoices)
	}
	seen := make(map[string]bool)
	for _, path := range choices {
		if path == "" || len(path) > 512 || strings.TrimSpace(path) != path || PathType(path) != TypeAutounattend {
			return fmt.Errorf("invalid Windows answer file: %q", path)
		}
		if seen[path] {
			return fmt.Errorf("duplicate answer file: %q", path)
		}
		seen[path] = true
	}
	return nil
}
