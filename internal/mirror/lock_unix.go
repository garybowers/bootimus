//go:build !windows

package mirror

import (
	"os"

	"golang.org/x/sys/unix"
)

func lockFile(f *os.File) error {
	return unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
}

func flush() {
	unix.Sync()
}

func flushFile(*os.File) error {
	return nil
}
