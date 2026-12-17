// SPDX-License-Identifier: AGPL-3.0-only
package main

// rc2 Service Monitor metrics: network throughput, disk I/O rate,
// HTTP status counts from nginx access logs, per-runtime process
// stats. Field names match apps/web/src/pages-rc2.tsx defensive
// pickers (network_in_mbps, network_out_mbps, disk_io_mbps,
// requests_2xx/3xx/4xx/5xx). Everything is measured from /proc and
// the real access logs; a field is omitted (nil) until it can be
// measured honestly — e.g. rates need two samples, request counts
// need a readable nginx log. Nothing is invented.

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// RuntimeStat is per-runtime process usage aggregated from /proc.
type RuntimeStat struct {
	ID         string   `json:"id"`
	Label      string   `json:"label"`
	Processes  int      `json:"processes"`
	MemoryMB   float64  `json:"memory_mb"`
	CPUPercent *float64 `json:"cpu_percent,omitempty"` // nil until 2nd sample
	Running    bool     `json:"running"`
}

var runtimeGroups = []struct {
	ID, Label string
	Match     []string // /proc comm prefixes
}{
	{"mysql", "MySQL / MariaDB", []string{"mariadbd", "mysqld"}},
	{"php", "PHP-FPM", []string{"php-fpm"}},
	{"node", "Node.js", []string{"node"}},
	{"python", "Python", []string{"python", "gunicorn", "uvicorn"}},
	{"nginx", "Nginx", []string{"nginx"}},
	{"postfix", "Postfix", []string{"master", "smtpd", "qmgr", "pickup", "cleanup"}},
	{"dovecot", "Dovecot", []string{"dovecot", "imap", "pop3"}},
	{"redis", "Redis", []string{"redis-server"}},
	{"docker", "Docker", []string{"dockerd", "containerd"}},
	{"dns", "BIND DNS", []string{"named"}},
	{"ftp", "vsftpd FTP", []string{"vsftpd"}},
	{"fail2ban", "Fail2ban", []string{"fail2ban-server", "fail2ban"}},
}

type rateSample struct {
	at        time.Time
	rxBytes   uint64
	txBytes   uint64
	rdSectors uint64
	wrSectors uint64
	procTicks map[string]uint64 // runtime id -> utime+stime ticks
}

var (
	metricsMu   sync.Mutex
	prevRate    *rateSample
	httpCacheAt time.Time
	httpCache   *httpCounts
)

type httpCounts struct {
	c2xx, c3xx, c4xx, c5xx int64
	files                  int
}

func procPath(envKey, def string) string { return envOr(envKey, def) }

// parseNetDev sums rx/tx bytes over non-loopback interfaces.
func parseNetDev(data string) (rx, tx uint64) {
	for _, line := range strings.Split(data, "\n") {
		name, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		if name == "" || name == "lo" {
			continue
		}
		f := strings.Fields(rest)
		if len(f) < 16 {
			continue
		}
		r, _ := strconv.ParseUint(f[0], 10, 64)
		t, _ := strconv.ParseUint(f[8], 10, 64)
		rx += r
		tx += t
	}
	return rx, tx
}

// parseDiskStats sums sectors read/written over whole disks
// (skips partitions, loop and ram devices to avoid double counting).
func parseDiskStats(data string) (rd, wr uint64) {
	for _, line := range strings.Split(data, "\n") {
		f := strings.Fields(line)
		if len(f) < 14 {
			continue
		}
		dev := f[2]
		if strings.HasPrefix(dev, "loop") || strings.HasPrefix(dev, "ram") {
			continue
		}
		// Whole disks: sda, vda, xvda, nvme0n1, mmcblk0.
		whole := false
		for _, p := range []string{"sd", "vd", "xvd", "hd"} {
			if strings.HasPrefix(dev, p) && len(dev) == len(p)+1 {
				whole = true
			}
		}
		if regexp.MustCompile(`^(nvme\d+n\d+|mmcblk\d+)$`).MatchString(dev) {
			whole = true
		}
		if !whole {
			continue
		}
		r, _ := strconv.ParseUint(f[5], 10, 64) // sectors read
		w, _ := strconv.ParseUint(f[9], 10, 64) // sectors written
		rd += r
		wr += w
	}
	return rd, wr
}

