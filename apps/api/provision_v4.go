// SPDX-License-Identifier: AGPL-3.0-only
package main

// v0.4.0 provisioning: email (Postfix/Dovecot/OpenDKIM config generation),
// DNS zones (BIND9 zone files), FTP accounts (vsftpd + system users),
// security centre (fail2ban/ufw/SSH keys). Typed allowlist only; external
// programs run via exec.Command arg arrays. All paths/binaries are
// env-configurable so tests run in temp dirs with stub binaries.

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha512"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

type ProvConfigV4 struct {
	MailRoot       string
	PostfixDir     string
	DovecotDir     string
	OpenDKIMDir    string
	BindDir        string
	VsftpdDir      string
	SSHAuthorized  string
	DoveadmBin     string
	PostmapBin     string
	PostqueueBin   string
	NamedCheckzone string
	RndcBin        string
	Fail2banBin    string
	UseraddBin     string
	UserdelBin     string
	ChpasswdBin    string
	MailHostname   string // mail.<hostname> for MX/SPF suggestions
	PublicIP       string
}

func (p *Provisioner) v4() ProvConfigV4 {
	return ProvConfigV4{
		MailRoot:       envOr("LIRA_MAIL_ROOT", "/var/mail/lirapanel"),
		PostfixDir:     envOr("LIRA_POSTFIX_DIR", "/etc/postfix/lirapanel"),
		DovecotDir:     envOr("LIRA_DOVECOT_DIR", "/etc/dovecot/lirapanel"),
		OpenDKIMDir:    envOr("LIRA_OPENDKIM_DIR", "/etc/opendkim"),
		BindDir:        envOr("LIRA_BIND_DIR", defaultBindDir()),
		VsftpdDir:      envOr("LIRA_VSFTPD_DIR", "/etc/vsftpd/lirapanel"),
		SSHAuthorized:  envOr("LIRA_SSH_AUTHORIZED_KEYS", "/root/.ssh/authorized_keys"),
		DoveadmBin:     envOr("LIRA_DOVEADM_BIN", "doveadm"),
		PostmapBin:     envOr("LIRA_POSTMAP_BIN", "postmap"),
		PostqueueBin:   envOr("LIRA_POSTQUEUE_BIN", "postqueue"),
		NamedCheckzone: envOr("LIRA_NAMED_CHECKZONE_BIN", "named-checkzone"),
		RndcBin:        envOr("LIRA_RNDC_BIN", "rndc"),
		Fail2banBin:    envOr("LIRA_FAIL2BAN_BIN", "fail2ban-client"),
		UseraddBin:     envOr("LIRA_USERADD_BIN", "useradd"),
		UserdelBin:     envOr("LIRA_USERDEL_BIN", "userdel"),
		ChpasswdBin:    envOr("LIRA_CHPASSWD_BIN", "chpasswd"),
		MailHostname:   getenv("LIRA_MAIL_HOSTNAME"),
		PublicIP:       getenv("LIRA_PUBLIC_IP"),
	}
}

