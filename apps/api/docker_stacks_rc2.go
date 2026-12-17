// SPDX-License-Identifier: AGPL-3.0-only
package main

// rc2 Docker Compose stacks.
//
// Endpoints (registered in main.go):
//   GET    /api/v1/docker/stacks                  list stacks + containers
//   POST   /api/v1/docker/stacks                  create from compose YAML
//   POST   /api/v1/docker/stacks/from-git         clone public repo + up
//   POST   /api/v1/docker/stacks/{name}/start|stop|restart|remove
//   DELETE /api/v1/docker/stacks/{name}
//
// GET /api/v1/docker containers are enriched with compose_project /
// compose_service / labels (docker ps labels), cpu_percent /
// memory_mb (docker stats --no-stream), network + ip (docker
// inspect) and disk_mb (docker ps --size virtual size) when Docker
// reports them; fields are omitted, never invented, when it does not.
//
// Safety: typed operations only, arg arrays only (never a shell).
// Compose YAML is validated before it is written: no privileged, no
// host/container network namespace, no host PID/IPC, no devices, no
// cap_add, no host bind mounts (named volumes and stack-relative
// paths only), no privileged host ports, no env_file outside the
// stack directory. Stack names are strict compose project names.
// Panel-created stacks live under LIRA_DOCKER_STACK_ROOT (default
// /var/lib/lirapanel/docker-stacks, inside the state dir so the rc1
// -> rc2 installer migration carries them). Stacks created outside
// the panel are listed from their compose labels and can be
// started/stopped/restarted/removed at container level.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var stackNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

func dockerStackRoot() string {
	return envOr("LIRA_DOCKER_STACK_ROOT", "/var/lib/lirapanel/docker-stacks")
}

func gitBin() string { return envOr("LIRA_GIT_BIN", "git") }

// composeArgv resolves how to invoke Compose: `docker compose`
// plugin preferred, standalone docker-compose as fallback.
// Returns nil when neither is available.
func (p *Provisioner) composeArgv(ctx context.Context) []string {
	if v := getenv("LIRA_DOCKER_COMPOSE_BIN"); v != "" {
		if _, err := exec.LookPath(v); err == nil {
			return []string{v}
		}
		return nil
	}
	if _, err := p.run(ctx, "", dockerBin(), "compose", "version"); err == nil {
		return []string{dockerBin(), "compose"}
	}
	if path, err := exec.LookPath("docker-compose"); err == nil {
		return []string{path}
	}
	return nil
}

// runLong is p.run with a longer timeout (image pulls on stack up).
func (p *Provisioner) runLong(ctx context.Context, timeout time.Duration, name string, args ...string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, name, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%s %s failed: %v: %s", name,
			strings.Join(args, " "), err, tailLinesText(strings.TrimSpace(string(out)), 20))
	}
	return string(out), nil
}

// --- container enrichment -----------------------------------------------------

func parseDockerLabels(s string) map[string]string {
	out := map[string]string{}
	for _, pair := range strings.Split(s, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(pair), "=")
		if ok && k != "" {
			out[k] = v
		}
	}
	return out
}

// parseDockerSizeMB parses docker sizes like "142MB", "1.24GB",
// "84MiB", "512kB" into megabytes (decimal, as displayed).
func parseDockerSizeMB(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	re := regexp.MustCompile(`^([0-9]+(?:\.[0-9]+)?)\s*([kKmMgGtT]?i?[bB])$`)
	m := re.FindStringSubmatch(s)
	if m == nil {
		return 0, false
	}
	v, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0, false
	}
	switch strings.ToLower(m[2]) {
	case "b":
	case "kb", "kib":
		v /= 1000
	case "mb", "mib":
	case "gb", "gib":
		v *= 1000
	case "tb", "tib":
		v *= 1000 * 1000
	default:
		return 0, false
	}
	return v, true
}

