// SPDX-License-Identifier: AGPL-3.0-only
package main

// rc24: large CMS downloads (the project owner live bug: Nextcloud install
// failed with "download larger than 200 MiB limit" — the official
// Nextcloud latest.zip is ~283 MiB, MediaWiki ~102 MiB; every other
// catalog package is under 45 MiB, audited 2026-12-17).
//
// The old downloader capped at 200 MiB with a 180s timeout and no
// resume, so Nextcloud could never install. Now: streaming to a
// .part file, 2 GiB cap (LIRA_CMS_MAX_DOWNLOAD_MB overrides),
// Range resume across retries and across install attempts, up to
// 3 attempts with backoff on network/5xx/truncation errors, a
// free-disk check before the body is accepted, and progress
// callbacks (downloaded/total bytes) for the install job UI.
// A partial file is never renamed into place: dest only appears
// complete, and the .part file is kept on failure so the next
// attempt resumes instead of restarting from zero.

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// downloadProgressFn receives downloaded/total bytes (total 0 when
// the server sends no Content-Length). Called on whole-percent
// changes and at completion, never per chunk.
type downloadProgressFn func(downloaded, total int64)

// cmsMaxDownloadBytes caps a single CMS package download. 2 GiB is
// far above the largest catalog package (Nextcloud ~283 MiB) while
// still bounding a runaway/malicious response.
func cmsMaxDownloadBytes() int64 {
	if v := strings.TrimSpace(getenv("LIRA_CMS_MAX_DOWNLOAD_MB")); v != "" {
		if mb, err := strconv.ParseInt(v, 10, 64); err == nil && mb > 0 {
			return mb << 20
		}
	}
	return 2 << 30
}

func humanMiB(n int64) string {
	return fmt.Sprintf("%.0f MiB", float64(n)/(1<<20))
}

// checkFreeDisk fails honestly when dir's filesystem cannot hold
// needed more bytes (download remainder + extracted tree estimate
// is the caller's job to fold into needed).
func checkFreeDisk(dir string, needed int64) error {
	if needed <= 0 {
		return nil
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return nil // cannot tell: do not block the install
	}
	free := int64(st.Bavail) * int64(st.Bsize)
	if free < needed {
		return fmt.Errorf("not enough free disk space: need about %s more (download + extracted files) but only %s is free — free up space or enlarge the disk, then retry (the partial download is kept and will resume)",
			humanMiB(needed), humanMiB(free))
	}
	return nil
}

// downloadFile keeps the old signature for existing callers.
func downloadFile(ctx context.Context, url, dest string) error {
	return downloadFileProgress(ctx, url, dest, nil)
}

func downloadFileProgress(ctx context.Context, url, dest string, progress downloadProgressFn) error {
	if strings.HasPrefix(url, "file://") { // tests / local mirror
		src := strings.TrimPrefix(url, "file://")
		in, err := os.Open(src)
		if err != nil {
			return err
		}
		defer in.Close()
		var total int64
		if st, err := in.Stat(); err == nil {
			total = st.Size()
		}
		if err := checkFreeDisk(filepath.Dir(dest), total*3); err != nil {
			return err
		}
		out, err := os.Create(dest)
		if err != nil {
			return err
		}
		n, err := io.Copy(out, &progressReader{r: in, total: total, fn: progress})
		cerr := out.Close()
		if err != nil {
			return err
		}
		if cerr != nil {
			return cerr
		}
		if progress != nil {
			progress(n, total)
		}
		return nil
	}

	part := dest + ".part"
	maxBytes := cmsMaxDownloadBytes()
	var lastErr error
	for attempt := 1; attempt <= 3; attempt++ {
		if attempt > 1 {
			backoff := time.Duration(attempt*attempt) * time.Second
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(backoff):
			}
		}
		done, retryable, err := downloadAttempt(ctx, url, dest, part, maxBytes, progress)
		if done {
			return nil
		}
		lastErr = err
		if !retryable || ctx.Err() != nil {
			break
		}
	}
	if lastErr != nil {
		return fmt.Errorf("%w (partial download kept for resume; retry the install to continue where it stopped)", lastErr)
	}
	return fmt.Errorf("download failed")
}

