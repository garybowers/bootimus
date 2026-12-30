package download

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v3/disk"
)

const (
	DefaultStallTimeout = time.Minute

	workPrefix = ".bootimus-"
	workSuffix = ".partial"
)

var (
	ErrStalled    = errors.New("the server stopped sending data")
	ErrIncomplete = errors.New("the download is incomplete")
	ErrNoSpace    = errors.New("not enough free disk space")
	ErrExists     = errors.New("a file with this name already exists")
	ErrTooLarge   = errors.New("the file is larger than allowed")
	ErrWebPage    = errors.New("the server sent a web page instead of the file")
)

type StatusError struct {
	Code   int
	Status string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("HTTP %d: %s", e.Code, e.Status)
}

type Options struct {
	StallTimeout time.Duration
	UserAgent    string
	Progress     func(done, total int64)
	Limit        int64
	RefuseHTML   bool
	Redirect     func(request *http.Request, via []*http.Request) error
}

type Result struct {
	Bytes  int64
	SHA256 string
}

func WorkFile(dir string) string {
	token := make([]byte, 8)
	rand.Read(token)
	return filepath.Join(dir, workPrefix+hex.EncodeToString(token)+workSuffix)
}

func IsWorkFile(path string) bool {
	name := filepath.Base(path)
	token, ok := strings.CutPrefix(name, workPrefix)
	if !ok {
		return false
	}
	token, ok = strings.CutSuffix(token, workSuffix)
	decoded, err := hex.DecodeString(token)
	return ok && err == nil && len(decoded) == 8
}

func RemoveWorkFile(path string) {
	if !IsWorkFile(path) {
		return
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	if err := os.Remove(path); err != nil {
		log.Printf("Failed to remove unfinished download %s: %v", path, err)
		return
	}
	log.Printf("Removed unfinished download %s", path)
}

func RemoveLeftovers(dir string, minimumAge time.Duration) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || !IsWorkFile(entry.Name()) || time.Since(info.ModTime()) < minimumAge {
			continue
		}
		RemoveWorkFile(filepath.Join(dir, entry.Name()))
	}
}

func Commit(work, destination string) error {
	err := os.Link(work, destination)
	if err == nil {
		return os.Remove(work)
	}
	if errors.Is(err, fs.ErrExist) {
		return ErrExists
	}
	if _, err := os.Lstat(destination); err == nil {
		return ErrExists
	}
	return os.Rename(work, destination)
}

func ToFile(ctx context.Context, address, path string, options Options) (result Result, err error) {
	stall := options.StallTimeout
	if stall <= 0 {
		stall = DefaultStallTimeout
	}
	parent := ctx
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	watchdog := time.AfterFunc(stall, func() {
		cancel(fmt.Errorf("%w for %s", ErrStalled, stall))
	})
	defer watchdog.Stop()
	defer func() {
		if err != nil {
			err = explain(parent, ctx, err)
		}
	}()

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return result, err
	}
	if options.UserAgent != "" {
		request.Header.Set("User-Agent", options.UserAgent)
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DisableCompression = true
	defer transport.CloseIdleConnections()
	response, err := (&http.Client{Transport: transport, CheckRedirect: options.Redirect}).Do(request)
	if err != nil {
		return result, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return result, &StatusError{Code: response.StatusCode, Status: http.StatusText(response.StatusCode)}
	}
	total := response.ContentLength
	if options.Limit > 0 && total > options.Limit {
		return result, ErrTooLarge
	}
	if err := checkSpace(filepath.Dir(path), total); err != nil {
		return result, err
	}

	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return result, err
	}
	defer func() {
		file.Close()
		if err != nil {
			os.Remove(path)
		}
	}()

	hasher := sha256.New()
	buffer := make([]byte, 128*1024)
	report := func() {
		if options.Progress != nil {
			options.Progress(result.Bytes, total)
		}
	}
	report()
	for {
		n, readErr := response.Body.Read(buffer)
		if n > 0 {
			watchdog.Reset(stall)
			if options.RefuseHTML && result.Bytes == 0 && strings.HasPrefix(http.DetectContentType(buffer[:n]), "text/html") {
				return result, ErrWebPage
			}
			if options.Limit > 0 && result.Bytes+int64(n) > options.Limit {
				return result, ErrTooLarge
			}
			if _, err := file.Write(buffer[:n]); err != nil {
				return result, writeError(err)
			}
			hasher.Write(buffer[:n])
			result.Bytes += int64(n)
			report()
		}
		if readErr == io.EOF {
			break
		}
		if errors.Is(readErr, io.ErrUnexpectedEOF) {
			return result, incomplete(result.Bytes, total)
		}
		if readErr != nil {
			return result, readErr
		}
	}
	watchdog.Stop()
	if total >= 0 && result.Bytes != total {
		return result, incomplete(result.Bytes, total)
	}
	if err := file.Sync(); err != nil {
		return result, writeError(err)
	}
	if err := file.Close(); err != nil {
		return result, writeError(err)
	}
	result.SHA256 = hex.EncodeToString(hasher.Sum(nil))
	return result, nil
}

func explain(parent, ctx context.Context, err error) error {
	if parent.Err() != nil {
		return parent.Err()
	}
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	var failed *url.Error
	if errors.As(err, &failed) {
		return failed.Err
	}
	return err
}

func incomplete(received, total int64) error {
	if total < 0 {
		return fmt.Errorf("%w: the connection closed after %d bytes", ErrIncomplete, received)
	}
	return fmt.Errorf("%w: received %d of %d bytes", ErrIncomplete, received, total)
}

func checkSpace(dir string, needed int64) error {
	usage, err := disk.Usage(dir)
	if err != nil || needed <= 0 || uint64(needed) <= usage.Free {
		return nil
	}
	return fmt.Errorf("%w: %d MB needed, %d MB free", ErrNoSpace, needed>>20, usage.Free>>20)
}