// parseDockerStats parses `docker stats --no-stream` TSV:
// name, cpu%, mem usage, net io, block io.
func parseDockerStats(out string) map[string][2]*float64 {
	stats := map[string][2]*float64{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Split(line, "\t")
		if len(f) < 3 || strings.TrimSpace(f[0]) == "" {
			continue
		}
		var cpu, mem *float64
		if v, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(f[1]), "%"), 64); err == nil {
			cpu = &v
		}
		used := strings.TrimSpace(strings.Split(f[2], "/")[0])
		if v, ok := parseDockerSizeMB(used); ok {
			mem = &v
		}
		stats[strings.TrimPrefix(strings.TrimSpace(f[0]), "/")] = [2]*float64{cpu, mem}
	}
	return stats
}

type dockerInspectEntry struct {
	Name            string `json:"Name"`
	NetworkSettings struct {
		Networks map[string]struct {
			IPAddress string `json:"IPAddress"`
		} `json:"Networks"`
	} `json:"NetworkSettings"`
}

// enrichContainers adds stats/IPs to containers when Docker reports
// them. Failures are silent (fields stay omitted) — listing must not
// break because stats/inspect is unavailable.
func (p *Provisioner) enrichContainers(ctx context.Context, containers []DockerContainer) {
	if len(containers) == 0 {
		return
	}
	if out, err := p.run(ctx, "", dockerBin(), "stats", "--no-stream", "--format",
		"{{.Name}}\t{{.CPUPerc}}\t{{.MemUsage}}\t{{.NetIO}}\t{{.BlockIO}}"); err == nil {
		stats := parseDockerStats(out)
		for i := range containers {
			if s, ok := stats[containers[i].Name]; ok {
				containers[i].CPUPercent, containers[i].MemoryMB = s[0], s[1]
			}
		}
	}
	ids := make([]string, 0, len(containers))
	for _, c := range containers {
		ids = append(ids, c.ID)
	}
	if out, err := p.run(ctx, "", dockerBin(), append([]string{"inspect"}, ids...)...); err == nil {
		var entries []dockerInspectEntry
		if json.Unmarshal([]byte(out), &entries) == nil {
			byName := map[string]dockerInspectEntry{}
			for _, e := range entries {
				byName[strings.TrimPrefix(e.Name, "/")] = e
			}
			for i := range containers {
				e, ok := byName[containers[i].Name]
				if !ok {
					continue
				}
				nets := make([]string, 0, len(e.NetworkSettings.Networks))
				for name := range e.NetworkSettings.Networks {
					nets = append(nets, name)
				}
				sort.Strings(nets)
				for _, name := range nets {
					ip := e.NetworkSettings.Networks[name].IPAddress
					if ip != "" {
						containers[i].IP = ip
						containers[i].Network = name + " · " + ip
						break
					}
					if containers[i].Network == "" {
						containers[i].Network = name
					}
				}
			}
		}
	}
}

// --- compose YAML validation --------------------------------------------------