var nginxStatusRe = regexp.MustCompile(`" (\d{3}) \d+`)

// countHTTPStatuses counts combined-log status classes in log text.
func countHTTPStatuses(data string) httpCounts {
	var c httpCounts
	for _, m := range nginxStatusRe.FindAllStringSubmatch(data, -1) {
		switch m[1][0] {
		case '2':
			c.c2xx++
		case '3':
			c.c3xx++
		case '4':
			c.c4xx++
		case '5':
			c.c5xx++
		}
	}
	return c
}

// nginxAccessLogs returns candidate log files: LIRA_NGINX_ACCESS_LOG
// (comma-separated, wins), else /var/log/nginx/access.log plus
// per-site <webroot>/<domain>/logs/access.log (max 50).
func nginxAccessLogs() []string {
	if v := getenv("LIRA_NGINX_ACCESS_LOG"); v != "" {
		var out []string
		for _, p := range strings.Split(v, ",") {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
		return out
	}
	out := []string{"/var/log/nginx/access.log"}
	webRoot := envOr("LIRA_WEB_ROOT", "/var/www")
	if matches, err := filepath.Glob(filepath.Join(webRoot, "*", "logs", "access.log")); err == nil {
		sort.Strings(matches)
		if len(matches) > 50 {
			matches = matches[:50]
		}
		out = append(out, matches...)
	}
	return out
}

// readTail reads at most the last n bytes of a file.
func readTail(path string, n int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	start := st.Size() - n
	if start < 0 {
		start = 0
	}
	buf := make([]byte, st.Size()-start)
	if _, err := f.ReadAt(buf, start); err != nil && len(buf) > 0 {
		// Short read at EOF is fine; return what we have.
		return string(buf), nil
	}
	return string(buf), nil
}

// runtimeProcessStats aggregates /proc processes by runtime group.
func runtimeProcessStats(prevTicks map[string]uint64, elapsedSec float64) ([]RuntimeStat, map[string]uint64) {
	procRoot := procPath("LIRA_PROC_ROOT", "/proc")
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return nil, nil
	}
	type agg struct {
		procs int
		rssKB uint64
		ticks uint64
	}
	aggs := map[string]*agg{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		stat, err := os.ReadFile(filepath.Join(procRoot, e.Name(), "stat"))
		if err != nil {
			continue
		}
		// comm is in parentheses and may contain spaces/parens.
		s := string(stat)
		open, closeIdx := strings.Index(s, "("), strings.LastIndex(s, ")")
		if open < 0 || closeIdx < open {
			continue
		}
		comm := s[open+1 : closeIdx]
		rest := strings.Fields(s[closeIdx+1:])
		// rest[0]=state(field3); utime=field14 -> rest[11], stime -> rest[12],
		// rss=field24 -> rest[21] (pages).
		if len(rest) < 22 {
			continue
		}
		var groupID string
		for _, g := range runtimeGroups {
			for _, prefix := range g.Match {
				if comm == prefix || strings.HasPrefix(comm, prefix) {
					groupID = g.ID
					break
				}
			}
			if groupID != "" {
				break
			}
		}
		if groupID == "" {
			continue
		}
		a := aggs[groupID]
		if a == nil {
			a = &agg{}
			aggs[groupID] = a
		}
		a.procs++
		utime, _ := strconv.ParseUint(rest[11], 10, 64)
		stime, _ := strconv.ParseUint(rest[12], 10, 64)
		a.ticks += utime + stime
		rssPages, _ := strconv.ParseInt(rest[21], 10, 64)
		if rssPages > 0 {
			a.rssKB += uint64(rssPages) * uint64(os.Getpagesize()) / 1024
		}
	}
	ticks := map[string]uint64{}
	out := []RuntimeStat{}
	for _, g := range runtimeGroups {
		a := aggs[g.ID]
		if a == nil {
			continue
		}
		ticks[g.ID] = a.ticks
		rs := RuntimeStat{ID: g.ID, Label: g.Label, Processes: a.procs,
			MemoryMB: float64(a.rssKB) / 1024, Running: a.procs > 0}
		// USER_HZ is 100 on Linux x86_64/arm64; cpu% of one core.
		if prev, ok := prevTicks[g.ID]; ok && elapsedSec > 0 && a.ticks >= prev {
			cpu := float64(a.ticks-prev) / 100 / elapsedSec * 100
			rs.CPUPercent = &cpu
		}
		out = append(out, rs)
	}
	return out, ticks
}