var (
	localPartRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9._-]{0,62}[a-z0-9])?$`)
	ftpUserRe   = regexp.MustCompile(`^[a-z][a-z0-9_-]{2,31}$`)
	// rc6: underscore labels are required for _dmarc / _domainkey /
	// _acme-challenge TXT records (previously rejected, so DMARC and
	// DKIM records could never be created through the panel).
	dnsNameRe = regexp.MustCompile(`^(@|\*|_?[a-z0-9]([a-z0-9_-]{0,61}[a-z0-9])?(\._?[a-z0-9]([a-z0-9_-]{0,61}[a-z0-9])?)*)$`)
)

func validLocalPart(s string) bool { return localPartRe.MatchString(s) && !strings.Contains(s, "..") }

// --- SHA512-CRYPT ($6$) ----------------------------------------------------
// Pure-Go implementation of the Unix SHA512 crypt scheme so mailbox
// passwords can be hashed for Dovecot ({SHA512-CRYPT}) even when doveadm
// is not present. Verified against known crypt(3) test vectors in tests.

const cryptAlphabet = "./0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

func sha512Crypt(password, salt string, rounds int) string {
	if rounds < 1000 {
		rounds = 1000
	}
	if rounds > 999999999 {
		rounds = 999999999
	}
	if len(salt) > 16 {
		salt = salt[:16]
	}
	pw, sa := []byte(password), []byte(salt)
	// Digest B
	h := sha512.New()
	h.Write(pw)
	h.Write(sa)
	h.Write(pw)
	digestB := h.Sum(nil)
	// Digest A
	h = sha512.New()
	h.Write(pw)
	h.Write(sa)
	for i := len(pw); i > 0; i -= 64 {
		h.Write(digestB[:min(i, 64)])
	}
	for i := len(pw); i > 0; i >>= 1 {
		if i&1 == 1 {
			h.Write(digestB)
		} else {
			h.Write(pw)
		}
	}
	digestA := h.Sum(nil)
	// P sequence
	h = sha512.New()
	for range pw {
		h.Write(pw)
	}
	digestP := h.Sum(nil)
	pBytes := make([]byte, 0, len(pw))
	for len(pBytes) < len(pw) {
		pBytes = append(pBytes, digestP...)
	}
	pBytes = pBytes[:len(pw)]
	// S sequence
	h = sha512.New()
	for i := 0; i < 16+int(digestA[0]); i++ {
		h.Write(sa)
	}
	digestS := h.Sum(nil)
	sBytes := make([]byte, 0, len(sa))
	for len(sBytes) < len(sa) {
		sBytes = append(sBytes, digestS...)
	}
	sBytes = sBytes[:len(sa)]
	// Main rounds
	c := digestA
	for i := 0; i < rounds; i++ {
		h = sha512.New()
		if i&1 == 1 {
			h.Write(pBytes)
		} else {
			h.Write(c)
		}
		if i%3 != 0 {
			h.Write(sBytes)
		}
		if i%7 != 0 {
			h.Write(pBytes)
		}
		if i&1 == 1 {
			h.Write(c)
		} else {
			h.Write(pBytes)
		}
		c = h.Sum(nil)
	}
	enc := func(b2, b1, b0 byte, n int) string {
		v := uint32(b2)<<16 | uint32(b1)<<8 | uint32(b0)
		var out []byte
		for i := 0; i < n; i++ {
			out = append(out, cryptAlphabet[v&0x3f])
			v >>= 6
		}
		return string(out)
	}
	var b strings.Builder
	order := [][3]int{{0, 21, 42}, {22, 43, 1}, {44, 2, 23}, {3, 24, 45}, {25, 46, 4},
		{47, 5, 26}, {6, 27, 48}, {28, 49, 7}, {50, 8, 29}, {9, 30, 51}, {31, 52, 10},
		{53, 11, 32}, {12, 33, 54}, {34, 55, 13}, {56, 14, 35}, {15, 36, 57},
		{37, 58, 16}, {59, 17, 38}, {18, 39, 60}, {40, 61, 19}, {62, 20, 41}}
	for _, t := range order {
		b.WriteString(enc(c[t[0]], c[t[1]], c[t[2]], 4))
	}
	b.WriteString(enc(0, 0, c[63], 2))
	if rounds == 5000 {
		return fmt.Sprintf("$6$%s$%s", salt, b.String())
	}
	return fmt.Sprintf("$6$rounds=%d$%s$%s", rounds, salt, b.String())
}

func randomSalt(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	var out []byte
	for _, v := range b {
		out = append(out, cryptAlphabet[int(v)%64])
	}
	return string(out)
}

// hashMailboxPassword prefers doveadm (canonical Dovecot hashing) when the
// binary exists; otherwise falls back to the Go SHA512-CRYPT above. The
// returned value includes the {SHA512-CRYPT} scheme prefix Dovecot expects.
func (p *Provisioner) hashMailboxPassword(ctx context.Context, password string) string {
	cfg := p.v4()
	if path, err := exec.LookPath(cfg.DoveadmBin); err == nil {
		if out, err := p.run(ctx, "", path, "pw", "-s", "SHA512-CRYPT", "-p", password); err == nil {
			v := strings.TrimSpace(out)
			if strings.HasPrefix(v, "{SHA512-CRYPT}$6$") {
				return v
			}
			if strings.HasPrefix(v, "$6$") {
				return "{SHA512-CRYPT}" + v
			}
		}
	}
	return "{SHA512-CRYPT}" + sha512Crypt(password, randomSalt(16), 5000)
}

// --- Email -----------------------------------------------------------------

type MailboxRecord struct {
	Email, Domain, LocalPart, PasswordHash string
	QuotaMB                                int64
	Autoresponder                          bool
	AutoresponderSubject                   string
	AutoresponderMessage                   string
}
type MailAliasRecord struct{ Source, Destination, Kind string }

// SyncMailConfig regenerates Postfix virtual maps + Dovecot users file from
// the full mailbox/alias set, creates Maildirs, and reloads services when
// they exist. Safe to call after every mailbox/alias change.
func (p *Provisioner) SyncMailConfig(ctx context.Context, domains []string, boxes []MailboxRecord, aliases []MailAliasRecord) error {
	cfg := p.v4()
	sort.Strings(domains)
	var domFile, boxFile, aliasFile, usersFile strings.Builder
	domFile.WriteString("# Managed by LiraPanel — do not edit manually.\n")
	for _, d := range domains {
		domFile.WriteString(d + "\n")
	}
	boxFile.WriteString("# Managed by LiraPanel — virtual_mailbox_maps\n")
	usersFile.WriteString("# Managed by LiraPanel — Dovecot passwd-file. Hashes only, never plaintext.\n")
	for _, m := range boxes {
		boxFile.WriteString(fmt.Sprintf("%s %s/%s/\n", m.Email, m.Domain, m.LocalPart))
		quota := ""
		if m.QuotaMB > 0 {
			quota = fmt.Sprintf("userdb_quota_rule=*:storage=%dM", m.QuotaMB)
		}
		// user:password:uid:gid::home::extra
		usersFile.WriteString(fmt.Sprintf("%s:%s:5000:5000::%s/%s/%s::%s\n",
			m.Email, m.PasswordHash, cfg.MailRoot, m.Domain, m.LocalPart, quota))
		for _, sub := range []string{"Maildir/cur", "Maildir/new", "Maildir/tmp"} {
			dir := filepath.Join(cfg.MailRoot, m.Domain, m.LocalPart, sub)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return err
			}
		}
		if m.Autoresponder {
			sieve := fmt.Sprintf("require [\"vacation\"];\nvacation :subject %q %q;\n",
				m.AutoresponderSubject, m.AutoresponderMessage)
			_ = writeFileAtomic(filepath.Join(cfg.MailRoot, m.Domain, m.LocalPart, ".dovecot.sieve"), []byte(sieve), 0o600)
		}
	}
	aliasFile.WriteString("# Managed by LiraPanel — virtual_alias_maps (alias/forwarder/catch-all)\n")
	for _, a := range aliases {
		aliasFile.WriteString(fmt.Sprintf("%s %s\n", a.Source, a.Destination))
	}
	files := []struct {
		path string
		data string
		perm os.FileMode
	}{
		{filepath.Join(cfg.PostfixDir, "virtual_mailbox_domains"), domFile.String(), 0o644},
		{filepath.Join(cfg.PostfixDir, "virtual_mailbox_maps"), boxFile.String(), 0o644},
		{filepath.Join(cfg.PostfixDir, "virtual_alias_maps"), aliasFile.String(), 0o644},
		{filepath.Join(cfg.DovecotDir, "users"), usersFile.String(), 0o640},
	}
	for _, f := range files {
		if err := writeFileAtomic(f.path, []byte(f.data), f.perm); err != nil {
			return err
		}
	}
	if p.cfg.SkipServiceOps {
		return nil
	}
	// Best-effort: only when the real binaries exist on this server.
	if path, err := exec.LookPath(cfg.PostmapBin); err == nil {
		for _, f := range []string{"virtual_mailbox_maps", "virtual_alias_maps"} {
			_, _ = p.run(ctx, "", path, filepath.Join(cfg.PostfixDir, f))
		}
	}
	for _, svc := range []string{"postfix", "dovecot", "opendkim"} {
		_, _ = p.run(ctx, "", p.cfg.SystemctlBin, "reload-or-restart", svc)
	}
	return nil
}

// GenerateDKIM creates (or replaces) an RSA-2048 DKIM key for a domain and
// returns the DNS TXT value to publish. Private key stays on disk (0600).
func (p *Provisioner) GenerateDKIM(domain, selector string) (txt string, err error) {
	cfg := p.v4()
	if !validDomain(domain) || selector == "" {
		return "", fmt.Errorf("invalid domain or selector")
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return "", err
	}
	priv := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(key)})
	privPath := filepath.Join(cfg.OpenDKIMDir, "keys", domain, selector+".private")
	if err := writeFileAtomic(privPath, priv, 0o600); err != nil {
		return "", err
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return "", err
	}
	txt = "v=DKIM1; k=rsa; p=" + base64.StdEncoding.EncodeToString(pubDER)
	// OpenDKIM KeyTable / SigningTable (append-or-replace this domain).
	if err := p.upsertLine(filepath.Join(cfg.OpenDKIMDir, "key.table"),
		selector+"._domainkey."+domain,
		fmt.Sprintf("%s._domainkey.%s %s:%s:%s", selector, domain, domain, selector, privPath)); err != nil {
		return "", err
	}
	if err := p.upsertLine(filepath.Join(cfg.OpenDKIMDir, "signing.table"),
		"*@"+domain,
		fmt.Sprintf("*@%s %s._domainkey.%s", domain, selector, domain)); err != nil {
		return "", err
	}
	_ = writeFileAtomic(filepath.Join(cfg.OpenDKIMDir, "trusted.hosts"),
		[]byte("127.0.0.1\nlocalhost\n"), 0o644)
	return txt, nil
}

func (p *Provisioner) upsertLine(path, key, line string) error {
	var kept []string
	if data, err := os.ReadFile(path); err == nil {
		for _, l := range strings.Split(string(data), "\n") {
			if l == "" || strings.HasPrefix(l, key+" ") || strings.HasPrefix(l, key+"\t") {
				continue
			}
			kept = append(kept, l)
		}
	}
	kept = append(kept, line)
	return writeFileAtomic(path, []byte(strings.Join(kept, "\n")+"\n"), 0o644)
}

// SuggestedMailDNS returns SPF/DKIM/DMARC/MX records to publish at the DNS
// provider. LiraPanel cannot publish these at a registrar for the user.
func (p *Provisioner) SuggestedMailDNS(domain, dkimSelector, dkimTXT string) []map[string]any {
	cfg := p.v4()
	mailHost := cfg.MailHostname
	if mailHost == "" {
		if h, err := os.Hostname(); err == nil && validDomain(strings.ToLower(h)) {
			mailHost = strings.ToLower(h)
		} else {
			mailHost = "mail." + domain
		}
	}
	spf := "v=spf1 mx -all"
	if cfg.PublicIP != "" && net.ParseIP(cfg.PublicIP) != nil {
		spf = fmt.Sprintf("v=spf1 ip4:%s mx -all", cfg.PublicIP)
	}
	out := []map[string]any{
		{"type": "MX", "host": "@", "value": mailHost, "priority": 10,
			"note": "Mail for this domain is delivered to this server. The MX host needs its own A record pointing to the VPS IP."},
		{"type": "TXT", "host": "@", "value": spf, "note": "SPF: only this server may send mail for the domain."},
		{"type": "TXT", "host": "_dmarc", "value": "v=DMARC1; p=none; rua=mailto:postmaster@" + domain,
			"note": "DMARC in monitor mode (p=none). Tighten to quarantine/reject after reports look clean."},
	}
	if dkimTXT != "" {
		out = append(out, map[string]any{"type": "TXT", "host": dkimSelector + "._domainkey",
			"value": dkimTXT, "note": "DKIM public key generated by LiraPanel. Long TXT values may need splitting into 255-char chunks at some DNS providers."})
	}
	return out
}

func (p *Provisioner) MailQueue(ctx context.Context) (string, string) {
	cfg := p.v4()
	if p.cfg.SkipServiceOps {
		return "unknown", "Queue check skipped (test mode)."
	}
	out, err := p.run(ctx, "", cfg.PostqueueBin, "-p")
	if err != nil {
		return "unavailable", strings.TrimSpace(out + " " + err.Error() +
			" — is Postfix installed? Install/upgrade with email enabled (install.sh default).")
	}
	if strings.Contains(out, "Mail queue is empty") {
		return "empty", strings.TrimSpace(out)
	}
	return "active", out
}

func serviceActive(p *Provisioner, ctx context.Context, unit string) string {
	if p.cfg.SkipServiceOps {
		return "unknown (test mode)"
	}
	out, err := p.run(ctx, "", p.cfg.SystemctlBin, "is-active", unit)
	s := strings.TrimSpace(out)
	if s == "" && err != nil {
		return "not installed / inactive"
	}
	return s
}

// --- DNS -------------------------------------------------------------------

type DNSRecord struct {
	Name, Type, Value string
	TTL, Priority     int
}

var dnsTypes = map[string]bool{"A": true, "AAAA": true, "CNAME": true, "MX": true,
	"TXT": true, "NS": true, "SRV": true, "CAA": true}

func validateDNSRecord(zone string, r DNSRecord) error {
	if !dnsTypes[r.Type] {
		return fmt.Errorf("record type must be one of A AAAA CNAME MX TXT NS SRV CAA")
	}
	name := strings.ToLower(strings.TrimSpace(r.Name))
	if name == "" {
		name = "@"
	}
	if !dnsNameRe.MatchString(name) {
		return fmt.Errorf("invalid record name %q (use @, www, mail, _dmarc, * …)", r.Name)
	}
	v := strings.TrimSpace(r.Value)
	if v == "" || strings.ContainsAny(v, "\n\r;") && r.Type != "TXT" {
		return fmt.Errorf("invalid record value")
	}
	if strings.ContainsAny(v, "\n\r") || len(v) > 1024 {
		return fmt.Errorf("invalid record value")
	}
	switch r.Type {
	case "A":
		if ip := net.ParseIP(v); ip == nil || ip.To4() == nil {
			return fmt.Errorf("A record value must be an IPv4 address")
		}
	case "AAAA":
		if ip := net.ParseIP(v); ip == nil || ip.To4() != nil {
			return fmt.Errorf("AAAA record value must be an IPv6 address")
		}
	case "CNAME", "NS":
		if !validDomain(strings.TrimSuffix(strings.ToLower(v), ".")) {
			return fmt.Errorf("%s value must be a hostname", r.Type)
		}
	case "MX":
		if !validDomain(strings.TrimSuffix(strings.ToLower(v), ".")) {
			return fmt.Errorf("MX value must be a mail hostname")
		}
		if r.Priority < 0 || r.Priority > 65535 {
			return fmt.Errorf("MX priority must be 0-65535")
		}
	case "SRV":
		// value: "weight port target" (priority in Priority field)
		f := strings.Fields(v)
		if len(f) != 3 {
			return fmt.Errorf("SRV value must be 'weight port target' e.g. '5 5060 sip.example.com'")
		}
		for _, n := range f[:2] {
			if _, err := strconv.Atoi(n); err != nil {
				return fmt.Errorf("SRV weight/port must be numbers")
			}
		}
		if !validDomain(strings.TrimSuffix(strings.ToLower(f[2]), ".")) {
			return fmt.Errorf("SRV target must be a hostname")
		}
	case "CAA":
		// value: 0 issue "letsencrypt.org"
		if !regexp.MustCompile(`^\d+\s+(issue|issuewild|iodef)\s+".+"$`).MatchString(v) {
			return fmt.Errorf(`CAA value must look like: 0 issue "letsencrypt.org"`)
		}
	}
	if r.TTL != 0 && (r.TTL < 60 || r.TTL > 604800) {
		return fmt.Errorf("TTL must be 60-604800 seconds")
	}
	return nil
}

// txtZoneValue renders a TXT value for a BIND zone file. A single
// character-string in a zone file is limited to 255 bytes, so long
// values (DKIM RSA keys are ~410 chars, long SPF/DMARC too) must be
// split into multiple quoted chunks; named-checkzone rejects a
// single >255-char string ("syntax error" / "character string too
// long"). BIND concatenates adjacent quoted strings, so resolvers
// see the original value. Chunking is by byte, never splitting a
// UTF-8 sequence, and quotes/backslashes are escaped per chunk.
func txtZoneValue(v string) string {
	// Strip one pair of surrounding quotes if the user pasted them.
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		v = v[1 : len(v)-1]
	}
	const maxChunk = 255
	if len(v) <= maxChunk {
		return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(v) + `"`
	}
	var chunks []string
	for len(v) > 0 {
		n := maxChunk
		if n > len(v) {
			n = len(v)
		}
		// Do not split a multi-byte UTF-8 sequence.
		for n > 0 && n < len(v) && v[n]&0xC0 == 0x80 {
			n--
		}
		chunk := v[:n]
		v = v[n:]
		chunks = append(chunks, `"`+strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(chunk)+`"`)
	}
	return strings.Join(chunks, " ")
}

