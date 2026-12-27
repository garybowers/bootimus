package extractor

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"bootimus/internal/udf"

	"github.com/kdomanski/iso9660"
)

type udfEntry struct {
	name     string
	content  string
	children []udfEntry
	dir      bool
}

type udfImage struct {
	sectors [][]byte
}

const (
	udfSectorSize     = 2048
	udfPartitionStart = 300
)

func (u *udfImage) allocate() (int, []byte) {
	sector := make([]byte, udfSectorSize)
	u.sectors = append(u.sectors, sector)
	return len(u.sectors) - 1, sector
}

func (u *udfImage) addDirectory(t *testing.T, entries []udfEntry) int {
	t.Helper()
	block, entry := u.allocate()
	dataBlock, data := u.allocate()
	offset := 0
	for _, child := range entries {
		childBlock := 0
		if child.dir {
			childBlock = u.addDirectory(t, child.children)
		} else {
			childBlock = u.addFile(t, child.content)
		}
		length := 4 * ((38 + 1 + len(child.name) + 3) / 4)
		if offset+length > udfSectorSize || len(child.name) > 250 {
			t.Fatal("test directory does not fit in one sector")
		}
		fid := data[offset:]
		binary.LittleEndian.PutUint16(fid[0:], 0x101)
		fid[19] = byte(1 + len(child.name))
		binary.LittleEndian.PutUint32(fid[24:], uint32(childBlock))
		fid[38] = 8
		copy(fid[39:], child.name)
		offset += length
	}
	binary.LittleEndian.PutUint16(entry[0:], 0x105)
	entry[16+11] = 4
	binary.LittleEndian.PutUint32(entry[172:], 8)
	binary.LittleEndian.PutUint32(entry[176:], uint32(offset))
	binary.LittleEndian.PutUint32(entry[180:], uint32(dataBlock))
	return block
}

func (u *udfImage) addFile(t *testing.T, content string) int {
	t.Helper()
	if len(content) > udfSectorSize {
		t.Fatal("test file does not fit in one sector")
	}
	block, entry := u.allocate()
	dataBlock, data := u.allocate()
	copy(data, content)
	binary.LittleEndian.PutUint16(entry[0:], 0x105)
	entry[16+11] = 5
	binary.LittleEndian.PutUint64(entry[56:], uint64(len(content)))
	binary.LittleEndian.PutUint32(entry[172:], 8)
	binary.LittleEndian.PutUint32(entry[176:], uint32(len(content)))
	binary.LittleEndian.PutUint32(entry[180:], uint32(dataBlock))
	return block
}

func writeTestUDF(t *testing.T, imagePath string, entries []udfEntry) {
	t.Helper()
	u := &udfImage{}
	_, fileSet := u.allocate()
	rootBlock := u.addDirectory(t, entries)
	binary.LittleEndian.PutUint16(fileSet[0:], 0x100)
	binary.LittleEndian.PutUint32(fileSet[404:], uint32(rootBlock))

	image := make([]byte, (udfPartitionStart+len(u.sectors))*udfSectorSize)
	sector := func(n int) []byte { return image[n*udfSectorSize:] }
	binary.LittleEndian.PutUint16(sector(256)[0:], 0x2)
	binary.LittleEndian.PutUint32(sector(256)[16:], 4*udfSectorSize)
	binary.LittleEndian.PutUint32(sector(256)[20:], 257)
	binary.LittleEndian.PutUint16(sector(257)[0:], 0x5)
	binary.LittleEndian.PutUint32(sector(257)[188:], udfPartitionStart)
	binary.LittleEndian.PutUint16(sector(258)[0:], 0x6)
	binary.LittleEndian.PutUint16(sector(259)[0:], 0x8)
	for i, data := range u.sectors {
		copy(sector(udfPartitionStart+i), data)
	}
	if err := os.WriteFile(imagePath, image, 0o644); err != nil {
		t.Fatal(err)
	}
}

type containmentEnv struct {
	parent  string
	destDir string
	outside string
}