// validateComposeYAML rejects dangerous compose features. It is a
// conservative line-based checker (no YAML dependency): anything it
// cannot prove safe in the dangerous categories is refused, with a
// message naming the offending line. Named volumes, stack-relative
// bind paths (./data:/data), published unprivileged ports and
// ordinary services pass.
func validateComposeYAML(yaml string) error {
	if len(yaml) > 64<<10 {
		return fmt.Errorf("compose YAML is too large (max 64 KiB)")
	}
	if strings.Contains(yaml, "\t") {
		// YAML forbids tabs for indentation; refuse rather than guess.
		return fmt.Errorf("compose YAML must use spaces, not tabs")
	}
	lines := strings.Split(yaml, "\n")
	hasServices, serviceCount := false, 0
	inServices := false
	for i, raw := range lines {
		line := strings.TrimRight(raw, " \r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " "))
		if indent == 0 {
			inServices = strings.HasPrefix(trimmed, "services:")
			if inServices {
				hasServices = true
			}
			// Top-level x- extensions are fine; other top-level keys
			// are checked by the generic rules below.
		} else if inServices && indent == 2 && strings.HasSuffix(trimmed, ":") &&
			!strings.Contains(trimmed, " ") {
			serviceCount++
		}
		key, value, _ := strings.Cut(trimmed, ":")
		key = strings.TrimSpace(strings.TrimPrefix(key, "- "))
		value = strings.TrimSpace(strings.Trim(value, `"'`))
		lowerVal := strings.ToLower(value)
		bad := func(why string) error {
			return fmt.Errorf("compose line %d: %s (%s)", i+1, why, trimmed)
		}
		switch key {
		case "privileged":
			if lowerVal == "true" {
				return bad("privileged containers are not allowed")
			}
		case "network_mode":
			if lowerVal == "host" || strings.HasPrefix(lowerVal, "container:") ||
				strings.HasPrefix(lowerVal, "service:") {
				return bad("network_mode host/container/service is not allowed")
			}
		case "pid", "ipc", "cgroup", "uts":
			if lowerVal == "host" {
				return bad(key + ": host is not allowed")
			}
		case "devices", "device_cgroup_rules", "cap_add", "security_opt",
			"sysctls", "external_links", "credential_spec", "runtime":
			return bad(key + " is not allowed in panel stacks")
		case "env_file":
			if strings.HasPrefix(value, "/") || strings.Contains(value, "..") {
				return bad("env_file must be a file inside the stack directory")
			}
		case "context", "build":
			// Build context (short "build: <path>" or long
			// "context: <path>"): stack-relative only, never a
			// URL or host path. Empty value = long syntax follows.
			if value != "" && value != "." && !strings.HasPrefix(value, "./") {
				return bad("build context must be inside the stack directory (./...)")
			}
		case "dockerfile":
			if strings.HasPrefix(value, "/") || strings.Contains(value, "..") {
				return bad("dockerfile must be inside the build context")
			}
		case "source":
			// Long-syntax volume source.
			if strings.HasPrefix(value, "/") || strings.HasPrefix(value, "~") ||
				strings.Contains(value, "..") {
				return bad("host bind mounts are not allowed (use a named volume)")
			}
		}
		// Short-syntax volumes: "- /host/path:/container" or "- ~/x:/y"
		// or "- ../x:/y". Named volumes (name:/path) and stack-relative
		// (./data:/path) are allowed.
		if strings.HasPrefix(trimmed, "- ") {
			item := strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "- ")), `"'`)
			if src, _, ok := strings.Cut(item, ":"); ok {
				if strings.HasPrefix(src, "/") || strings.HasPrefix(src, "~") ||
					strings.HasPrefix(src, "../") || src == ".." {
					return bad("host bind mounts are not allowed (use a named volume or ./relative path)")
				}
				// Published ports "8081:80" / "127.0.0.1:8081:80".
				if hostPort, isPort := composeHostPort(item); isPort {
					if hostPort < 1024 {
						return bad("publishing a privileged host port (<1024) is not allowed")
					}
					switch hostPort {
					case 2087, 2083, 8080, 8090, 8091, 8443: // rc24 panel ports + legacy/API/app-auth/mTLS
						return bad(fmt.Sprintf("host port %d is reserved for the panel", hostPort))
					}
				}
			}
		}
		// Long-syntax published port.
		if key == "published" {
			if n, err := strconv.Atoi(value); err == nil && n < 1024 {
				return bad("publishing a privileged host port (<1024) is not allowed")
			}
		}
	}
	if !hasServices || serviceCount == 0 {
		return fmt.Errorf("compose YAML must define at least one service under services:")
	}
	return nil
}

// composeHostPort extracts the host port from a short-syntax port
// mapping, reporting whether the item looks like one.
func composeHostPort(item string) (int, bool) {
	// Strip protocol suffix /tcp /udp.
	item = strings.TrimSuffix(strings.TrimSuffix(item, "/tcp"), "/udp")
	parts := strings.Split(item, ":")
	var host string
	switch len(parts) {
	case 2:
		host = parts[0]
	case 3: // ip:host:container
		host = parts[1]
	default:
		return 0, false
	}
	// Container side must be numeric too (else it's a volume).
	if _, err := strconv.Atoi(parts[len(parts)-1]); err != nil {
		return 0, false
	}
	n, err := strconv.Atoi(host)
	if err != nil {
		return 0, false
	}
	return n, true
}

