package widgets

import (
	"context"
	"math"
	"runtime"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/mem"
)

// SysStats holds host telemetry collected purely in Go via gopsutil.
type SysStats struct {
	Hostname    string  `json:"hostname"`
	OS          string  `json:"os"`
	UptimeSec   uint64  `json:"uptime_sec"`
	CPUPercent  float64 `json:"cpu_percent"`
	RAMPercent  float64 `json:"ram_percent"`
	RAMUsedMB   uint64  `json:"ram_used_mb"`
	RAMTotalMB  uint64  `json:"ram_total_mb"`
	DiskPercent float64 `json:"disk_percent"`
}

// CollectSysStats samples CPU, memory, root disk, and uptime cleanly.
func CollectSysStats(ctx context.Context) (SysStats, error) {
	var out SysStats
	if hi, err := host.InfoWithContext(ctx); err == nil {
		out.Hostname = hi.Hostname
		out.OS = hi.OS
		out.UptimeSec = hi.Uptime
	}
	if pcts, err := cpu.PercentWithContext(ctx, 150*time.Millisecond, false); err == nil && len(pcts) > 0 {
		out.CPUPercent = math.Round(pcts[0]*10) / 10
	}
	if vm, err := mem.VirtualMemoryWithContext(ctx); err == nil {
		out.RAMPercent = math.Round(vm.UsedPercent*10) / 10
		out.RAMUsedMB = vm.Used / (1024 * 1024)
		out.RAMTotalMB = vm.Total / (1024 * 1024)
	}
	diskPath := "/"
	if runtime.GOOS == "windows" {
		diskPath = "C:\\"
	}
	if du, err := disk.UsageWithContext(ctx, diskPath); err == nil {
		out.DiskPercent = math.Round(du.UsedPercent*10) / 10
	}
	return out, nil
}