// ZoneFile renders a BIND zone file. Serial is caller-managed (increment on
// every change) so secondaries/registrars see updates.
func ZoneFile(zone string, serial int64, records []DNSRecord) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("; Zone file for %s — managed by LiraPanel, do not edit manually.\n", zone))
	b.WriteString("$TTL 3600\n")
	b.WriteString(fmt.Sprintf("@ IN SOA ns1.%s. hostmaster.%s. (\n    %d ; serial\n    7200 ; refresh\n    3600 ; retry\n    1209600 ; expire\n    3600 ) ; minimum\n", zone, zone, serial))
	// Ensure NS records exist so the zone is loadable.
	hasNS := false
	for _, r := range records {
		if r.Type == "NS" && (r.Name == "@" || r.Name == "") {
			hasNS = true
		}
	}
	if !hasNS {
		b.WriteString(fmt.Sprintf("@ 3600 IN NS ns1.%s.\n@ 3600 IN NS ns2.%s.\n", zone, zone))
	}
	// In-zone glue fallback (rc10): the NS targets above are inside
	// this zone, so BIND requires A records for them in the same
	// zone file. syncZone normally repairs the stored records
	// first; if a caller renders directly and glue is missing but
	// an apex A exists, synthesise glue from it so the zone still
	// passes named-checkzone instead of 502ing the first create.
	{
		apexIP := ""
		hasGlue := map[string]bool{}
		for _, r := range records {
			if r.Type == "A" && (r.Name == "@" || r.Name == "") {
				apexIP = strings.TrimSpace(r.Value)
			}
			if r.Type == "A" && (r.Name == "ns1" || r.Name == "ns2") {
				hasGlue[r.Name] = true
			}
		}
		if apexIP != "" {
			for _, name := range []string{"ns1", "ns2"} {
				if !hasGlue[name] {
					b.WriteString(fmt.Sprintf("%s 3600 IN A %s\n", name, apexIP))
				}
			}
		}
	}
	sorted := append([]DNSRecord(nil), records...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Name != sorted[j].Name {
			return sorted[i].Name < sorted[j].Name
		}
		return sorted[i].Type < sorted[j].Type
	})
	for _, r := range sorted {
		name := r.Name
		if name == "" {
			name = "@"
		}
		ttl := r.TTL
		if ttl == 0 {
			ttl = 3600
		}
		v := strings.TrimSpace(r.Value)
		switch r.Type {
		case "CNAME", "NS":
			v = strings.TrimSuffix(v, ".") + "."
		case "MX":
			v = fmt.Sprintf("%d %s.", r.Priority, strings.TrimSuffix(v, "."))
		case "SRV":
			f := strings.Fields(v)
			v = fmt.Sprintf("%d %s %s %s.", r.Priority, f[0], f[1], strings.TrimSuffix(f[2], "."))
		case "TXT":
			v = txtZoneValue(v)
		}
		b.WriteString(fmt.Sprintf("%s %d IN %s %s\n", name, ttl, r.Type, v))
	}
	return b.String()
}

