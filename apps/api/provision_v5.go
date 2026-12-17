// SPDX-License-Identifier: AGPL-3.0-only
package main

// v0.5.0 provisioning: Docker (via docker CLI arg arrays, never a shell),
// app-marketplace recipes (download + extract + DB + config), local
// sendmail notification. All binaries env-configurable for stubbed tests.

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// --- Docker ---

func dockerBin() string { return envOr("LIRA_DOCKER_BIN", "docker") }

// dockerAvailable reports whether the docker CLI exists and the daemon
// answers. The error is user-facing and honest.
func dockerAvailable(ctx context.Context) error {
	bin := dockerBin()
	if _, err := exec.LookPath(bin); err != nil {
		return fmt.Errorf("Docker is not installed on this server. Re-run the installer with --with-docker (installs docker.io), then retry")
	}
	p := &Provisioner{cfg: provConfigFromEnv()}
	if _, err := p.run(ctx, "", bin, "version", "--format", "{{.Server.Version}}"); err != nil {
		return fmt.Errorf("Docker CLI found but the daemon is not reachable (is the docker service running?): %v", err)
	}
	return nil
}

var (
	dockerNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
	// Repository must be lowercase (Docker rejects uppercase repos);
	// the tag may contain uppercase. An optional registry host may
	// carry a port: localhost:5000/myimage:latest, ghcr.io/o/i:1.
	dockerImageRe = regexp.MustCompile(`^[a-z0-9]+([._-][a-z0-9]+)*(:[0-9]{1,5})?(/[a-z0-9]+([._/-][a-z0-9]+)*)?(:[a-zA-Z0-9._-]{1,128})?(@sha256:[a-f0-9]{64})?$`)
	envKeyRe      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// validDockerImage validates an image reference without lowercasing
// it first (the old ToLower check let NGINX:ALPINE through, which
// Docker then rejected at run time with a confusing error).
func validDockerImage(image string) bool {
	if image == "" || strings.HasPrefix(image, "-") || !dockerImageRe.MatchString(image) {
		return false
	}
	// A colon in the first component of a multi-component reference
	// is a registry port and must be in range.
	if i := strings.Index(image, "/"); i > 0 {
		if j := strings.Index(image[:i], ":"); j >= 0 {
			port, err := strconv.Atoi(image[j+1 : i])
			if err != nil || port < 1 || port > 65535 {
				return false
			}
		}
	}
	return true
}

// validateContainerSpec rejects anything that could smuggle docker flags:
// no privileged, no host network, no volume mounts, no extra args. Ports
// are host:container numeric pairs; env is KEY=value with a strict key.
func validateContainerSpec(name, image, restart string, ports []string, env map[string]string) error {
	if !dockerNameRe.MatchString(name) {
		return fmt.Errorf("container name must be letters/numbers/._- and start alphanumeric")
	}
	if !validDockerImage(image) {
		return fmt.Errorf("image must look like name, name:tag or registry[:port]/name:tag (repository lowercase)")
	}
	switch restart {
	case "", "no", "always", "unless-stopped", "on-failure":
	default:
		return fmt.Errorf("restart policy must be no, always, unless-stopped or on-failure")
	}
	for _, p := range ports {
		parts := strings.Split(p, ":")
		// v0.7.0: also allow localhost-bound 127.0.0.1:host:container (Ghost).
		if len(parts) == 3 && parts[0] == "127.0.0.1" {
			parts = parts[1:]
		}
		if len(parts) != 2 {
			return fmt.Errorf("port mapping %q must be host:container (example 8081:80) or 127.0.0.1:host:container", p)
		}
		for _, n := range parts {
			v, err := strconv.Atoi(n)
			if err != nil || v < 1 || v > 65535 {
				return fmt.Errorf("port mapping %q has an invalid port", p)
			}
		}
	}
	for k, v := range env {
		if !envKeyRe.MatchString(k) {
			return fmt.Errorf("environment key %q is invalid", k)
		}
		if strings.ContainsAny(v, "\n\r\x00") {
			return fmt.Errorf("environment value for %s contains control characters", k)
		}
	}
	return nil
}

// dockerRunArgs builds the exact arg array for `docker run -d`. Pure and
// unit-tested: privileged/host-network/volume flags can never appear.
func dockerRunArgs(name, image, restart string, ports []string, env map[string]string) []string {
	if restart == "" {
		restart = "unless-stopped"
	}
	args := []string{"run", "-d", "--name", name, "--restart", restart,
		"--security-opt", "no-new-privileges", "--cap-drop", "ALL",
		"--label", "lirapanel.managed=true"}
	for _, p := range ports {
		args = append(args, "-p", p)
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	for i := 0; i < len(keys); i++ {
		for j := i + 1; j < len(keys); j++ {
			if keys[j] < keys[i] {
				keys[i], keys[j] = keys[j], keys[i]
			}
		}
	}
	for _, k := range keys {
		args = append(args, "-e", k+"="+env[k])
	}
	return append(args, image)
}

type DockerContainer struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Image   string `json:"image"`
	Status  string `json:"status"`
	State   string `json:"state"`
	Ports   string `json:"ports"`
	Managed bool   `json:"managed"`
	// rc2 stack/stats enrichment (docker_stacks_rc2.go). Omitted
	// when Docker does not report them.
	ComposeProject string            `json:"compose_project,omitempty"`
	ComposeService string            `json:"compose_service,omitempty"`
	Labels         map[string]string `json:"labels,omitempty"`
	CPUPercent     *float64          `json:"cpu_percent,omitempty"`
	MemoryMB       *float64          `json:"memory_mb,omitempty"`
	DiskMB         *float64          `json:"disk_mb,omitempty"`
	Network        string            `json:"network,omitempty"`
	IP             string            `json:"ip,omitempty"`
}

func parseDockerPS(out string) []DockerContainer {
	var list []DockerContainer
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		f := strings.Split(line, "\t")
		for len(f) < 8 {
			f = append(f, "")
		}
		labels := parseDockerLabels(f[6])
		c := DockerContainer{
			ID: f[0], Name: strings.TrimPrefix(f[1], "/"), Image: f[2],
			Status: f[3], State: f[4], Ports: f[5],
			Managed: labels["lirapanel.managed"] == "true" ||
				labels["velopanel.managed"] == "true",
			ComposeProject: labels["com.docker.compose.project"],
			ComposeService: labels["com.docker.compose.service"],
			Labels:         labels,
		}
		// Size column: "12MB (virtual 142MB)" — report virtual size.
		size := f[7]
		if i := strings.Index(size, "(virtual "); i >= 0 {
			size = strings.TrimSuffix(strings.TrimSpace(size[i+len("(virtual "):]), ")")
		}
		if v, ok := parseDockerSizeMB(size); ok {
			c.DiskMB = &v
		}
		list = append(list, c)
	}
	if list == nil {
		list = []DockerContainer{}
	}
	return list
}

