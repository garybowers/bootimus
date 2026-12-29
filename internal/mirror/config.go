package mirror

import (
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"

	"bootimus/internal/models"

	"github.com/robfig/cron/v3"
)

const (
	FormatPacman = "pacman"
	FormatAPT    = "apt"
	FormatRPM    = "rpm"

	DefaultPacmanLayout = "{repo}/os/{arch}"
	DefaultParallel     = 6
	DefaultMinFreeGB    = 20
	MaxParallel         = 32

	rootPath = "."
)

var Formats = []string{FormatPacman, FormatAPT, FormatRPM}

var DefaultChannels = []string{"testing", "stable"}

var (
	namePattern   = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)
	tokenPattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+~-]*$`)
	repoPattern   = regexp.MustCompile(`^[A-Za-z0-9{][A-Za-z0-9._+~{}-]*(/[A-Za-z0-9{][A-Za-z0-9._+~{}-]*)*/?$`)
	placeholderRE = regexp.MustCompile(`\{[^}]*\}`)
)

func ValidName(name string) bool {
	return namePattern.MatchString(name) && !strings.Contains(name, "..")
}

func Normalise(m *models.PackageMirror) {
	m.Name = strings.TrimSpace(m.Name)
	if m.Location = strings.TrimSpace(m.Location); m.Location == "" {
		m.Location = DefaultLocation
	}
	m.Format = strings.ToLower(strings.TrimSpace(m.Format))
	m.Layout = trimPath(m.Layout)
	m.Schedule = strings.TrimSpace(m.Schedule)
	m.Keyring = strings.TrimSpace(m.Keyring)
	m.KeyringPackage = strings.TrimSpace(m.KeyringPackage)
	m.ClientKey = strings.TrimSpace(m.ClientKey)
	m.Archive = strings.TrimSpace(m.Archive)
	m.KeyURLs = cleanList(m.KeyURLs, nil)
	m.TrustedKeys = cleanList(m.TrustedKeys, func(s string) string { return strings.ToUpper(strings.ReplaceAll(s, " ", "")) })
	m.Upstreams = cleanList(m.Upstreams, func(s string) string { return strings.TrimRight(s, "/") })
	m.Repositories = cleanList(m.Repositories, func(s string) string {
		if m.Format != FormatAPT {
			return trimPath(s)
		}
		if trimmed := strings.TrimLeft(s, "/"); trimmed != "" && trimmed != "." {
			return trimmed
		}
		return "./"
	})
	m.Components = cleanList(m.Components, nil)
	m.Architectures = cleanList(m.Architectures, nil)
	if m.Format == FormatPacman && m.Layout == "" {
		m.Layout = DefaultPacmanLayout
	}
	if m.Format != FormatPacman {
		m.Layout = ""
	}
	if m.Format != FormatAPT {
		m.Components = models.StringSlice{}
	}
	if m.Parallel == 0 {
		m.Parallel = DefaultParallel
	}
}

func trimPath(s string) string {
	s = strings.TrimSpace(s)
	if trimmed := strings.Trim(s, "/"); trimmed != "" || s == "" {
		return trimmed
	}
	return rootPath
}

func cleanList(in models.StringSlice, transform func(string) string) models.StringSlice {
	out := models.StringSlice{}
	for _, item := range in {
		item = strings.TrimSpace(item)
		if transform != nil {
			item = transform(item)
		}
		if item != "" && !slices.Contains(out, item) {
			out = append(out, item)
		}
	}
	return out
}

func Validate(m *models.PackageMirror) error {
	if !ValidName(m.Name) {
		return fmt.Errorf("name must be 1 to 63 lowercase letters, digits, dots, dashes or underscores, starting with a letter or digit")
	}
	if !slices.Contains(Formats, m.Format) {
		return fmt.Errorf("format must be one of %s", strings.Join(Formats, ", "))
	}
	if len(m.Upstreams) == 0 {
		return fmt.Errorf("at least one upstream URL is required")
	}
	for _, upstream := range m.Upstreams {
		if !validURL(upstream) || strings.Contains(upstream, "?") {
			return fmt.Errorf("upstream %q must be an http or https URL without a user name or query", upstream)
		}
	}
	if len(m.Repositories) == 0 {
		return fmt.Errorf("at least one repository is required")
	}
	if len(m.Architectures) == 0 {
		return fmt.Errorf("at least one architecture is required")
	}
	for _, arch := range m.Architectures {
		if !tokenPattern.MatchString(arch) {
			return fmt.Errorf("invalid architecture %q", arch)
		}
	}
	for _, component := range m.Components {
		if !tokenPattern.MatchString(component) {
			return fmt.Errorf("invalid component %q", component)
		}
	}
	for _, repo := range m.Repositories {
		if err := validateRepository(m, repo); err != nil {
			return err
		}
	}
	if m.Format == FormatPacman {
		if err := validateTemplate(m.Layout, "layout", "{repo}", "{arch}"); err != nil {
			return err
		}
		if len(m.Repositories) > 1 && !strings.Contains(m.Layout, "{repo}") {
			return fmt.Errorf("layout must contain {repo} when there is more than one repository")
		}
		if len(m.Architectures) > 1 && !strings.Contains(m.Layout, "{arch}") {
			return fmt.Errorf("layout must contain {arch} when there is more than one architecture")
		}
	}
	if m.Parallel < 1 || m.Parallel > MaxParallel {
		return fmt.Errorf("parallel downloads must be between 1 and %d", MaxParallel)
	}
	if m.BandwidthMbps < 0 || m.KeepSnapshots < 0 || m.MinFreeGB < 0 {
		return fmt.Errorf("bandwidth, snapshots to keep and minimum free space cannot be negative")
	}
	if m.Schedule != "" {
		if _, err := cron.ParseStandard(m.Schedule); err != nil {
			return fmt.Errorf("invalid schedule: %w", err)
		}
	}
	if strings.ContainsAny(m.ClientKey, " \t\r\n") {
		return fmt.Errorf("the client key must be a single path or URL")
	}
	if err := validateArchive(m); err != nil {
		return err
	}
	return validateKeys(m)
}

func validateKeys(m *models.PackageMirror) error {
	if m.Keyring != "" {
		if _, err := parseKeyring([]byte(m.Keyring)); err != nil {
			return fmt.Errorf("invalid signing key: %w", err)
		}
	}
	for _, fingerprint := range m.TrustedKeys {
		if _, err := normaliseFingerprint(fingerprint); err != nil {
			return err
		}
	}
	for _, address := range m.KeyURLs {
		if !validURL(address) {
			return fmt.Errorf("signing key address %q must be an http or https URL", address)
		}
	}
	if len(m.KeyURLs) > 0 && len(m.TrustedKeys) == 0 {
		return fmt.Errorf("signing keys fetched from a URL need their full fingerprints as trusted keys")
	}
	if m.KeyringPackage != "" {
		if m.Format != FormatPacman {
			return fmt.Errorf("a keyring package only works with the %s format", FormatPacman)
		}
		if !tokenPattern.MatchString(m.KeyringPackage) {
			return fmt.Errorf("invalid keyring package %q", m.KeyringPackage)
		}
		if len(m.TrustedKeys) == 0 {
			return fmt.Errorf("a keyring package needs the distribution's master key fingerprints as trusted keys")
		}
	}
	if m.VerifySignatures && m.Keyring == "" && len(m.KeyURLs) == 0 && m.KeyringPackage == "" {
		return fmt.Errorf("checking signatures needs a signing key, a key URL or a keyring package")
	}
	return nil
}

func validURL(address string) bool {
	u, err := url.Parse(address)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && u.User == nil && u.Fragment == ""
}

func validateRepository(m *models.PackageMirror, repo string) error {
	switch m.Format {
	case FormatPacman:
		if !tokenPattern.MatchString(repo) {
			return fmt.Errorf("invalid repository %q", repo)
		}
	case FormatAPT:
		if repo == "./" {
			return nil
		}
		if !repoPattern.MatchString(repo) || placeholderRE.MatchString(repo) || !localPath(strings.TrimSuffix(repo, "/")) {
			return fmt.Errorf("invalid suite %q", repo)
		}
		if !strings.HasSuffix(repo, "/") && len(m.Components) == 0 {
			return fmt.Errorf("suite %q needs at least one component, or a trailing slash if the repository has no components", repo)
		}
	case FormatRPM:
		if err := validateTemplate(repo, "repository path", "{arch}"); err != nil {
			return err
		}
	}
	return nil
}

func validateTemplate(value, what string, allowed ...string) error {
	if value == rootPath {
		return nil
	}
	if !repoPattern.MatchString(value) || !localPath(value) {
		return fmt.Errorf("invalid %s %q", what, value)
	}
	for _, placeholder := range placeholderRE.FindAllString(value, -1) {
		if !slices.Contains(allowed, placeholder) {
			return fmt.Errorf("%s %q has unknown placeholder %s", what, value, placeholder)
		}
	}
	if strings.ContainsAny(placeholderRE.ReplaceAllString(value, ""), "{}") {
		return fmt.Errorf("invalid %s %q", what, value)
	}
	return nil
}

func localPath(p string) bool {
	if p == "" || strings.ContainsAny(p, "\\\x00\n\r") || strings.HasPrefix(p, "/") {
		return false
	}
	clean := path.Clean(p)
	return clean == p && clean != "." && clean != ".." && !strings.HasPrefix(clean, "../")
}

func Warnings(m *models.PackageMirror) []string {
	warnings := []string{}
	if !m.VerifySignatures {
		for _, upstream := range m.Upstreams {
			if strings.HasPrefix(upstream, "http://") {
				warnings = append(warnings, fmt.Sprintf("%s uses plain HTTP and nothing checks its index signatures, so a tampered index would not be noticed while syncing", upstream))
			}
		}
	}
	return warnings
}

func inDir(dir, name string) string {
	if dir == rootPath {
		return name
	}
	return dir + "/" + name
}

func expand(template, repo, arch string) string {
	return strings.NewReplacer("{repo}", repo, "{arch}", arch).Replace(template)
}
