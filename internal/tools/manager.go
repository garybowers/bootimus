package tools

import (
	"archive/zip"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"bootimus/internal/checksums"
	"bootimus/internal/download"
	"bootimus/internal/extractor"
	"bootimus/internal/models"
	"bootimus/internal/pathsafe"
	"bootimus/internal/storage"
)

//go:embed tools-profiles.json
var embeddedTools embed.FS

const RemoteToolsURL = "https://raw.githubusercontent.com/garybowers/bootimus/main/tools-profiles.json"

type ToolDefinition struct {
	Name            string `json:"name"`
	DisplayName     string `json:"display_name"`
	Description     string `json:"description"`
	Version         string `json:"version"`
	DownloadURL     string `json:"download_url"`
	KernelPath      string `json:"kernel_path"`
	InitrdPath      string `json:"initrd_path"`
	BootParams      string `json:"boot_params"`
	BootMethod      string `json:"boot_method,omitempty"`
	ArchiveType     string `json:"archive_type,omitempty"`
	SHA256          string `json:"sha256,omitempty"`
	ChecksumURL     string `json:"checksum_url,omitempty"`
	DownloadURLBIOS string `json:"download_url_bios,omitempty"`
	KernelPathBIOS  string `json:"kernel_path_bios,omitempty"`
}

type toolsManifest struct {
	Version string           `json:"version"`
	Tools   []ToolDefinition `json:"tools"`
}

var BuiltInTools []ToolDefinition

func init() {
	data, err := embeddedTools.ReadFile("tools-profiles.json")
	if err != nil {
		panic(fmt.Sprintf("tools: failed to read embedded tools-profiles.json: %v", err))
	}
	var m toolsManifest
	if err := json.Unmarshal(data, &m); err != nil {
		panic(fmt.Sprintf("tools: failed to parse embedded tools-profiles.json: %v", err))
	}
	BuiltInTools = m.Tools
}

const userAgent = "Bootimus PXE Server"

type DownloadProgress struct {
	Status     string  `json:"status"`
	Percent    float64 `json:"percent"`
	Downloaded int64   `json:"downloaded"`
	Total      int64   `json:"total"`
	Error      string  `json:"error,omitempty"`
}

type Manager struct {
	store              storage.Storage
	dataDir            string
	progressMu         sync.RWMutex
	progress           map[string]DownloadProgress
	DisableRemoteCheck bool
}

func NewManager(store storage.Storage, dataDir string) *Manager {
	return &Manager{store: store, dataDir: dataDir, progress: make(map[string]DownloadProgress)}
}

func (m *Manager) GetProgress(name string) DownloadProgress {
	m.progressMu.RLock()
	defer m.progressMu.RUnlock()
	if p, ok := m.progress[name]; ok {
		return p
	}
	return DownloadProgress{Status: "idle"}
}

func activeStatus(status string) bool {
	return status == "starting" || status == "downloading" || status == "extracting"
}

func (m *Manager) InProgress(name string) bool {
	m.progressMu.RLock()
	defer m.progressMu.RUnlock()
	p, ok := m.progress[name]
	return ok && activeStatus(p.Status)
}

func (m *Manager) beginDownload(name string) error {
	m.progressMu.Lock()
	defer m.progressMu.Unlock()
	if p, ok := m.progress[name]; ok && activeStatus(p.Status) {
		return ErrDownloadInProgress
	}
	m.progress[name] = DownloadProgress{Status: "starting"}
	return nil
}

func (m *Manager) setProgress(name string, p DownloadProgress) {
	m.progressMu.Lock()
	defer m.progressMu.Unlock()
	m.progress[name] = p
}

func (m *Manager) ToolsDir() string {
	return filepath.Join(m.dataDir, "tools")
}

var (
	ErrInvalidName = errors.New("invalid tool name")
	ErrInvalidPath = errors.New("invalid tool file path")
)

func ValidName(name string) bool {
	return pathsafe.Segment(name)
}