func (p *Provisioner) DockerList(ctx context.Context) (containers []DockerContainer, images, volumes []map[string]any, err error) {
	if err := dockerAvailable(ctx); err != nil {
		return nil, nil, nil, err
	}
	out, err := p.run(ctx, "", dockerBin(), "ps", "-a", "--size", "--format",
		"{{.ID}}\t{{.Names}}\t{{.Image}}\t{{.Status}}\t{{.State}}\t{{.Ports}}\t{{.Labels}}\t{{.Size}}")
	if err != nil {
		return nil, nil, nil, err
	}
	containers = parseDockerPS(out)
	p.enrichContainers(ctx, containers)
	images = []map[string]any{}
	if out, e := p.run(ctx, "", dockerBin(), "images", "--format", "{{.Repository}}\t{{.Tag}}\t{{.ID}}\t{{.Size}}"); e == nil {
		for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
			f := strings.Split(line, "\t")
			if len(f) >= 4 && f[0] != "" {
				images = append(images, map[string]any{"repository": f[0], "tag": f[1], "id": f[2], "size": f[3]})
			}
		}
	}
	volumes = []map[string]any{}
	if out, e := p.run(ctx, "", dockerBin(), "volume", "ls", "--format", "{{.Name}}\t{{.Driver}}"); e == nil {
		for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
			f := strings.Split(line, "\t")
			if len(f) >= 2 && f[0] != "" {
				volumes = append(volumes, map[string]any{"name": f[0], "driver": f[1]})
			}
		}
	}
	return containers, images, volumes, nil
}

