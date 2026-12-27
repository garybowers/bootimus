package sysstats

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"bootimus/internal/patience"

	"github.com/shirou/gopsutil/v3/cpu"
	"github.com/shirou/gopsutil/v3/disk"
	"github.com/shirou/gopsutil/v3/host"
	"github.com/shirou/gopsutil/v3/mem"
)

type Stats struct {
	CPU       CPUStats    `json:"cpu"`
	Memory    MemoryStats `json:"memory"`
	Disk      []DiskStats `json:"disk"`
	Host      HostInfo    `json:"host"`
	Timestamp time.Time   `json:"timestamp"`
	Uptime    string      `json:"uptime"`
}

type CPUStats struct {
	UsagePercent float64 `json:"usage_percent"`
	Cores        int     `json:"cores"`
}

type MemoryStats struct {
	Total       uint64  `json:"total"`
	Used        uint64  `json:"used"`
	Free        uint64  `json:"free"`
	UsedPercent float64 `json:"used_percent"`
}

type DiskStats struct {
	Path        string  `json:"path"`
	Total       uint64  `json:"total"`
	Used        uint64  `json:"used"`
	Free        uint64  `json:"free"`
	UsedPercent float64 `json:"used_percent"`
}

type HostInfo struct {
	OS              string `json:"os"`
	Platform        string `json:"platform"`
	PlatformVersion string `json:"platform_version"`
	Architecture    string `json:"architecture"`
}

var startTime = time.Now()

func GetStats(paths []string) (*Stats, error) {
	stats := &Stats{
		Timestamp: time.Now(),
		Uptime:    formatUptime(time.Since(startTime)),
	}

	hostInfo, err := host.Info()
	if err == nil {
		stats.Host = HostInfo{
			OS:              hostInfo.OS,
			Platform:        hostInfo.Platform,
			PlatformVersion: hostInfo.PlatformVersion,
			Architecture:    hostInfo.KernelArch,
		}
	} else {
		stats.Host = HostInfo{
			OS:           runtime.GOOS,
			Architecture: runtime.GOARCH,
		}
	}

	cpuPercent, err := cpu.Percent(time.Second, false)
	if err == nil && len(cpuPercent) > 0 {
		stats.CPU.UsagePercent = cpuPercent[0]
	}
	stats.CPU.Cores = runtime.NumCPU()

	vmStat, err := mem.VirtualMemory()
	if err == nil {
		stats.Memory.Total = vmStat.Total
		stats.Memory.Used = vmStat.Used
		stats.Memory.Free = vmStat.Available
		stats.Memory.UsedPercent = vmStat.UsedPercent
	}

	for _, path := range paths {
		diskStat, err := getDiskStats(path)
		if err == nil {
			stats.Disk = append(stats.Disk, diskStat)
		}
	}

	return stats, nil
}

func getDiskStats(path string) (DiskStats, error) {
	usage, err := patience.Try("stats:"+path, patience.Limit, func() (*disk.UsageStat, error) { return disk.Usage(path) })
	if err != nil {
		return DiskStats{}, err
	}

	return DiskStats{
		Path:        path,
		Total:       usage.Total,
		Used:        usage.Used,
		Free:        usage.Free,
		UsedPercent: usage.UsedPercent,
	}, nil
}

func formatUptime(d time.Duration) string {
	days := int(d.Hours() / 24)
	hours := int(d.Hours()) % 24
	minutes := int(d.Minutes()) % 60
	seconds := int(d.Seconds()) % 60

	if days > 0 {
		return fmt.Sprintf("%dd %dh %dm %ds", days, hours, minutes, seconds)
	} else if hours > 0 {
		return fmt.Sprintf("%dh %dm %ds", hours, minutes, seconds)
	} else if minutes > 0 {
		return fmt.Sprintf("%dm %ds", minutes, seconds)
	}
	return fmt.Sprintf("%ds", seconds)
}

func FormatBytes(bytes uint64) string {
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%d B", bytes)
	}
	div, exp := uint64(unit), 0
	for n := bytes / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(bytes)/float64(div), "KMGTPE"[exp])
}

func GetMonitoredPaths(dataDir string, others ...string) []string {
	paths := []string{"/"}

	for _, dir := range append([]string{dataDir}, others...) {
		if dir == "" {
			continue
		}
		if _, err := os.Stat(dir); err != nil {
			continue
		}
		if dir != dataDir && dataDir != "" && isInside(dataDir, dir) {
			continue
		}
		if !slices.Contains(paths, dir) {
			paths = append(paths, dir)
		}
	}

	return paths
}

func isInside(parent, child string) bool {
	parentAbs, errParent := filepath.Abs(parent)
	childAbs, errChild := filepath.Abs(child)
	if errParent != nil || errChild != nil {
		return false
	}
	rel, err := filepath.Rel(parentAbs, childAbs)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
