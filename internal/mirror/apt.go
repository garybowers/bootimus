package mirror

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

var aptCompressions = []string{".gz", ".zst", ".xz"}

type aptEntry struct {
	sum  string
	size int64
}

type aptRelease struct {
	fields map[string]string
	files  map[string]aptEntry
}

func (s *source) planAPT(ctx context.Context, p *plan) error {
	keys, err := s.signingKeys(ctx)
	if err != nil {
		return err
	}
	for _, suite := range s.mirror.Repositories {
		if err := s.planAPTSuite(ctx, p, suite, keys); err != nil {
			return fmt.Errorf("suite %s: %w", suite, err)
		}
	}
	return nil
}

func (s *source) planAPTSuite(ctx context.Context, p *plan, suite string, keys signingKeys) error {
	flat := strings.HasSuffix(suite, "/")
	dir := "dists/" + suite + "/"
	if flat {
		dir = strings.TrimPrefix(suite, "./")
	}
	text, err := s.aptRelease(ctx, p, dir, keys)
	if err != nil {
		return err
	}
	release, err := parseAPTRelease(text)
	if err != nil {
		return err
	}
	if until := release.fields["Valid-Until"]; until != "" && !s.mirror.AllowExpired {
		if expiry, err := parseAPTDate(until); err == nil && s.now.After(expiry) {
			return fmt.Errorf("the index expired on %s, so this upstream is out of date", expiry.Format("2 January 2006"))
		}
	}

	byHash := strings.EqualFold(release.fields["Acquire-By-Hash"], "yes")
	groups := map[string][]string{}
	for name := range release.files {
		base := name
		if ext := path.Ext(name); slices.Contains(aptCompressions, ext) {
			base = strings.TrimSuffix(name, ext)
		}
		if s.wantsAPTIndex(base, flat) {
			groups[base] = append(groups[base], name)
		}
	}
	if err := s.checkAPTCoverage(release, groups, flat); err != nil {
		return err
	}
	bases := make([]string, 0, len(groups))
	for base := range groups {
		bases = append(bases, base)
	}
	sort.Strings(bases)
	for _, base := range bases {
		if err := s.planAPTIndex(ctx, p, suite, dir, base, groups[base], release, byHash); err != nil {
			return err
		}
	}
	return nil
}

func (s *source) aptRelease(ctx context.Context, p *plan, dir string, keys signingKeys) ([]byte, error) {
	inline, err := s.optional(ctx, dir+"InRelease")
	if err != nil {
		return nil, err
	}
	var text []byte
	if inline != nil {
		text = clearsignedText(inline)
		if keys != nil {
			if text, err = keys.verifyClearsigned(inline); err != nil {
				return nil, &SignatureError{What: dir + "InRelease", Err: err}
			}
		}
		if err := p.put(dir+"InRelease", inline); err != nil {
			return nil, err
		}
	}
	plain, err := s.optional(ctx, dir+"Release")
	if err != nil {
		return nil, err
	}
	if plain == nil {
		if inline == nil {
			return nil, fmt.Errorf("%sInRelease and %sRelease: %w", dir, dir, errNotFound)
		}
		return text, nil
	}
	signature, err := s.optional(ctx, dir+"Release.gpg")
	if err != nil {
		return nil, err
	}
	if inline != nil && !bytes.Equal(bytes.TrimSpace(plain), bytes.TrimSpace(text)) {
		return text, nil
	}
	if keys != nil && inline == nil {
		if signature == nil {
			return nil, &SignatureError{What: dir + "Release", Err: errors.New("the index has no signature")}
		}
		if err := keys.verifyDetached(bytes.NewReader(plain), signature); err != nil {
			return nil, &SignatureError{What: dir + "Release", Err: err}
		}
	}
	if err := p.put(dir+"Release", plain); err != nil {
		return nil, err
	}
	if signature != nil {
		if err := p.put(dir+"Release.gpg", signature); err != nil {
			return nil, err
		}
	}
	return plain, nil
}