func (p *Provisioner) DockerCreate(ctx context.Context, name, image, restart string, ports []string, env map[string]string) (string, error) {
	if err := validateContainerSpec(name, image, restart, ports, env); err != nil {
		return "", err
	}
	if err := dockerAvailable(ctx); err != nil {
		return "", err
	}
	out, err := p.run(ctx, "", dockerBin(), dockerRunArgs(name, image, restart, ports, env)...)
	return strings.TrimSpace(out), err
}

func (p *Provisioner) DockerAction(ctx context.Context, id, action string) (string, error) {
	if !dockerNameRe.MatchString(id) {
		return "", fmt.Errorf("invalid container id/name")
	}
	switch action {
	case "start", "stop", "restart":
	default:
		return "", fmt.Errorf("unsupported container action %q", action)
	}
	if err := dockerAvailable(ctx); err != nil {
		return "", err
	}
	return p.run(ctx, "", dockerBin(), action, id)
}

func (p *Provisioner) DockerRemove(ctx context.Context, id string, force bool) (string, error) {
	if !dockerNameRe.MatchString(id) {
		return "", fmt.Errorf("invalid container id/name")
	}
	if err := dockerAvailable(ctx); err != nil {
		return "", err
	}
	args := []string{"rm"}
	if force {
		args = append(args, "-f")
	}
	return p.run(ctx, "", dockerBin(), append(args, id)...)
}

func (p *Provisioner) DockerLogs(ctx context.Context, id string, tail int) (string, error) {
	if !dockerNameRe.MatchString(id) {
		return "", fmt.Errorf("invalid container id/name")
	}
	if tail <= 0 || tail > 1000 {
		tail = 200
	}
	if err := dockerAvailable(ctx); err != nil {
		return "", err
	}
	return p.run(ctx, "", dockerBin(), "logs", "--tail", strconv.Itoa(tail), id)
}

// --- Marketplace recipes ---

type AppRecipe struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Category    string `json:"category"`
	Description string `json:"description"`
	Status      string `json:"status"` // ready, coming
	NeedsDB     bool   `json:"needs_database"`
	URL         string `json:"-"` // download URL (env-overridable per app)
	StripPrefix string `json:"-"`
}

func appCatalog() []AppRecipe {
	return []AppRecipe{
		{ID: "wordpress", Name: "WordPress", Category: "CMS", Status: "ready", NeedsDB: true,
			Description: "The world's most popular CMS. One-click with WP-CLI admin creation."},
		{ID: "joomla", Name: "Joomla", Category: "CMS", Status: "ready", NeedsDB: true,
			Description: "Joomla CMS — files + database + configuration.php written for you; finish the web installer to create the admin.",
			URL:         envOr("LIRA_JOOMLA_URL", "https://downloads.joomla.org/cms/joomla5/5-2-3/Joomla_5-2-3-Stable-Full_Package.zip?format=zip")},
		{ID: "matomo", Name: "Matomo", Category: "Analytics", Status: "ready", NeedsDB: true,
			Description: "Privacy-friendly web analytics. Files + database created; finish setup in the browser wizard.",
			URL:         envOr("LIRA_MATOMO_URL", "https://builds.matomo.org/matomo.zip"), StripPrefix: "matomo/"},
		{ID: "drupal", Name: "Drupal", Category: "CMS", Status: "ready", NeedsDB: true,
			Description: "Drupal CMS — official tarball + MariaDB + settings.php database block written; finish the web installer to create the admin. Needs PHP extensions (gd, mbstring, xml, curl) from the installer.",
			URL:         envOr("LIRA_DRUPAL_URL", "https://www.drupal.org/download-latest/tar.gz")},
		{ID: "nextcloud", Name: "Nextcloud", Category: "Files", Status: "ready", NeedsDB: true,
			Description: "Nextcloud files — official zip + MariaDB + config.php (trusted domain + data dir); finish admin creation in the browser. Needs PHP modules (gd, intl, zip, mbstring) and more RAM than a blog.",
			URL:         envOr("LIRA_NEXTCLOUD_URL", "https://download.nextcloud.com/server/releases/latest.zip"), StripPrefix: "nextcloud/"},
		{ID: "ghost", Name: "Ghost", Category: "Blog", Status: "ready", NeedsDB: false,
			Description: "Ghost blog via Docker (requires install.sh --with-docker): official ghost image bound to localhost, nginx reverse proxy for the domain. Data lives in the container volume — back it up via Docker page."},
		{ID: "prestashop", Name: "PrestaShop", Category: "E-commerce", Status: "coming", NeedsDB: true,
			Description: "Recipe coming — blocker: the official download is a nested archive (prestashop.zip inside the release zip), its Symfony installer renames the admin directory and writes app/config/parameters.php, and it needs PHP intl/zip/gd/fileinfo plus Nginx rewrite rules different from the panel vhost. Shipping an untested recipe could leave a half-installed shop, so install manually via Files + Databases for now."},
		{ID: "opencart", Name: "OpenCart", Category: "E-commerce", Status: "ready", NeedsDB: true,
			Description: "OpenCart store — official release zip (upload/ contents) + MariaDB + config.php/admin/config.php created from the dist templates; finish the web installer to create the store admin, then delete install/ and move system/storage outside the web root as OpenCart asks. Needs PHP mysqli, gd, curl, zip, mbstring, xml.",
			URL:         envOr("LIRA_OPENCART_URL", "https://github.com/opencart/opencart/releases/download/4.1.0.4/opencart-4.1.0.4.zip"), StripPrefix: "upload/"},
		{ID: "moodle", Name: "Moodle", Category: "Education", Status: "coming", NeedsDB: true,
			Description: "Recipe coming — blocker: Moodle requires a moodledata directory outside the web root, a config.php pointing at it, a per-minute cron job, and PHP extensions (intl, soap, xml, zip, gd, mbstring) with higher memory limits; its installer also refuses several default PHP settings. Until the recipe can create/verify all of that, install manually via Files + Databases."},
		{ID: "mediawiki", Name: "MediaWiki", Category: "Wiki", Status: "ready", NeedsDB: true,
			Description: "MediaWiki — official tarball + MariaDB created; finish the web installer (/mw-config/) with the database credentials shown once here — it generates LocalSettings.php (the panel deliberately does not pre-write it, a partial LocalSettings breaks the installer). Needs PHP 8.3+, intl, mbstring, xml, curl.",
			URL:         envOr("LIRA_MEDIAWIKI_URL", "https://releases.wikimedia.org/mediawiki/1.47/mediawiki-1.47.0.tar.gz")},
	}
}

