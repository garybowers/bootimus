package mirror

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	maxMetadata    = 1 << 30
	stallTimeout   = 60 * time.Second
	attemptsPerURL = 3
	userAgent      = "bootimus-mirror"
	maxUnknownSize = 64 << 30

	algoSHA256 = "sha256"
	algoSHA512 = "sha512"
)

var errNotFound = errors.New("not found")

type fetcher struct {
	client    *http.Client
	upstreams []string
	limit     *limiter
	retryWait time.Duration
	onBytes   func(int64)
}

func newFetcher(upstreams []string, parallel, mbps int, onBytes func(int64)) *fetcher {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = parallel
	transport.MaxConnsPerHost = parallel
	transport.ResponseHeaderTimeout = stallTimeout
	transport.DisableCompression = true
	return &fetcher{
		client:    &http.Client{Transport: transport},
		upstreams: upstreams,
		limit:     newLimiter(mbps),
		retryWait: time.Second,
		onBytes:   onBytes,
	}
}

func (f *fetcher) close() {
	f.client.CloseIdleConnections()
}

func (f *fetcher) only(upstream string) *fetcher {
	single := *f
	single.upstreams = []string{upstream}
	return &single
}

func joinURL(base, rel string) string {
	segments := strings.Split(rel, "/")
	for i, segment := range segments {
		segments[i] = url.PathEscape(segment)
	}
	return base + "/" + strings.Join(segments, "/")
}

func (f *fetcher) copyFrom(ctx context.Context, address string, dst io.Writer, maxBytes int64) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := f.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound, http.StatusGone, http.StatusForbidden:
		return fmt.Errorf("%s: %w (HTTP %d)", address, errNotFound, resp.StatusCode)
	default:
		return fmt.Errorf("%s returned HTTP %d", address, resp.StatusCode)
	}

	stalled := time.AfterFunc(stallTimeout, func() { cancel(fmt.Errorf("no data received for %s", stallTimeout)) })
	defer stalled.Stop()
	buf := make([]byte, 64*1024)
	var total int64
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			stalled.Reset(stallTimeout)
			if total += int64(n); total > maxBytes {
				return fmt.Errorf("%s is larger than the expected %d bytes", address, maxBytes)
			}
			if _, err := dst.Write(buf[:n]); err != nil {
				return err
			}
			if f.onBytes != nil {
				f.onBytes(int64(n))
			}
			if wait := f.limit.delay(n); wait > 0 {
				select {
				case <-time.After(wait):
				case <-ctx.Done():
					return context.Cause(ctx)
				}
				stalled.Reset(stallTimeout)
			}
		}
		if readErr == io.EOF {
			return nil
		}
		if readErr != nil {
			if cause := context.Cause(ctx); cause != nil {
				return cause
			}
			return fmt.Errorf("read %s: %w", address, readErr)
		}
	}
}

func (f *fetcher) each(ctx context.Context, rel string, try func(address string) error) error {
	var failures []error
	missing := 0
	for _, upstream := range f.upstreams {
		address := joinURL(upstream, rel)
		var err error
		for attempt := range attemptsPerURL {
			if attempt > 0 {
				select {
				case <-time.After(f.retryWait * time.Duration(attempt)):
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			if err = try(address); err == nil {
				return nil
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			var mismatch *mismatchError
			var signature *SignatureError
			if errors.Is(err, errNotFound) || errors.As(err, &mismatch) || errors.As(err, &signature) {
				break
			}
		}
		if errors.Is(err, errNotFound) {
			missing++
		}
		failures = append(failures, err)
	}
	if missing == len(f.upstreams) {
		return fmt.Errorf("%s: %w on any upstream", rel, errNotFound)
	}
	return errors.Join(failures...)
}

type mismatchError struct{ detail string }

func (e *mismatchError) Error() string { return e.detail }

func (f *fetcher) metadata(ctx context.Context, rel string) ([]byte, error) {
	var out []byte
	err := f.each(ctx, rel, func(address string) error {
		var buf bytes.Buffer
		if err := f.copyFrom(ctx, address, &buf, maxMetadata); err != nil {
			return err
		}
		out = buf.Bytes()
		return nil
	})
	return out, err
}

func (f *fetcher) size(ctx context.Context, rel string) int64 {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, joinURL(f.upstreams[0], rel), nil)
	if err != nil {
		return -1
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := f.client.Do(req)
	if err != nil {
		return -1
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return -1
	}
	return resp.ContentLength
}

func newDigest(algo string) (hash.Hash, error) {
	switch algo {
	case algoSHA256:
		return sha256.New(), nil
	case algoSHA512:
		return sha512.New(), nil
	}
	return nil, fmt.Errorf("unsupported checksum type %q", algo)
}

func (f *fetcher) blob(ctx context.Context, store *blobStore, w want) (File, error) {
	var file File
	err := f.each(ctx, w.upstreamPath(), func(address string) error {
		digest, err := newDigest(w.Algo)
		if err != nil {
			return err
		}
		out, err := store.create()
		if err != nil {
			return err
		}
		limit := int64(maxUnknownSize)
		if w.Size >= 0 {
			limit = w.Size
		}
		if err := f.copyFrom(ctx, address, io.MultiWriter(out, digest), limit); err != nil {
			out.abort()
			return err
		}
		if w.Size >= 0 && out.size != w.Size {
			out.abort()
			return &mismatchError{fmt.Sprintf("%s has %d bytes, expected %d", address, out.size, w.Size)}
		}
		if got := hex.EncodeToString(digest.Sum(nil)); got != w.Sum {
			out.abort()
			return &mismatchError{fmt.Sprintf("%s has %s %s, expected %s", address, w.Algo, got, w.Sum)}
		}
		if w.verify != nil {
			if _, err := out.file.Seek(0, io.SeekStart); err != nil {
				out.abort()
				return err
			}
			if err := w.verify(out.file); err != nil {
				out.abort()
				return &SignatureError{What: w.Path, Err: err}
			}
		}
		sum, size, err := out.commit()
		file = File{Path: w.Path, SHA256: sum, Size: size}
		return err
	})
	return file, err
}

type want struct {
	Path     string
	Aliases  []string
	Upstream string
	Algo     string
	Sum      string
	Size     int64
	Optional bool
	verify   func(io.Reader) error
}

func (w want) upstreamPath() string {
	if w.Upstream != "" {
		return w.Upstream
	}
	return w.Path
}