func (s *source) wantsAPTIndex(base string, flat bool) bool {
	name := path.Base(base)
	if flat {
		return name == "Packages" || (name == "Sources" && s.wantsArch("source"))
	}
	for _, component := range s.mirror.Components {
		rest, ok := strings.CutPrefix(base, component+"/")
		if !ok {
			continue
		}
		rest = strings.TrimPrefix(rest, "debian-installer/")
		dir, file := path.Split(rest)
		switch {
		case strings.HasPrefix(dir, "binary-"):
			return (file == "Packages" || file == "Release") && s.wantsArch(strings.TrimSuffix(strings.TrimPrefix(dir, "binary-"), "/"))
		case dir == "source/":
			return (file == "Sources" || file == "Release") && s.wantsArch("source")
		case dir == "i18n/":
			return file == "Translation-en"
		case dir == "dep11/":
			return s.wantsArch(strings.TrimSuffix(strings.TrimPrefix(file, "Components-"), ".yml"))
		case dir == "cnf/":
			return s.wantsArch(strings.TrimPrefix(file, "Commands-"))
		}
	}
	return false
}

func (s *source) wantsArch(arch string) bool {
	return arch == "all" || slices.Contains(s.mirror.Architectures, arch)
}

func (s *source) checkAPTCoverage(release *aptRelease, groups map[string][]string, flat bool) error {
	if flat {
		if len(groups) == 0 {
			return errors.New("the index lists no Packages file")
		}
		return nil
	}
	for _, component := range s.mirror.Components {
		for _, arch := range s.mirror.Architectures {
			base := component + "/binary-" + arch + "/Packages"
			if arch == "source" {
				base = component + "/source/Sources"
			}
			if len(groups[base]) == 0 {
				return fmt.Errorf("there is no %s for component %s (the suite offers components %q and architectures %q)",
					arch, component, release.fields["Components"], release.fields["Architectures"])
			}
		}
	}
	return nil
}

func (s *source) planAPTIndex(ctx context.Context, p *plan, suite, dir, base string, names []string, release *aptRelease, byHash bool) error {
	compressed := slices.DeleteFunc(slices.Clone(names), func(name string) bool { return name == base })
	if len(compressed) > 0 {
		names = compressed
	}
	slices.SortFunc(names, func(a, b string) int {
		return slices.Index(aptCompressions, path.Ext(a)) - slices.Index(aptCompressions, path.Ext(b))
	})
	wants := make([]want, len(names))
	for i, name := range names {
		entry := release.files[name]
		wants[i] = want{Path: dir + name, Algo: algoSHA256, Sum: entry.sum, Size: entry.size, Optional: true}
		if byHash {
			hashed := dir + path.Join(path.Dir(name), "by-hash", "SHA256", entry.sum)
			wants[i].Upstream = hashed
			wants[i].Aliases = []string{hashed}
		}
	}

	kind := path.Base(base)
	if kind == "Packages" || kind == "Sources" {
		var data []byte
		var chosen int
		var err error
		for chosen = range wants {
			if data, err = s.checked(ctx, wants[chosen]); err == nil || !errors.Is(err, errNotFound) {
				break
			}
		}
		if err != nil {
			return fmt.Errorf("fetch package index: %w", err)
		}
		if err := p.put(wants[chosen].Path, data, wants[chosen].Aliases...); err != nil {
			return err
		}
		wants = slices.Delete(wants, chosen, chosen+1)
		repo := suite
		if component, _, ok := strings.Cut(base, "/"); ok && !strings.HasSuffix(suite, "/") {
			repo += "/" + component
			if strings.Contains(base, "/debian-installer/") {
				repo += "/debian-installer"
			}
		}
		if err := s.readAPTIndex(p, repo, kind, data); err != nil {
			return fmt.Errorf("read %s: %w", base, err)
		}
	}
	for _, w := range wants {
		if err := p.add(w); err != nil {
			return err
		}
	}
	return nil
}

