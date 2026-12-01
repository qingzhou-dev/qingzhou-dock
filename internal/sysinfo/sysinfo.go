package sysinfo

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/mem"
	gnet "github.com/shirou/gopsutil/v4/net"
)

// DiskStat represents capacity usage for a data directory or mounted media storage path.
type DiskStat struct {
	Name        string  `json:"name"`
	Path        string  `json:"path"`
	TotalBytes  uint64  `json:"total_bytes"`
	UsedBytes   uint64  `json:"used_bytes"`
	FreeBytes   uint64  `json:"free_bytes"`
	UsedPercent float64 `json:"used_percent"`
}

// SystemStats summarizes host hardware, runtime process, and storage usage.
type SystemStats struct {
	Hostname         string     `json:"hostname"`
	OS               string     `json:"os"`
	Arch             string     `json:"arch"`
	Platform         string     `json:"platform"`
	UptimeSec        uint64     `json:"uptime_sec"`
	ProcessUptimeSec int64      `json:"process_uptime_sec"`
	CPUModel         string     `json:"cpu_model"`
	CPUCores         int        `json:"cpu_cores"`
	CPUPercent       float64    `json:"cpu_percent"`
	MemTotal         uint64     `json:"mem_total"`
	MemUsed          uint64     `json:"mem_used"`
	MemAvailable     uint64     `json:"mem_available"`
	MemPercent       float64    `json:"mem_percent"`
	GoAllocBytes     uint64     `json:"go_alloc_bytes"`
	Goroutines       int        `json:"goroutines"`
	NetRxBytes       uint64     `json:"net_rx_bytes"`
	NetTxBytes       uint64     `json:"net_tx_bytes"`
	NetRxBps         float64    `json:"net_rx_bps"`
	NetTxBps         float64    `json:"net_tx_bps"`
	Disks            []DiskStat `json:"disks"`
}

// MountPath names a storage directory to include in disk reporting.
type MountPath struct {
	Name string
	Path string
}

// Collector samples host CPU, memory, and disk statistics without blocking HTTP requests.
type Collector struct {
	startedAt   time.Time
	mu          sync.Mutex
	lastCPU     float64
	lastCheck   time.Time
	lastNetTime time.Time
	lastRxBytes uint64
	lastTxBytes uint64
	lastRxBps   float64
	lastTxBps   float64
	hasNetPrev  bool
	cpuModel    string
	cpuCores    int
}

// NewCollector initializes a Collector and primes initial CPU counters.
func NewCollector() *Collector {
	c := &Collector{
		startedAt: time.Now(),
		cpuCores:  runtime.NumCPU(),
	}
	if infos, err := cpu.Info(); err == nil && len(infos) > 0 {
		c.cpuModel = infos[0].ModelName
	}
	// Prime gopsutil's internal delta counter.
	_, _ = cpu.Percent(0, false)
	return c
}

// Collect gathers live host and process statistics along with disk usage for mountPaths.
func (c *Collector) Collect(ctx context.Context, mountPaths []MountPath) SystemStats {
	stats := SystemStats{
		OS:               runtime.GOOS,
		Arch:             runtime.GOARCH,
		CPUCores:         c.cpuCores,
		CPUModel:         c.cpuModel,
		ProcessUptimeSec: int64(time.Since(c.startedAt).Seconds()),
		Goroutines:       runtime.NumGoroutine(),
		Disks:            []DiskStat{},
	}

	if hn, err := os.Hostname(); err == nil {
		stats.Hostname = hn
	}
	if hi, err := host.InfoWithContext(ctx); err == nil {
		if hi.Hostname != "" {
			stats.Hostname = hi.Hostname
		}
		stats.Platform = hi.Platform
		if hi.PlatformVersion != "" {
			stats.Platform += " " + hi.PlatformVersion
		}
		stats.UptimeSec = hi.Uptime
	}

	stats.CPUPercent = c.sampleCPU(ctx)

	if vm, err := mem.VirtualMemoryWithContext(ctx); err == nil {
		stats.MemTotal = vm.Total
		stats.MemUsed = vm.Used
		stats.MemAvailable = vm.Available
		stats.MemPercent = vm.UsedPercent
	}

	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	stats.GoAllocBytes = ms.Alloc

	stats.NetRxBytes, stats.NetTxBytes, stats.NetRxBps, stats.NetTxBps = c.sampleNet(ctx)

	seenPaths := make(map[string]bool)
	for _, mp := range mountPaths {
		if mp.Path == "" {
			continue
		}
		abs, err := filepath.Abs(mp.Path)
		if err != nil {
			continue
		}
		if seenPaths[abs] {
			continue
		}
		seenPaths[abs] = true
		if du, err := disk.UsageWithContext(ctx, abs); err == nil && du.Total > 0 {
			stats.Disks = append(stats.Disks, DiskStat{
				Name:        mp.Name,
				Path:        abs,
				TotalBytes:  du.Total,
				UsedBytes:   du.Used,
				FreeBytes:   du.Free,
				UsedPercent: du.UsedPercent,
			})
		}
	}

	return stats
}

func (c *Collector) sampleCPU(ctx context.Context) float64 {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.lastCheck.IsZero() && time.Since(c.lastCheck) < 1500*time.Millisecond {
		return c.lastCPU
	}
	if pcts, err := cpu.PercentWithContext(ctx, 0, false); err == nil && len(pcts) > 0 {
		c.lastCPU = pcts[0]
		c.lastCheck = time.Now()
	}
	return c.lastCPU
}

func isLoopbackNIC(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "lo" || strings.HasPrefix(lower, "lo") {
		return len(lower) == 2 || (lower[2] >= '0' && lower[2] <= '9')
	}
	return false
}

func (c *Collector) sampleNet(ctx context.Context) (uint64, uint64, float64, float64) {
	counters, err := gnet.IOCountersWithContext(ctx, true)
	if err != nil {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.lastRxBytes, c.lastTxBytes, c.lastRxBps, c.lastTxBps
	}

	var rx, tx uint64
	for _, nic := range counters {
		if isLoopbackNIC(nic.Name) {
			continue
		}
		rx += nic.BytesRecv
		tx += nic.BytesSent
	}

	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.hasNetPrev {
		c.hasNetPrev = true
		c.lastNetTime = now
		c.lastRxBytes = rx
		c.lastTxBytes = tx
		return rx, tx, 0, 0
	}

	elapsed := now.Sub(c.lastNetTime).Seconds()
	if elapsed < 1.5 {
		return rx, tx, c.lastRxBps, c.lastTxBps
	}

	if rx >= c.lastRxBytes {
		c.lastRxBps = float64(rx-c.lastRxBytes) / elapsed
	} else {
		c.lastRxBps = 0
	}
	if tx >= c.lastTxBytes {
		c.lastTxBps = float64(tx-c.lastTxBytes) / elapsed
	} else {
		c.lastTxBps = 0
	}
	c.lastRxBytes = rx
	c.lastTxBytes = tx
	c.lastNetTime = now
	return rx, tx, c.lastRxBps, c.lastTxBps
}