// downloadAttempt runs one HTTP attempt, resuming from part when the
// server honours Range. Returns done=true on a complete file.
func downloadAttempt(ctx context.Context, url, dest, part string, maxBytes int64, progress downloadProgressFn) (bool, bool, error) {
	var have int64
	if st, err := os.Stat(part); err == nil {
		have = st.Size()
		if have > maxBytes {
			_ = os.Remove(part)
			have = 0
		}
	}
	// Large packages on slow links: 20 minutes per attempt, not 180s.
	cctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, url, nil)
	if err != nil {
		return false, false, err
	}
	req.Header.Set("User-Agent", "LiraPanel/1.0 (+https://lirapanel.com)")
	if have > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", have))
	}
	resp, err := guardedHTTPClient(20*time.Minute, true).Do(req)
	if err != nil {
		return false, true, err
	}
	defer resp.Body.Close()

	resuming := have > 0 && resp.StatusCode == http.StatusPartialContent
	switch {
	case resp.StatusCode == http.StatusOK:
		have = 0 // server ignored Range (or fresh): start over
	case resuming:
		// append below
	case resp.StatusCode == http.StatusRequestedRangeNotSatisfiable && have > 0:
		// .part is already the whole file (or stale): if its size
		// matches the advertised total, finish; else restart.
		if total := contentRangeTotal(resp.Header.Get("Content-Range")); total > 0 && total == have {
			if err := os.Rename(part, dest); err != nil {
				return false, false, err
			}
			if progress != nil {
				progress(have, have)
			}
			return true, false, nil
		}
		_ = os.Remove(part)
		return false, true, fmt.Errorf("server rejected resume offset, restarting download")
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		return false, true, fmt.Errorf("HTTP %d from download server", resp.StatusCode)
	default:
		return false, false, fmt.Errorf("HTTP %d from download server", resp.StatusCode)
	}

	total := int64(0)
	if resp.ContentLength > 0 {
		total = have + resp.ContentLength
	}
	if total > maxBytes {
		return false, false, fmt.Errorf("download is %s, larger than the %s limit (raise LIRA_CMS_MAX_DOWNLOAD_MB if this package is legitimate)",
			humanMiB(total), humanMiB(maxBytes))
	}
	// Disk: remaining download + ~2x package size for the extracted
	// tree. Unknown total: require at least 1 GiB headroom.
	needed := int64(1 << 30)
	if total > 0 {
		needed = (total - have) + total*2
	}
	if err := checkFreeDisk(filepath.Dir(dest), needed); err != nil {
		return false, false, err
	}

	flags := os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	if resuming {
		flags = os.O_CREATE | os.O_WRONLY | os.O_APPEND
	}
	f, err := os.OpenFile(part, flags, 0o644)
	if err != nil {
		return false, false, err
	}
	pr := &progressReader{r: resp.Body, total: total, done: have, fn: progress}
	n, copyErr := io.Copy(f, io.LimitReader(pr, maxBytes-have+1))
	cerr := f.Close()
	got := have + n
	if copyErr == nil && cerr != nil {
		copyErr = cerr
	}
	if got > maxBytes {
		_ = os.Remove(part)
		return false, false, fmt.Errorf("download larger than %s limit (raise LIRA_CMS_MAX_DOWNLOAD_MB if this package is legitimate)", humanMiB(maxBytes))
	}
	if copyErr != nil {
		return false, true, fmt.Errorf("download interrupted at %s: %w", humanMiB(got), copyErr)
	}
	if total > 0 && got < total {
		return false, true, fmt.Errorf("download truncated at %s of %s", humanMiB(got), humanMiB(total))
	}
	if err := os.Rename(part, dest); err != nil {
		return false, false, err
	}
	if progress != nil {
		progress(got, total)
	}
	return true, false, nil
}

// contentRangeTotal parses "bytes */12345" (416 responses).
func contentRangeTotal(h string) int64 {
	i := strings.LastIndex(h, "/")
	if i < 0 {
		return 0
	}
	n, err := strconv.ParseInt(strings.TrimSpace(h[i+1:]), 10, 64)
	if err != nil {
		return 0
	}
	return n
}

// progressReader reports whole-percent progress as bytes flow.
type progressReader struct {
	r       io.Reader
	total   int64
	done    int64
	fn      downloadProgressFn
	lastPct int
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	if n > 0 {
		p.done += int64(n)
		if p.fn != nil && p.total > 0 {
			pct := int(p.done * 100 / p.total)
			if pct != p.lastPct {
				p.lastPct = pct
				p.fn(p.done, p.total)
			}
		}
	}
	return n, err
}