func (s *source) readAPTIndex(p *plan, repo, kind string, data []byte) error {
	stream, err := decompress(bytes.NewReader(data))
	if err != nil {
		return err
	}
	defer stream.Close()
	return eachParagraph(stream, func(fields map[string]string) error {
		if kind == "Sources" {
			return addAPTSource(p, repo, fields)
		}
		arch := fields["Architecture"]
		if !s.wantsArch(arch) {
			return nil
		}
		size, err := strconv.ParseInt(fields["Size"], 10, 64)
		if err != nil || size < 0 {
			return fmt.Errorf("package %s has no size", fields["Package"])
		}
		if err := p.add(want{Path: path.Clean(fields["Filename"]), Algo: algoSHA256, Sum: strings.ToLower(fields["SHA256"]), Size: size}); err != nil {
			return err
		}
		p.packages[Package{Repo: repo, Name: fields["Package"], Arch: arch, Version: fields["Version"]}] = true
		return nil
	})
}

func addAPTSource(p *plan, repo string, fields map[string]string) error {
	for _, line := range strings.Split(fields["Checksums-Sha256"], "\n") {
		parts := strings.Fields(line)
		if len(parts) == 0 {
			continue
		}
		if len(parts) != 3 {
			return fmt.Errorf("source package %s has a damaged file list", fields["Package"])
		}
		size, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || size < 0 {
			return fmt.Errorf("source package %s has a damaged file list", fields["Package"])
		}
		if err := p.add(want{Path: path.Join(fields["Directory"], parts[2]), Algo: algoSHA256, Sum: strings.ToLower(parts[0]), Size: size}); err != nil {
			return err
		}
	}
	p.packages[Package{Repo: repo, Name: fields["Package"], Arch: "source", Version: fields["Version"]}] = true
	return nil
}

func eachParagraph(r io.Reader, visit func(map[string]string) error) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 16<<20)
	fields := map[string]string{}
	last := ""
	flush := func() error {
		if len(fields) == 0 {
			return nil
		}
		err := visit(fields)
		fields, last = map[string]string{}, ""
		return err
	}
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case strings.TrimSpace(line) == "":
			if err := flush(); err != nil {
				return err
			}
		case line[0] == ' ' || line[0] == '\t':
			if last != "" {
				fields[last] += "\n" + strings.TrimSpace(line)
			}
		default:
			name, value, ok := strings.Cut(line, ":")
			if !ok {
				return fmt.Errorf("unexpected line %q", line)
			}
			last = name
			fields[name] = strings.TrimSpace(value)
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return flush()
}

func parseAPTRelease(text []byte) (*aptRelease, error) {
	release := &aptRelease{files: map[string]aptEntry{}}
	err := eachParagraph(bytes.NewReader(text), func(fields map[string]string) error {
		if release.fields == nil {
			release.fields = fields
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read index: %w", err)
	}
	if release.fields == nil || strings.TrimSpace(release.fields["SHA256"]) == "" {
		return nil, errors.New("the index has no SHA-256 checksums")
	}
	for _, line := range strings.Split(release.fields["SHA256"], "\n") {
		parts := strings.Fields(line)
		if len(parts) == 0 {
			continue
		}
		if len(parts) != 3 {
			return nil, errors.New("the index has a damaged file list")
		}
		size, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || size < 0 {
			return nil, errors.New("the index has a damaged file list")
		}
		release.files[strings.TrimPrefix(parts[2], "./")] = aptEntry{sum: strings.ToLower(parts[0]), size: size}
	}
	return release, nil
}

func parseAPTDate(value string) (time.Time, error) {
	for _, layout := range []string{time.RFC1123, time.RFC1123Z, "Mon, _2 Jan 2006 15:04:05 MST", "Mon, _2 Jan 2006 15:04:05 -0700"} {
		if t, err := time.Parse(layout, value); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("unknown date %q", value)
}