func ValidPath(rel string) bool {
	_, ok := pathsafe.Local(rel)
	return ok
}

func (m *Manager) ToolDir(name string) (string, error) {
	if !ValidName(name) {
		return "", fmt.Errorf("%w: %q", ErrInvalidName, name)
	}
	return filepath.Join(m.ToolsDir(), name), nil
}

func (m *Manager) toolFile(name, rel string) (string, error) {
	toolDir, err := m.ToolDir(name)
	if err != nil {
		return "", err
	}
	full, ok := pathsafe.Join(toolDir, rel)
	if !ok {
		return "", fmt.Errorf("%w: %q", ErrInvalidPath, rel)
	}
	return full, nil
}

func (d ToolDefinition) valid() bool {
	if !ValidName(d.Name) {
		return false
	}
	for _, rel := range []string{d.KernelPath, d.InitrdPath, d.KernelPathBIOS} {
		if rel != "" && !ValidPath(rel) {
			return false
		}
	}
	return true
}

func GetDefinition(name string) *ToolDefinition {
	for i := range BuiltInTools {
		if BuiltInTools[i].Name == name {
			return &BuiltInTools[i]
		}
	}
	return nil
}

func (m *Manager) SeedTools() error {
	data, err := embeddedTools.ReadFile("tools-profiles.json")
	if err != nil {
		return fmt.Errorf("failed to read embedded tools manifest: %w", err)
	}

	var mnf toolsManifest
	if err := json.Unmarshal(data, &mnf); err != nil {
		return fmt.Errorf("failed to parse embedded tools manifest: %w", err)
	}

	added, updated := m.applyManifest(mnf)
	if added+updated > 0 {
		log.Printf("Tools: Seeded/updated %d tools (version: %s)", added+updated, mnf.Version)
	} else {
		log.Printf("Tools: %d tools loaded (version: %s)", len(mnf.Tools), mnf.Version)
	}
	return nil
}

