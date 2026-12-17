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
	Hostname      string    `json:"hostname"`
	OS            string    `json:"os"`
	Arch          string    `json:"arch"`
	CPUCount      int       `json:"cpu_count"`
	Load1         float64   `json:"load1"`
	Load5         float64   `json:"load5"`
	Load15        float64   `json:"load15"`
	MemoryTotalMB uint64    `json:"memory_total_mb"`
	MemoryUsedMB  uint64    `json:"memory_used_mb"`
	DiskTotalGB   uint64    `json:"disk_total_gb"`
	DiskUsedGB    uint64    `json:"disk_used_gb"`
	UptimeSeconds uint64    `json:"uptime_seconds"`
	CollectedAt   time.Time `json:"collected_at"`
	Notes         []string  `json:"notes,omitempty"`
}

func CollectMetrics() Metrics {
	m := Metrics{Arch: runtime.GOARCH, CPUCount: runtime.NumCPU(), CollectedAt: time.Now().UTC()}
	m.Hostname, _ = os.Hostname()
	m.OS = osRelease()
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
