// SPDX-License-Identifier: AGPL-3.0-only
package main

// rc2 Docker Compose stacks + Service Monitor metrics tests, with a
// stub docker binary (arg arrays recorded, no daemon needed).

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// stubDockerStacks installs a docker stub that reports two compose
// containers (shop-web-1, shop-db-1) plus stats/inspect, and records
// every invocation in docker.args.
func stubDockerStacks(t *testing.T, dir string) string {
	t.Helper()
	bin := filepath.Join(dir, "bin")
	_ = os.MkdirAll(bin, 0o755)
	stub := filepath.Join(bin, "docker")
	script := `#!/bin/sh
echo "$@" >> ` + filepath.Join(dir, "docker.args") + `
case "$1" in
  version) echo "27.0.0" ;;
  compose) echo "Docker Compose version v2.29.0" ;;
  ps) printf 'aaa111\tshop-web-1\tnginx:alpine\tUp 3 days\trunning\t0.0.0.0:8081->80/tcp\tcom.docker.compose.project=shop,com.docker.compose.service=web\t12MB (virtual 142MB)\nbbb222\tshop-db-1\tmariadb:11\tUp 3 days\trunning\t0.0.0.0:3307->3306/tcp\tcom.docker.compose.project=shop,com.docker.compose.service=db\t300MB (virtual 1240MB)\nccc333\tredis-cache\tredis:7-alpine\tUp 5 days\trunning\t0.0.0.0:6379->6379/tcp\t\t2MB (virtual 58MB)\n' ;;
  stats) printf 'shop-web-1\t6.00%%\t84MiB / 2GiB\t1.2MB / 3.4MB\t0B / 4kB\nshop-db-1\t9.50%%\t512MiB / 2GiB\t2MB / 1MB\t10MB / 20MB\n' ;;
  inspect) printf '[{"Name":"/shop-web-1","NetworkSettings":{"Networks":{"shop_default":{"IPAddress":"172.20.0.3"}}}},{"Name":"/shop-db-1","NetworkSettings":{"Networks":{"shop_default":{"IPAddress":"172.20.0.2"}}}}]' ;;
  images) printf 'nginx\talpine\timg123\t43MB\n' ;;
  volume) printf 'shop_db-data\tlocal\n' ;;
  logs) echo "container log line" ;;
  *) echo "ok" ;;
esac
exit 0
`
	if err := os.WriteFile(stub, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LIRA_DOCKER_BIN", stub)
	t.Setenv("LIRA_DOCKER_STACK_ROOT", filepath.Join(dir, "stacks"))
	return stub
}

func TestRC2DockerStacksListAndEnrichment(t *testing.T) {
	h, _, dir := testAppV5(t)
	stubDockerStacks(t, dir)
	admin := login(t, h, "admin@lirapanel.local")

	// GET /docker containers carry stack labels + stats/IPs.
	code, out := do(t, h, "GET", "/api/v1/docker", admin, "")
	if code != 200 {
		t.Fatalf("docker list %d %v", code, out)
	}
	containers := out["data"].(map[string]any)["containers"].([]any)
	var web map[string]any
	for _, c := range containers {
		if c.(map[string]any)["name"] == "shop-web-1" {
			web = c.(map[string]any)
		}
	}
	if web == nil || web["compose_project"] != "shop" || web["compose_service"] != "web" {
		t.Fatalf("compose labels missing: %v", web)
	}
	if web["cpu_percent"].(float64) != 6 || web["memory_mb"].(float64) != 84 ||
		web["disk_mb"].(float64) != 142 || web["ip"] != "172.20.0.3" ||
		!strings.Contains(web["network"].(string), "shop_default") {
		t.Fatalf("stats/IP enrichment missing: %v", web)
	}

	// GET /docker/stacks groups by compose project.
	code, out = do(t, h, "GET", "/api/v1/docker/stacks", admin, "")
	data := out["data"].(map[string]any)
	if code != 200 || data["installed"] != true {
		t.Fatalf("stacks list %d %v", code, out)
	}
	stacks := data["stacks"].([]any)
	if len(stacks) != 1 {
		t.Fatalf("expected 1 stack, got %v", stacks)
	}
	shop := stacks[0].(map[string]any)
	if shop["name"] != "shop" || shop["running"].(float64) != 2 ||
		shop["total"].(float64) != 2 || shop["status"] != "running" ||
		len(shop["containers"].([]any)) != 2 {
		t.Fatalf("shop stack wrong: %v", shop)
	}
}

func TestRC2DockerStackCreateValidateAndActions(t *testing.T) {
	h, _, dir := testAppV5(t)
	stubDockerStacks(t, dir)
	admin := login(t, h, "admin@lirapanel.local")
	cust := login(t, h, "customer@lirapanel.local")

	good := "services:\n  web:\n    image: nginx:alpine\n    ports:\n      - \"8081:80\"\n    volumes:\n      - web-data:/usr/share/nginx/html\nvolumes:\n  web-data:\n"
	code, out := doJSON(t, h, "POST", "/api/v1/docker/stacks", admin,
		map[string]any{"name": "mysite", "compose_yaml": good, "compose": good, "yaml": good})
	if code != 201 {
		t.Fatalf("create stack %d %v", code, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "stacks", "mysite", "docker-compose.yml")); err != nil {
		t.Fatalf("compose file not written: %v", err)
	}
	args, _ := os.ReadFile(filepath.Join(dir, "docker.args"))
	if !strings.Contains(string(args), "compose -p mysite") ||
		!strings.Contains(string(args), "up -d") {
		t.Fatalf("compose up not invoked via arg array: %s", args)
	}
	// Duplicate name refused.
	code, _ = doJSON(t, h, "POST", "/api/v1/docker/stacks", admin,
		map[string]any{"name": "mysite", "compose_yaml": good})
	if code == 201 {
		t.Fatal("duplicate stack should be refused")
	}
	// Customer cannot create stacks.
	code, _ = doJSON(t, h, "POST", "/api/v1/docker/stacks", cust,
		map[string]any{"name": "evil", "compose_yaml": good})
	if code != 403 {
		t.Fatalf("customer create stack: got %d want 403", code)
	}
	// Dangerous YAML refused, nothing written.
	for name, yaml := range map[string]string{
		"priv":  "services:\n  x:\n    image: alpine\n    privileged: true\n",
		"hostn": "services:\n  x:\n    image: alpine\n    network_mode: host\n",
		"bind":  "services:\n  x:\n    image: alpine\n    volumes:\n      - /etc:/host-etc\n",
		"bind2": "services:\n  x:\n    image: alpine\n    volumes:\n      - type: bind\n        source: /root/.ssh\n        target: /ssh\n",
		"cap":   "services:\n  x:\n    image: alpine\n    cap_add:\n      - SYS_ADMIN\n",
		"port":  "services:\n  x:\n    image: nginx\n    ports:\n      - \"80:80\"\n",
		"panel": "services:\n  x:\n    image: nginx\n    ports:\n      - \"8080:80\"\n",
		"empty": "volumes:\n  data:\n",
	} {
		code, out = doJSON(t, h, "POST", "/api/v1/docker/stacks", admin,
			map[string]any{"name": name, "compose_yaml": yaml})
		if code == 201 {
			t.Fatalf("dangerous stack %s accepted: %v", name, out)
		}
		if _, err := os.Stat(filepath.Join(dir, "stacks", name)); !os.IsNotExist(err) {
			t.Fatalf("dangerous stack %s left files behind", name)
		}
	}
	// Stack actions go through compose with the panel compose file.
	for _, action := range []string{"stop", "start", "restart"} {
		code, out = do(t, h, "POST", "/api/v1/docker/stacks/mysite/"+action, admin, `{}`)
		if code != 200 {
			t.Fatalf("stack %s %d %v", action, code, out)
		}
	}
	// External stack (labels only) action hits its containers.
	code, out = do(t, h, "POST", "/api/v1/docker/stacks/shop/restart", admin, `{}`)
	if code != 200 {
		t.Fatalf("external stack restart %d %v", code, out)
	}
	args, _ = os.ReadFile(filepath.Join(dir, "docker.args"))
	if !strings.Contains(string(args), "restart aaa111 bbb222") {
		t.Fatalf("external stack should restart its containers: %s", args)
	}
	// Remove panel stack: compose down + directory gone.
	code, out = do(t, h, "POST", "/api/v1/docker/stacks/mysite/remove", admin, `{}`)
	if code != 200 {
		t.Fatalf("stack remove %d %v", code, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "stacks", "mysite")); !os.IsNotExist(err) {
		t.Fatal("panel stack directory should be removed")
	}
	args, _ = os.ReadFile(filepath.Join(dir, "docker.args"))
	if !strings.Contains(string(args), "down") {
		t.Fatalf("compose down not invoked: %s", args)
	}
	// Unknown stack action 502s honestly.
	code, _ = do(t, h, "POST", "/api/v1/docker/stacks/nope/stop", admin, `{}`)
	if code == 200 {
		t.Fatal("unknown stack stop should fail")
	}
}

func TestRC2DockerStackFromGit(t *testing.T) {
	h, _, dir := testAppV5(t)
	stubDockerStacks(t, dir)
	// Stub git: clone creates the target dir with a compose file.
	bin := filepath.Join(dir, "bin")
	gitStub := filepath.Join(bin, "git")
	script := `#!/bin/sh
echo "$@" >> ` + filepath.Join(dir, "git.args") + `
# last argument is the target directory
for last; do :; done
mkdir -p "$last"
printf 'services:\n  web:\n    image: nginx:alpine\n    ports:\n      - "8082:80"\n' > "$last/docker-compose.yml"
exit 0
`
	if err := os.WriteFile(gitStub, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LIRA_GIT_BIN", gitStub)
	admin := login(t, h, "admin@lirapanel.local")
	code, out := doJSON(t, h, "POST", "/api/v1/docker/stacks/from-git", admin, map[string]any{
		"name": "fromgit", "git_url": "https://github.com/example/app",
		"repository_url": "https://github.com/example/app", "repo_url": "https://github.com/example/app",
		"branch": "main", "compose_path": "docker-compose.yml",
	})
	if code != 201 {
		t.Fatalf("from-git %d %v", code, out)
	}
	gitArgs, _ := os.ReadFile(filepath.Join(dir, "git.args"))
	if !strings.Contains(string(gitArgs), "clone --depth 1 --branch main https://github.com/example/app.git") {
		t.Fatalf("git clone args: %s", gitArgs)
	}
	// Credential-bearing / non-allowlisted repo URLs refused.
	code, _ = doJSON(t, h, "POST", "/api/v1/docker/stacks/from-git", admin, map[string]any{
		"name": "evil", "git_url": "https://token@github.com/example/app.git", "branch": "main",
	})
	if code == 201 {
		t.Fatal("repo URL with credentials must be refused")
	}
	code, _ = doJSON(t, h, "POST", "/api/v1/docker/stacks/from-git", admin, map[string]any{
		"name": "evil2", "git_url": "https://169.254.169.254/app.git", "branch": "main",
	})
	if code == 201 {
		t.Fatal("non-allowlisted repo host must be refused")
	}
	// compose_path escape refused.
	code, _ = doJSON(t, h, "POST", "/api/v1/docker/stacks/from-git", admin, map[string]any{
		"name": "evil3", "git_url": "https://github.com/example/app.git",
		"branch": "main", "compose_path": "../../etc/docker-compose.yml",
	})
	if code == 201 {
		t.Fatal("compose_path traversal must be refused")
	}
}

func TestRC2DockerStacksNotInstalledHonest(t *testing.T) {
	h, _, dir := testAppV5(t)
	t.Setenv("LIRA_DOCKER_BIN", filepath.Join(dir, "no-docker-here"))
	t.Setenv("LIRA_DOCKER_STACK_ROOT", filepath.Join(dir, "stacks"))
	admin := login(t, h, "admin@lirapanel.local")
	code, out := do(t, h, "GET", "/api/v1/docker/stacks", admin, "")
	data := out["data"].(map[string]any)
	if code != 200 || data["installed"] != false ||
		!strings.Contains(data["error"].(string), "--with-docker") {
		t.Fatalf("not-installed stacks: %d %v", code, out)
	}
	code, _ = doJSON(t, h, "POST", "/api/v1/docker/stacks", admin, map[string]any{
		"name": "x", "compose_yaml": "services:\n  web:\n    image: nginx\n"})
	if code == 201 {
		t.Fatal("create without docker must fail")
	}
}

func TestRC2ComposeValidationUnits(t *testing.T) {
	good := []string{
		"services:\n  web:\n    image: nginx:alpine\n    ports:\n      - \"8081:80\"\n",
		"services:\n  app:\n    build:\n      context: ./app\n    volumes:\n      - ./data:/data\n      - named:/named\n",
		"services:\n  db:\n    image: mariadb:11\n    environment:\n      - MARIADB_ROOT_PASSWORD=secret\n",
	}
	for _, y := range good {
		if err := validateComposeYAML(y); err != nil {
			t.Errorf("good compose rejected: %v\n%s", err, y)
		}
	}
	bad := []string{
		"services:\n  x:\n    image: a\n    devices:\n      - /dev/kvm\n",
		"services:\n  x:\n    image: a\n    pid: host\n",
		"services:\n  x:\n    image: a\n    volumes:\n      - ../secret:/secret\n",
		"services:\n  x:\n    build: https://example.com/repo.git\n",
		"services:\n  x:\n    image: a\n    env_file: /etc/passwd\n",
	}
	for _, y := range bad {
		if err := validateComposeYAML(y); err == nil {
			t.Errorf("bad compose accepted:\n%s", y)
		}
	}
}

// --- metrics rc2 ---------------------------------------------------------------

func TestRC2MetricsParsers(t *testing.T) {
	rx, tx := parseNetDev("Inter-| Receive | Transmit\n lo: 1000 1 0 0 0 0 0 0 1000 1 0 0 0 0 0 0\n eth0: 8000000 10 0 0 0 0 0 0 4000000 10 0 0 0 0 0 0\n")
	if rx != 8000000 || tx != 4000000 {
		t.Fatalf("netdev rx/tx = %d/%d", rx, tx)
	}
	rd, wr := parseDiskStats("8 0 sda 100 0 2048 0 50 0 1024 0 0 0 0\n8 1 sda1 100 0 9999 0 50 0 9999 0 0 0 0\n7 0 loop0 1 0 8 0 1 0 8 0 0 0 0\n259 0 nvme0n1 10 0 512 0 10 0 256 0 0 0 0\n")
	if rd != 2048+512 || wr != 1024+256 {
		t.Fatalf("diskstats rd/wr = %d/%d", rd, wr)
	}
	c := countHTTPStatuses("1.2.4.4 - - [15/Dec/2026:10:00:00 +0000] \"GET / HTTP/1.1\" 200 1234\n" +
		"1.2.4.4 - - [15/Dec/2026:10:00:01 +0000] \"GET /x HTTP/1.1\" 301 0\n" +
		"1.2.4.4 - - [15/Dec/2026:10:00:02 +0000] \"GET /y HTTP/1.1\" 404 99\n" +
		"1.2.4.4 - - [15/Dec/2026:10:00:03 +0000] \"POST /z HTTP/1.1\" 502 10\n")
	if c.c2xx != 1 || c.c3xx != 1 || c.c4xx != 1 || c.c5xx != 1 {
		t.Fatalf("http counts %+v", c)
	}
}

func TestRC2MetricsEnrichmentRatesAndHTTP(t *testing.T) {
	dir := t.TempDir()
	netDev := filepath.Join(dir, "dev")
	diskStats := filepath.Join(dir, "diskstats")
	accessLog := filepath.Join(dir, "access.log")
	write := func(path, content string) {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(netDev, " eth0: 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0\n")
	write(diskStats, "8 0 sda 0 0 0 0 0 0 0 0 0 0 0\n")
	write(accessLog, "1.1.1.1 - - [x] \"GET / HTTP/1.1\" 200 10\n1.1.1.1 - - [x] \"GET /a HTTP/1.1\" 500 10\n")
	t.Setenv("LIRA_PROC_NET_DEV", netDev)
	t.Setenv("LIRA_PROC_DISKSTATS", diskStats)
	t.Setenv("LIRA_NGINX_ACCESS_LOG", accessLog)

	metricsMu.Lock()
	prevRate, httpCache = nil, nil
	metricsMu.Unlock()

	t0 := time.Now().UTC()
	m1 := SystemMetrics{CollectedAt: t0}
	enrichMetrics(&m1)
	if m1.NetworkInMbps != nil || m1.DiskIOMbps != nil {
		t.Fatal("first sample must omit rates (no delta yet)")
	}
	if m1.Requests2xx == nil || *m1.Requests2xx != 1 || *m1.Requests5xx != 1 ||
		*m1.RequestsTotal != 2 {
		t.Fatalf("http counts missing: %+v", m1)
	}
	// +8 MB rx, +4 MB tx, +2048 sectors read (1 MiB), +1024 written in 1s.
	write(netDev, " eth0: 8000000 0 0 0 0 0 0 0 4000000 0 0 0 0 0 0 0\n")
	write(diskStats, "8 0 sda 0 0 2048 0 0 0 1024 0 0 0 0\n")
	m2 := SystemMetrics{CollectedAt: t0.Add(time.Second)}
	enrichMetrics(&m2)
	if m2.NetworkInMbps == nil || *m2.NetworkInMbps != 64 || *m2.NetworkOutMbps != 32 {
		t.Fatalf("network rates wrong: in=%v out=%v", m2.NetworkInMbps, m2.NetworkOutMbps)
	}
	if m2.DiskIOMbps == nil || *m2.DiskReadMBps < 1.04 || *m2.DiskReadMBps > 1.05 {
		t.Fatalf("disk io wrong: %+v", m2.DiskIOMbps)
	}
}