func (m *Manager) UpdateFromRemote() (added int, updated int, version string, err error) {
	if m.DisableRemoteCheck {
		return 0, 0, "", fmt.Errorf("remote tool updates are disabled")
	}
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Get(RemoteToolsURL)
	if err != nil {
		return 0, 0, "", fmt.Errorf("failed to fetch remote tools manifest: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return 0, 0, "", fmt.Errorf("remote tools manifest returned HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, 0, "", fmt.Errorf("failed to read response: %w", err)
	}

	var mnf toolsManifest
	if err := json.Unmarshal(body, &mnf); err != nil {
		return 0, 0, "", fmt.Errorf("failed to parse remote tools manifest: %w", err)
	}

	added, updated = m.applyManifest(mnf)
	log.Printf("Tools: Remote update complete (version: %s, added: %d, updated: %d)", mnf.Version, added, updated)
	return added, updated, mnf.Version, nil
}

func (m *Manager) applyManifest(mnf toolsManifest) (added int, updated int) {
	definitions := make([]ToolDefinition, 0, len(mnf.Tools))
	for _, def := range mnf.Tools {
		if !def.valid() {
			log.Printf("Tools: Ignoring %q: its name or file paths are not valid", def.Name)
			continue
		}
		definitions = append(definitions, def)
	}
	BuiltInTools = definitions

	for _, def := range definitions {
		existing, err := m.store.GetBootTool(def.Name)
		if err != nil {
			tool := &models.BootTool{
				Name:        def.Name,
				DisplayName: def.DisplayName,
				Description: def.Description,
				Version:     def.Version,
				DownloadURL: def.DownloadURL,
				KernelPath:  def.KernelPath,
				InitrdPath:  def.InitrdPath,
				BootParams:  def.BootParams,
				BootMethod:  def.BootMethod,
				ArchiveType: def.ArchiveType,
				Downloaded:  m.IsDownloaded(def.Name),
			}
			if err := m.store.SaveBootTool(tool); err != nil {
				log.Printf("Tools: Failed to seed %s: %v", def.Name, err)
				continue
			}
			added++
			continue
		}

		if existing.Custom {
			continue
		}

		existing.DisplayName = def.DisplayName
		existing.Description = def.Description
		existing.Version = def.Version
		existing.DownloadURL = def.DownloadURL
		existing.KernelPath = def.KernelPath
		existing.InitrdPath = def.InitrdPath
		existing.BootParams = def.BootParams
		existing.BootMethod = def.BootMethod
		existing.ArchiveType = def.ArchiveType
		existing.Downloaded = m.IsDownloaded(def.Name)
		if err := m.store.SaveBootTool(existing); err != nil {
			log.Printf("Tools: Failed to update %s: %v", def.Name, err)
			continue
		}
		updated++
	}
	return added, updated
}

func (m *Manager) IsDownloaded(name string) bool {
	var kernelPath, initrdPath string

	if def := GetDefinition(name); def != nil {
		kernelPath = def.KernelPath
		initrdPath = def.InitrdPath
	} else if tool, err := m.store.GetBootTool(name); err == nil && tool.Custom {
		kernelPath = tool.KernelPath
		initrdPath = tool.InitrdPath
	} else {
		return false
	}

	if kernelPath == "" {
		return false
	}
	for _, rel := range []string{kernelPath, initrdPath} {
		if rel == "" {
			continue
		}
		full, err := m.toolFile(name, rel)
		if err != nil {
			return false
		}
		if _, err := os.Stat(full); err != nil {
			return false
		}
	}
	return true
}

var ErrDownloadInProgress = errors.New("download already in progress")

type Report func(status string, done, total int64)

func (m *Manager) Download(ctx context.Context, name string, report Report) error {
	if _, err := m.ToolDir(name); err != nil {
		return err
	}
	if err := m.beginDownload(name); err != nil {
		return err
	}
	track := func(status string, done, total int64) {
		progress := DownloadProgress{Status: status, Downloaded: done, Total: total}
		if total > 0 {
			progress.Percent = float64(done) / float64(total) * 100
		}
		if status == "extracting" {
			progress.Percent = 100
		}
		m.setProgress(name, progress)
		if report != nil {
			report(status, done, total)
		}
	}
	written, err := m.download(ctx, name, track)
	if ctx.Err() != nil && err != nil {
		m.setProgress(name, DownloadProgress{Status: "error", Error: "the download was cancelled"})
		return ctx.Err()
	}
	if err != nil {
		m.setProgress(name, DownloadProgress{Status: "error", Error: err.Error()})
		return err
	}
	m.setProgress(name, DownloadProgress{Status: "done", Percent: 100, Downloaded: written, Total: written})
	return nil
}

func (m *Manager) download(ctx context.Context, name string, report Report) (int64, error) {
	tool, err := m.store.GetBootTool(name)
	if err != nil {
		return 0, fmt.Errorf("tool not found in database: %w", err)
	}

	var displayName, downloadURL, kernelPath, archiveType string
	var downloadURLBIOS, kernelPathBIOS string

	if def := GetDefinition(name); def != nil {
		displayName = def.DisplayName
		downloadURL = tool.DownloadURL
		if downloadURL == "" {
			downloadURL = def.DownloadURL
		}
		kernelPath = def.KernelPath
		archiveType = def.ArchiveType
		downloadURLBIOS = def.DownloadURLBIOS
		kernelPathBIOS = def.KernelPathBIOS
	} else if tool.Custom {
		displayName = tool.DisplayName
		downloadURL = tool.DownloadURL
		kernelPath = tool.KernelPath
		archiveType = tool.ArchiveType
		downloadURLBIOS = tool.DownloadURLBIOS
		kernelPathBIOS = tool.KernelPathBIOS
	} else {
		return 0, fmt.Errorf("unknown tool: %s", name)
	}

	if downloadURL == "" {
		return 0, fmt.Errorf("no download URL configured for %s", name)
	}

	toolDir, err := m.ToolDir(name)
	if err != nil {
		return 0, err
	}
	destName := kernelPath
	if destName == "" {
		destName = filepath.Base(downloadURL)
	}
	if archiveType == "bin" {
		if _, err := m.toolFile(name, destName); err != nil {
			return 0, err
		}
	}
	biosDest := ""
	if downloadURLBIOS != "" && kernelPathBIOS != "" {
		if biosDest, err = m.toolFile(name, kernelPathBIOS); err != nil {
			return 0, err
		}
	}
	if err := os.MkdirAll(toolDir, 0755); err != nil {
		return 0, fmt.Errorf("failed to create tool directory: %w", err)
	}

	expected, err := expectedChecksum(ctx, name, downloadURL)
	if err != nil {
		return 0, err
	}
	log.Printf("Tools: Downloading %s from %s", displayName, downloadURL)
	workFile := download.WorkFile(m.ToolsDir())
	defer os.Remove(workFile)
	result, err := download.ToFile(ctx, downloadURL, workFile, download.Options{
		UserAgent: userAgent,
		Redirect:  download.SafeRedirect,
		Progress:  func(done, total int64) { report("downloading", done, total) },
	})
	if err != nil {
		return 0, fmt.Errorf("download failed: %w", err)
	}
	if expected != "" && result.SHA256 != expected {
		return 0, fmt.Errorf("SHA-256 mismatch: expected %s but the download hashed to %s", expected, result.SHA256)
	}
	if expected == "" {
		log.Printf("Tools: No published checksum is known for %s; it was not verified", displayName)
	}
	log.Printf("Tools: Downloaded %s (%d bytes)", displayName, result.Bytes)
	report("extracting", result.Bytes, result.Bytes)

	switch archiveType {
	case "zip", "":
		if err := extractZip(ctx, workFile, toolDir); err != nil {
			return 0, fmt.Errorf("zip extraction failed: %w", err)
		}
	case "bin":
		destPath, err := m.toolFile(name, destName)
		if err != nil {
			return 0, err
		}
		if err := replaceFile(workFile, destPath); err != nil {
			return 0, fmt.Errorf("failed to save binary: %w", err)
		}
	case "iso":
		if err := extractor.ExtractTree(ctx, workFile, toolDir); err != nil {
			return 0, fmt.Errorf("iso extraction failed: %w", err)
		}
		os.Remove(filepath.Join(toolDir, name+".iso"))
	default:
		return 0, fmt.Errorf("unknown archive type: %s", archiveType)
	}

	if biosDest != "" {
		log.Printf("Tools: Downloading BIOS variant for %s from %s", displayName, downloadURLBIOS)
		if err := m.fetchToFile(ctx, downloadURLBIOS, biosDest); err != nil {
			return 0, fmt.Errorf("failed to download BIOS variant: %w", err)
		}
	}

	tool, err = m.store.GetBootTool(name)
	if err != nil {
		return 0, err
	}
	tool.Downloaded = true
	tool.DownloadedURL = downloadURL
	tool.UpdateAvailable = false
	tool.UpdateURL = ""
	if err := m.store.SaveBootTool(tool); err != nil {
		return 0, err
	}

	log.Printf("Tools: %s ready at %s", displayName, toolDir)
	return result.Bytes, nil
}

func expectedChecksum(ctx context.Context, name, address string) (string, error) {
	def := GetDefinition(name)
	if def == nil || def.DownloadURL != address {
		return "", nil
	}
	if def.SHA256 != "" {
		return checksums.NormaliseSHA256(def.SHA256)
	}
	if def.ChecksumURL == "" {
		return "", nil
	}
	parsed, err := url.Parse(address)
	if err != nil {
		return "", err
	}
	sum, err := checksums.FetchChecksum(ctx, def.ChecksumURL, path.Base(parsed.Path))
	if err != nil {
		return "", fmt.Errorf("the checksum could not be fetched: %w", err)
	}
	return sum, nil
}

func (m *Manager) fetchToFile(ctx context.Context, address, destPath string) error {
	workFile := download.WorkFile(m.ToolsDir())
	defer os.Remove(workFile)
	if _, err := download.ToFile(ctx, address, workFile, download.Options{UserAgent: userAgent, Redirect: download.SafeRedirect}); err != nil {
		return err
	}
	return replaceFile(workFile, destPath)
}

func replaceFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}
	return os.Rename(src, dst)
}