func recipeByID(id string) (AppRecipe, bool) {
	for _, r := range appCatalog() {
		if r.ID == id {
			return r, true
		}
	}
	return AppRecipe{}, false
}

// extractZipInto extracts a zip into dest, zip-slip safe, optionally
// stripping one top-level prefix (e.g. matomo/).
func extractZipInto(zipPath, dest, stripPrefix string) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer r.Close()
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	cleanDest := filepath.Clean(dest)
	extracted := 0
	for _, f := range r.File {
		name := f.Name
		if stripPrefix != "" {
			if strings.HasPrefix(name, stripPrefix) {
				name = strings.TrimPrefix(name, stripPrefix)
			} else if i := strings.Index(name, "/"+stripPrefix); i >= 0 {
				// Some release zips nest the tree: opencart-x.y/upload/...
				name = name[i+len(stripPrefix)+1:]
			} else {
				continue
			}
		}
		if name == "" {
			continue
		}
		target := filepath.Join(cleanDest, name)
		if target != cleanDest && !strings.HasPrefix(target, cleanDest+string(os.PathSeparator)) {
			continue // zip-slip entry: skip it, never write outside docroot
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
		if err != nil {
			rc.Close()
			return err
		}
		n, err := io.Copy(out, io.LimitReader(rc, (512<<20)+1))
		out.Close()
		rc.Close()
		if err != nil {
			return err
		}
		if n > 512<<20 {
			return fmt.Errorf("archive file %s exceeds 512MiB limit", f.Name)
		}
		extracted++
	}
	if extracted == 0 {
		return fmt.Errorf("archive contained no files matching prefix %q — download layout changed, nothing installed", stripPrefix)
	}
	return nil
}