// SyncZone writes the zone file + BIND include, validates with
// named-checkzone when present, and reloads BIND when running. On
// any failure the previous zone file + include are restored: leaving
// a rejected zone file (and an include referencing it) on disk broke
// BIND on its next reload and made the panel retry conflict.
func (p *Provisioner) SyncZone(ctx context.Context, zone string, serial int64, records []DNSRecord, allZones []string) error {
	if !validDomain(zone) {
		return fmt.Errorf("invalid zone %q", zone)
	}
	cfg := p.v4()
	path := filepath.Join(cfg.BindDir, "db."+zone)
	incPath := filepath.Join(cfg.BindDir, "named.conf.lirapanel")
	zoneSnap := snapshotFile(path)
	incSnap := snapshotFile(incPath)
	rollback := func(err error) error {
		zoneSnap.restore()
		incSnap.restore()
		return err
	}
	if err := writeFileAtomic(path, []byte(ZoneFile(zone, serial, records)), 0o644); err != nil {
		return rollback(err)
	}
	var inc strings.Builder
	inc.WriteString("// Managed by LiraPanel — include from named.conf.local\n")
	sort.Strings(allZones)
	for _, z := range allZones {
		if !validDomain(z) {
			continue
		}
		inc.WriteString(fmt.Sprintf("zone \"%s\" { type master; file \"%s\"; };\n",
			z, filepath.Join(cfg.BindDir, "db."+z)))
	}
	if err := writeFileAtomic(incPath, []byte(inc.String()), 0o644); err != nil {
		return rollback(err)
	}
	if p.cfg.SkipServiceOps {
		return nil
	}
	if bin, err := exec.LookPath(cfg.NamedCheckzone); err == nil {
		if out, err := p.run(ctx, "", bin, zone, path); err != nil {
			return rollback(fmt.Errorf("named-checkzone rejected zone %s: %s", zone, strings.TrimSpace(out)))
		}
	}
	if bin, err := exec.LookPath(cfg.RndcBin); err == nil {
		_, _ = p.run(ctx, "", bin, "reload", zone)
	}
	return nil
}