func (m *Manager) Delete(name string) error {
	toolDir, err := m.ToolDir(name)
	if err != nil {
		return err
	}
	tool, err := m.store.GetBootTool(name)
	if err != nil {
		return err
	}
	if err := os.RemoveAll(toolDir); err != nil {
		return err
	}
	tool.Downloaded = false
	tool.Enabled = false
	return m.store.SaveBootTool(tool)
}

func (m *Manager) GetEnabledTools(serverURL string) []EnabledTool {
	tools, err := m.store.ListBootTools()
	if err != nil {
		return nil
	}

	var result []EnabledTool
	for _, tool := range tools {
		if !tool.Enabled || !tool.Downloaded {
			continue
		}

		var kp, ip, bp, bm, kpBIOS string

		if def := GetDefinition(tool.Name); def != nil {
			kp = def.KernelPath
			ip = def.InitrdPath
			bp = def.BootParams
			bm = def.BootMethod
			kpBIOS = def.KernelPathBIOS
		} else if tool.Custom {
			kp = tool.KernelPath
			ip = tool.InitrdPath
			bp = tool.BootParams
			bm = tool.BootMethod
			kpBIOS = tool.KernelPathBIOS
		} else {
			continue
		}

		if kp == "" || !ValidName(tool.Name) {
			continue
		}

		params := strings.ReplaceAll(bp, "{{HTTP_URL}}", serverURL)
		if bm == "" {
			bm = "kernel"
		}
		et := EnabledTool{
			Name:        tool.Name,
			DisplayName: tool.DisplayName,
			KernelURL:   fmt.Sprintf("%s/tools/%s/%s", serverURL, tool.Name, kp),
			BootParams:  params,
			BootMethod:  bm,
		}
		if ip != "" {
			et.InitrdURL = fmt.Sprintf("%s/tools/%s/%s", serverURL, tool.Name, ip)
		}
		if kpBIOS != "" {
			et.KernelURLBIOS = fmt.Sprintf("%s/tools/%s/%s", serverURL, tool.Name, kpBIOS)
		}
		result = append(result, et)
	}
	return result
}

type EnabledTool struct {
	Name          string
	DisplayName   string
	KernelURL     string
	KernelURLBIOS string
	InitrdURL     string
	BootParams    string
	BootMethod    string
}

const unpackedLimit = 32 << 30

func extractZip(ctx context.Context, zipPath, destDir string) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer r.Close()

	allowance := int64(unpackedLimit)
	for _, f := range r.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		target := filepath.Join(destDir, f.Name)

		if !strings.HasPrefix(filepath.Clean(target), filepath.Clean(destDir)+string(os.PathSeparator)) {
			continue
		}

		if f.FileInfo().IsDir() {
			os.MkdirAll(target, 0755)
			continue
		}

		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}

		if !f.Mode().IsRegular() {
			continue
		}
		outFile, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, f.Mode().Perm())
		if err != nil {
			return err
		}

		rc, err := f.Open()
		if err != nil {
			outFile.Close()
			return err
		}

		written, err := io.Copy(outFile, io.LimitReader(rc, allowance+1))
		rc.Close()
		outFile.Close()
		if err != nil {
			return err
		}
		if allowance -= written; allowance < 0 {
			return errors.New("the archive is larger than allowed once unpacked")
		}
	}
	return nil
}
