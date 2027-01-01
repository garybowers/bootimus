package nfs

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	billy "github.com/go-git/go-billy/v5"
)

type rootedFS struct {
	dir      string
	hidden   string
	writable bool
}

type rootedFile struct {
	*os.File
	name string
}

func (f *rootedFile) Name() string  { return f.name }
func (f *rootedFile) Lock() error   { return nil }
func (f *rootedFile) Unlock() error { return nil }

func (r *rootedFS) local(name string) (string, error) {
	clean := strings.TrimPrefix(path.Clean("/"+filepath.ToSlash(name)), "/")
	if clean == "" {
		return ".", nil
	}
	if first, _, _ := strings.Cut(clean, "/"); r.hidden != "" && first == r.hidden {
		return "", &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	return filepath.FromSlash(clean), nil
}

func (r *rootedFS) within(name string, use func(root *os.Root, local string) error) error {
	local, err := r.local(name)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(r.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	return use(root, local)
}

func (r *rootedFS) change(name string, use func(root *os.Root, local string) error) error {
	if !r.writable {
		return os.ErrPermission
	}
	return r.within(name, use)
}

func (r *rootedFS) Capabilities() billy.Capability {
	if r.writable {
		return billy.ReadCapability | billy.WriteCapability | billy.ReadAndWriteCapability | billy.SeekCapability | billy.TruncateCapability
	}
	return billy.ReadCapability | billy.SeekCapability
}

func (r *rootedFS) Root() string { return r.dir }

func (r *rootedFS) Join(elem ...string) string { return filepath.Join(elem...) }

func (r *rootedFS) Chroot(string) (billy.Filesystem, error) { return nil, billy.ErrNotSupported }

func (r *rootedFS) Open(name string) (billy.File, error) {
	return r.OpenFile(name, os.O_RDONLY, 0)
}

func (r *rootedFS) Create(name string) (billy.File, error) {
	return r.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o666)
}

func (r *rootedFS) OpenFile(name string, flag int, perm os.FileMode) (billy.File, error) {
	if !r.writable && flag&(os.O_WRONLY|os.O_RDWR|os.O_CREATE|os.O_TRUNC|os.O_APPEND) != 0 {
		return nil, os.ErrPermission
	}
	var file *os.File
	err := r.within(name, func(root *os.Root, local string) error {
		if info, err := root.Stat(local); err == nil && !info.Mode().IsRegular() && !info.IsDir() {
			return os.ErrPermission
		}
		var err error
		file, err = root.OpenFile(local, flag, perm.Perm())
		return err
	})
	if err != nil {
		return nil, err
	}
	return &rootedFile{File: file, name: name}, nil
}

func (r *rootedFS) Stat(name string) (info os.FileInfo, err error) {
	err = r.within(name, func(root *os.Root, local string) error {
		info, err = root.Stat(local)
		return err
	})
	return info, err
}

func (r *rootedFS) Lstat(name string) (info os.FileInfo, err error) {
	err = r.within(name, func(root *os.Root, local string) error {
		info, err = root.Lstat(local)
		return err
	})
	return info, err
}

func (r *rootedFS) ReadDir(name string) ([]os.FileInfo, error) {
	infos := []os.FileInfo{}
	err := r.within(name, func(root *os.Root, local string) error {
		entries, err := fs.ReadDir(root.FS(), filepath.ToSlash(local))
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if local == "." && r.hidden != "" && entry.Name() == r.hidden {
				continue
			}
			info, err := entry.Info()
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return err
			}
			infos = append(infos, info)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return infos, nil
}

func (r *rootedFS) Readlink(name string) (target string, err error) {
	err = r.within(name, func(root *os.Root, local string) error {
		target, err = root.Readlink(local)
		return err
	})
	return target, err
}

func (r *rootedFS) Symlink(string, string) error { return os.ErrPermission }

func (r *rootedFS) TempFile(string, string) (billy.File, error) { return nil, os.ErrPermission }

func (r *rootedFS) Rename(from, to string) error {
	return r.change(from, func(root *os.Root, local string) error {
		target, err := r.local(to)
		if err != nil {
			return err
		}
		return root.Rename(local, target)
	})
}

func (r *rootedFS) Remove(name string) error {
	return r.change(name, func(root *os.Root, local string) error { return root.Remove(local) })
}

func (r *rootedFS) MkdirAll(name string, perm os.FileMode) error {
	return r.change(name, func(root *os.Root, local string) error { return root.MkdirAll(local, perm.Perm()|0o700) })
}

func (r *rootedFS) Chmod(name string, mode os.FileMode) error {
	return r.change(name, func(root *os.Root, local string) error { return root.Chmod(local, mode.Perm()) })
}

func (r *rootedFS) Lchown(name string, uid, gid int) error {
	return r.change(name, func(root *os.Root, local string) error { return root.Lchown(local, uid, gid) })
}

func (r *rootedFS) Chown(name string, uid, gid int) error {
	return r.change(name, func(root *os.Root, local string) error { return root.Chown(local, uid, gid) })
}

func (r *rootedFS) Chtimes(name string, atime, mtime time.Time) error {
	return r.change(name, func(root *os.Root, local string) error { return root.Chtimes(local, atime, mtime) })
}