func (p *Provisioner) DeleteZoneFile(zone string) {
	cfg := p.v4()
	_ = os.Remove(filepath.Join(cfg.BindDir, "db."+zone))
}

// PropagationCheck does a live resolver lookup (public DNS as seen from
// this server). Honest: it shows what resolvers return now, not a guarantee.
func PropagationCheck(ctx context.Context, domain, typ string) ([]string, error) {
	if !validDomain(domain) {
		return nil, fmt.Errorf("invalid domain")
	}
	r := &net.Resolver{}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	switch strings.ToUpper(typ) {
	case "A", "AAAA", "":
		ips, err := r.LookupIPAddr(ctx, domain)
		var out []string
		for _, ip := range ips {
			out = append(out, ip.IP.String())
		}
		return out, err
	case "MX":
		mxs, err := r.LookupMX(ctx, domain)
		var out []string
		for _, m := range mxs {
			out = append(out, fmt.Sprintf("%d %s", m.Pref, m.Host))
		}
		return out, err
	case "TXT":
		return r.LookupTXT(ctx, domain)
	case "NS":
		nss, err := r.LookupNS(ctx, domain)
		var out []string
		for _, n := range nss {
			out = append(out, n.Host)
		}
		return out, err
	case "CNAME":
		c, err := r.LookupCNAME(ctx, domain)
		if err != nil {
			return nil, err
		}
		return []string{c}, nil
	}
	return nil, fmt.Errorf("propagation check supports A AAAA MX TXT NS CNAME")
}

