package mirror

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/clearsign"
	"github.com/ProtonMail/go-crypto/openpgp/packet"
	openpgp "github.com/ProtonMail/go-crypto/openpgp/v2"
	"github.com/klauspost/compress/zstd"
	"github.com/ulikunitz/xz"
)

const (
	certificationsNeeded = 3
	maxKeyringPackage    = 64 << 20
)

var fingerprintPattern = regexp.MustCompile(`^[0-9A-F]{40}([0-9A-F]{24})?$`)

var acceptedHashes = []crypto.Hash{crypto.SHA256, crypto.SHA384, crypto.SHA512, crypto.SHA224, crypto.SHA3_256, crypto.SHA3_512}

type SignatureError struct {
	What string
	Err  error
}

func (e *SignatureError) Error() string {
	return fmt.Sprintf("signature check failed for %s: %v", e.What, e.Err)
}

func (e *SignatureError) Unwrap() error { return e.Err }

func parseKeyring(data []byte) (openpgp.EntityList, error) {
	if !bytes.Contains(data, []byte("-----BEGIN PGP")) {
		ring, err := openpgp.ReadKeyRing(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		return nonEmpty(ring)
	}
	var ring openpgp.EntityList
	rest := data
	for {
		start := bytes.Index(rest, []byte("-----BEGIN PGP PUBLIC KEY BLOCK-----"))
		if start < 0 {
			break
		}
		rest = rest[start:]
		end := bytes.Index(rest, []byte("-----END PGP PUBLIC KEY BLOCK-----"))
		if end < 0 {
			return nil, errors.New("key block has no end line")
		}
		end += len("-----END PGP PUBLIC KEY BLOCK-----")
		block, err := armor.Decode(bytes.NewReader(rest[:end]))
		if err != nil {
			return nil, err
		}
		keys, err := openpgp.ReadKeyRing(block.Body)
		if err != nil {
			return nil, err
		}
		ring = append(ring, keys...)
		rest = rest[end:]
	}
	return nonEmpty(ring)
}

func ArmourKeys(data []byte) (string, error) {
	ring, err := parseKeyring(data)
	if err != nil {
		return "", err
	}
	if bytes.Contains(data, []byte("-----BEGIN PGP")) {
		return string(data), nil
	}
	var out bytes.Buffer
	w, err := armor.Encode(&out, openpgp.PublicKeyType, nil)
	if err != nil {
		return "", err
	}
	for _, e := range ring {
		if err := e.Serialize(w); err != nil {
			return "", err
		}
	}
	if err := w.Close(); err != nil {
		return "", err
	}
	return out.String() + "\n", nil
}

func nonEmpty(ring openpgp.EntityList) (openpgp.EntityList, error) {
	if len(ring) == 0 {
		return nil, errors.New("no public keys found")
	}
	return ring, nil
}

func normaliseFingerprint(value string) (string, error) {
	fp := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(value), " ", ""))
	if !fingerprintPattern.MatchString(fp) {
		return "", fmt.Errorf("%q is not a full key fingerprint", value)
	}
	return fp, nil
}

func fingerprintOf(e *openpgp.Entity) string {
	return strings.ToUpper(hex.EncodeToString(e.PrimaryKey.Fingerprint))
}

func certifiedKeys(ring openpgp.EntityList, masters []string, revoked map[string]bool, now time.Time) (openpgp.EntityList, error) {
	trusted := map[uint64]*openpgp.Entity{}
	for _, master := range masters {
		fp, err := normaliseFingerprint(master)
		if err != nil {
			return nil, err
		}
		if revoked[fp] {
			continue
		}
		for _, e := range ring {
			if fingerprintOf(e) == fp && !e.Revoked(now) {
				trusted[e.PrimaryKey.KeyId] = e
			}
		}
	}
	needed := min(certificationsNeeded, len(masters))
	if len(trusted) < needed {
		return nil, fmt.Errorf("the keyring holds %d of the %d trusted master keys, %d needed", len(trusted), len(masters), needed)
	}

	var out openpgp.EntityList
	for _, e := range ring {
		if revoked[fingerprintOf(e)] || e.Revoked(now) {
			continue
		}
		if _, ok := trusted[e.PrimaryKey.KeyId]; ok || certifications(e, trusted, now) >= needed {
			out = append(out, e)
		}
	}
	return nonEmpty(out)
}