// --- stack model --------------------------------------------------------------

type DockerStack struct {
	Name        string            `json:"name"`
	Project     string            `json:"project"`
	Source      string            `json:"source"` // panel | compose
	Status      string            `json:"status"` // running | partial | stopped | not_created
	Running     int               `json:"running"`
	Total       int               `json:"total"`
	Containers  []DockerContainer `json:"containers"`
	ComposeFile string            `json:"compose_file,omitempty"`
}

// panelStackDirs lists stack names created by the panel (dirs under
// the stack root containing a compose file).
func panelStackDirs() map[string]string {
	out := map[string]string{}
	entries, err := os.ReadDir(dockerStackRoot())
	if err != nil {
		return out
	}
	for _, e := range entries {
		if !e.IsDir() || !stackNameRe.MatchString(e.Name()) {
			continue
		}
		for _, cand := range []string{"docker-compose.yml", "docker-compose.yaml", "compose.yml", "compose.yaml"} {
			p := filepath.Join(dockerStackRoot(), e.Name(), cand)
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				out[e.Name()] = p
				break
			}
		}
		// from-git stacks may keep the compose file in a subpath;
		// recorded in .lirapanel-compose-path by the create handler.
		if _, ok := out[e.Name()]; !ok {
			if data, err := os.ReadFile(filepath.Join(dockerStackRoot(), e.Name(), ".lirapanel-compose-path")); err == nil {
				rel := strings.TrimSpace(string(data))
				if rel != "" && !strings.Contains(rel, "..") && !filepath.IsAbs(rel) {
					out[e.Name()] = filepath.Join(dockerStackRoot(), e.Name(), rel)
				}
			}
		}
	}
	return out
}

// groupStacks groups containers by compose project label and merges
// panel-created stacks that have no containers yet.
func groupStacks(containers []DockerContainer) []DockerStack {
	byName := map[string]*DockerStack{}
	panel := panelStackDirs()
	get := func(name string) *DockerStack {
		if s, ok := byName[name]; ok {
			return s
		}
		s := &DockerStack{Name: name, Project: name, Source: "compose",
			Containers: []DockerContainer{}}
		if cf, ok := panel[name]; ok {
			s.Source = "panel"
			s.ComposeFile = cf
		}
		byName[name] = s
		return s
	}
	for _, c := range containers {
		if c.ComposeProject == "" {
			continue
		}
		s := get(c.ComposeProject)
		s.Containers = append(s.Containers, c)
	}
	for name := range panel {
		get(name)
	}
	out := []DockerStack{}
	for _, s := range byName {
		s.Total = len(s.Containers)
		for _, c := range s.Containers {
			if c.State == "running" {
				s.Running++
			}
		}
		switch {
		case s.Total == 0:
			s.Status = "not_created"
		case s.Running == s.Total:
			s.Status = "running"
		case s.Running > 0:
			s.Status = "partial"
		default:
			s.Status = "stopped"
		}
		sort.Slice(s.Containers, func(i, j int) bool {
			return s.Containers[i].Name < s.Containers[j].Name
		})
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// --- handlers -----------------------------------------------------------------

func (a *app) handleDockerStacks(w http.ResponseWriter, r *http.Request) {
	prov := a.prov
	if prov == nil {
		prov = NewProvisioner(provConfigFromEnv())
	}
	containers, _, _, err := prov.DockerList(r.Context())
	if err != nil {
		// Honest not-installed, still 200 like GET /docker so the UI
		// can show the install hint instead of an error banner.
		writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
			"installed": false, "error": err.Error(), "stacks": []any{},
			"hint": "Install Docker with: curl -fsSL https://lirapanel.com/release/install.sh | sudo bash -s -- --with-docker",
		}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"installed": true, "stacks": groupStacks(containers),
		"containers": containers,
	}})
}

