package pathsafe

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

func Open(dir, rel string) (*os.File, os.FileInfo, error) {
	local := "."
	if rel != "" && rel != "." {
		clean, ok := Local(rel)
		if !ok {
			return nil, nil, &fs.PathError{Op: "open", Path: rel, Err: fs.ErrNotExist}
		}
		local = clean
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	info, err := root.Stat(local)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() && !info.IsDir() {
		return nil, nil, &fs.PathError{Op: "open", Path: rel, Err: fs.ErrPermission}
	}
	file, err := root.Open(local)
	if err != nil {
		return nil, nil, err
	}
	return file, info, nil
}

func OpenImage(imagesDir, rel string) (*os.File, os.FileInfo, error) {
	clean, ok := Local(rel)
	if !ok {
		return nil, nil, &fs.PathError{Op: "open", Path: rel, Err: fs.ErrNotExist}
	}
	if tree, rest, found := extractedTree(clean); found {
		return Open(filepath.Join(imagesDir, tree), rest)
	}
	return openPlain(filepath.Join(imagesDir, clean))
}

func openPlain(path string) (*os.File, os.FileInfo, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() && !info.IsDir() {
		return nil, nil, &fs.PathError{Op: "open", Path: path, Err: fs.ErrPermission}
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	return file, info, nil
}

func extractedTree(clean string) (tree, rest string, found bool) {
	parts := strings.Split(clean, string(filepath.Separator))
	for i := 1; i < len(parts)-1; i++ {
		if parts[i] == "iso" {
			return filepath.Join(parts[:i+1]...), filepath.Join(parts[i+1:]...), true
		}
	}
	return "", "", false
}

func ImageFolderIsContained(imagesDir, rel string) bool {
	clean, ok := Local(rel)
	if !ok {
		return false
	}
	tree, _, found := extractedTree(clean)
	if !found {
		return true
	}
	top, err := filepath.EvalSymlinks(filepath.Join(imagesDir, tree))
	if err != nil {
		return false
	}
	folder, err := filepath.EvalSymlinks(filepath.Join(imagesDir, clean))
	return err == nil && Contains(top, folder)
}

func RemoveUnsafeEntries(dir string) ([]string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	removed := []string{}
	err = fs.WalkDir(root.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || entry.Type().IsRegular() {
			return nil
		}
		if entry.Type()&fs.ModeSymlink != 0 {
			if info, err := root.Stat(path); err == nil && (info.IsDir() || info.Mode().IsRegular()) {
				return nil
			}
		}
		if err := root.Remove(path); err != nil {
			return err
		}
		removed = append(removed, path)
		return nil
	})
	return removed, err
}
