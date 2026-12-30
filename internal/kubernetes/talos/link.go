package talos

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	"bootimus/internal/download"
	"bootimus/internal/kubernetes"
	"bootimus/internal/models"
)

const (
	pxeFactory      = "https://pxe.factory.talos.dev"
	platformPrefix  = "metal-"
	secureBootEnd   = "-secureboot"
	scriptTimeout   = 45 * time.Second
	maxScriptLength = 64 << 10
	maxLinkLength   = 8 << 10
)

var (
	schematicPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
	versionPattern   = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$`)

	errNotALink     = errors.New("this is not a PXE link; it should look like https://pxe.factory.talos.dev/pxe/.../v1.15.0/metal-amd64")
	errDiskImage    = errors.New("this link is for a disk image or ISO file; copy the PXE link instead")
	errSecureBoot   = errors.New("Secure Boot images are not supported; choose an image without Secure Boot and paste its PXE link")
	errPlatform     = errors.New("this link is not for bare metal machines; choose the bare metal platform for amd64 or arm64 and paste its PXE link")
	errNotAScript   = errors.New("the factory did not answer with a boot script; check the link")
	errUnknownImage = errors.New("the factory does not know this image or version; check the link")
	errPaidPlan     = errors.New("the factory needs a paid plan for this image")
	errUnreachable  = errors.New("the factory cannot be reached; check the address and the network connection")
	errSlow         = errors.New("the factory took too long to answer; try again")
	errRedirect     = errors.New("the factory redirected to an address that cannot be used")
	errPlainFiles   = errors.New("the boot script loads its files without encryption although the link uses HTTPS")
	errForeignFiles = errors.New("the boot script loads files from another server than the factory in the link")
)

type pxeLink struct {
	base      url.URL
	query     url.Values
	schematic string
	version   string
	arch      string
}

func parseLink(raw string) (*pxeLink, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > maxLinkLength {
		return nil, errNotALink
	}
	address, err := url.Parse(raw)
	if err != nil || address.Host == "" || (address.Scheme != "https" && address.Scheme != "http") {
		return nil, errNotALink
	}
	segments := strings.Split(strings.Trim(address.Path, "/"), "/")
	if len(segments) >= 4 && segments[len(segments)-4] == "image" {
		return nil, errDiskImage
	}
	if len(segments) < 4 || segments[len(segments)-4] != "pxe" {
		return nil, errNotALink
	}
	prefix, parts := segments[:len(segments)-4], segments[len(segments)-3:]
	schematic, version, target := parts[0], parts[1], parts[2]
	if !strings.HasPrefix(version, "v") {
		version = "v" + version
	}
	if !schematicPattern.MatchString(schematic) || !versionPattern.MatchString(version) {
		return nil, errNotALink
	}
	if strings.HasSuffix(target, secureBootEnd) {
		return nil, errSecureBoot
	}
	arch, metal := strings.CutPrefix(target, platformPrefix)
	if !metal || firmwareArchs[arch] == nil {
		return nil, errPlatform
	}
	link := &pxeLink{
		base:      url.URL{Scheme: address.Scheme, Host: strings.ToLower(address.Host), User: address.User},
		query:     address.Query(),
		schematic: schematic,
		version:   version,
		arch:      arch,
	}
	for _, segment := range prefix {
		link.base.Path += "/" + segment
	}
	return link, nil
}

func (link *pxeLink) factory() string {
	base := link.base
	base.User = nil
	return base.String()
}

func (link *pxeLink) address() string {
	address := link.base.JoinPath("pxe", url.PathEscape(link.schematic), url.PathEscape(link.version), platformPrefix+link.arch)
	address.RawQuery = link.query.Encode()
	return address.String()
}

func (link *pxeLink) token() string {
	return link.query.Get("token")
}

func (link *pxeLink) authenticated() bool {
	return link.base.User != nil || link.token() != ""
}

func (p Provider) Address(image *models.NodeImage) string {
	switch {
	case image.Factory != "":
		return image.Factory
	case p.Factory != "":
		return p.Factory
	}
	return pxeFactory
}

func (Provider) DefaultName(image *models.NodeImage) string {
	return fmt.Sprintf("Talos %s (%s)", image.Version, kubernetes.Arch(image))
}

func (p Provider) ReadLink(ctx context.Context, raw string) (*kubernetes.LinkedImage, error) {
	link, err := parseLink(raw)
	if err != nil {
		return nil, err
	}
	return link.read(ctx)
}

func (p Provider) ReadImage(ctx context.Context, image *models.NodeImage) (*kubernetes.LinkedImage, error) {
	if image.Version == "" || image.ImageRef == "" {
		return nil, errors.New("the node image needs a version and schematic ID")
	}
	base, err := url.Parse(p.Address(image))
	if err != nil {
		return nil, errUnreachable
	}
	link := &pxeLink{base: *base, query: url.Values{}, schematic: image.ImageRef, version: image.Version, arch: kubernetes.Arch(image)}
	return link.read(ctx)
}

func (link *pxeLink) read(ctx context.Context) (*kubernetes.LinkedImage, error) {
	script, source, err := link.fetch(ctx)
	if err != nil {
		return nil, err
	}
	kernel, initramfs, args, err := parseScript(script)
	if err != nil {
		return nil, err
	}
	linked := &kubernetes.LinkedImage{
		Image: models.NodeImage{
			Provider:    models.ProviderTalos,
			Version:     link.version,
			ImageRef:    link.schematic,
			Arch:        link.arch,
			Factory:     link.factory(),
			SelfJoining: joinsByItself(args),
			KernelArgs:  args,
		},
		Authenticated: link.authenticated(),
	}
	for _, file := range []struct{ address, name string }{{kernel, kernelFile}, {initramfs, initramfsFile}} {
		address, err := link.asset(source, file.address)
		if err != nil {
			return nil, err
		}
		linked.Assets = append(linked.Assets, kubernetes.Asset{URL: address, Path: file.name})
	}
	return linked, nil
}

func (link *pxeLink) fetch(ctx context.Context) (string, *url.URL, error) {
	ctx, cancel := context.WithTimeout(ctx, scriptTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, link.address(), nil)
	if err != nil {
		return "", nil, errNotALink
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	defer transport.CloseIdleConnections()
	response, err := (&http.Client{Transport: transport, CheckRedirect: download.SafeRedirect}).Do(request)
	if err != nil {
		return "", nil, fetchError(ctx, err)
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return "", nil, kubernetes.ErrLinkRefused
	case http.StatusPaymentRequired:
		return "", nil, errPaidPlan
	case http.StatusNotFound, http.StatusBadRequest:
		return "", nil, errUnknownImage
	default:
		return "", nil, fmt.Errorf("the factory answered with HTTP %d; try again later", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxScriptLength+1))
	if err != nil {
		return "", nil, fetchError(ctx, err)
	}
	if len(body) > maxScriptLength {
		return "", nil, errNotAScript
	}
	return string(body), response.Request.URL, nil
}

func fetchError(ctx context.Context, err error) error {
	var timeout net.Error
	switch {
	case errors.Is(err, download.ErrUnsafeRedirect):
		return errRedirect
	case errors.Is(ctx.Err(), context.DeadlineExceeded), errors.As(err, &timeout) && timeout.Timeout():
		return errSlow
	case ctx.Err() != nil:
		return ctx.Err()
	}
	return errUnreachable
}

func parseScript(script string) (kernel, initramfs, args string, err error) {
	lines := strings.Split(strings.ReplaceAll(script, "\r\n", "\n"), "\n")
	if strings.TrimSpace(lines[0]) != "#!ipxe" {
		return "", "", "", errNotAScript
	}
	for _, line := range lines[1:] {
		command, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
		address, options, _ := strings.Cut(strings.TrimSpace(rest), " ")
		switch command {
		case "kernel":
			if kernel != "" || address == "" {
				return "", "", "", errNotAScript
			}
			kernel, args = address, strings.TrimSpace(options)
		case "initrd":
			if initramfs != "" || address == "" || strings.TrimSpace(options) != "" {
				return "", "", "", errNotAScript
			}
			initramfs = address
		}
	}
	if kernel != "" && strings.HasSuffix(strings.SplitN(kernel, "?", 2)[0], ".uki.efi") {
		return "", "", "", errSecureBoot
	}
	if kernel == "" || initramfs == "" {
		return "", "", "", errNotAScript
	}
	if err := validateArgs(args); err != nil {
		return "", "", "", err
	}
	return kernel, initramfs, args, nil
}

func (link *pxeLink) asset(source *url.URL, raw string) (string, error) {
	if strings.Contains(raw, "${") {
		return "", errNotAScript
	}
	address, err := source.Parse(raw)
	if err != nil {
		return "", errNotAScript
	}
	address.Host = strings.ToLower(address.Host)
	if address.Scheme != "https" && address.Scheme != "http" {
		return "", errNotAScript
	}
	if address.Scheme == "http" && source.Scheme == "https" {
		return "", errPlainFiles
	}
	own := sameServer(address, &link.base)
	if !own && !sameServer(address, source) || path.Clean(address.Path) == "/" {
		return "", errForeignFiles
	}
	if own && (address.Scheme == link.base.Scheme || address.Scheme == "https") {
		if address.User == nil {
			address.User = link.base.User
		}
		query := address.Query()
		if token := link.token(); token != "" && query.Get("token") == "" {
			query.Set("token", token)
			address.RawQuery = query.Encode()
		}
	}
	return address.String(), nil
}

func sameServer(a, b *url.URL) bool {
	return strings.EqualFold(a.Hostname(), b.Hostname()) && (serverPort(a) == serverPort(b) || a.Scheme != b.Scheme)
}

func serverPort(address *url.URL) string {
	if port := address.Port(); port != "" {
		return port
	}
	return map[string]string{"http": "80", "https": "443"}[address.Scheme]
}