func certifications(e *openpgp.Entity, masters map[uint64]*openpgp.Entity, now time.Time) int {
	best := 0
	for _, identity := range e.Identities {
		self, err := identity.LatestValidSelfCertification(now, nil)
		if err != nil || identity.Revoked(self, now, nil) {
			continue
		}
		signers := map[uint64]bool{}
		for _, cert := range identity.OtherCertifications {
			sig := cert.Packet
			if sig.IssuerKeyId == nil || sig.SigExpired(now) {
				continue
			}
			master, ok := masters[*sig.IssuerKeyId]
			if ok && !signers[*sig.IssuerKeyId] && master.PrimaryKey.VerifyUserIdSignature(identity.UserId.Id, e.PrimaryKey, sig) == nil {
				signers[*sig.IssuerKeyId] = true
			}
		}
		best = max(best, len(signers))
	}
	return best
}

func keyringFromPackage(r io.Reader) (ring []byte, revoked map[string]bool, err error) {
	stream, err := decompress(r)
	if err != nil {
		return nil, nil, err
	}
	defer stream.Close()
	revoked = map[string]bool{}
	archive := tar.NewReader(io.LimitReader(stream, maxKeyringPackage))
	for {
		header, err := archive.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, fmt.Errorf("read keyring package: %w", err)
		}
		if path.Dir(header.Name) != "usr/share/pacman/keyrings" || header.Typeflag != tar.TypeReg {
			continue
		}
		switch {
		case strings.HasSuffix(header.Name, ".gpg"):
			data, err := io.ReadAll(archive)
			if err != nil {
				return nil, nil, fmt.Errorf("read keyring package: %w", err)
			}
			ring = data
		case strings.HasSuffix(header.Name, "-revoked"):
			data, err := io.ReadAll(archive)
			if err != nil {
				return nil, nil, fmt.Errorf("read keyring package: %w", err)
			}
			for _, line := range strings.Fields(string(data)) {
				revoked[strings.ToUpper(line)] = true
			}
		}
	}
	if len(ring) == 0 {
		return nil, nil, errors.New("the keyring package has no keyring")
	}
	return ring, revoked, nil
}

type signingKey struct {
	public  *packet.PublicKey
	expires time.Time
}

type signingKeys map[uint64][]signingKey

func newSigningKeys(ring openpgp.EntityList, now time.Time) (signingKeys, error) {
	keys := signingKeys{}
	add := func(public *packet.PublicKey, self *packet.Signature) {
		if self.FlagsValid && !self.FlagSign {
			return
		}
		key := signingKey{public: public}
		if self.KeyLifetimeSecs != nil && *self.KeyLifetimeSecs != 0 {
			key.expires = public.CreationTime.Add(time.Duration(*self.KeyLifetimeSecs) * time.Second)
		}
		keys[public.KeyId] = append(keys[public.KeyId], key)
	}
	for _, e := range ring {
		if e.Revoked(now) {
			continue
		}
		if self, err := e.PrimarySelfSignature(time.Time{}, nil); err == nil {
			add(e.PrimaryKey, self)
		}
		for i := range e.Subkeys {
			subkey := &e.Subkeys[i]
			binding, err := subkey.LatestValidBindingSignature(time.Time{}, nil)
			if err == nil && !subkey.Revoked(binding, now) {
				add(subkey.PublicKey, binding)
			}
		}
	}
	if len(keys) == 0 {
		return nil, errors.New("none of the trusted keys can sign")
	}
	return keys, nil
}

