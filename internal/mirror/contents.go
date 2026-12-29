package mirror

import (
	"archive/tar"
	"bytes"
	"context"
	"debug/elf"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"html"
	"io"
	"os"
	"path"
	"slices"
	"strings"
)

const (
	maxLibrary   = 128 << 20
	maxRPMHeader = 256 << 20
)

type libraries struct {
	offers  map[string]bool
	needs   map[string]bool
	skipped bool
}

func libraryName(f *elf.File, name string) string {
	if f.Class == elf.ELFCLASS64 {
		return name + " (64-bit)"
	}
	return name + " (32-bit)"
}

func (s *blobStore) libraries(ctx context.Context, sum string) (*libraries, error) {
	f, err := os.Open(s.blobPath(sum))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	stream, err := decompress(stoppable{ctx, f})
	if err != nil {
		return nil, err
	}
	defer stream.Close()
	found := &libraries{offers: map[string]bool{}, needs: map[string]bool{}}
	archive := tar.NewReader(stream)
	for {
		header, err := archive.Next()
		if err == io.EOF {
			return found, nil
		}
		if err != nil {
			return nil, err
		}
		if header.Typeflag != tar.TypeReg || header.Size < 64 {
			continue
		}
		magic := make([]byte, 4)
		if _, err := io.ReadFull(archive, magic); err != nil {
			return nil, err
		}
		if string(magic) != elf.ELFMAG {
			continue
		}
		if header.Size > maxLibrary {
			found.skipped = true
			continue
		}
		rest, err := io.ReadAll(archive)
		if err != nil {
			return nil, err
		}
		object, err := elf.NewFile(bytes.NewReader(append(magic, rest...)))
		if err != nil {
			continue
		}
		names, _ := object.DynString(elf.DT_NEEDED)
		for _, name := range names {
			found.needs[libraryName(object, name)] = true
		}
		names, _ = object.DynString(elf.DT_SONAME)
		for _, name := range names {
			found.offers[libraryName(object, name)] = true
		}
	}
}

func readPacmanPackage(r io.Reader) (info map[string][]string, files []string, err error) {
	stream, err := decompress(r)
	if err != nil {
		return nil, nil, err
	}
	defer stream.Close()
	archive := tar.NewReader(stream)
	for {
		header, err := archive.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, err
		}
		name := strings.TrimPrefix(header.Name, "./")
		if name == ".PKGINFO" {
			data, err := readLimited(archive)
			if err != nil {
				return nil, nil, err
			}
			info = map[string][]string{}
			for line := range strings.Lines(string(data)) {
				if key, value, ok := strings.Cut(strings.TrimSpace(line), " = "); ok && !strings.HasPrefix(key, "#") {
					info[key] = append(info[key], value)
				}
			}
			continue
		}
		if name == "" || strings.HasPrefix(name, ".") || strings.ContainsAny(name, "\n\r") {
			continue
		}
		if header.Typeflag == tar.TypeDir && !strings.HasSuffix(name, "/") {
			name += "/"
		}
		files = append(files, name)
	}
	if info == nil {
		return nil, nil, errors.New("the package has no .PKGINFO")
	}
	slices.Sort(files)
	return info, files, nil
}

func pacmanDesc(filename string, info map[string][]string, sum string, size int64, signature []byte) []byte {
	var out strings.Builder
	field := func(name string, values ...string) {
		if len(values) == 0 {
			return
		}
		fmt.Fprintf(&out, "%%%s%%\n%s\n\n", name, strings.Join(values, "\n"))
	}
	field("FILENAME", filename)
	field("NAME", info["pkgname"]...)
	field("BASE", info["pkgbase"]...)
	field("VERSION", info["pkgver"]...)
	field("DESC", info["pkgdesc"]...)
	field("GROUPS", info["group"]...)
	field("CSIZE", fmt.Sprint(size))
	field("ISIZE", info["size"]...)
	field("SHA256SUM", sum)
	if len(signature) > 0 {
		field("PGPSIG", base64.StdEncoding.EncodeToString(signature))
	}
	field("URL", info["url"]...)
	field("LICENSE", info["license"]...)
	field("ARCH", info["arch"]...)
	field("BUILDDATE", info["builddate"]...)
	field("PACKAGER", info["packager"]...)
	field("REPLACES", info["replaces"]...)
	field("CONFLICTS", info["conflict"]...)
	field("PROVIDES", info["provides"]...)
	field("DEPENDS", info["depend"]...)
	field("OPTDEPENDS", info["optdepend"]...)
	field("MAKEDEPENDS", info["makedepend"]...)
	field("CHECKDEPENDS", info["checkdepend"]...)
	return []byte(out.String())
}

