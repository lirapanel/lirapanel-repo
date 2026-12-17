// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Metrics is a point-in-time snapshot read from the real local system
// (/proc on Linux). No values are fabricated: fields that cannot be read
// on the current OS are left at zero and noted in Notes.
type Metrics struct {
	Hostname string `json:"hostname"`
	OS       string `json:"os"`
	Arch     string `json:"arch"`
	CPUCount int    `json:"cpu_count"`
	// CPUPercent is a real /proc/stat delta sample (same method as
	// the panel API), not load-derived. Memory/DiskPercent are
	// computed from raw bytes, not the truncated GB/MB fields.
	CPUPercent    float64   `json:"cpu_percent"`
	Load1         float64   `json:"load1"`
	Load5         float64   `json:"load5"`
	Load15        float64   `json:"load15"`
	MemoryTotalMB uint64    `json:"memory_total_mb"`
	MemoryUsedMB  uint64    `json:"memory_used_mb"`
	MemoryPercent float64   `json:"memory_percent"`
	DiskTotalGB   uint64    `json:"disk_total_gb"`
	DiskUsedGB    uint64    `json:"disk_used_gb"`
	DiskPercent   float64   `json:"disk_percent"`
	UptimeSeconds uint64    `json:"uptime_seconds"`
	CollectedAt   time.Time `json:"collected_at"`
	Notes         []string  `json:"notes,omitempty"`
}

// readCPUCounters returns idle/total jiffies from /proc/stat.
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
				if i == 3 || i == 4 { // idle + iowait
					idle += n
				}
			}
			return idle, total, total > 0
		}
	}
	return 0, 0, false
}

// cpuPercentSample measures real CPU utilisation over a short
// interval, matching the panel API's method. The heartbeat used to
// report load1/cpu_count*100 as "cpu_percent", which disagreed with
// every other CPU figure in the panel (load is a queue length, not
// utilisation).
func cpuPercentSample() (float64, bool) {
	idle1, total1, ok := readCPUCounters()
	if !ok {
		return 0, false
	}
	time.Sleep(250 * time.Millisecond)
	idle2, total2, ok := readCPUCounters()
	if !ok || total2 <= total1 {
		return 0, false
	}
	dTotal, dIdle := total2-total1, idle2-idle1
	if dIdle > dTotal {
		dIdle = dTotal
	}
	return float64(dTotal-dIdle) / float64(dTotal) * 100, true
}

func CollectMetrics() Metrics {
	m := Metrics{Arch: runtime.GOARCH, CPUCount: runtime.NumCPU(), CollectedAt: time.Now().UTC()}
	m.Hostname, _ = os.Hostname()
	m.OS = osRelease()
	if pct, ok := cpuPercentSample(); ok {
		m.CPUPercent = pct
	} else {
		m.Notes = append(m.Notes, "cpu percent unavailable on this OS")
	}
	if data, err := os.ReadFile("/proc/loadavg"); err == nil {
		f := strings.Fields(string(data))
		if len(f) >= 3 {
			m.Load1, _ = strconv.ParseFloat(f[0], 64)
			m.Load5, _ = strconv.ParseFloat(f[1], 64)
			m.Load15, _ = strconv.ParseFloat(f[2], 64)
		}
	} else {
		m.Notes = append(m.Notes, "load average unavailable on this OS")
	}
	if data, err := os.ReadFile("/proc/meminfo"); err == nil {
		var total, available uint64
		for _, line := range strings.Split(string(data), "\n") {
			f := strings.Fields(line)
			if len(f) < 2 {
				continue
			}
			v, _ := strconv.ParseUint(f[1], 10, 64) // KiB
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
		if total > 0 && total >= available {
			m.MemoryPercent = float64(total-available) / float64(total) * 100
		}
	} else {
		m.Notes = append(m.Notes, "memory info unavailable on this OS")
	}
	if data, err := os.ReadFile("/proc/uptime"); err == nil {
		f := strings.Fields(string(data))
		if len(f) >= 1 {
			secs, _ := strconv.ParseFloat(f[0], 64)
			m.UptimeSeconds = uint64(secs)
		}
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs("/", &st); err == nil {
		total := st.Blocks * uint64(st.Bsize)
		free := st.Bavail * uint64(st.Bsize)
		m.DiskTotalGB = total / (1024 * 1024 * 1024)
		if total >= free {
			m.DiskUsedGB = (total - free) / (1024 * 1024 * 1024)
			if total > 0 {
				m.DiskPercent = float64(total-free) / float64(total) * 100
			}
		}
	} else {
		m.Notes = append(m.Notes, "disk info unavailable")
	}
	return m
}

func osRelease() string {
	data, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return runtime.GOOS
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "PRETTY_NAME=") {
			return strings.Trim(strings.TrimPrefix(line, "PRETTY_NAME="), `"`)
		}
	}
	return runtime.GOOS
}

// Heartbeat is the payload the agent will POST to the control plane over
// mutual TLS (transport lands in Milestone 2; payload shape is fixed now).
type Heartbeat struct {
	AgentVersion string    `json:"agent_version"`
	Hostname     string    `json:"hostname"`
	SentAt       time.Time `json:"sent_at"`
	Metrics      Metrics   `json:"metrics"`
	Capabilities []string  `json:"capabilities"`
}

func BuildHeartbeat() Heartbeat {
	m := CollectMetrics()
	return Heartbeat{
		AgentVersion: version, Hostname: m.Hostname, SentAt: time.Now().UTC(),
		Metrics: m, Capabilities: RegisteredCommands(),
	}
}