func (a *app) handleDockerStackCreate(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	var body struct {
		Name        string `json:"name"`
		ComposeYAML string `json:"compose_yaml"`
		Compose     string `json:"compose"`
		YAML        string `json:"yaml"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	yaml := body.ComposeYAML
	if yaml == "" {
		yaml = body.Compose
	}
	if yaml == "" {
		yaml = body.YAML
	}
	name := strings.ToLower(strings.TrimSpace(body.Name))
	if err := a.createStack(r.Context(), name, yaml); err != nil {
		a.job(actor.OrganizationID, "docker.stack.create", name, "failed", err.Error())
		writeError(w, r, http.StatusBadGateway, "provision_failed", err.Error())
		return
	}
	a.job(actor.OrganizationID, "docker.stack.create", name, "succeeded", "Stack created from compose YAML")
	writeJSON(w, http.StatusCreated, map[string]any{
		"data":    map[string]any{"name": name, "project": name},
		"message": "Stack " + name + " created and started (docker compose up -d).",
	})
}

// createStack validates + writes the compose file and runs compose up.
func (a *app) createStack(ctx context.Context, name, yaml string) error {
	if !stackNameRe.MatchString(name) {
		return fmt.Errorf("stack name must be lowercase letters/numbers/-/_ (max 64 chars)")
	}
	if strings.TrimSpace(yaml) == "" {
		return fmt.Errorf("compose_yaml is required")
	}
	if err := validateComposeYAML(yaml); err != nil {
		return err
	}
	if !a.requireProvSilent() {
		return fmt.Errorf("Docker stacks need the real server install (demo mode)")
	}
	if err := dockerAvailable(ctx); err != nil {
		return err
	}
	compose := a.prov.composeArgv(ctx)
	if compose == nil {
		return fmt.Errorf("Docker Compose is not available (no `docker compose` plugin or docker-compose binary). Install docker-compose-plugin, then retry")
	}
	dir := filepath.Join(dockerStackRoot(), name)
	if _, err := os.Stat(dir); err == nil {
		return fmt.Errorf("stack %q already exists — remove it first or choose another name", name)
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	composeFile := filepath.Join(dir, "docker-compose.yml")
	if err := os.WriteFile(composeFile, []byte(yaml), 0o600); err != nil {
		return err
	}
	args := append(append([]string{}, compose[1:]...),
		"-p", name, "-f", composeFile, "--project-directory", dir, "up", "-d")
	if out, err := a.prov.runLong(ctx, 10*time.Minute, compose[0], args...); err != nil {
		return fmt.Errorf("docker compose up failed (files kept in %s for inspection): %v: %s",
			dir, err, tailLinesText(strings.TrimSpace(out), 20))
	}
	return nil
}

func (a *app) requireProvSilent() bool { return a.prov != nil }

func (a *app) handleDockerStackFromGit(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	var body struct {
		Name          string `json:"name"`
		GitURL        string `json:"git_url"`
		RepositoryURL string `json:"repository_url"`
		RepoURL       string `json:"repo_url"`
		Branch        string `json:"branch"`
		ComposePath   string `json:"compose_path"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	repoURL := body.GitURL
	if repoURL == "" {
		repoURL = body.RepositoryURL
	}
	if repoURL == "" {
		repoURL = body.RepoURL
	}
	name := strings.ToLower(strings.TrimSpace(body.Name))
	if err := a.createStackFromGit(r.Context(), name, repoURL, body.Branch, body.ComposePath); err != nil {
		a.job(actor.OrganizationID, "docker.stack.from_git", name, "failed", err.Error())
		writeError(w, r, http.StatusBadGateway, "provision_failed", err.Error())
		return
	}
	a.job(actor.OrganizationID, "docker.stack.from_git", name, "succeeded", "Stack cloned from "+repoURL)
	writeJSON(w, http.StatusCreated, map[string]any{
		"data":    map[string]any{"name": name, "project": name},
		"message": "Stack " + name + " cloned and started (docker compose up -d).",
	})
}

func (a *app) createStackFromGit(ctx context.Context, name, repoURL, branch, composePath string) error {
	if !stackNameRe.MatchString(name) {
		return fmt.Errorf("stack name must be lowercase letters/numbers/-/_ (max 64 chars)")
	}
	// Public https repos on the known hosts only, same rule as Git
	// deployments (validateRepoURL): no credentials, no private repos.
	if !strings.HasSuffix(strings.TrimSpace(repoURL), ".git") {
		repoURL = strings.TrimSpace(repoURL) + ".git"
	}
	if err := validateRepoURL(repoURL); err != nil {
		return err
	}
	if branch == "" {
		branch = "main"
	}
	if err := validateBranch(branch); err != nil {
		return err
	}
	if composePath == "" {
		composePath = "docker-compose.yml"
	}
	composePath = filepath.Clean(composePath)
	if filepath.IsAbs(composePath) || strings.HasPrefix(composePath, "..") ||
		!(strings.HasSuffix(composePath, ".yml") || strings.HasSuffix(composePath, ".yaml")) {
		return fmt.Errorf("compose_path must be a relative .yml/.yaml path inside the repository")
	}
	if !a.requireProvSilent() {
		return fmt.Errorf("Docker stacks need the real server install (demo mode)")
	}
	if err := dockerAvailable(ctx); err != nil {
		return err
	}
	compose := a.prov.composeArgv(ctx)
	if compose == nil {
		return fmt.Errorf("Docker Compose is not available (no `docker compose` plugin or docker-compose binary)")
	}
	if _, err := exec.LookPath(gitBin()); err != nil {
		return fmt.Errorf("git is not installed on this server (LIRA_GIT_BIN=%s)", gitBin())
	}
	dir := filepath.Join(dockerStackRoot(), name)
	if _, err := os.Stat(dir); err == nil {
		return fmt.Errorf("stack %q already exists — remove it first or choose another name", name)
	}
	if err := os.MkdirAll(dockerStackRoot(), 0o750); err != nil {
		return err
	}
	if out, err := a.prov.runLong(ctx, 5*time.Minute, gitBin(),
		"clone", "--depth", "1", "--branch", branch, repoURL, dir); err != nil {
		_ = os.RemoveAll(dir)
		return fmt.Errorf("git clone failed (is the repository public and the branch correct?): %v: %s",
			err, tailLinesText(strings.TrimSpace(out), 10))
	}
	composeFile := filepath.Join(dir, composePath)
	data, err := os.ReadFile(composeFile)
	if err != nil {
		_ = os.RemoveAll(dir)
		return fmt.Errorf("compose file %s not found in the repository — check compose_path", composePath)
	}
	if err := validateComposeYAML(string(data)); err != nil {
		_ = os.RemoveAll(dir)
		return fmt.Errorf("repository compose file rejected: %w", err)
	}
	// Record a non-default compose path so later actions find it.
	if composePath != "docker-compose.yml" {
		_ = os.WriteFile(filepath.Join(dir, ".lirapanel-compose-path"),
			[]byte(composePath+"\n"), 0o600)
	}
	args := append(append([]string{}, compose[1:]...),
		"-p", name, "-f", composeFile, "--project-directory", dir, "up", "-d")
	if out, err := a.prov.runLong(ctx, 10*time.Minute, compose[0], args...); err != nil {
		return fmt.Errorf("docker compose up failed (clone kept in %s for inspection): %v: %s",
			dir, err, tailLinesText(strings.TrimSpace(out), 20))
	}
	return nil
}

func (a *app) handleDockerStackAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor := userFrom(r.Context())
		name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
		// rc13: delete stack with or without volumes (the project owner).
		deleteVolumes := r.URL.Query().Get("delete_volumes") == "true"
		if action == "remove" && r.Body != nil {
			var body struct {
				DeleteVolumes bool `json:"delete_volumes"`
			}
			if json.NewDecoder(r.Body).Decode(&body) == nil && body.DeleteVolumes {
				deleteVolumes = true
			}
		}
		if err := a.stackActionVolumes(r.Context(), name, action, deleteVolumes); err != nil {
			a.job(actor.OrganizationID, "docker.stack."+action, name, "failed", err.Error())
			writeError(w, r, http.StatusBadGateway, "provision_failed", err.Error())
			return
		}
		a.job(actor.OrganizationID, "docker.stack."+action, name, "succeeded", "Stack "+action+" done")
		writeJSON(w, http.StatusOK, map[string]any{"ok": true,
			"message": "Stack " + name + ": " + action + " done"})
	}
}

