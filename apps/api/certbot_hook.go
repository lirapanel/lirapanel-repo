package main

import (
	"os"
	"path/filepath"
	"strings"
)

// Certbot validates --deploy-hook BEFORE issuing a certificate: the
// hook file must exist and be executable at invocation time, or
// certbot aborts with "Unable to find deploy-hook command ... in the
// PATH" (v1.2.7 bug — the installer only created the hook after
// certbot succeeded, and panel calls assumed it existed). Every
// certbot call must therefore go through certbotHookArgs(), which
// creates+chmods the hook first and omits --deploy-hook entirely if
// that fails, and retry once without the hook on a hook error.
var certbotDeployHookPath = "/etc/letsencrypt/renewal-hooks/deploy/lirapanel-reload-nginx"

const certbotDeployHookScript = "#!/bin/sh\nnginx -t && systemctl reload-or-restart nginx\n"

// ensureCertbotDeployHook creates the deploy hook executable.
// Returns true only when the file exists and is executable.
func ensureCertbotDeployHook() bool {
	if err := os.MkdirAll(filepath.Dir(certbotDeployHookPath), 0o755); err != nil {
		return false
	}
	if err := os.WriteFile(certbotDeployHookPath, []byte(certbotDeployHookScript), 0o755); err != nil {
		return false
	}
	if err := os.Chmod(certbotDeployHookPath, 0o755); err != nil {
		return false
	}
	st, err := os.Stat(certbotDeployHookPath)
	return err == nil && st.Mode()&0o111 != 0
}

// certbotHookArgs returns --deploy-hook args only when the hook is
// present and executable; otherwise no hook args (SSL must not fail
// because of a renewal convenience hook).
func certbotHookArgs() []string {
	if ensureCertbotDeployHook() {
		return []string{"--deploy-hook", certbotDeployHookPath}
	}
	return nil
}

func isCertbotDeployHookError(out string, err error) bool {
	s := strings.ToLower(out)
	if err != nil {
		s += " " + strings.ToLower(err.Error())
	}
	return strings.Contains(s, "deploy-hook") || strings.Contains(s, "deploy hook")
}

// stripCertbotHookArgs removes --deploy-hook <path> and adds
// --disable-hook-validation so a stale hook saved in a renewal
// config cannot block the retry either.
func stripCertbotHookArgs(args []string) []string {
	out := make([]string, 0, len(args)+1)
	for i := 0; i < len(args); i++ {
		if args[i] == "--deploy-hook" {
			i++ // skip hook path
			continue
		}
		out = append(out, args[i])
	}
	return append(out, "--disable-hook-validation")
}

// runCertbotWithHookRetry runs certbot via run; on a deploy-hook
// validation error it retries exactly once without the hook.
func runCertbotWithHookRetry(run func(args []string) (string, error), args []string) (string, error) {
	out, err := run(args)
	if err != nil && isCertbotDeployHookError(out, err) {
		out2, err2 := run(stripCertbotHookArgs(args))
		return strings.TrimSpace(out + "\n" + out2), err2
	}
	return out, err
}
