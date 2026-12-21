package admin

import (
	"archive/tar"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"bootimus/internal/storage"
)

var backupSkipDirs = map[string]bool{
	"isos":             true,
	"tools":            true,
	".restore-pending": true,
	".restore-failed":  true,
}

var backupSkipFiles = map[string]bool{
	"bootimus.db":         true,
	"bootimus.db-wal":     true,
	"bootimus.db-shm":     true,
	"bootimus.db-journal": true,
}

func sameDir(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	absA, errA := filepath.Abs(a)
	absB, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return absA == absB
}

func bootloadersOutsideDefault(dataDir, bootDir string) bool {
	if bootDir == "" {
		return false
	}
	if _, err := os.Stat(bootDir); err != nil {
		return false
	}
	return !sameDir(bootDir, filepath.Join(dataDir, storage.BackupBootloadersDir))
}

func backupSkipper(dataDir, isoDir, bootDir string) func(fullPath, rel string, info os.FileInfo) bool {
	relocatedBootloaders := bootloadersOutsideDefault(dataDir, bootDir)
	return func(fullPath, rel string, info os.FileInfo) bool {
		topLevel := rel
		if i := strings.Index(topLevel, string(os.PathSeparator)); i >= 0 {
			topLevel = topLevel[:i]
		}
		if backupSkipDirs[topLevel] {
			return true
		}
		if relocatedBootloaders && topLevel == storage.BackupBootloadersDir {
			return true
		}
		if info.IsDir() && (sameDir(fullPath, isoDir) || (relocatedBootloaders && sameDir(fullPath, bootDir))) {
			return true
		}
		return !info.IsDir() && backupSkipFiles[filepath.Base(rel)]
	}
}

func writeBackupTree(tw *tar.Writer, root, prefix string, skip func(fullPath, rel string, info os.FileInfo) bool) error {
	return filepath.Walk(root, func(fullPath string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, relErr := filepath.Rel(root, fullPath)
		if relErr != nil {
			return relErr
		}
		if rel == "." {
			if prefix == "" {
				return nil
			}
		} else if skip != nil && skip(fullPath, rel, info) {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		hdr, hdrErr := tar.FileInfoHeader(info, "")
		if hdrErr != nil {
			return hdrErr
		}
		hdr.Name = path.Join(prefix, filepath.ToSlash(rel))
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if info.IsDir() || !info.Mode().IsRegular() {
			return nil
		}
		f, openErr := os.Open(fullPath)
		if openErr != nil {
			return openErr
		}
		defer f.Close()
		_, copyErr := io.Copy(tw, f)
		return copyErr
	})
}
