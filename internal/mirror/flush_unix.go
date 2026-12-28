//go:build !windows && !linux

package mirror

import "golang.org/x/sys/unix"

func flush(string) error {
	return unix.Sync()
}
