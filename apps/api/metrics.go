// SPDX-License-Identifier: AGPL-3.0-only
package main

// Real local-server metrics from /proc (Linux). No fabricated values.

import (
	"net"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type SystemMetrics struct {
	Hostname      string    `json:"hostname"`
	OS            string    `json:"os"`
	Arch          string    `json:"arch"`
	IP            string    `json:"ip"`
	CPUCount      int       `json:"cpu_count"`
	CPUPercent    float64   `json:"cpu_percent"`
	// CPUSampleWindowSeconds: cpu_percent is the average over at
	// least this many seconds (see cpuPercent) — every widget that
	// reads it inside the window sees the identical value.
	CPUSampleWindowSeconds int `json:"cpu_sample_window_seconds,omitempty"`
	MemoryPercent float64   `json:"memory_percent"`
	DiskPercent   float64   `json:"disk_percent"`
	MemoryTotalMB uint64    `json:"memory_total_mb"`
	MemoryUsedMB  uint64    `json:"memory_used_mb"`
	DiskTotalGB   uint64    `json:"disk_total_gb"`
	DiskUsedGB    uint64    `json:"disk_used_gb"`
	Load1         float64   `json:"load1"`
	Load5         float64   `json:"load5"`
	Load15        float64   `json:"load15"`
	UptimeSeconds uint64    `json:"uptime_seconds"`
	CollectedAt   time.Time `json:"collected_at"`
	// rc2 Service Monitor fields (metrics_rc2.go). Pointers: omitted
	// until measurable (rates need two samples; request counts need
	// a readable nginx access log).
	NetworkInMbps  *float64      `json:"network_in_mbps,omitempty"`
	NetworkOutMbps *float64      `json:"network_out_mbps,omitempty"`
	DiskIOMbps     *float64      `json:"disk_io_mbps,omitempty"`
	DiskReadMBps   *float64      `json:"disk_read_mbps,omitempty"`
	DiskWriteMBps  *float64      `json:"disk_write_mbps,omitempty"`
	Requests2xx    *int64        `json:"requests_2xx,omitempty"`
	Requests3xx    *int64        `json:"requests_3xx,omitempty"`
	Requests4xx    *int64        `json:"requests_4xx,omitempty"`
	Requests5xx    *int64        `json:"requests_5xx,omitempty"`
	RequestsTotal  *int64        `json:"requests_total,omitempty"`
	HTTPLogFiles   int           `json:"http_log_files,omitempty"`
	Runtimes       []RuntimeStat `json:"runtimes,omitempty"`
}

// CPU sampling (v1.2.3): cpu_percent is ONE shared measurement — the
// average utilisation over a window of at least cpuSampleWindow
// seconds, cached and returned identically to every caller inside
// that window. Before this, each call consumed the /proc/stat delta
// since the previous caller, so the dashboard header, the stats
// rail, Server Health and the health score (all polling different
// endpoints at slightly different times) each showed a different
// CPU value and the health grade flipped between refreshes.
const cpuSampleWindow = 2 * time.Second

var cpuMu sync.Mutex
var prevIdle, prevTotal uint64
var lastCPUPercent float64
var lastCPUSampleAt time.Time
var hasCPUSample bool

func readCPUCounters() (idle, total uint64, ok bool) {
	data, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0, 0, false
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "cpu ") {
			f := strings.Fields(line)[1:]
			for i, v := range f {
				n, _ := strconv.ParseUint(v, 10, 64)
				total += n
				if i == 3 || i == 4 {
					idle += n
				}
			}
			return idle, total, total > 0
		}
	}
	return 0, 0, false
}

func cpuPercent() float64 {
	cpuMu.Lock()
	defer cpuMu.Unlock()
	now := time.Now()
	if hasCPUSample && now.Sub(lastCPUSampleAt) < cpuSampleWindow {
		return lastCPUPercent
	}
	idle, total, ok := readCPUCounters()
	if !ok {
		return lastCPUPercent
	}
	if prevTotal == 0 {
		// First sample after start: measure over a short real
		// interval instead of reporting the since-boot average,
		// which disagreed with every later reading.
		prevIdle, prevTotal = idle, total
		time.Sleep(250 * time.Millisecond)
		idle, total, ok = readCPUCounters()
		if !ok {
			return 0
		}
	}
	dTotal, dIdle := total-prevTotal, idle-prevIdle
	prevIdle, prevTotal = idle, total
	if dTotal == 0 {
		return lastCPUPercent
	}
	lastCPUPercent = float64(dTotal-dIdle) / float64(dTotal) * 100
	lastCPUSampleAt = now
	hasCPUSample = true
	return lastCPUPercent
}

func primaryIP() string {
	if v := getenv("LIRA_PUBLIC_IP"); v != "" {
		return v
	}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if ipnet, ok := a.(*net.IPNet); ok && !ipnet.IP.IsLoopback() {
			if ip4 := ipnet.IP.To4(); ip4 != nil {
				return ip4.String()
			}
		}
	}
	return ""
}

func osPrettyName() string {
	data, err := os.ReadFile("/etc/os-release")
	if err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "PRETTY_NAME=") {
				return strings.Trim(strings.TrimPrefix(line, "PRETTY_NAME="), `"`)
			}
		}
	}
	return runtime.GOOS
}

func collectMetrics() SystemMetrics {
	m := SystemMetrics{Arch: runtime.GOARCH, CPUCount: runtime.NumCPU(),
		CollectedAt: time.Now().UTC(), OS: osPrettyName(), IP: primaryIP()}
	m.Hostname, _ = os.Hostname()
	m.CPUPercent = cpuPercent()
	m.CPUSampleWindowSeconds = int(cpuSampleWindow / time.Second)
	if data, err := os.ReadFile("/proc/loadavg"); err == nil {
		f := strings.Fields(string(data))
		if len(f) >= 3 {
			m.Load1, _ = strconv.ParseFloat(f[0], 64)
			m.Load5, _ = strconv.ParseFloat(f[1], 64)
			m.Load15, _ = strconv.ParseFloat(f[2], 64)
		}
	}
	if data, err := os.ReadFile("/proc/meminfo"); err == nil {
		var total, available uint64
		for _, line := range strings.Split(string(data), "\n") {
			f := strings.Fields(line)
			if len(f) < 2 {
				continue
			}
			v, _ := strconv.ParseUint(f[1], 10, 64)
			switch f[0] {
			case "MemTotal:":
				total = v
			case "MemAvailable:":
				available = v
			}
		}
		m.MemoryTotalMB = total / 1024
		if total >= available {
			m.MemoryUsedMB = (total - available) / 1024
		}
		if total > 0 {
			m.MemoryPercent = float64(total-available) / float64(total) * 100
		}
	}
	if data, err := os.ReadFile("/proc/uptime"); err == nil {
		f := strings.Fields(string(data))
		if len(f) >= 1 {
			secs, _ := strconv.ParseFloat(f[0], 64)
			m.UptimeSeconds = uint64(secs)
		}
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs("/", &st); err == nil && st.Blocks > 0 {
		total := st.Blocks * uint64(st.Bsize)
		free := st.Bavail * uint64(st.Bsize)
		m.DiskTotalGB = total / (1024 * 1024 * 1024)
		if total >= free {
			m.DiskUsedGB = (total - free) / (1024 * 1024 * 1024)
			m.DiskPercent = float64(total-free) / float64(total) * 100
		}
	}
	enrichMetrics(&m)
	return m
}