// --- FTP -------------------------------------------------------------------

// CreateFTPAccount creates a chrooted system user (nologin shell) whose home
// is the website directory, plus a vsftpd per-user config. Password is set
// via chpasswd stdin — never on a command line, never stored by the panel.
func (p *Provisioner) CreateFTPAccount(ctx context.Context, username, password, home string) error {
	cfg := p.v4()
	if !ftpUserRe.MatchString(username) {
		return fmt.Errorf("FTP username must be 3-32 chars: lowercase letters, digits, _ or -, starting with a letter")
	}
	if len(password) < 10 {
		return fmt.Errorf("FTP password must be at least 10 characters")
	}
	if !filepath.IsAbs(home) || strings.Contains(home, "..") {
		return fmt.Errorf("invalid FTP home directory")
	}
	if err := os.MkdirAll(home, 0o755); err != nil {
		return err
	}
	if !p.cfg.SkipServiceOps {
		if _, err := p.run(ctx, "", cfg.UseraddBin, "--home-dir", home,
			"--shell", "/usr/sbin/nologin", "--no-create-home", username); err != nil {
			// Existing user: update home/shell instead of failing the panel op.
			if !strings.Contains(err.Error(), "already exists") {
				return err
			}
		}
		if _, err := p.run(ctx, username+":"+password+"\n", cfg.ChpasswdBin); err != nil {
			return err
		}
	}
	conf := fmt.Sprintf("# Managed by LiraPanel — vsftpd per-user config for %s\nlocal_root=%s\nchroot_local_user=YES\nallow_writeable_chroot=YES\nwrite_enable=YES\n", username, home)
	return writeFileAtomic(filepath.Join(cfg.VsftpdDir, "users", username), []byte(conf), 0o644)
}

