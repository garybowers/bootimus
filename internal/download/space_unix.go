//go:build !windows

package download

import (
	"errors"
	"fmt"
	"syscall"
)

func writeError(err error) error {
	if errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) {
		return fmt.Errorf("%w: the disk filled up during the download", ErrNoSpace)
	}
	return err
}