// extractTarGzInto extracts a .tar.gz into dest, stripping the first path
// component (drupal-x.y.z/), zip-slip safe, size-capped per file.
func extractTarGzInto(tarPath, dest string) error {
	f, err := os.Open(tarPath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	cleanDest := filepath.Clean(dest)
	extracted := 0
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		parts := strings.SplitN(strings.TrimPrefix(hdr.Name, "./"), "/", 2)
		if len(parts) < 2 || parts[1] == "" {
			continue
		}
		target := filepath.Join(cleanDest, parts[1])
		if target != cleanDest && !strings.HasPrefix(target, cleanDest+string(os.PathSeparator)) {
			continue
		}
		if hdr.Typeflag == tar.TypeDir {
			_ = os.MkdirAll(target, 0o755)
			continue
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		n, err := io.Copy(out, io.LimitReader(tr, (512<<20)+1))
		out.Close()
		if err != nil {
			return err
		}
		if n > 512<<20 {
			return fmt.Errorf("archive file %s exceeds 512MiB limit", hdr.Name)
		}
		extracted++
	}
	if extracted == 0 {
		return fmt.Errorf("archive contained no files — download layout changed, nothing installed")
	}
	return nil
}

func phpEsc(s string) string { return strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `'`, `\'`) }

// joomlaConfig renders configuration.php with the created DB credentials.
func joomlaConfig(dbName, dbUser, dbPass, siteName string) string {
	esc := func(s string) string { return strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `'`, `\'`) }
	return fmt.Sprintf(`<?php
class JConfig {
	public $sitename = '%s';
	public $dbtype = 'mysqli';
	public $host = 'localhost';
	public $user = '%s';
	public $password = '%s';
	public $db = '%s';
	public $dbprefix = 'jos_';
	public $secret = '%s';
	public $offline = '0';
	public $editor = 'tinymce';
	public $sef = '1';
	public $sef_rewrite = '0';
	public $tmp_path = '/tmp';
	public $log_path = '/tmp';
	public $cache_handler = 'file';
	public $debug = '0';
	public $error_reporting = 'default';
}
`, esc(siteName), esc(dbUser), esc(dbPass), esc(dbName), wpSalt()[:32])
}

// InstallAppRecipe downloads + extracts a ready recipe into the website
// docroot and writes its config (Joomla). Matomo's wizard writes its own
// config, so only files are placed. Refuses to overwrite an existing app.
func (p *Provisioner) InstallAppRecipe(ctx context.Context, recipe AppRecipe, domain, dbName, dbUser, dbPass string) (string, error) {
	return p.InstallAppRecipeProgress(ctx, recipe, domain, dbName, dbUser, dbPass, nil)
}