const (
	rpmTagFileModes  = 1030
	rpmTagFileFlags  = 1037
	rpmTagDirIndexes = 1116
	rpmTagBaseNames  = 1117
	rpmTagDirNames   = 1118
	rpmFileGhost     = 1 << 6
)

func rpmHeader(r io.Reader, pad bool) (map[uint32]func() []uint32, map[uint32]func() []string, error) {
	intro := make([]byte, 16)
	if _, err := io.ReadFull(r, intro); err != nil {
		return nil, nil, err
	}
	if !bytes.Equal(intro[:3], []byte{0x8e, 0xad, 0xe8}) {
		return nil, nil, errors.New("this is not an rpm package")
	}
	count, size := binary.BigEndian.Uint32(intro[8:]), binary.BigEndian.Uint32(intro[12:])
	if count > 1<<16 || size > maxRPMHeader {
		return nil, nil, errors.New("the rpm header is too large")
	}
	data := make([]byte, int(count)*16+int(size))
	if _, err := io.ReadFull(r, data); err != nil {
		return nil, nil, err
	}
	if extra := size % 8; pad && extra != 0 {
		if _, err := io.CopyN(io.Discard, r, int64(8-extra)); err != nil {
			return nil, nil, err
		}
	}
	index, body := data[:count*16], data[count*16:]
	numbers, texts := map[uint32]func() []uint32{}, map[uint32]func() []string{}
	for i := range int(count) {
		item := index[i*16:]
		tag, kind := binary.BigEndian.Uint32(item), binary.BigEndian.Uint32(item[4:])
		offset, n := binary.BigEndian.Uint32(item[8:]), binary.BigEndian.Uint32(item[12:])
		if offset > size {
			return nil, nil, errors.New("the rpm header is damaged")
		}
		value := body[offset:]
		width := map[uint32]int{3: 2, 4: 4}[kind]
		switch {
		case width != 0:
			numbers[tag] = func() []uint32 {
				var out []uint32
				for j := 0; j < int(n) && (j+1)*width <= len(value); j++ {
					if width == 2 {
						out = append(out, uint32(binary.BigEndian.Uint16(value[j*2:])))
					} else {
						out = append(out, binary.BigEndian.Uint32(value[j*4:]))
					}
				}
				return out
			}
		case kind == 6 || kind == 8 || kind == 9:
			texts[tag] = func() []string {
				rest := value
				var out []string
				for range n {
					text, after, ok := bytes.Cut(rest, []byte{0})
					if !ok {
						break
					}
					out, rest = append(out, string(text)), after
				}
				return out
			}
		}
	}
	return numbers, texts, nil
}

func (e *entry) readRPMFiles(r io.Reader) error {
	if _, err := io.CopyN(io.Discard, r, 96); err != nil {
		return err
	}
	if _, _, err := rpmHeader(r, true); err != nil {
		return err
	}
	numbers, texts, err := rpmHeader(r, false)
	if err != nil {
		return err
	}
	number := func(tag uint32) []uint32 {
		if read := numbers[tag]; read != nil {
			return read()
		}
		return nil
	}
	text := func(tag uint32) []string {
		if read := texts[tag]; read != nil {
			return read()
		}
		return nil
	}
	names, dirs, indexes := text(rpmTagBaseNames), text(rpmTagDirNames), number(rpmTagDirIndexes)
	modes, flags := number(rpmTagFileModes), number(rpmTagFileFlags)
	var body strings.Builder
	for i, name := range names {
		if i >= len(indexes) || int(indexes[i]) >= len(dirs) {
			return errors.New("the rpm file list is damaged")
		}
		kind := ""
		if i < len(modes) && modes[i]&0170000 == 0040000 {
			kind = ` type="dir"`
		} else if i < len(flags) && flags[i]&rpmFileGhost != 0 {
			kind = ` type="ghost"`
		}
		fmt.Fprintf(&body, "<file%s>%s</file>", kind, html.EscapeString(path.Join(dirs[indexes[i]], name)))
	}
	e.fileList = e.rpmStub(body.String())
	return nil
}
