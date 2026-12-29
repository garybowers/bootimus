package admin

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"bootimus/internal/storage"
	"bootimus/internal/unattended"
)

var backupSkipDirs = map[string]bool{
	"isos":             true,
	"tools":            true,
	"mirrors":          true,
	".restore-pending": true,
	".restore-failed":  true,
}

var backupSkipFiles = map[string]bool{
	"bootimus.db":         true,
	"bootimus.db-wal":     true,
	"bootimus.db-shm":     true,
	"bootimus.db-journal": true,
	unattended.KeyFile:    true,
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
		written, copyErr := io.CopyN(tw, f, hdr.Size)
		if copyErr == io.EOF {
			return fmt.Errorf("%s shrank from %d to %d bytes while it was being backed up", fullPath, hdr.Size, written)
		}
		return copyErr
	})
}

func writeBackupArchive(w io.Writer, dbName string, db []byte, dataDir, isoDir, bootDir string) error {
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)

	dbHdr := &tar.Header{
		Name:    dbName,
		Mode:    0o600,
		Size:    int64(len(db)),
		ModTime: time.Now(),
	}
	if err := tw.WriteHeader(dbHdr); err != nil {
		return fmt.Errorf("write database header: %w", err)
	}
	if _, err := tw.Write(db); err != nil {
		return fmt.Errorf("write database: %w", err)
	}

	if err := writeBackupTree(tw, dataDir, "", backupSkipper(dataDir, isoDir, bootDir)); err != nil {
		return err
	}
	if bootloadersOutsideDefault(dataDir, bootDir) {
		if err := writeBackupTree(tw, bootDir, storage.BackupBootloadersDir, nil); err != nil {
			return err
		}
	}

	if err := tw.Close(); err != nil {
		return fmt.Errorf("finish archive: %w", err)
	}
	if err := gz.Close(); err != nil {
		return fmt.Errorf("finish compression: %w", err)
	}
	return nil
}