// stackAction runs start/stop/restart/remove for a stack. Panel
// stacks go through docker compose with their compose file;
// external stacks (labels only) act on their containers directly.
// Remove deletes containers (and, for panel stacks, the stack
// directory); named volumes are kept.
func (a *app) stackAction(ctx context.Context, name, action string) error {
	return a.stackActionVolumes(ctx, name, action, false)
}
func (a *app) stackActionVolumes(ctx context.Context, name, action string, deleteVolumes bool) error {
	if !stackNameRe.MatchString(name) {
		return fmt.Errorf("invalid stack name %q", name)
	}
	switch action {
	case "start", "stop", "restart", "remove":
	default:
		return fmt.Errorf("unsupported stack action %q", action)
	}
	if !a.requireProvSilent() {
		return fmt.Errorf("Docker stacks need the real server install (demo mode)")
	}
	if err := dockerAvailable(ctx); err != nil {
		return err
	}
	panel := panelStackDirs()
	composeFile, isPanel := panel[name]
	if isPanel {
		if compose := a.prov.composeArgv(ctx); compose != nil {
			dir := filepath.Join(dockerStackRoot(), name)
			verb := map[string][]string{
				"start": {"up", "-d"}, "stop": {"stop"},
				"restart": {"restart"}, "remove": {"down"},
			}[action]
			if action == "remove" && deleteVolumes {
				verb = []string{"down", "-v"}
			}
			args := append(append([]string{}, compose[1:]...),
				"-p", name, "-f", composeFile, "--project-directory", dir)
			args = append(args, verb...)
			if out, err := a.prov.runLong(ctx, 10*time.Minute, compose[0], args...); err != nil {
				return fmt.Errorf("docker compose %s failed: %v: %s", verb[0], err,
					tailLinesText(strings.TrimSpace(out), 20))
			}
			if action == "remove" {
				// Containers/network are down; drop panel files too.
				// Named volumes survive (compose down without -v).
				return os.RemoveAll(dir)
			}
			return nil
		}
		if action == "remove" {
			return fmt.Errorf("Docker Compose is not available, so the panel stack cannot be removed cleanly")
		}
		// Fall through to container-level action.
	}
	containers, _, _, err := a.prov.DockerList(ctx)
	if err != nil {
		return err
	}
	var ids []string
	for _, c := range containers {
		if c.ComposeProject == name {
			ids = append(ids, c.ID)
		}
	}
	if len(ids) == 0 {
		if isPanel && action == "remove" {
			return os.RemoveAll(filepath.Join(dockerStackRoot(), name))
		}
		return fmt.Errorf("stack %q not found (no containers with compose project %q)", name, name)
	}
	verb := action
	if action == "remove" {
		verb = "rm"
	}
	args := []string{verb}
	if action == "remove" {
		args = append(args, "-f")
	}
	args = append(args, ids...)
	if _, err := a.prov.runLong(ctx, 5*time.Minute, dockerBin(), args...); err != nil {
		return err
	}
	if action == "remove" && deleteVolumes {
		// External stack: drop its named volumes by compose label.
		if out, err := a.prov.runLong(ctx, time.Minute, dockerBin(), "volume", "ls", "-q",
			"--filter", "label=com.docker.compose.project="+name); err == nil {
			for _, v := range strings.Fields(out) {
				_, _ = a.prov.runLong(ctx, time.Minute, dockerBin(), "volume", "rm", v)
			}
		}
	}
	if action == "remove" && isPanel {
		return os.RemoveAll(filepath.Join(dockerStackRoot(), name))
	}
	return nil
}
