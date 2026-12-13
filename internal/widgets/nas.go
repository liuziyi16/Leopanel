package widgets

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// nasStatusData: pointers are null when the source is unreadable
// (e.g. temperature inside a container without thermal zones).
type nasStatusData struct {
	CPUPercent     *float64  `json:"cpuPercent"`
	LoadAvg        []float64 `json:"loadAvg"`
	MemTotalBytes  uint64    `json:"memTotalBytes"`
	MemUsedBytes   uint64    `json:"memUsedBytes"`
	MemPercent     *float64  `json:"memPercent"`
	DiskPath       string    `json:"diskPath"`
	DiskTotalBytes uint64    `json:"diskTotalBytes"`
	DiskUsedBytes  uint64    `json:"diskUsedBytes"`
	DiskPercent    *float64  `json:"diskPercent"`
	UptimeSec      float64   `json:"uptimeSec"`
	TempC          *float64  `json:"tempC"`
	Note           string    `json:"note"`
}

func nasStatusWidget() *Widget {
	return &Widget{
		ID:          "nas-status",
		Name:        "NAS 状态",
		Description: "CPU / 内存 / 磁盘 / 运行时间。容器内 /proc 口径：CPU 与内存为宿主机内核数据，磁盘为数据目录所在文件系统。",
		RefreshSec:  10,
		DefaultSize: "2x1",
		ParamsSchema: []ParamSchema{
			{Key: "diskPath", Label: "磁盘路径（留空=数据目录）", Type: "text", Default: ""},
		},
		Fetch: fetchNASStatus,
	}
}

func fetchNASStatus(ctx context.Context, deps *Deps, params map[string]any) (any, error) {
	procRoot := deps.ProcRoot
	if procRoot == "" {
		procRoot = "/proc"
	}
	sysRoot := deps.SysRoot
	if sysRoot == "" {
		sysRoot = "/sys"
	}
	data := nasStatusData{
		LoadAvg: []float64{},
		Note:    "容器内 /proc 口径：CPU/内存为宿主机内核数据，磁盘为数据目录所在文件系统",
	}

	// CPU: two /proc/stat samples 200ms apart.
	if first, err := readCPUStat(procRoot); err == nil {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
		if second, err := readCPUStat(procRoot); err == nil {
			if pct, ok := cpuPercent(first, second); ok {
				data.CPUPercent = &pct
			}
		}
	}
	if raw, err := os.ReadFile(filepath.Join(procRoot, "loadavg")); err == nil {
		data.LoadAvg = parseLoadAvg(string(raw))
	}
	if raw, err := os.ReadFile(filepath.Join(procRoot, "meminfo")); err == nil {
		total, available := parseMeminfo(string(raw))
		data.MemTotalBytes = total
		if total > 0 && available <= total {
			data.MemUsedBytes = total - available
			pct := float64(data.MemUsedBytes) / float64(total) * 100
			data.MemPercent = &pct
		}
	}
	if raw, err := os.ReadFile(filepath.Join(procRoot, "uptime")); err == nil {
		fields := strings.Fields(string(raw))
		if len(fields) > 0 {
			data.UptimeSec, _ = strconv.ParseFloat(fields[0], 64)
		}
	}

	diskPath := paramString(params, "diskPath")
	if diskPath == "" {
		diskPath = deps.DiskPath
	}
	if diskPath == "" {
		diskPath = os.Getenv("LEOPANEL_DATA_DIR")
	}
	if diskPath == "" {
		diskPath = "/"
	}
	total, used, err := diskUsage(diskPath)
	if err != nil && diskPath != "/" {
		// Data dir may not exist in dev; fall back to root filesystem.
		diskPath = "/"
		total, used, err = diskUsage(diskPath)
	}
	if err == nil {
		data.DiskPath = diskPath
		data.DiskTotalBytes = total
		data.DiskUsedBytes = used
		if total > 0 {
			pct := float64(used) / float64(total) * 100
			data.DiskPercent = &pct
		}
	}

	if temp, ok := readTemperature(sysRoot); ok {
		data.TempC = &temp
	}
	return data, nil
}

type cpuSample struct{ idle, total uint64 }

func readCPUStat(procRoot string) (cpuSample, error) {
	raw, err := os.ReadFile(filepath.Join(procRoot, "stat"))
	if err != nil {
		return cpuSample{}, err
	}
	return parseCPUStat(string(raw))
}

// parseCPUStat parses the aggregate "cpu" line of /proc/stat.
func parseCPUStat(content string) (cpuSample, error) {
	for _, line := range strings.Split(content, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 || fields[0] != "cpu" {
			continue
		}
		var s cpuSample
		for i, f := range fields[1:] {
			v, err := strconv.ParseUint(f, 10, 64)
			if err != nil {
				continue
			}
			s.total += v
			if i == 3 || i == 4 { // idle + iowait
				s.idle += v
			}
		}
		return s, nil
	}
	return cpuSample{}, os.ErrNotExist
}

func cpuPercent(first, second cpuSample) (float64, bool) {
	totalDelta := second.total - first.total
	if totalDelta == 0 || second.total < first.total {
		return 0, false
	}
	idleDelta := second.idle - first.idle
	if idleDelta > totalDelta {
		idleDelta = totalDelta
	}
	return float64(totalDelta-idleDelta) / float64(totalDelta) * 100, true
}

func parseLoadAvg(content string) []float64 {
	fields := strings.Fields(content)
	out := []float64{}
	for i := 0; i < 3 && i < len(fields); i++ {
		if v, err := strconv.ParseFloat(fields[i], 64); err == nil {
			out = append(out, v)
		}
	}
	return out
}

// parseMeminfo returns MemTotal and MemAvailable in bytes.
func parseMeminfo(content string) (total, available uint64) {
	for _, line := range strings.Split(content, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		kb, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			continue
		}
		switch fields[0] {
		case "MemTotal:":
			total = kb * 1024
		case "MemAvailable:":
			available = kb * 1024
		}
	}
	return total, available
}

func diskUsage(path string) (total, used uint64, err error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0, err
	}
	block := uint64(st.Bsize)
	total = st.Blocks * block
	free := st.Bavail * block
	if free > total {
		free = total
	}
	return total, total - free, nil
}

// readTemperature tries thermal zones, then hwmon sensors. Values are
// millidegrees on Linux; anything implausible is ignored.
func readTemperature(sysRoot string) (float64, bool) {
	patterns := []string{
		filepath.Join(sysRoot, "class", "thermal", "thermal_zone*", "temp"),
		filepath.Join(sysRoot, "class", "hwmon", "hwmon*", "temp*_input"),
	}
	best := 0.0
	found := false
	for _, pattern := range patterns {
		matches, _ := filepath.Glob(pattern)
		for _, path := range matches {
			raw, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			v, err := strconv.ParseFloat(strings.TrimSpace(string(raw)), 64)
			if err != nil {
				continue
			}
			if v > 1000 {
				v /= 1000
			}
			if v <= 0 || v > 150 {
				continue
			}
			if !found || v > best {
				best, found = v, true
			}
		}
		if found {
			return best, true
		}
	}
	return 0, false
}
