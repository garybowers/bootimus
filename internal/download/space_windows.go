//go:build windows

package download

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows"
)

func writeError(err error) error {
	if errors.Is(err, windows.ERROR_DISK_FULL) || errors.Is(err, windows.ERROR_HANDLE_DISK_FULL) {
		return fmt.Errorf("%w: the disk filled up during the download", ErrNoSpace)
	}
	return err
}