// enrichMetrics adds rc2 monitor fields to a metrics sample.
func enrichMetrics(m *SystemMetrics) {
	now := m.CollectedAt
	if now.IsZero() {
		now = time.Now().UTC()
	}
	var rx, tx, rd, wr uint64
	haveNet, haveDisk := false, false
	if data, err := os.ReadFile(procPath("LIRA_PROC_NET_DEV", "/proc/net/dev")); err == nil {
		rx, tx = parseNetDev(string(data))
		haveNet = true
	}
	if data, err := os.ReadFile(procPath("LIRA_PROC_DISKSTATS", "/proc/diskstats")); err == nil {
		rd, wr = parseDiskStats(string(data))
		haveDisk = true
	}

	metricsMu.Lock()
	prev := prevRate
	var elapsed float64
	if prev != nil {
		elapsed = now.Sub(prev.at).Seconds()
	}
	prevTicks := map[string]uint64{}
	if prev != nil {
		prevTicks = prev.procTicks
	}
	metricsMu.Unlock()

	runtimes, ticks := runtimeProcessStats(prevTicks, elapsed)
	m.Runtimes = runtimes

	metricsMu.Lock()
	defer metricsMu.Unlock()
	if prev != nil && elapsed > 0 {
		if haveNet && rx >= prev.rxBytes && tx >= prev.txBytes {
			in := float64(rx-prev.rxBytes) * 8 / elapsed / 1e6
			out := float64(tx-prev.txBytes) * 8 / elapsed / 1e6
			m.NetworkInMbps, m.NetworkOutMbps = &in, &out
		}
		if haveDisk && rd >= prev.rdSectors && wr >= prev.wrSectors {
			read := float64(rd-prev.rdSectors) * 512 / elapsed / 1e6
			write := float64(wr-prev.wrSectors) * 512 / elapsed / 1e6
			total := read + write
			m.DiskReadMBps, m.DiskWriteMBps, m.DiskIOMbps = &read, &write, &total
		}
	}
	prevRate = &rateSample{at: now, rxBytes: rx, txBytes: tx,
		rdSectors: rd, wrSectors: wr, procTicks: ticks}

	if counts := httpStatusCounts(now); counts != nil {
		m.Requests2xx = &counts.c2xx
		m.Requests3xx = &counts.c3xx
		m.Requests4xx = &counts.c4xx
		m.Requests5xx = &counts.c5xx
		total := counts.c2xx + counts.c3xx + counts.c4xx + counts.c5xx
		m.RequestsTotal = &total
		m.HTTPLogFiles = counts.files
	}
}

// httpStatusCounts tails nginx logs (cached 30s). Caller holds metricsMu.
// Nil when no log is readable — UI honestly shows "no data".
func httpStatusCounts(now time.Time) *httpCounts {
	if httpCache != nil && now.Sub(httpCacheAt) < 30*time.Second {
		return httpCache
	}
	var total httpCounts
	for _, path := range nginxAccessLogs() {
		data, err := readTail(path, 256<<10)
		if err != nil {
			continue
		}
		c := countHTTPStatuses(data)
		total.c2xx += c.c2xx
		total.c3xx += c.c3xx
		total.c4xx += c.c4xx
		total.c5xx += c.c5xx
		total.files++
	}
	httpCacheAt = now
	if total.files == 0 {
		httpCache = nil
		return nil
	}
	httpCache = &total
	return httpCache
}
