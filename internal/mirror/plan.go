package mirror

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"bootimus/internal/models"

	openpgp "github.com/ProtonMail/go-crypto/openpgp/v2"
)

type inlineFile struct {
	data    []byte
	aliases []string
}

type plan struct {
	upstream string
	wants    map[string]want
	inline   map[string]inlineFile
	packages map[Package]bool
	verified bool
	notices  []string
}

type source struct {
	mirror   *models.PackageMirror
	upstream string
	fetch    *fetcher
	store    *blobStore
	previous *Manifest
	now      time.Time
}

func (s *source) plan(ctx context.Context) (*plan, error) {
	p := &plan{
		upstream: s.upstream,
		wants:    map[string]want{},
		inline:   map[string]inlineFile{},
		packages: map[Package]bool{},
		verified: s.mirror.VerifySignatures,
	}
	var err error
	switch s.mirror.Format {
	case FormatPacman:
		err = s.planPacman(ctx, p)
	case FormatAPT:
		err = s.planAPT(ctx, p)
	case FormatRPM:
		err = s.planRPM(ctx, p)
	default:
		err = fmt.Errorf("unknown format %q", s.mirror.Format)
	}
	if err != nil {
		return nil, err
	}
	return p, nil
}

func (p *plan) add(w want) error {
	if !localPath(w.Path) {
		return fmt.Errorf("the repository lists an unsafe file path %q", w.Path)
	}
	if w.Algo == "" {
		w.Algo = algoSHA256
	}
	digest, err := newDigest(w.Algo)
	if err != nil {
		return fmt.Errorf("%s: %w", w.Path, err)
	}
	if raw, err := hex.DecodeString(w.Sum); err != nil || len(raw) != digest.Size() || hex.EncodeToString(raw) != w.Sum {
		return fmt.Errorf("%s has no usable %s checksum", w.Path, w.Algo)
	}
	if existing, ok := p.wants[w.Path]; ok {
		if existing.Algo == w.Algo && existing.Sum != w.Sum {
			return fmt.Errorf("the repository lists %s twice with different checksums", w.Path)
		}
		return nil
	}
	p.wants[w.Path] = w
	return nil
}

func (p *plan) put(path string, data []byte, aliases ...string) error {
	if !localPath(path) {
		return fmt.Errorf("the repository lists an unsafe file path %q", path)
	}
	p.inline[path] = inlineFile{data: data, aliases: aliases}
	return nil
}

func (p *plan) notice(format string, args ...interface{}) {
	p.notices = append(p.notices, fmt.Sprintf(format, args...))
}

func (s *source) optional(ctx context.Context, rel string) ([]byte, error) {
	data, err := s.fetch.metadata(ctx, rel)
	if errors.Is(err, errNotFound) {
		return nil, nil
	}
	return data, err
}

func (s *source) checked(ctx context.Context, w want) ([]byte, error) {
	if w.Algo == algoSHA256 && s.store.has(w.Sum, w.Size) {
		if data, err := s.store.read(w.Sum); err == nil {
			return data, nil
		}
	}
	data, err := s.fetch.metadata(ctx, w.upstreamPath())
	if err != nil {
		return nil, err
	}
	digest, err := newDigest(w.Algo)
	if err != nil {
		return nil, err
	}
	digest.Write(data)
	if hex.EncodeToString(digest.Sum(nil)) != w.Sum {
		return nil, &mismatchError{fmt.Sprintf("%s does not match its checksum; the upstream may be part way through an update", w.Path)}
	}
	return data, nil
}

func (s *source) signingKeys(ctx context.Context) (signingKeys, error) {
	if !s.mirror.VerifySignatures {
		return nil, nil
	}
	ring, err := s.keyring(ctx)
	if err != nil {
		return nil, err
	}
	return newSigningKeys(ring, s.now)
}

func (s *source) keyring(ctx context.Context) (openpgp.EntityList, error) {
	var ring openpgp.EntityList
	if s.mirror.Keyring != "" {
		keys, err := parseKeyring([]byte(s.mirror.Keyring))
		if err != nil {
			return nil, fmt.Errorf("read signing key: %w", err)
		}
		ring = append(ring, keys...)
	}
	for _, address := range s.mirror.KeyURLs {
		keys, err := s.keysFrom(ctx, address)
		if err != nil {
			return nil, err
		}
		ring = append(ring, keys...)
	}
	if len(s.mirror.TrustedKeys) == 0 {
		return nonEmpty(ring)
	}
	trusted := s.onlyTrusted(ring)
	if len(trusted) == 0 {
		return nil, errors.New("none of the signing keys match the trusted fingerprints")
	}
	return trusted, nil
}

func (s *source) onlyTrusted(ring openpgp.EntityList) openpgp.EntityList {
	wanted := map[string]bool{}
	for _, fingerprint := range s.mirror.TrustedKeys {
		if fp, err := normaliseFingerprint(fingerprint); err == nil {
			wanted[fp] = true
		}
	}
	var trusted openpgp.EntityList
	for _, e := range ring {
		if wanted[fingerprintOf(e)] {
			trusted = append(trusted, e)
		}
	}
	return trusted
}

func (s *source) keysFrom(ctx context.Context, address string) (openpgp.EntityList, error) {
	name := sha256.Sum256([]byte(address))
	cache := filepath.Join(s.store.root, "keys", hex.EncodeToString(name[:]))
	if data, err := os.ReadFile(cache); err == nil {
		if keys, err := parseKeyring(data); err == nil {
			if trusted := s.onlyTrusted(keys); len(trusted) > 0 {
				return trusted, nil
			}
		}
	}
	var buf bytes.Buffer
	if err := s.fetch.copyFrom(ctx, address, &buf, maxKeyringPackage); err != nil {
		return nil, fmt.Errorf("fetch signing key: %w", err)
	}
	keys, err := parseKeyring(buf.Bytes())
	if err != nil {
		return nil, fmt.Errorf("read signing key from %s: %w", address, err)
	}
	trusted := s.onlyTrusted(keys)
	if len(trusted) == 0 {
		return nil, fmt.Errorf("the signing key at %s does not match any trusted fingerprint", address)
	}
	if err := os.MkdirAll(filepath.Dir(cache), 0755); err == nil {
		_ = os.WriteFile(cache, buf.Bytes(), 0644)
	}
	return trusted, nil
}

func (s *blobStore) resolve(w want, previous *Manifest) (File, bool) {
	if w.Algo == algoSHA256 {
		info, err := os.Stat(s.blobPath(w.Sum))
		if err != nil || (w.Size >= 0 && info.Size() != w.Size) {
			return File{}, false
		}
		return File{Path: w.Path, SHA256: w.Sum, Size: info.Size()}, true
	}
	if previous == nil {
		return File{}, false
	}
	old, ok := previous.Files[w.Path]
	if !ok || (w.Size >= 0 && old.Size != w.Size) {
		return File{}, false
	}
	f, err := os.Open(s.blobPath(old.SHA256))
	if err != nil {
		return File{}, false
	}
	defer f.Close()
	digest, err := newDigest(w.Algo)
	if err != nil {
		return File{}, false
	}
	if _, err := io.Copy(digest, f); err != nil || hex.EncodeToString(digest.Sum(nil)) != w.Sum {
		return File{}, false
	}
	return old, true
}