// InstallAppRecipeProgress is InstallAppRecipe with download
// progress (rc24: Nextcloud is ~283 MiB, the UI shows % + MiB).
func (p *Provisioner) InstallAppRecipeProgress(ctx context.Context, recipe AppRecipe, domain, dbName, dbUser, dbPass string, onProgress downloadProgressFn) (string, error) {
	if !validDomain(domain) {
		return "", fmt.Errorf("invalid domain")
	}
	if recipe.Status != "ready" {
		return "", fmt.Errorf("%s recipe is not ready yet in this release", recipe.Name)
	}
	if recipe.ID == "ghost" {
		return p.installGhost(ctx, domain)
	}
	if recipe.URL == "" {
		return "", fmt.Errorf("%s recipe has no download URL configured", recipe.Name)
	}
	doc := p.docRoot(domain)
	marker := map[string]string{"joomla": "configuration.php", "matomo": "config/config.ini.php", "drupal": "sites/default/settings.php", "nextcloud": "config/config.php", "mediawiki": "LocalSettings.php", "opencart": "config.php"}[recipe.ID]
	if marker != "" {
		if st, err := os.Stat(filepath.Join(doc, marker)); err == nil {
			// OpenCart: an empty config.php is just the copied dist
			// template (installer not finished) — only a non-empty
			// one means a configured store.
			if recipe.ID != "opencart" || st.Size() > 0 {
				return "", fmt.Errorf("%s already installed on %s (%s exists)", recipe.Name, domain, marker)
			}
		}
	}
	tmpZip := filepath.Join(p.siteDir(domain), "tmp", recipe.ID+".zip")
	if err := os.MkdirAll(filepath.Dir(tmpZip), 0o755); err != nil {
		return "", err
	}
	if err := downloadFileProgress(ctx, recipe.URL, tmpZip, onProgress); err != nil {
		return "", fmt.Errorf("%s download failed from %s: %w (check server internet/DNS, then retry)", recipe.Name, recipe.URL, err)
	}
	defer os.Remove(tmpZip)
	var err error
	if strings.HasSuffix(recipe.URL, ".tar.gz") || recipe.ID == "drupal" || recipe.ID == "mediawiki" {
		err = extractTarGzInto(tmpZip, doc)
	} else {
		err = extractZipInto(tmpZip, doc, recipe.StripPrefix)
	}
	if err != nil {
		return "", fmt.Errorf("%s extract failed: %w", recipe.Name, err)
	}
	note := ""
	if recipe.ID == "joomla" {
		if err := writeFileAtomic(filepath.Join(doc, "configuration.php"),
			[]byte(joomlaConfig(dbName, dbUser, dbPass, domain)), 0o640); err != nil {
			return "", err
		}
		note = "configuration.php written with the new database. Open http://" + domain + "/installation/ to create the admin user, then delete the installation folder."
	}
	if recipe.ID == "drupal" {
		settings := fmt.Sprintf("<?php\n// Managed by LiraPanel — Drupal database (finish installer in browser)\n$databases['default']['default'] = [\n  'database' => '%s', 'username' => '%s', 'password' => '%s',\n  'host' => 'localhost', 'port' => '3306', 'driver' => 'mysql', 'prefix' => '',\n];\n$settings['hash_salt'] = '%s';\n$settings['config_sync_directory'] = '../config/sync';\n",
			phpEsc(dbName), phpEsc(dbUser), phpEsc(dbPass), randomPassword()+randomPassword())
		_ = os.MkdirAll(filepath.Join(doc, "sites", "default", "files"), 0o755)
		_ = os.MkdirAll(filepath.Join(p.siteDir(domain), "config", "sync"), 0o755)
		if err := writeFileAtomic(filepath.Join(doc, "sites", "default", "settings.php"), []byte(settings), 0o640); err != nil {
			return "", err
		}
		note = "Drupal files + database ready, settings.php written. Open http://" + domain + "/core/install.php to create the admin."
	}
	if recipe.ID == "nextcloud" {
		dataDir := filepath.Join(p.siteDir(domain), "nextcloud-data")
		_ = os.MkdirAll(dataDir, 0o750)
		_ = os.MkdirAll(filepath.Join(doc, "config"), 0o755)
		cfg := fmt.Sprintf("<?php\n// Managed by LiraPanel — Nextcloud (finish admin creation in browser)\n$CONFIG = [\n  'datadirectory' => '%s',\n  'dbtype' => 'mysql', 'dbname' => '%s', 'dbuser' => '%s', 'dbpassword' => '%s', 'dbhost' => 'localhost',\n  'trusted_domains' => ['%s'],\n  'installed' => false,\n];\n",
			phpEsc(dataDir), phpEsc(dbName), phpEsc(dbUser), phpEsc(dbPass), phpEsc(domain))
		if err := writeFileAtomic(filepath.Join(doc, "config", "config.php"), []byte(cfg), 0o640); err != nil {
			return "", err
		}
		note = "Nextcloud files + database + config.php ready. Open http://" + domain + "/ to create the admin account. Data dir is outside public_html."
	}
	if recipe.ID == "matomo" {
		note = "Files placed. Open http://" + domain + "/ and run the Matomo wizard with the database credentials shown once here."
	}
	if recipe.ID == "mediawiki" {
		// No LocalSettings.php pre-write: MediaWiki's installer
		// generates it (with secret keys) and a partial one makes
		// the installer treat the site as already installed.
		_ = os.MkdirAll(filepath.Join(doc, "images"), 0o755)
		note = "MediaWiki files + database ready. Open http://" + domain + "/mw-config/ and run the installer with the database credentials shown once here; it generates LocalSettings.php — place that file in public_html as the installer instructs, then the wiki is live."
	}
	if recipe.ID == "opencart" {
		// Official step: config.php + admin/config.php start as copies
		// of the dist templates; the web installer writes the real
		// DB/store settings into them. Pre-filling DB constants here
		// would make the storefront try an empty database.
		for _, pair := range [][2]string{
			{"config-dist.php", "config.php"},
			{filepath.Join("admin", "config-dist.php"), filepath.Join("admin", "config.php")},
		} {
			src := filepath.Join(doc, pair[0])
			dst := filepath.Join(doc, pair[1])
			if data, err := os.ReadFile(src); err == nil {
				if _, err := os.Stat(dst); os.IsNotExist(err) {
					if err := writeFileAtomic(dst, data, 0o644); err != nil {
						return "", err
					}
				}
			}
		}
		for _, d := range []string{"system/storage/cache", "system/storage/logs",
			"system/storage/download", "system/storage/upload",
			"system/storage/modification", "image/cache", "image/catalog"} {
			_ = os.MkdirAll(filepath.Join(doc, d), 0o755)
		}
		note = "OpenCart files + database ready, config.php and admin/config.php created from the dist templates. Open http://" + domain + "/install/ and finish the installer with the database credentials shown once here. Afterwards delete the install/ folder and move system/storage outside public_html when OpenCart asks (security steps)."
	}
	p.chownWeb(p.siteDir(domain))
	return note, nil
}