func (p *Provisioner) SetFTPPassword(ctx context.Context, username, password string) error {
	cfg := p.v4()
	if !ftpUserRe.MatchString(username) || len(password) < 10 {
		return fmt.Errorf("invalid FTP username or password too short (min 10)")
	}
	if p.cfg.SkipServiceOps {
		return nil
	}
	_, err := p.run(ctx, username+":"+password+"\n", cfg.ChpasswdBin)
	return err
}

func (p *Provisioner) DeleteFTPAccount(ctx context.Context, username string) error {
	cfg := p.v4()
	if !ftpUserRe.MatchString(username) {
		return fmt.Errorf("invalid FTP username")
	}
	_ = os.Remove(filepath.Join(cfg.VsftpdDir, "users", username))
	if p.cfg.SkipServiceOps {
		return nil
	}
	// userdel without -r: website files are never deleted with the FTP login.
	_, err := p.run(ctx, "", cfg.UserdelBin, username)
	return err
}

// --- Security centre ---------------------------------------------------------

func (p *Provisioner) Fail2banStatus(ctx context.Context) map[string]any {
	cfg := p.v4()
	if p.cfg.SkipServiceOps {
		return map[string]any{"status": "unknown (test mode)", "jails": []any{}, "raw": ""}
	}
	out, err := p.run(ctx, "", cfg.Fail2banBin, "status")
	if err != nil {
		return map[string]any{"status": "unavailable", "jails": []any{},
			"raw": strings.TrimSpace(out + " " + err.Error())}
	}
	jails := []map[string]any{}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "Jail list:") {
			names := strings.TrimSpace(strings.SplitN(line, "Jail list:", 2)[1])
			for _, name := range strings.Split(names, ",") {
				name = strings.TrimSpace(name)
				if name == "" {
					continue
				}
				j := map[string]any{"name": name, "status": "active", "banned_count": 0, "banned_ips": []string{}}
				if jo, err := p.run(ctx, "", cfg.Fail2banBin, "status", name); err == nil {
					for _, jl := range strings.Split(jo, "\n") {
						if strings.Contains(jl, "Currently banned:") {
							n, _ := strconv.Atoi(strings.TrimSpace(strings.SplitN(jl, ":", 2)[1]))
							j["banned_count"] = n
						}
					}
					j["banned_ips"] = parseBannedIPs(jo)
					j["raw"] = jo
				}
				jails = append(jails, j)
			}
		}
	}
	total := 0
	for _, j := range jails {
		if ips, ok := j["banned_ips"].([]string); ok {
			total += len(ips)
		}
	}
	return map[string]any{"status": "active", "installed": true, "jails": jails,
		"total_banned": total, "raw": out,
		"note": "Fail2ban is installed and enabled by default (install.sh --with-fail2ban; opt out with --without-fail2ban). Unban runs fail2ban-client set <jail> unbanip <ip>."}
}

type FirewallRule struct {
	Port   int    `json:"port"`
	Proto  string `json:"proto"`
	Action string `json:"action"`
	From   string `json:"from"`
	Raw    string `json:"raw"`
}

func validateFirewallRule(port int, proto, action string) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("port must be 1-65535")
	}
	if proto != "tcp" && proto != "udp" {
		return fmt.Errorf("protocol must be tcp or udp")
	}
	if action != "allow" && action != "deny" {
		return fmt.Errorf("action must be allow or deny")
	}
	return nil
}

func (p *Provisioner) FirewallRules(ctx context.Context) (string, []FirewallRule, string) {
	status, raw := p.FirewallStatus(ctx)
	rules := []FirewallRule{}
	re := regexp.MustCompile(`^(\d+)(?:/(tcp|udp))?\s+(ALLOW|DENY|LIMIT)\s+(.+)$`)
	for _, line := range strings.Split(raw, "\n") {
		m := re.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		port, _ := strconv.Atoi(m[1])
		proto := m[2]
		if proto == "" {
			proto = "tcp"
		}
		rules = append(rules, FirewallRule{Port: port, Proto: proto,
			Action: strings.ToLower(m[3]), From: strings.TrimSpace(m[4]), Raw: strings.TrimSpace(line)})
	}
	return status, rules, raw
}

