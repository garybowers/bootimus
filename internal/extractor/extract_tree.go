package extractor

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"bootimus/internal/pathsafe"

	"github.com/kdomanski/iso9660"
)

func ExtractTree(ctx context.Context, isoPath, destDir string) error {
	if err := os.MkdirAll(destDir, 0755); err != nil {
		return err
	}

	tarErr := extractWithBsdtar(ctx, isoPath, destDir, nil)
	if tarErr == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}

	log.Printf("bsdtar tree extraction unavailable or failed (%v), using the built-in ISO9660 reader; long file names may be shortened", tarErr)
	if err := extractTreeViaISO9660(ctx, isoPath, destDir); err != nil {
		return fmt.Errorf("iso9660 tree extraction failed: %w (bsdtar: %v)", err, tarErr)
	}
	return nil
}

func extractWithBsdtar(ctx context.Context, isoPath, destDir string, progress *ProgressReporter) error {
	bsdtarPath, err := exec.LookPath("bsdtar")
	if err != nil {
		return err
	}

	cmd := exec.CommandContext(ctx, bsdtarPath, "-xvf", isoPath, "-C", destDir)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}

	var messages []string
	previous := ""
	entries := 0
	scanner := bufio.NewScanner(stderr)
	for scanner.Scan() {
		line := scanner.Text()
		if name, ok := strings.CutPrefix(line, "x "); ok {
			addExtractedSize(progress, destDir, previous)
			previous = name
			if name != "." && name != "./" {
				entries++
			}
			continue
		}
		if len(messages) < 5 {
			messages = append(messages, line)
		}
	}
	addExtractedSize(progress, destDir, previous)

	waitErr := cmd.Wait()
	makeTreeWritable(destDir)
	if err := dropUnsafeEntries(destDir); err != nil {
		return err
	}
	if waitErr != nil {
		return fmt.Errorf("bsdtar failed: %w (%s)", waitErr, strings.Join(messages, "; "))
	}
	if entries == 0 {
		return fmt.Errorf("bsdtar extracted nothing from %s", isoPath)
	}
	return nil
}

func dropUnsafeEntries(destDir string) error {
	removed, err := pathsafe.RemoveUnsafeEntries(destDir)
	if len(removed) > 0 {
		shown := removed[:min(len(removed), 5)]
		log.Printf("Warning: removed %d link(s) or special file(s) that lead outside %s: %s", len(removed), destDir, strings.Join(shown, ", "))
	}
	if err != nil {
		return fmt.Errorf("check the extracted files: %w", err)
	}
	return nil
}

func addExtractedSize(progress *ProgressReporter, destDir, name string) {
	if progress == nil || name == "" {
		return
	}
	if info, err := os.Lstat(filepath.Join(destDir, name)); err == nil && info.Mode().IsRegular() {
		progress.AddBytes(info.Size())
	}
}

func makeTreeWritable(root string) {
	filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		want := info.Mode().Perm() | 0644
		if d.IsDir() {
			want = info.Mode().Perm() | 0755
		} else if !info.Mode().IsRegular() {
			return nil
		}
		if want != info.Mode().Perm() {
			os.Chmod(path, want)
		}
		return nil
	})
}

func extractTreeViaISO9660(ctx context.Context, isoPath, destDir string) error {
	f, err := os.Open(isoPath)
	if err != nil {
		return err
	}
	defer f.Close()

	img, err := iso9660.OpenImage(f)
	if err != nil {
		return err
	}
	root, err := img.RootDir()
	if err != nil {
		return err
	}
	dest, err := os.OpenRoot(destDir)
	if err != nil {
		return err
	}
	defer dest.Close()
	return extractTreeNode(ctx, root, dest, ".", 0)
}

func extractTreeNode(ctx context.Context, node *iso9660.File, dest *os.Root, destRel string, depth int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if depth > maxFolderDepth {
		return fmt.Errorf("%w: folders are nested too deeply", ErrUnsafeEntry)
	}
	if node.IsDir() {
		if err := dest.MkdirAll(destRel, 0755); err != nil {
			return err
		}
		children, err := safeGetChildren(node)
		if err != nil {
			return err
		}
		for _, child := range children {
			name := child.Name()
			if name == "" || name == "." || name == ".." {
				continue
			}
			if !pathsafe.EntryName(name) {
				return fmt.Errorf("%w: %q", ErrUnsafeEntry, name)
			}
			if err := extractTreeNode(ctx, child, dest, filepath.Join(destRel, name), depth+1); err != nil {
				return err
			}
		}
		return nil
	}

	out, err := dest.Create(destRel)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, cancellable{ctx, node.Reader()})
	return err
}

type cancellable struct {
	ctx context.Context
	io.Reader
}

func (r cancellable) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}
