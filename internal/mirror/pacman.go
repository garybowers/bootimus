package mirror

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

type pacmanPackage struct {
	dir       string
	repo      string
	name      string
	version   string
	arch      string
	filename  string
	sha256    string
	size      int64
	signature []byte
}

func (s *source) planPacman(ctx context.Context, p *plan) error {
	var packages []pacmanPackage
	for _, arch := range s.mirror.Architectures {
		for _, repo := range s.mirror.Repositories {
			dir := expand(s.mirror.Layout, repo, arch)
			db := inDir(dir, repo+".db")
			data, err := s.fetch.metadata(ctx, db)
			if err != nil {
				return fmt.Errorf("fetch %s database: %w", repo, err)
			}
			if err := p.put(db, data); err != nil {
				return err
			}
			for _, extra := range []string{db + ".sig", inDir(dir, repo+".files"), inDir(dir, repo+".files.sig")} {
				content, err := s.optional(ctx, extra)
				if err != nil {
					return err
				}
				if content != nil {
					if err := p.put(extra, content); err != nil {
						return err
					}
				}
			}
			found, err := parsePacmanDB(data)
			if err != nil {
				return fmt.Errorf("read %s database: %w", repo, err)
			}
			for i := range found {
				found[i].dir, found[i].repo = dir, repo
			}
			packages = append(packages, found...)
		}
	}

	keys, err := s.pacmanKeys(ctx, packages)
	if err != nil {
		return err
	}
	for _, pkg := range packages {
		target := inDir(pkg.dir, pkg.filename)
		if len(pkg.signature) == 0 {
			signature, err := s.pacmanSignature(ctx, target, pkg.sha256)
			if err != nil {
				return err
			}
			pkg.signature = signature
		}
		w := want{Path: target, Algo: algoSHA256, Sum: pkg.sha256, Size: pkg.size}
		if keys != nil {
			if len(pkg.signature) == 0 {
				return &SignatureError{What: target, Err: errors.New("the package has no signature")}
			}
			signature := pkg.signature
			w.verify = func(r io.Reader) error { return keys.verifyDetached(r, signature) }
		}
		if err := p.add(w); err != nil {
			return err
		}
		if len(pkg.signature) > 0 {
			if err := p.put(target+".sig", pkg.signature); err != nil {
				return err
			}
		}
		p.packages[Package{Repo: pkg.repo, Name: pkg.name, Arch: pkg.arch, Version: pkg.version}] = true
	}
	return nil
}

func (s *source) pacmanSignature(ctx context.Context, target, sum string) ([]byte, error) {
	if s.previous != nil && s.previous.Files[target].SHA256 == sum {
		if old, ok := s.previous.Files[target+".sig"]; ok {
			if data, err := s.store.read(old.SHA256); err == nil {
				return data, nil
			}
		} else if !s.mirror.VerifySignatures {
			return nil, nil
		}
	}
	return s.optional(ctx, target+".sig")
}

func (s *source) pacmanKeys(ctx context.Context, packages []pacmanPackage) (signingKeys, error) {
	if !s.mirror.VerifySignatures || s.mirror.KeyringPackage == "" {
		return s.signingKeys(ctx)
	}
	for _, pkg := range packages {
		if pkg.name != s.mirror.KeyringPackage {
			continue
		}
		if err := s.store.prepare(); err != nil {
			return nil, err
		}
		w := want{Path: inDir(pkg.dir, pkg.filename), Algo: algoSHA256, Sum: pkg.sha256, Size: pkg.size}
		if !s.store.has(pkg.sha256, pkg.size) {
			if _, err := s.fetch.blob(ctx, s.store, w); err != nil {
				return nil, fmt.Errorf("fetch keyring package: %w", err)
			}
		}
		f, err := os.Open(s.store.blobPath(pkg.sha256))
		if err != nil {
			return nil, fmt.Errorf("open keyring package: %w", err)
		}
		defer f.Close()
		data, revoked, err := keyringFromPackage(f)
		if err != nil {
			return nil, err
		}
		ring, err := parseKeyring(data)
		if err != nil {
			return nil, fmt.Errorf("read keyring package: %w", err)
		}
		trusted, err := certifiedKeys(ring, s.mirror.TrustedKeys, revoked, s.now)
		if err != nil {
			return nil, err
		}
		return newSigningKeys(trusted, s.now)
	}
	return nil, fmt.Errorf("none of the chosen repositories contain %s, which is needed to check signatures; add the repository that holds it, or turn signature checks off", s.mirror.KeyringPackage)
}

func parsePacmanDB(data []byte) ([]pacmanPackage, error) {
	stream, err := decompress(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer stream.Close()
	var packages []pacmanPackage
	archive := tar.NewReader(stream)
	for {
		header, err := archive.Next()
		if err == io.EOF {
			return packages, nil
		}
		if err != nil {
			return nil, err
		}
		if header.Typeflag != tar.TypeReg || !strings.HasSuffix(header.Name, "/desc") {
			continue
		}
		content, err := io.ReadAll(archive)
		if err != nil {
			return nil, err
		}
		pkg, err := parsePacmanDesc(string(content))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", header.Name, err)
		}
		packages = append(packages, pkg)
	}
}

func parsePacmanDesc(content string) (pacmanPackage, error) {
	fields := map[string]string{}
	lines := strings.Split(content, "\n")
	for i := 0; i+1 < len(lines); i++ {
		if len(lines[i]) > 2 && strings.HasPrefix(lines[i], "%") && strings.HasSuffix(lines[i], "%") {
			if _, seen := fields[lines[i]]; !seen {
				fields[lines[i]] = lines[i+1]
			}
		}
	}
	pkg := pacmanPackage{
		name:     fields["%NAME%"],
		version:  fields["%VERSION%"],
		arch:     fields["%ARCH%"],
		filename: fields["%FILENAME%"],
		sha256:   strings.ToLower(fields["%SHA256SUM%"]),
	}
	if pkg.name == "" || pkg.version == "" || pkg.filename == "" || strings.Contains(pkg.filename, "/") {
		return pkg, errors.New("the package entry is incomplete")
	}
	size, err := strconv.ParseInt(fields["%CSIZE%"], 10, 64)
	if err != nil || size < 0 {
		return pkg, errors.New("the package entry has no size")
	}
	pkg.size = size
	if encoded := fields["%PGPSIG%"]; encoded != "" {
		if pkg.signature, err = base64.StdEncoding.DecodeString(encoded); err != nil {
			return pkg, fmt.Errorf("read package signature: %w", err)
		}
	}
	return pkg, nil
}