// rc24: 2087 admin panel, 2083 user/reseller panel, 8080 legacy
// redirect listener — removing any allow rule could lock the
// admin/users out of the panel.
var protectedPorts = map[int]string{22: "SSH", 80: "HTTP", 443: "HTTPS", 2087: "LiraPanel admin", 2083: "LiraPanel user", 8080: "LiraPanel redirect"}

func (p *Provisioner) FirewallChange(ctx context.Context, port int, proto, action string, remove bool) error {
	if err := validateFirewallRule(port, proto, action); err != nil {
		return err
	}
	if remove && action == "allow" {
		if label, ok := protectedPorts[port]; ok {
			return fmt.Errorf("refusing to remove the allow rule for port %d (%s) — you could lock yourself out of the server/panel", port, label)
		}
	}
	if p.cfg.SkipServiceOps {
		return nil
	}
	spec := fmt.Sprintf("%d/%s", port, proto)
	var err error
	if currentOSInfo().Firewall == "firewalld" && getenv("LIRA_UFW_BIN") == "" {
		// firewalld has no deny-by-port in the default zone model the
		// panel exposes; allow/remove map to add/remove-port. Deny is
		// reported honestly instead of faked.
		bin := currentOSInfo().firewallBin()
		switch {
		case remove:
			_, err = p.run(ctx, "", bin, "--permanent", "--remove-port="+spec)
		case action == "allow":
			_, err = p.run(ctx, "", bin, "--permanent", "--add-port="+spec)
		default:
			return fmt.Errorf("firewalld: deny rules are not supported by the panel yet — use a rich rule by hand (firewall-cmd --permanent --add-rich-rule)")
		}
		if err == nil {
			_, err = p.run(ctx, "", bin, "--reload")
		}
		return err
	}
	if remove {
		_, err = p.run(ctx, "", p.cfg.UfwBin, "delete", action, spec)
	} else {
		_, err = p.run(ctx, "", p.cfg.UfwBin, action, spec)
	}
	return err
}

// --- SSH keys ----------------------------------------------------------------

type SSHKeyInfo struct {
	Fingerprint string `json:"fingerprint"`
	Type        string `json:"type"`
	Comment     string `json:"comment"`
	Label       string `json:"label,omitempty"`
}

func parseSSHKey(line string) (SSHKeyInfo, string, error) {
	line = strings.TrimSpace(line)
	if line == "" || strings.ContainsAny(line, "\n\r") || len(line) > 4096 {
		return SSHKeyInfo{}, "", fmt.Errorf("invalid SSH public key")
	}
	pub, comment, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil {
		return SSHKeyInfo{}, "", fmt.Errorf("could not parse SSH public key: %v", err)
	}
	info := SSHKeyInfo{Fingerprint: ssh.FingerprintSHA256(pub), Type: pub.Type(), Comment: comment}
	return info, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub))) +
		func() string {
			if comment != "" {
				return " " + comment
			}
			return ""
		}(), nil
}

func (p *Provisioner) ListSSHKeys() ([]SSHKeyInfo, error) {
	cfg := p.v4()
	data, err := os.ReadFile(cfg.SSHAuthorized)
	if os.IsNotExist(err) {
		return []SSHKeyInfo{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []SSHKeyInfo{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if info, _, err := parseSSHKey(line); err == nil {
			out = append(out, info)
		}
	}
	return out, nil
}

func (p *Provisioner) AddSSHKey(publicKey string) (SSHKeyInfo, error) {
	cfg := p.v4()
	info, normalized, err := parseSSHKey(publicKey)
	if err != nil {
		return info, err
	}
	existing, _ := p.ListSSHKeys()
	for _, k := range existing {
		if k.Fingerprint == info.Fingerprint {
			return info, fmt.Errorf("this SSH key is already authorized (%s)", info.Fingerprint)
		}
	}
	if err := os.MkdirAll(filepath.Dir(cfg.SSHAuthorized), 0o700); err != nil {
		return info, err
	}
	f, err := os.OpenFile(cfg.SSHAuthorized, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return info, err
	}
	defer f.Close()
	if _, err := f.WriteString(normalized + "\n"); err != nil {
		return info, err
	}
	return info, nil
}

func (p *Provisioner) RemoveSSHKey(fingerprint string) error {
	cfg := p.v4()
	data, err := os.ReadFile(cfg.SSHAuthorized)
	if err != nil {
		return err
	}
	var kept []string
	found := false
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" && !strings.HasPrefix(trimmed, "#") {
			if info, _, err := parseSSHKey(trimmed); err == nil && info.Fingerprint == fingerprint {
				found = true
				continue
			}
		}
		if trimmed != "" {
			kept = append(kept, line)
		}
	}
	if !found {
		return fmt.Errorf("SSH key %s not found", fingerprint)
	}
	return writeFileAtomic(cfg.SSHAuthorized, []byte(strings.Join(kept, "\n")+"\n"), 0o600)
}

var _ = crypto.SHA256
