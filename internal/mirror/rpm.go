package mirror

import (
	"bufio"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
)

type rpmChecksum struct {
	Type  string `xml:"type,attr"`
	Value string `xml:",chardata"`
}

type rpmLocation struct {
	Href string `xml:"href,attr"`
	Base string `xml:"http://www.w3.org/XML/1998/namespace base,attr"`
}

type rpmIndex struct {
	Data []struct {
		Type     string      `xml:"type,attr"`
		Checksum rpmChecksum `xml:"checksum"`
		Location rpmLocation `xml:"location"`
		Size     *int64      `xml:"size"`
	} `xml:"data"`
}

type rpmPackage struct {
	Name    string `xml:"name"`
	Arch    string `xml:"arch"`
	Version struct {
		Epoch   string `xml:"epoch,attr"`
		Version string `xml:"ver,attr"`
		Release string `xml:"rel,attr"`
	} `xml:"version"`
	Checksum rpmChecksum `xml:"checksum"`
	Size     struct {
		Package int64 `xml:"package,attr"`
	} `xml:"size"`
	Location rpmLocation `xml:"location"`
}

func (s *source) planRPM(ctx context.Context, p *plan) error {
	keys, err := s.signingKeys(ctx)
	if err != nil {
		return err
	}
	done := map[string]bool{}
	for _, repo := range s.mirror.Repositories {
		var archs []string
		if !strings.Contains(repo, "{arch}") {
			archs = append([]string{"noarch"}, s.mirror.Architectures...)
		}
		for _, arch := range s.mirror.Architectures {
			dir := expand(repo, "", arch)
			if done[dir] {
				continue
			}
			done[dir] = true
			if err := s.planRPMRepo(ctx, p, dir, archs, keys); err != nil {
				return fmt.Errorf("repository %s: %w", dir, err)
			}
		}
	}
	return nil
}

func (s *source) planRPMRepo(ctx context.Context, p *plan, dir string, archs []string, keys signingKeys) error {
	index := inDir(dir, "repodata/repomd.xml")
	data, err := s.fetch.metadata(ctx, index)
	if err != nil {
		return err
	}
	signature, err := s.optional(ctx, index+".asc")
	if err != nil {
		return err
	}
	if keys != nil {
		if signature == nil {
			return &SignatureError{What: index, Err: errors.New("the index has no signature")}
		}
		if err := keys.verifyDetached(bytes.NewReader(data), signature); err != nil {
			return &SignatureError{What: index, Err: err}
		}
	}
	if err := p.put(index, data); err != nil {
		return err
	}
	if signature != nil {
		if err := p.put(index+".asc", signature); err != nil {
			return err
		}
		key, err := s.optional(ctx, index+".key")
		if err != nil {
			return err
		}
		if key != nil {
			if err := p.put(index+".key", key); err != nil {
				return err
			}
		}
	}

	var repomd rpmIndex
	if err := xml.Unmarshal(data, &repomd); err != nil {
		return fmt.Errorf("read repomd.xml: %w", err)
	}
	foundPrimary := false
	for _, entry := range repomd.Data {
		w, err := rpmWant(dir, entry.Location, entry.Checksum, -1)
		if err != nil {
			return fmt.Errorf("%s metadata: %w", entry.Type, err)
		}
		if entry.Size != nil {
			w.Size = *entry.Size
		}
		if entry.Type != "primary" {
			if err := p.add(w); err != nil {
				return err
			}
			continue
		}
		foundPrimary = true
		primary, err := s.checked(ctx, w)
		if err != nil {
			return fmt.Errorf("fetch package list: %w", err)
		}
		if err := p.put(w.Path, primary); err != nil {
			return err
		}
		if err := readRPMPrimary(p, dir, archs, primary); err != nil {
			return fmt.Errorf("read package list: %w", err)
		}
	}
	if !foundPrimary {
		return errors.New("repomd.xml lists no packages file")
	}
	return s.planTreeInfo(ctx, p, dir)
}

func rpmWant(dir string, location rpmLocation, checksum rpmChecksum, size int64) (want, error) {
	if location.Base != "" {
		return want{}, fmt.Errorf("files stored at another address (%s) are not supported", location.Base)
	}
	return want{
		Path: inDir(dir, location.Href),
		Algo: strings.ToLower(checksum.Type),
		Sum:  strings.ToLower(strings.TrimSpace(checksum.Value)),
		Size: size,
	}, nil
}

func readRPMPrimary(p *plan, dir string, archs []string, data []byte) error {
	stream, err := decompress(bytes.NewReader(data))
	if err != nil {
		return err
	}
	defer stream.Close()
	decoder := xml.NewDecoder(bufio.NewReader(stream))
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		start, ok := token.(xml.StartElement)
		if !ok || start.Name.Local != "package" {
			continue
		}
		var pkg rpmPackage
		if err := decoder.DecodeElement(&pkg, &start); err != nil {
			return err
		}
		if archs != nil && !slices.Contains(archs, pkg.Arch) {
			continue
		}
		w, err := rpmWant(dir, pkg.Location, pkg.Checksum, pkg.Size.Package)
		if err != nil {
			return fmt.Errorf("package %s: %w", pkg.Name, err)
		}
		if err := p.add(w); err != nil {
			return err
		}
		version := pkg.Version.Version + "-" + pkg.Version.Release
		if pkg.Version.Epoch != "" && pkg.Version.Epoch != "0" {
			version = pkg.Version.Epoch + ":" + version
		}
		p.packages[Package{Repo: dir, Name: pkg.Name, Arch: pkg.Arch, Version: version}] = true
	}
}

func (s *source) planTreeInfo(ctx context.Context, p *plan, dir string) error {
	data, err := s.optional(ctx, inDir(dir, ".treeinfo"))
	if err != nil || data == nil {
		return err
	}
	if err := p.put(inDir(dir, ".treeinfo"), data); err != nil {
		return err
	}
	section := ""
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			section = strings.Trim(line, "[]")
			continue
		}
		name, value, ok := strings.Cut(line, "=")
		if section != "checksums" || !ok {
			continue
		}
		name = strings.TrimSpace(name)
		algo, sum, ok := strings.Cut(strings.TrimSpace(value), ":")
		if !ok || strings.HasPrefix(name, "repodata/") {
			continue
		}
		w := want{Path: inDir(dir, name), Algo: strings.ToLower(algo), Sum: strings.ToLower(sum), Size: -1, Optional: true}
		if _, known := p.wants[w.Path]; !known {
			w.Size = s.fetch.size(ctx, w.Path)
		}
		if err := p.add(w); err != nil {
			return fmt.Errorf("installer files: %w", err)
		}
	}
	return nil
}