func newContainmentEnv(t *testing.T) *containmentEnv {
	t.Helper()
	parent := filepath.Join(t.TempDir(), "images", "sample")
	destDir := filepath.Join(parent, "iso")
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(parent, "outside.txt")
	if err := os.WriteFile(outside, []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	return &containmentEnv{parent: parent, destDir: destDir, outside: outside}
}

func (e *containmentEnv) filesOutsideDest(t *testing.T) []string {
	t.Helper()
	var paths []string
	top := filepath.Dir(filepath.Dir(e.parent))
	filepath.WalkDir(top, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if path == e.destDir {
			return filepath.SkipDir
		}
		if rel, relErr := filepath.Rel(top, path); relErr == nil && rel != "." {
			paths = append(paths, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(paths)
	return paths
}

func (e *containmentEnv) assertNothingOutside(t *testing.T, before []string) {
	t.Helper()
	after := e.filesOutsideDest(t)
	if len(after) != len(before) {
		t.Errorf("entries outside the destination changed: before %v, after %v", before, after)
	}
	if data, err := os.ReadFile(e.outside); err != nil || string(data) != "original" {
		t.Errorf("file outside the destination was modified: %q, %v", data, err)
	}
}

func openTestUDF(t *testing.T, imagePath string) *udf.Reader {
	t.Helper()
	f, err := os.Open(imagePath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return udf.NewReader(f)
}

func newTestExtractor(t *testing.T, dataDir string) *Extractor {
	t.Helper()
	e, err := New(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	e.SetProgress(NewProgressReporter())
	return e
}

func withoutBsdtar(t *testing.T) {
	t.Helper()
	t.Setenv("PATH", t.TempDir())
}

func TestUDFExtractionWritesTheTree(t *testing.T) {
	env := newContainmentEnv(t)
	imagePath := filepath.Join(env.parent, "sample.iso")
	writeTestUDF(t, imagePath, []udfEntry{
		{name: "readme.txt", content: "read me"},
		{name: "..data", content: "dotted"},
		{name: "sources", dir: true, children: []udfEntry{
			{name: "boot.wim", content: "wim"},
			{name: "nested", dir: true, children: []udfEntry{{name: "deep.txt", content: "deep"}}},
		}},
	})
	before := env.filesOutsideDest(t)
	if isUDF, _ := detectISOFormat(imagePath); !isUDF {
		t.Fatal("test image was not detected as UDF")
	}
	if err := newTestExtractor(t, env.parent).extractUDFContents(openTestUDF(t, imagePath), env.destDir); err != nil {
		t.Fatal(err)
	}
	for rel, want := range map[string]string{
		"readme.txt":              "read me",
		"..data":                  "dotted",
		"sources/boot.wim":        "wim",
		"sources/nested/deep.txt": "deep",
	} {
		if got := readFileString(t, filepath.Join(env.destDir, filepath.FromSlash(rel))); got != want {
			t.Errorf("%s = %q, want %q", rel, got, want)
		}
	}
	env.assertNothingOutside(t, before)
}

func TestUDFExtractionRejectsEntryNamesThatLeaveTheDestination(t *testing.T) {
	cases := map[string][]udfEntry{
		"parent file":        {{name: "../escaped.txt", content: "x"}},
		"grandparent file":   {{name: "../../escaped.txt", content: "x"}},
		"overwrite":          {{name: "../outside.txt", content: "replaced"}},
		"nested climb":       {{name: "a/../../escaped.txt", content: "x"}},
		"dot dot directory":  {{name: "..", dir: true, children: []udfEntry{{name: "escaped.txt", content: "x"}}}},
		"climbing directory": {{name: "../escaped-dir", dir: true, children: []udfEntry{{name: "f", content: "x"}}}},
		"inside a directory": {{name: "sources", dir: true, children: []udfEntry{{name: "../../escaped.txt", content: "x"}}}},
		"after a valid file": {{name: "readme.txt", content: "ok"}, {name: "../escaped.txt", content: "x"}},
	}
	for label, entries := range cases {
		t.Run(label, func(t *testing.T) {
			env := newContainmentEnv(t)
			imagePath := filepath.Join(env.parent, "sample.iso")
			writeTestUDF(t, imagePath, entries)
			before := env.filesOutsideDest(t)
			err := newTestExtractor(t, env.parent).extractUDFContents(openTestUDF(t, imagePath), env.destDir)
			if !errors.Is(err, ErrUnsafeEntry) {
				t.Errorf("error = %v, want ErrUnsafeEntry", err)
			}
			env.assertNothingOutside(t, before)
		})
	}
}

func TestUDFExtractionDoesNotWriteThroughLinksThatLeaveTheDestination(t *testing.T) {
	env := newContainmentEnv(t)
	if err := os.Symlink(env.outside, filepath.Join(env.destDir, "link.txt")); err != nil {
		t.Skipf("symbolic links unavailable: %v", err)
	}
	if err := os.Symlink(env.parent, filepath.Join(env.destDir, "linkdir")); err != nil {
		t.Fatal(err)
	}
	imagePath := filepath.Join(env.parent, "sample.iso")
	writeTestUDF(t, imagePath, []udfEntry{
		{name: "link.txt", content: "replaced"},
		{name: "linkdir", dir: true, children: []udfEntry{{name: "outside.txt", content: "replaced"}, {name: "new.txt", content: "new"}}},
		{name: "readme.txt", content: "read me"},
	})
	before := env.filesOutsideDest(t)
	if err := newTestExtractor(t, env.parent).extractUDFContents(openTestUDF(t, imagePath), env.destDir); err != nil {
		t.Fatal(err)
	}
	env.assertNothingOutside(t, before)
	if got := readFileString(t, filepath.Join(env.destDir, "readme.txt")); got != "read me" {
		t.Errorf("readme.txt = %q; the remaining entries should still be extracted", got)
	}
}

func writePatchedTestISO(t *testing.T, isoPath string, files map[string]string, placeholder, replacement string) {
	t.Helper()
	if len(placeholder) != len(replacement) {
		t.Fatal("placeholder and replacement must have the same length")
	}
	writeTestISO(t, isoPath, files)
	data, err := os.ReadFile(isoPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte(placeholder)) {
		t.Fatalf("placeholder %q not found in the test image", placeholder)
	}
	if err := os.WriteFile(isoPath, bytes.ReplaceAll(data, []byte(placeholder), []byte(replacement)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func openTestISO(t *testing.T, isoPath string) *iso9660.Image {
	t.Helper()
	f, err := os.Open(isoPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	img, err := iso9660.OpenImage(f)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

var unsafeISONames = map[string]struct{ placeholder, replacement string }{
	"file":      {"aaaaaaaa.bbbbbbbb", "a.b/../../escaped"},
	"directory": {"placeholderdir", "../escaped-dir"},
}

func unsafeISOFiles(placeholder string) map[string]string {
	files := map[string]string{"boot/vmlinuz": "kernel", "boot/core.gz": "initrd"}
	if filepath.Ext(placeholder) == "" {
		files[placeholder+"/inner.txt"] = "x"
	} else {
		files[placeholder] = "replaced"
	}
	return files
}

func TestISO9660FallbackRejectsEntryNamesThatLeaveTheDestination(t *testing.T) {
	withoutBsdtar(t)
	for label, c := range unsafeISONames {
		t.Run(label, func(t *testing.T) {
			env := newContainmentEnv(t)
			isoPath := filepath.Join(env.parent, "sample.iso")
			writePatchedTestISO(t, isoPath, unsafeISOFiles(c.placeholder), c.placeholder, c.replacement)
			before := env.filesOutsideDest(t)
			err := newTestExtractor(t, env.parent).extractISOContents(openTestISO(t, isoPath), isoPath, env.destDir)
			if !errors.Is(err, ErrUnsafeEntry) {
				t.Errorf("error = %v, want ErrUnsafeEntry", err)
			}
			env.assertNothingOutside(t, before)
		})
	}
}

func TestExtractFailsForImagesWithEntryNamesThatLeaveTheDestination(t *testing.T) {
	withoutBsdtar(t)
	dataDir := filepath.Join(t.TempDir(), "data", "isos")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	isoPath := filepath.Join(dataDir, "sample.iso")
	writePatchedTestISO(t, isoPath, unsafeISOFiles("aaaaaaaa.bbbbbbbb"), "aaaaaaaa.bbbbbbbb", "a.b/../../escaped")
	if _, err := newTestExtractor(t, dataDir).Extract(isoPath); err == nil {
		t.Error("Extract succeeded for an image with an entry name that leaves the destination")
	}
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() != "sample.iso" && entry.Name() != "sample" {
			t.Errorf("unexpected entry %q next to the image", entry.Name())
		}
	}
	if _, err := os.Stat(filepath.Join(dataDir, "sample", "escaped")); err == nil {
		t.Error("an entry was written outside the extraction directory")
	}
}

func TestISO9660FallbackDoesNotWriteThroughLinksThatLeaveTheDestination(t *testing.T) {
	withoutBsdtar(t)
	env := newContainmentEnv(t)
	if err := os.Symlink(env.outside, filepath.Join(env.destDir, "link.txt")); err != nil {
		t.Skipf("symbolic links unavailable: %v", err)
	}
	if err := os.Symlink(filepath.Join("..", "outside.txt"), filepath.Join(env.destDir, "relative.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(env.parent, filepath.Join(env.destDir, "linkdir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real.txt", filepath.Join(env.destDir, "alias.txt")); err != nil {
		t.Fatal(err)
	}
	isoPath := filepath.Join(env.parent, "sample.iso")
	writeTestISO(t, isoPath, map[string]string{
		"link.txt":            "replaced",
		"relative.txt":        "replaced",
		"linkdir/outside.txt": "replaced",
		"linkdir/new.txt":     "new",
		"alias.txt":           "through alias",
		"boot/vmlinuz":        "kernel",
	})
	before := env.filesOutsideDest(t)
	if err := newTestExtractor(t, env.parent).extractISOContents(openTestISO(t, isoPath), isoPath, env.destDir); err != nil {
		t.Fatal(err)
	}
	env.assertNothingOutside(t, before)
	if got := readFileString(t, filepath.Join(env.destDir, "boot", "vmlinuz")); got != "kernel" {
		t.Errorf("boot/vmlinuz = %q; the remaining entries should still be extracted", got)
	}
	if got := readFileString(t, filepath.Join(env.destDir, "real.txt")); got != "through alias" {
		t.Errorf("real.txt = %q; links that stay inside the destination should keep working", got)
	}
}

func TestExtractTreeFallbackStaysInsideTheDestination(t *testing.T) {
	withoutBsdtar(t)

	t.Run("links", func(t *testing.T) {
		env := newContainmentEnv(t)
		if err := os.Symlink(env.outside, filepath.Join(env.destDir, "link.txt")); err != nil {
			t.Skipf("symbolic links unavailable: %v", err)
		}
		isoPath := filepath.Join(env.parent, "sample.iso")
		writeTestISO(t, isoPath, map[string]string{"link.txt": "replaced", "boot/vmlinuz": "kernel"})
		before := env.filesOutsideDest(t)
		if err := ExtractTree(t.Context(), isoPath, env.destDir); err == nil {
			t.Error("ExtractTree succeeded although an entry could not be written inside the destination")
		}
		env.assertNothingOutside(t, before)
	})

	for label, c := range unsafeISONames {
		t.Run(label, func(t *testing.T) {
			env := newContainmentEnv(t)
			isoPath := filepath.Join(env.parent, "sample.iso")
			writePatchedTestISO(t, isoPath, unsafeISOFiles(c.placeholder), c.placeholder, c.replacement)
			before := env.filesOutsideDest(t)
			if err := ExtractTree(t.Context(), isoPath, env.destDir); !errors.Is(err, ErrUnsafeEntry) {
				t.Errorf("error = %v, want ErrUnsafeEntry", err)
			}
			env.assertNothingOutside(t, before)
		})
	}
}
