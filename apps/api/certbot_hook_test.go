package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCertbotHookCreatedExecutableBeforeUse(t *testing.T) {
	old := certbotDeployHookPath
	certbotDeployHookPath = filepath.Join(t.TempDir(), "renewal-hooks", "deploy", "lirapanel-reload-nginx")
	defer func() { certbotDeployHookPath = old }()
	args := certbotHookArgs()
	if len(args) != 2 || args[0] != "--deploy-hook" || args[1] != certbotDeployHookPath {
		t.Fatalf("hook args = %v", args)
	}
	st, err := os.Stat(certbotDeployHookPath)
	if err != nil || st.Mode()&0o111 == 0 {
		t.Fatalf("hook not executable: %v %v", st, err)
	}
}

func TestCertbotHookRetryWithoutHook(t *testing.T) {
	calls := 0
	out, err := runCertbotWithHookRetry(func(args []string) (string, error) {
		calls++
		joined := strings.Join(args, " ")
		if strings.Contains(joined, "--deploy-hook") {
			return "Unable to find deploy-hook command /etc/letsencrypt/renewal-hooks/deploy/lirapanel-reload-nginx in the PATH.", errors.New("exit 1")
		}
		if !strings.Contains(joined, "--disable-hook-validation") {
			t.Fatalf("retry missing --disable-hook-validation: %s", joined)
		}
		return "ok", nil
	}, []string{"certonly", "--deploy-hook", "/x/hook", "-d", "panel.example.com"})
	if err != nil || calls != 2 || !strings.Contains(out, "ok") {
		t.Fatalf("calls=%d out=%q err=%v", calls, out, err)
	}
	// Non-hook errors must not retry.
	calls = 0
	_, err = runCertbotWithHookRetry(func(args []string) (string, error) {
		calls++
		return "rate limit", errors.New("exit 1")
	}, []string{"certonly"})
	if err == nil || calls != 1 {
		t.Fatalf("non-hook retry: calls=%d err=%v", calls, err)
	}
}