func (k signingKeys) verify(signed io.Reader, signature io.Reader) error {
	type candidate struct {
		sig  *packet.Signature
		key  signingKey
		hash hash.Hash
	}
	var candidates []candidate
	var writers []io.Writer
	problem := errors.New("it is not signed by a trusted key")
	packets := packet.NewReader(signature)
	for {
		p, err := packets.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("read signature: %w", err)
		}
		sig, ok := p.(*packet.Signature)
		if !ok || sig.IssuerKeyId == nil {
			continue
		}
		for _, key := range k[*sig.IssuerKeyId] {
			switch {
			case sig.SigType != packet.SigTypeBinary && sig.SigType != packet.SigTypeText:
				problem = errors.New("the signature has the wrong type")
			case !slices.Contains(acceptedHashes, sig.Hash):
				problem = errors.New("the signature uses an outdated hash")
			case !key.expires.IsZero() && sig.CreationTime.After(key.expires):
				problem = fmt.Errorf("it was signed after key %s expired", key.public.KeyIdString())
			default:
				h, err := sig.PrepareVerify()
				if err != nil {
					return fmt.Errorf("read signature: %w", err)
				}
				candidates = append(candidates, candidate{sig, key, h})
				if sig.SigType == packet.SigTypeText {
					writers = append(writers, openpgp.NewCanonicalTextHash(h))
				} else {
					writers = append(writers, h)
				}
			}
		}
	}
	if len(candidates) == 0 {
		return problem
	}
	if _, err := io.Copy(io.MultiWriter(writers...), signed); err != nil {
		return fmt.Errorf("read signed data: %w", err)
	}
	for _, c := range candidates {
		if err := c.key.public.VerifySignature(c.hash, c.sig); err != nil {
			problem = err
			continue
		}
		return nil
	}
	return problem
}

func (k signingKeys) verifyClearsigned(data []byte) ([]byte, error) {
	block, _ := clearsign.Decode(data)
	if block == nil {
		return nil, errors.New("no signed text found")
	}
	if err := k.verify(bytes.NewReader(block.Bytes), block.ArmoredSignature.Body); err != nil {
		return nil, err
	}
	return block.Plaintext, nil
}

func (k signingKeys) verifyDetached(signed io.Reader, signature []byte) error {
	if !bytes.HasPrefix(bytes.TrimSpace(signature), []byte("-----BEGIN PGP")) {
		return k.verify(signed, bytes.NewReader(signature))
	}
	block, err := armor.Decode(bytes.NewReader(signature))
	if err != nil {
		return fmt.Errorf("read signature: %w", err)
	}
	return k.verify(signed, block.Body)
}

func clearsignedText(data []byte) []byte {
	if block, _ := clearsign.Decode(data); block != nil {
		return block.Plaintext
	}
	return data
}

func decompress(r io.Reader) (io.ReadCloser, error) {
	buffered := bufio.NewReaderSize(r, 64*1024)
	magic, err := buffered.Peek(6)
	if err != nil && err != io.EOF {
		return nil, err
	}
	switch {
	case bytes.HasPrefix(magic, []byte{0x28, 0xb5, 0x2f, 0xfd}):
		zr, err := zstd.NewReader(buffered, zstd.WithDecoderConcurrency(1))
		if err != nil {
			return nil, fmt.Errorf("open zstd data: %w", err)
		}
		return zr.IOReadCloser(), nil
	case bytes.HasPrefix(magic, []byte{0xfd, '7', 'z', 'X', 'Z', 0}):
		xr, err := xz.NewReader(buffered)
		if err != nil {
			return nil, fmt.Errorf("open xz data: %w", err)
		}
		return io.NopCloser(xr), nil
	case bytes.HasPrefix(magic, []byte{0x1f, 0x8b}):
		gz, err := gzip.NewReader(buffered)
		if err != nil {
			return nil, fmt.Errorf("open gzip data: %w", err)
		}
		return gz, nil
	}
	return io.NopCloser(buffered), nil
}