// installGhost runs Ghost via Docker bound to localhost and points the
// domain's nginx vhost at it (previous vhost backed up as .bak-ghost).
func (p *Provisioner) installGhost(ctx context.Context, domain string) (string, error) {
	if err := dockerAvailable(ctx); err != nil {
		return "", fmt.Errorf("Ghost needs Docker: %w", err)
	}
	slug := strings.ReplaceAll(strings.Split(domain, ".")[0], "_", "-")
	name := "lira-ghost-" + slug
	// Deterministic localhost port from domain hash (2400-3399).
	h := 0
	for _, c := range domain {
		h = (h*31 + int(c)) % 1000
	}
	port := 2400 + h
	env := map[string]string{"url": "http://" + domain}
	id, err := p.DockerCreate(ctx, name, envOr("LIRA_GHOST_IMAGE", "ghost:5-alpine"), "unless-stopped",
		[]string{fmt.Sprintf("127.0.0.1:%d:2368", port)}, env)
	if err != nil {
		return "", fmt.Errorf("Ghost container create failed: %w", err)
	}
	_ = id
	vhost := fmt.Sprintf("# Managed by LiraPanel — Ghost (Docker) reverse proxy\nserver {\n    listen 80;\n    listen [::]:80;\n    server_name %s www.%s;\n    client_max_body_size 50m;\n    location / {\n        proxy_pass http://127.0.0.1:%d;\n        proxy_set_header Host $host;\n        proxy_set_header X-Real-IP $remote_addr;\n        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;\n        proxy_set_header X-Forwarded-Proto $scheme;\n    }\n}\n", domain, domain, port)
	vpath := filepath.Join(p.cfg.NginxAvailable, p.vhostName(domain))
	if old, err := os.ReadFile(vpath); err == nil {
		_ = writeFileAtomic(vpath+".bak-ghost", old, 0o644)
	}
	if err := writeFileAtomic(vpath, []byte(vhost), 0o644); err != nil {
		return "", err
	}
	// Enable the vhost (rc8 wrote sites-available/<domain>.conf and
	// never linked it, so the domain kept serving the PHP docroot).
	_ = os.MkdirAll(p.cfg.NginxEnabled, 0o755)
	enabled := filepath.Join(p.cfg.NginxEnabled, p.vhostName(domain))
	_ = os.Remove(enabled)
	if err := os.Symlink(vpath, enabled); err != nil {
		return "", fmt.Errorf("enable Ghost vhost: %w", err)
	}
	if !p.cfg.SkipServiceOps {
		if out, err := p.run(ctx, "", p.cfg.NginxBin, "-t"); err != nil {
			return "", fmt.Errorf("nginx test failed after Ghost vhost: %s %w", out, err)
		}
		_, _ = p.run(ctx, "", p.cfg.SystemctlBin, "reload", "nginx")
	}
	return fmt.Sprintf("Ghost container %s running on 127.0.0.1:%d, nginx proxying %s to it. Open http://%s/ghost/ to create the admin. Container data is NOT in website backups — back up the Docker volume.", name, port, domain, domain), nil
}

// --- Notification email via local sendmail (Postfix) ---

func sendLocalMail(ctx context.Context, to, subject, body string) error {
	if !emailRe.MatchString(to) {
		return fmt.Errorf("invalid notification email address")
	}
	bin := envOr("LIRA_SENDMAIL_BIN", "/usr/sbin/sendmail")
	if _, err := exec.LookPath(bin); err != nil {
		return fmt.Errorf("sendmail not found (%s) — install the email stack (--with-email) or use a webhook instead", bin)
	}
	subject = strings.NewReplacer("\n", " ", "\r", " ").Replace(subject)
	msg := "To: " + to + "\r\nSubject: " + subject + "\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n" + body + "\r\n"
	p := &Provisioner{cfg: provConfigFromEnv()}
	_, err := p.run(ctx, msg, bin, "-t", "-i")
	return err
}
