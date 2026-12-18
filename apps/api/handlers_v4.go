// SPDX-License-Identifier: AGPL-3.0-only
package main

// v0.4.0 endpoints: email (mailboxes/aliases/forwarder/catch-all/DKIM),
// DNS zones/records, FTP accounts, security centre (fail2ban/firewall/
// SSH keys/audit/login history) and TOTP 2FA.

import (
	"fmt"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// --- helpers -----------------------------------------------------------------

func fieldStr(r Resource, key string) string {
	if v, ok := r.Fields[key].(string); ok {
		return v
	}
	return ""
}
func fieldInt(r Resource, key string) int64 {
	switch v := r.Fields[key].(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	case int:
		return int64(v)
	}
	return 0
}
func fieldBool(r Resource, key string) bool {
	v, _ := r.Fields[key].(bool)
	return v
}

// publicResource strips secret fields before returning a resource.
func publicResource(r Resource) Resource {
	out := r
	out.Fields = map[string]any{}
	for k, v := range r.Fields {
		if strings.Contains(k, "password") || strings.Contains(k, "secret") || strings.Contains(k, "hash") {
			continue
		}
		out.Fields[k] = v
	}
	// Normalise legacy demo seed fields.
	if _, ok := out.Fields["email"]; !ok {
		if addr := fieldStr(r, "address"); addr != "" {
			out.Fields["email"] = addr
			if parts := strings.SplitN(addr, "@", 2); len(parts) == 2 {
				out.Fields["domain"] = parts[1]
				out.Fields["local_part"] = parts[0]
			}
		}
	}
	if _, ok := out.Fields["domain"]; !ok {
		if name := fieldStr(r, "name"); name != "" {
			out.Fields["domain"] = name
		}
	}
	return out
}

func (a *app) visibleResources(actor *User, collection string) []Resource {
	var out []Resource
	for _, r := range a.store.Resources(collection) {
		if a.canAccessOwner(actor, r.OrganizationID, r.OwnerID) {
			out = append(out, publicResource(r))
		}
	}
	if out == nil {
		out = []Resource{}
	}
	return out
}

func (a *app) resourceForActor(w http.ResponseWriter, r *http.Request, collection, id string) (*Resource, bool) {
	actor := userFrom(r.Context())
	res, ok := a.store.Resource(collection, id)
	if !ok || !a.canAccessOwner(actor, res.OrganizationID, res.OwnerID) {
		writeError(w, r, http.StatusNotFound, "not_found", "Not found")
		return nil, false
	}
	return res, true
}

// domainClaimedByOther reports whether domain (or a parent of it)
// is already a website/alias, mail domain, DNS zone, mailbox or
// mail-alias domain belonging to an account the actor cannot
// access. Mailbox/alias/mail-domain creation had no such check, so
// any tenant could create e.g. info@<another tenant's domain> or a
// catch-all for it and syncMail would publish it server-wide in
// Postfix/Dovecot. Unclaimed domains stay allowed (standalone mail
// domains without a website are a supported flow).
func (a *app) domainClaimedByOther(actor *User, domain string) bool {
	domain = strings.ToLower(strings.TrimSpace(domain))
	claimed := func(claimedDomain, orgID, ownerID string) bool {
		claimedDomain = strings.ToLower(strings.TrimSpace(claimedDomain))
		if claimedDomain == "" {
			return false
		}
		if domain != claimedDomain && !strings.HasSuffix(domain, "."+claimedDomain) {
			return false
		}
		return !a.canAccessOwner(actor, orgID, ownerID)
	}
	for _, site := range a.store.Websites() {
		if claimed(site.Domain, site.OrganizationID, site.OwnerID) {
			return true
		}
		for _, al := range site.Aliases {
			if claimed(al, site.OrganizationID, site.OwnerID) {
				return true
			}
		}
	}
	for _, coll := range []string{"mail_domains", "dns_zones"} {
		for _, res := range a.store.Resources(coll) {
			d := fieldStr(res, "domain")
			if d == "" {
				d = fieldStr(res, "name")
			}
			if claimed(d, res.OrganizationID, res.OwnerID) {
				return true
			}
		}
	}
	for _, res := range a.store.Resources("mailboxes") {
		d := fieldStr(res, "domain")
		if d == "" {
			addr := fieldStr(res, "email")
			if addr == "" {
				addr = fieldStr(res, "address")
			}
			if parts := strings.SplitN(addr, "@", 2); len(parts) == 2 {
				d = parts[1]
			}
		}
		if d != "" && strings.EqualFold(d, domain) &&
			!a.canAccessOwner(actor, res.OrganizationID, res.OwnerID) {
			return true
		}
	}
	for _, res := range a.store.Resources("mail_aliases") {
		src := strings.TrimPrefix(fieldStr(res, "source"), "@")
		if parts := strings.SplitN(src, "@", 2); len(parts) == 2 {
			src = parts[1]
		}
		if src != "" && strings.EqualFold(src, domain) &&
			!a.canAccessOwner(actor, res.OrganizationID, res.OwnerID) {
			return true
		}
	}
	return false
}

// syncMail rebuilds Postfix/Dovecot config from ALL mailboxes/aliases in
// state (server-wide config, not per-tenant). Demo mode: records only.
func (a *app) syncMail(r *http.Request) error {
	if a.prov == nil {
		return nil
	}
	domainSet := map[string]bool{}
	var boxes []MailboxRecord
	for _, m := range a.store.Resources("mailboxes") {
		email := fieldStr(m, "email")
		if email == "" {
			email = fieldStr(m, "address")
		}
		parts := strings.SplitN(email, "@", 2)
		if len(parts) != 2 {
			continue
		}
		domainSet[parts[1]] = true
		boxes = append(boxes, MailboxRecord{Email: email, LocalPart: parts[0], Domain: parts[1],
			PasswordHash: fieldStr(m, "password_hash"), QuotaMB: fieldInt(m, "quota_mb"),
			Autoresponder:        fieldBool(m, "autoresponder_enabled"),
			AutoresponderSubject: fieldStr(m, "autoresponder_subject"),
			AutoresponderMessage: fieldStr(m, "autoresponder_message")})
	}
	for _, d := range a.store.Resources("mail_domains") {
		if dom := fieldStr(d, "domain"); dom != "" {
			domainSet[dom] = true
		}
	}
	var aliases []MailAliasRecord
	for _, al := range a.store.Resources("mail_aliases") {
		aliases = append(aliases, MailAliasRecord{Source: fieldStr(al, "source"),
			Destination: fieldStr(al, "destination"), Kind: fieldStr(al, "kind")})
		if parts := strings.SplitN(fieldStr(al, "source"), "@", 2); len(parts) == 2 {
			domainSet[parts[1]] = true
		}
	}
	var domains []string
	for d := range domainSet {
		domains = append(domains, d)
	}
	return a.prov.SyncMailConfig(r.Context(), domains, boxes, aliases)
}

func (a *app) mailDomainRecord(domain string) (*Resource, bool) {
	for _, d := range a.store.Resources("mail_domains") {
		if fieldStr(d, "domain") == domain {
			dd := d
			return &dd, true
		}
	}
	return nil, false
}

// --- Email -------------------------------------------------------------------

func (a *app) handleMailStatus(w http.ResponseWriter, r *http.Request) {
	if a.prov == nil {
		writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
			"postfix": "unknown (demo mode)", "dovecot": "unknown (demo mode)",
			"opendkim": "unknown (demo mode)", "webmail": "not installed (optional: install.sh --with-webmail)",
			"note": "Demo mode: mailbox records only. On the VPS, install.sh sets up Postfix + Dovecot + OpenDKIM."}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"postfix":  serviceActive(a.prov, r.Context(), "postfix"),
		"dovecot":  serviceActive(a.prov, r.Context(), "dovecot"),
		"opendkim": serviceActive(a.prov, r.Context(), "opendkim"),
		"webmail":  serviceActive(a.prov, r.Context(), "roundcube"),
		"note":     "Sending mail also needs: PTR/rDNS for the VPS IP, port 25 open (many providers block it), and SPF/DKIM/DMARC records published in DNS."}})
}

func (a *app) handleListMailDomains(w http.ResponseWriter, r *http.Request) {
	listResponse(w, r, a.visibleResources(userFrom(r.Context()), "mail_domains"))
}

func (a *app) handleCreateMailDomain(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	var body struct {
		Domain  string `json:"domain"`
		OwnerID string `json:"owner_id"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	domain := strings.ToLower(strings.TrimSpace(body.Domain))
	if !validDomain(domain) {
		writeError(w, r, http.StatusBadRequest, "validation", "Enter a valid domain, e.g. example.com")
		return
	}
	if _, exists := a.mailDomainRecord(domain); exists {
		writeError(w, r, http.StatusConflict, "exists", "Mail domain already exists")
		return
	}
	ownerID, ok := a.resolveOwner(w, r, body.OwnerID)
	if !ok {
		return
	}
	if a.domainClaimedByOther(actor, domain) {
		writeError(w, r, http.StatusForbidden, "forbidden", "Domain "+domain+" belongs to another account")
		return
	}
	selector := "default"
	dkimTXT := ""
	if a.prov != nil {
		txt, err := a.prov.GenerateDKIM(domain, selector)
		if err != nil {
			writeError(w, r, http.StatusBadGateway, "dkim_failed", err.Error())
			return
		}
		dkimTXT = txt
	}
	rec := a.store.CreateResource("mail_domains", Resource{
		OrganizationID: actor.OrganizationID, OwnerID: ownerID,
		Fields: map[string]any{"domain": domain, "dkim_selector": selector,
			"dkim_txt": dkimTXT, "status": "active"}})
	// Attach suggested DNS records for convenience.
	suggested := []map[string]any{}
	if a.prov != nil {
		suggested = a.prov.SuggestedMailDNS(domain, selector, dkimTXT)
	}
	if err := a.syncMail(r); err != nil {
		writeError(w, r, http.StatusBadGateway, "mail_sync_failed", err.Error())
		return
	}
	a.job(actor.OrganizationID, "mail.domain.create", domain, "succeeded", "Mail domain + DKIM key created; publish the DNS records shown")
	writeJSON(w, http.StatusCreated, map[string]any{"data": publicResource(rec), "dns_records": suggested})
}

func (a *app) handleDeleteMailDomain(w http.ResponseWriter, r *http.Request) {
	rec, ok := a.resourceForActor(w, r, "mail_domains", r.PathValue("id"))
	if !ok {
		return
	}
	domain := fieldStr(*rec, "domain")
	for _, m := range a.store.Resources("mailboxes") {
		if strings.HasSuffix(fieldStr(m, "email"), "@"+domain) {
			writeError(w, r, http.StatusConflict, "in_use", "Delete the mailboxes on this domain first")
			return
		}
	}
	a.store.DeleteResource("mail_domains", rec.ID)
	_ = a.syncMail(r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *app) handleRegenerateDKIM(w http.ResponseWriter, r *http.Request) {
	rec, ok := a.resourceForActor(w, r, "mail_domains", r.PathValue("id"))
	if !ok {
		return
	}
	if a.prov == nil {
		writeError(w, r, http.StatusServiceUnavailable, "demo_mode", "DKIM keys are generated on the real server install")
		return
	}
	domain := fieldStr(*rec, "domain")
	selector := fieldStr(*rec, "dkim_selector")
	if selector == "" {
		selector = "default"
	}
	txt, err := a.prov.GenerateDKIM(domain, selector)
	if err != nil {
		writeError(w, r, http.StatusBadGateway, "dkim_failed", err.Error())
		return
	}
	updated, _ := a.store.UpdateResource("mail_domains", rec.ID, map[string]any{"dkim_txt": txt})
	writeJSON(w, http.StatusOK, map[string]any{"data": publicResource(*updated),
		"message": "New DKIM key generated — update the " + selector + "._domainkey TXT record in DNS, old signatures will fail until DNS propagates"})
}

func (a *app) handleMailDNSRecords(w http.ResponseWriter, r *http.Request) {
	domain := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("domain")))
	if !validDomain(domain) {
		writeError(w, r, http.StatusBadRequest, "validation", "domain query parameter must be a valid domain")
		return
	}
	selector, txt := "default", ""
	if rec, ok := a.mailDomainRecord(domain); ok {
		selector, txt = fieldStr(*rec, "dkim_selector"), fieldStr(*rec, "dkim_txt")
	}
	prov := a.prov
	if prov == nil {
		prov = NewProvisioner(provConfigFromEnv())
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": prov.SuggestedMailDNS(domain, selector, txt)})
}

func (a *app) handleListMailboxes(w http.ResponseWriter, r *http.Request) {
	listResponse(w, r, a.visibleResources(userFrom(r.Context()), "mailboxes"))
}

func (a *app) handleCreateMailbox(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	var body struct {
		LocalPart string `json:"local_part"`
		Domain    string `json:"domain"`
		Password  string `json:"password"`
		QuotaMB   int64  `json:"quota_mb"`
		OwnerID   string `json:"owner_id"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	local := strings.ToLower(strings.TrimSpace(body.LocalPart))
	domain := strings.ToLower(strings.TrimSpace(body.Domain))
	if !validLocalPart(local) || !validDomain(domain) {
		writeError(w, r, http.StatusBadRequest, "validation", "Enter a valid mailbox name and domain, e.g. info + example.com")
		return
	}
	generated := false
	if body.Password == "" {
		body.Password = generateStrongPasswordRC27()
		generated = true
	}
	if len(body.Password) < 10 {
		writeError(w, r, http.StatusBadRequest, "validation", "Mailbox password must be at least 10 characters")
		return
	}
	if body.QuotaMB < 0 || body.QuotaMB > 102400 {
		writeError(w, r, http.StatusBadRequest, "validation", "Quota must be 0-102400 MB (0 = default 2048 MB)")
		return
	}
	email := local + "@" + domain
	for _, m := range a.store.Resources("mailboxes") {
		if fieldStr(m, "email") == email || fieldStr(m, "address") == email {
			writeError(w, r, http.StatusConflict, "exists", "Mailbox already exists")
			return
		}
	}
	ownerID, ok := a.resolveOwner(w, r, body.OwnerID)
	if !ok {
		return
	}
	if err := a.quotaCheck(ownerID, "email"); err != nil {
		writeError(w, r, http.StatusForbidden, "quota_exceeded", err.Error())
		return
	}
	if a.domainClaimedByOther(actor, domain) {
		writeError(w, r, http.StatusForbidden, "forbidden", "Domain "+domain+" belongs to another account")
		return
	}
	// Auto-create the mail domain (with DKIM) on first mailbox.
	if _, exists := a.mailDomainRecord(domain); !exists && a.prov != nil {
		selector := "default"
		txt, err := a.prov.GenerateDKIM(domain, selector)
		if err != nil {
			writeError(w, r, http.StatusBadGateway, "dkim_failed", err.Error())
			return
		}
		a.store.CreateResource("mail_domains", Resource{OrganizationID: actor.OrganizationID,
			OwnerID: ownerID, Fields: map[string]any{"domain": domain,
				"dkim_selector": selector, "dkim_txt": txt, "status": "active"}})
	}
	hash := ""
	if a.prov != nil {
		hash = a.prov.hashMailboxPassword(r.Context(), body.Password)
	} else {
		hash = "{SHA512-CRYPT}" + sha512Crypt(body.Password, randomSalt(16), 5000)
	}
	quota := body.QuotaMB
	if quota == 0 {
		quota = 2048
	}
	rec := a.store.CreateResource("mailboxes", Resource{
		OrganizationID: actor.OrganizationID, OwnerID: ownerID,
		Fields: map[string]any{"email": email, "local_part": local, "domain": domain,
			"quota_mb": quota, "used_mb": int64(0), "status": "active",
			"password_hash": hash, "autoresponder_enabled": false}})
	if err := a.syncMail(r); err != nil {
		writeError(w, r, http.StatusBadGateway, "mail_sync_failed",
			"Mailbox saved but mail config sync failed: "+err.Error())
		return
	}
	a.job(actor.OrganizationID, "mailbox.create", email, "succeeded", "Mailbox created; publish MX/SPF/DKIM/DMARC DNS records")
	writeJSON(w, http.StatusCreated, map[string]any{"data": publicResource(rec),
		"password_once": body.Password, "generated": generated,
		"credentials": map[string]any{"email": email, "password": body.Password,
			"imap_host": "mail." + domain, "smtp_host": "mail." + domain,
			"quota_mb": quota}})
}

func (a *app) handlePatchMailbox(w http.ResponseWriter, r *http.Request) {
	rec, ok := a.resourceForActor(w, r, "mailboxes", r.PathValue("id"))
	if !ok {
		return
	}
	var body struct {
		QuotaMB              *int64  `json:"quota_mb"`
		Password             *string `json:"password"`
		AutoresponderEnabled *bool   `json:"autoresponder_enabled"`
		AutoresponderSubject *string `json:"autoresponder_subject"`
		AutoresponderMessage *string `json:"autoresponder_message"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	patch := map[string]any{}
	if body.QuotaMB != nil {
		if *body.QuotaMB < 0 {
			writeError(w, r, http.StatusBadRequest, "validation", "Quota cannot be negative")
			return
		}
		patch["quota_mb"] = *body.QuotaMB
	}
	if body.Password != nil {
		if len(*body.Password) < 10 {
			writeError(w, r, http.StatusBadRequest, "validation", "Mailbox password must be at least 10 characters")
			return
		}
		if a.prov != nil {
			patch["password_hash"] = a.prov.hashMailboxPassword(r.Context(), *body.Password)
		} else {
			patch["password_hash"] = "{SHA512-CRYPT}" + sha512Crypt(*body.Password, randomSalt(16), 5000)
		}
	}
	if body.AutoresponderEnabled != nil {
		patch["autoresponder_enabled"] = *body.AutoresponderEnabled
	}
	if body.AutoresponderSubject != nil {
		patch["autoresponder_subject"] = strings.TrimSpace(*body.AutoresponderSubject)
	}
	if body.AutoresponderMessage != nil {
		patch["autoresponder_message"] = strings.TrimSpace(*body.AutoresponderMessage)
	}
	updated, _ := a.store.UpdateResource("mailboxes", rec.ID, patch)
	if err := a.syncMail(r); err != nil {
		writeError(w, r, http.StatusBadGateway, "mail_sync_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": publicResource(*updated),
		"message": "Mailbox updated. Autoresponder writes a Sieve vacation script; it activates when Dovecot Sieve is enabled on the server."})
}

func (a *app) handleDeleteMailbox(w http.ResponseWriter, r *http.Request) {
	rec, ok := a.resourceForActor(w, r, "mailboxes", r.PathValue("id"))
	if !ok {
		return
	}
	a.store.DeleteResource("mailboxes", rec.ID)
	_ = a.syncMail(r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true,
		"message": "Mailbox login removed. Stored mail files are kept on the server under the mail root (delete manually if wanted)."})
}

func (a *app) handleListMailAliases(w http.ResponseWriter, r *http.Request) {
	listResponse(w, r, a.visibleResources(userFrom(r.Context()), "mail_aliases"))
}

func (a *app) handleCreateMailAlias(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	var body struct {
		Source      string `json:"source"`
		Destination string `json:"destination"`
		Kind        string `json:"kind"`
		OwnerID     string `json:"owner_id"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	source := strings.ToLower(strings.TrimSpace(body.Source))
	dest := strings.ToLower(strings.TrimSpace(body.Destination))
	kind := body.Kind
	if kind == "" {
		kind = "alias"
	}
	if kind != "alias" && kind != "forwarder" && kind != "catch_all" {
		writeError(w, r, http.StatusBadRequest, "validation", "kind must be alias, forwarder or catch_all")
		return
	}
	if kind == "catch_all" {
		// Accept "example.com" or "@example.com", store Postfix form "@example.com".
		dom := strings.TrimPrefix(strings.TrimPrefix(source, "*@"), "@")
		if !validDomain(dom) {
			writeError(w, r, http.StatusBadRequest, "validation", "Catch-all source must be a domain, e.g. example.com")
			return
		}
		source = "@" + dom
	} else if !emailRe.MatchString(source) {
		writeError(w, r, http.StatusBadRequest, "validation", "Source must be a full email address")
		return
	}
	if !emailRe.MatchString(dest) {
		writeError(w, r, http.StatusBadRequest, "validation", "Destination must be a full email address")
		return
	}
	for _, al := range a.store.Resources("mail_aliases") {
		if fieldStr(al, "source") == source {
			writeError(w, r, http.StatusConflict, "exists", "An alias/forwarder for this source already exists")
			return
		}
	}
	ownerID, ok := a.resolveOwner(w, r, body.OwnerID)
	if !ok {
		return
	}
	sourceDomain := strings.TrimPrefix(source, "@")
	if parts := strings.SplitN(sourceDomain, "@", 2); len(parts) == 2 {
		sourceDomain = parts[1]
	}
	if a.domainClaimedByOther(actor, sourceDomain) {
		writeError(w, r, http.StatusForbidden, "forbidden", "Domain "+sourceDomain+" belongs to another account")
		return
	}
	rec := a.store.CreateResource("mail_aliases", Resource{
		OrganizationID: actor.OrganizationID, OwnerID: ownerID,
		Fields: map[string]any{"source": source, "destination": dest, "kind": kind, "status": "active"}})
	if err := a.syncMail(r); err != nil {
		writeError(w, r, http.StatusBadGateway, "mail_sync_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"data": publicResource(rec)})
}

func (a *app) handleDeleteMailAlias(w http.ResponseWriter, r *http.Request) {
	rec, ok := a.resourceForActor(w, r, "mail_aliases", r.PathValue("id"))
	if !ok {
		return
	}
	a.store.DeleteResource("mail_aliases", rec.ID)
	_ = a.syncMail(r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *app) handleMailQueue(w http.ResponseWriter, r *http.Request) {
	if a.prov == nil {
		writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
			"status": "unknown", "raw": "Demo mode: mail queue is only available on the real server install."}})
		return
	}
	status, raw := a.prov.MailQueue(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"status": status, "raw": raw}})
}

// --- DNS ---------------------------------------------------------------------

func (a *app) zoneRecords(zoneID string) []Resource {
	var out []Resource
	for _, rec := range a.store.Resources("dns_records") {
		if fieldStr(rec, "zone_id") == zoneID {
			out = append(out, rec)
		}
	}
	return out
}

// ensureZoneGlueRC10 repairs zones created before rc10 (and any
// zone whose glue was deleted): ZoneFile declares ns1/ns2.<zone> as
// NS, so in-zone A glue for both must exist or named-checkzone
// rejects the zone and every record create returns 502. Called at
// the top of syncZone so glue is added BEFORE the zone file is
// rendered/reloaded — the first record create after repair must
// not 502 once and succeed on retry (rc9 live ordering bug).
func (a *app) ensureZoneGlueRC10(zone *Resource) bool {
	ip := a.serverIPRC6()
	if ip == "" {
		// Fall back to any A record already in this zone (apex
		// first, then www/mail/ftp), then ns1 glue from another
		// zone on this server (rc11: live auto-created test zone
		// had synthesised zone-file glue but no store records).
		for _, want := range []string{"@", "www", "mail", "ftp", "ns1", "ns2"} {
			for _, rec := range a.zoneRecords(zone.ID) {
				if fieldStr(rec, "name") == want && fieldStr(rec, "type") == "A" {
					ip = fieldStr(rec, "value")
					break
				}
			}
			if ip != "" {
				break
			}
		}
	}
	if ip == "" {
		for _, rec := range a.store.Resources("dns_records") {
			if fieldStr(rec, "name") == "ns1" && fieldStr(rec, "type") == "A" {
				ip = fieldStr(rec, "value")
				break
			}
		}
	}
	if ip == "" {
		return false
	}
	added := false
	for _, name := range []string{"ns1", "ns2"} {
		found := false
		for _, rec := range a.zoneRecords(zone.ID) {
			if fieldStr(rec, "name") == name && fieldStr(rec, "type") == "A" {
				found = true
				break
			}
		}
		if !found {
			a.addDNSRecord(zone, zone.OwnerID, DNSRecord{Name: name, Type: "A", Value: ip, TTL: 3600})
			added = true
		}
	}
	return added
}

func (a *app) syncZone(r *http.Request, zone *Resource) error {
	// rc11: store glue repair runs even without provisioning, so
	// records list always shows ns1/ns2 (not only zone file).
	if a.ensureZoneGlueRC10(zone) {
		a.bumpSerial(zone)
	}
	if a.prov == nil {
		return nil
	}
	domain := fieldStr(*zone, "domain")
	if domain == "" {
		domain = fieldStr(*zone, "name")
	}
	var records []DNSRecord
	for _, rec := range a.zoneRecords(zone.ID) {
		records = append(records, DNSRecord{Name: fieldStr(rec, "name"),
			Type: fieldStr(rec, "type"), Value: fieldStr(rec, "value"),
			TTL: int(fieldInt(rec, "ttl")), Priority: int(fieldInt(rec, "priority"))})
	}
	var all []string
	for _, z := range a.store.Resources("dns_zones") {
		d := fieldStr(z, "domain")
		if d == "" {
			d = fieldStr(z, "name")
		}
		if d != "" {
			all = append(all, d)
		}
	}
	return a.prov.SyncZone(r.Context(), domain, fieldInt(*zone, "serial"), records, all)
}

func (a *app) bumpSerial(zone *Resource) {
	serial := fieldInt(*zone, "serial")
	nowSerial, _ := strconv.ParseInt(time.Now().UTC().Format("20060102")+"01", 10, 64)
	if serial < nowSerial {
		serial = nowSerial
	} else {
		serial++
	}
	a.store.UpdateResource("dns_zones", zone.ID, map[string]any{"serial": serial})
	zone.Fields["serial"] = serial
}

func (a *app) handleListDNSZones(w http.ResponseWriter, r *http.Request) {
	zones := a.visibleResources(userFrom(r.Context()), "dns_zones")
	for i := range zones {
		if a.ensureZoneGlueRC10(&zones[i]) {
			a.bumpSerial(&zones[i])
		}
		zones[i].Fields["records"] = len(a.zoneRecords(zones[i].ID))
	}
	listResponse(w, r, zones)
}

func (a *app) handleCreateDNSZone(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	var body struct {
		Domain  string `json:"domain"`
		OwnerID string `json:"owner_id"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	domain := strings.ToLower(strings.TrimSpace(body.Domain))
	if !validDomain(domain) {
		writeError(w, r, http.StatusBadRequest, "validation", "Enter a valid domain, e.g. example.com")
		return
	}
	for _, z := range a.store.Resources("dns_zones") {
		if fieldStr(z, "domain") == domain || fieldStr(z, "name") == domain {
			writeError(w, r, http.StatusConflict, "exists", "DNS zone already exists for this domain")
			return
		}
	}
	ownerID, ok := a.resolveOwner(w, r, body.OwnerID)
	if !ok {
		return
	}
	serial, _ := strconv.ParseInt(time.Now().UTC().Format("20060102")+"01", 10, 64)
	rec := a.store.CreateResource("dns_zones", Resource{
		OrganizationID: actor.OrganizationID, OwnerID: ownerID,
		Fields: map[string]any{"domain": domain, "name": domain, "serial": serial, "status": "active"}})
	if err := a.syncZone(r, &rec); err != nil {
		// Roll back the half-created zone (incl. glue records the
		// sync added) so fixing the cause and retrying the same
		// domain works instead of hitting "already exists".
		for _, rr := range a.zoneRecords(rec.ID) {
			a.store.DeleteResource("dns_records", rr.ID)
		}
		a.store.DeleteResource("dns_zones", rec.ID)
		writeError(w, r, http.StatusBadGateway, "dns_sync_failed",
			"DNS zone creation failed and was rolled back (fix the cause, then retry): "+err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"data": publicResource(rec),
		"message": "Zone created. It only answers public queries if BIND is installed (install.sh --with-dns) AND the registrar NS records + glue point to this server (ns1/ns2." + domain + ")."})
}

func (a *app) handleDeleteDNSZone(w http.ResponseWriter, r *http.Request) {
	rec, ok := a.resourceForActor(w, r, "dns_zones", r.PathValue("id"))
	if !ok {
		return
	}
	for _, rr := range a.zoneRecords(rec.ID) {
		a.store.DeleteResource("dns_records", rr.ID)
	}
	domain := fieldStr(*rec, "domain")
	a.store.DeleteResource("dns_zones", rec.ID)
	if a.prov != nil && domain != "" {
		a.prov.DeleteZoneFile(domain)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *app) handleListDNSRecords(w http.ResponseWriter, r *http.Request) {
	zone, ok := a.resourceForActor(w, r, "dns_zones", r.PathValue("id"))
	if !ok {
		return
	}
	// rc11: repair existing zones on read so ns1/ns2 store
	// records exist, not only synthesised zone-file glue.
	if a.ensureZoneGlueRC10(zone) {
		a.bumpSerial(zone)
		_ = a.syncZone(r, zone)
	}
	var out []Resource
	for _, rec := range a.zoneRecords(zone.ID) {
		out = append(out, publicResource(rec))
	}
	listResponse(w, r, out)
}

func (a *app) addDNSRecord(zone *Resource, ownerID string, rec DNSRecord) Resource {
	name := strings.ToLower(strings.TrimSpace(rec.Name))
	if name == "" {
		name = "@"
	}
	ttl := rec.TTL
	if ttl == 0 {
		ttl = 3600
	}
	return a.store.CreateResource("dns_records", Resource{
		OrganizationID: zone.OrganizationID, OwnerID: ownerID,
		Fields: map[string]any{"zone_id": zone.ID, "name": name,
			"type": strings.ToUpper(rec.Type), "value": strings.TrimSpace(rec.Value),
			"ttl": int64(ttl), "priority": int64(rec.Priority)}})
}

func (a *app) handleCreateDNSRecord(w http.ResponseWriter, r *http.Request) {
	zone, ok := a.resourceForActor(w, r, "dns_zones", r.PathValue("id"))
	if !ok {
		return
	}
	var body struct {
		Name     string `json:"name"`
		Type     string `json:"type"`
		Value    string `json:"value"`
		TTL      int    `json:"ttl"`
		Priority int    `json:"priority"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	rec := DNSRecord{Name: body.Name, Type: strings.ToUpper(body.Type),
		Value: body.Value, TTL: body.TTL, Priority: body.Priority}
	domain := fieldStr(*zone, "domain")
	if err := validateDNSRecord(domain, rec); err != nil {
		writeError(w, r, http.StatusBadRequest, "validation", err.Error())
		return
	}
	created := a.addDNSRecord(zone, zone.OwnerID, rec)
	a.bumpSerial(zone)
	if err := a.syncZone(r, zone); err != nil {
		a.store.DeleteResource("dns_records", created.ID)
		writeError(w, r, http.StatusBadGateway, "dns_sync_failed",
			"DNS record creation failed and was rolled back (fix the cause, then retry): "+err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"data": publicResource(created)})
}

func (a *app) handlePatchDNSRecord(w http.ResponseWriter, r *http.Request) {
	rec, ok := a.resourceForActor(w, r, "dns_records", r.PathValue("id"))
	if !ok {
		return
	}
	var body struct {
		Name     *string `json:"name"`
		Type     *string `json:"type"`
		Value    *string `json:"value"`
		TTL      *int    `json:"ttl"`
		Priority *int    `json:"priority"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	merged := DNSRecord{Name: fieldStr(*rec, "name"), Type: fieldStr(*rec, "type"),
		Value: fieldStr(*rec, "value"), TTL: int(fieldInt(*rec, "ttl")),
		Priority: int(fieldInt(*rec, "priority"))}
	if body.Name != nil {
		merged.Name = *body.Name
	}
	if body.Type != nil {
		merged.Type = strings.ToUpper(*body.Type)
	}
	if body.Value != nil {
		merged.Value = *body.Value
	}
	if body.TTL != nil {
		merged.TTL = *body.TTL
	}
	if body.Priority != nil {
		merged.Priority = *body.Priority
	}
	if err := validateDNSRecord("", merged); err != nil {
		writeError(w, r, http.StatusBadRequest, "validation", err.Error())
		return
	}
	oldFields := map[string]any{
		"name": fieldStr(*rec, "name"), "type": fieldStr(*rec, "type"),
		"value": fieldStr(*rec, "value"), "ttl": fieldInt(*rec, "ttl"),
		"priority": fieldInt(*rec, "priority")}
	updated, _ := a.store.UpdateResource("dns_records", rec.ID, map[string]any{
		"name": strings.ToLower(merged.Name), "type": merged.Type,
		"value": strings.TrimSpace(merged.Value), "ttl": int64(merged.TTL),
		"priority": int64(merged.Priority)})
	if zone, ok := a.store.Resource("dns_zones", fieldStr(*rec, "zone_id")); ok {
		a.bumpSerial(zone)
		if err := a.syncZone(r, zone); err != nil {
			_, _ = a.store.UpdateResource("dns_records", rec.ID, oldFields)
			writeError(w, r, http.StatusBadGateway, "dns_sync_failed",
				"DNS record update failed and was rolled back: "+err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": publicResource(*updated)})
}

func (a *app) handleDeleteDNSRecord(w http.ResponseWriter, r *http.Request) {
	rec, ok := a.resourceForActor(w, r, "dns_records", r.PathValue("id"))
	if !ok {
		return
	}
	zoneID := fieldStr(*rec, "zone_id")
	saved := *rec
	a.store.DeleteResource("dns_records", rec.ID)
	if zone, ok := a.store.Resource("dns_zones", zoneID); ok {
		a.bumpSerial(zone)
		if err := a.syncZone(r, zone); err != nil {
			// Restore the record (new ID) so panel and zone file
			// stay in agreement instead of silently diverging.
			fields := map[string]any{}
			for k, v := range saved.Fields {
				fields[k] = v
			}
			a.store.CreateResource("dns_records", Resource{
				OrganizationID: saved.OrganizationID, OwnerID: saved.OwnerID, Fields: fields})
			writeError(w, r, http.StatusBadGateway, "dns_sync_failed",
				"DNS record delete failed and was rolled back: "+err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *app) handleExportZone(w http.ResponseWriter, r *http.Request) {
	zone, ok := a.resourceForActor(w, r, "dns_zones", r.PathValue("id"))
	if !ok {
		return
	}
	domain := fieldStr(*zone, "domain")
	if domain == "" {
		domain = fieldStr(*zone, "name")
	}
	var records []DNSRecord
	for _, rec := range a.zoneRecords(zone.ID) {
		records = append(records, DNSRecord{Name: fieldStr(rec, "name"),
			Type: fieldStr(rec, "type"), Value: fieldStr(rec, "value"),
			TTL: int(fieldInt(rec, "ttl")), Priority: int(fieldInt(rec, "priority"))})
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"domain": domain, "zone_file": ZoneFile(domain, fieldInt(*zone, "serial"), records)}})
}

func (a *app) handleDNSTemplate(w http.ResponseWriter, r *http.Request) {
	zone, ok := a.resourceForActor(w, r, "dns_zones", r.PathValue("id"))
	if !ok {
		return
	}
	var body struct {
		Template string `json:"template"`
		IP       string `json:"ip"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	domain := fieldStr(*zone, "domain")
	ip := strings.TrimSpace(body.IP)
	if ip == "" {
		ip = collectMetrics().IP
	}
	if net.ParseIP(ip) == nil || net.ParseIP(ip).To4() == nil {
		writeError(w, r, http.StatusBadRequest, "validation", "Template needs the server IPv4 address (ip field)")
		return
	}
	var recs []DNSRecord
	switch body.Template {
	case "web":
		recs = []DNSRecord{{"@", "A", ip, 3600, 0}, {"www", "CNAME", domain, 3600, 0}}
	case "mail":
		recs = []DNSRecord{{"mail", "A", ip, 3600, 0}, {"@", "MX", "mail." + domain, 3600, 10},
			{"@", "TXT", "v=spf1 mx -all", 3600, 0},
			{"_dmarc", "TXT", "v=DMARC1; p=none; rua=mailto:postmaster@" + domain, 3600, 0}}
	case "full":
		recs = []DNSRecord{{"@", "A", ip, 3600, 0}, {"www", "CNAME", domain, 3600, 0},
			{"mail", "A", ip, 3600, 0}, {"ns1", "A", ip, 3600, 0}, {"ns2", "A", ip, 3600, 0},
			{"@", "MX", "mail." + domain, 3600, 10},
			{"@", "TXT", "v=spf1 mx -all", 3600, 0},
			{"_dmarc", "TXT", "v=DMARC1; p=none; rua=mailto:postmaster@" + domain, 3600, 0}}
	default:
		writeError(w, r, http.StatusBadRequest, "validation", "template must be web, mail or full")
		return
	}
	existing := map[string]bool{}
	for _, e := range a.zoneRecords(zone.ID) {
		existing[fieldStr(e, "name")+"|"+fieldStr(e, "type")+"|"+fieldStr(e, "value")] = true
	}
	added := 0
	var addedIDs []string
	for _, rec := range recs {
		key := rec.Name + "|" + rec.Type + "|" + rec.Value
		if existing[key] {
			continue
		}
		created := a.addDNSRecord(zone, zone.OwnerID, rec)
		addedIDs = append(addedIDs, created.ID)
		added++
	}
	a.bumpSerial(zone)
	if err := a.syncZone(r, zone); err != nil {
		for _, id := range addedIDs {
			a.store.DeleteResource("dns_records", id)
		}
		writeError(w, r, http.StatusBadGateway, "dns_sync_failed",
			"DNS template failed and was rolled back: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "added": added,
		"message": fmt.Sprintf("Template applied: %d record(s) added. Publish DKIM TXT from the Email page separately.", added)})
}

func (a *app) handleDNSPropagation(w http.ResponseWriter, r *http.Request) {
	domain := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("domain")))
	typ := strings.ToUpper(r.URL.Query().Get("type"))
	if typ == "" {
		typ = "A"
	}
	values, err := PropagationCheck(r.Context(), domain, typ)
	resp := map[string]any{"domain": domain, "type": typ, "values": values}
	if values == nil {
		resp["values"] = []string{}
	}
	if err != nil {
		resp["error"] = err.Error()
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": resp})
}

// --- FTP ---------------------------------------------------------------------

func (a *app) handleListFTP(w http.ResponseWriter, r *http.Request) {
	listResponse(w, r, a.visibleResources(userFrom(r.Context()), "ftp_accounts"))
}

func (a *app) handleCreateFTP(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	var body struct {
		Username  string `json:"username"`
		Password  string `json:"password"`
		WebsiteID string `json:"website_id"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	username := strings.ToLower(strings.TrimSpace(body.Username))
	web, ok := a.store.Website(body.WebsiteID)
	if !ok || !a.canAccessWebsite(actor, *web) {
		writeError(w, r, http.StatusNotFound, "not_found", "Website not found")
		return
	}
	for _, f := range a.store.Resources("ftp_accounts") {
		if fieldStr(f, "username") == username {
			writeError(w, r, http.StatusConflict, "exists", "FTP username already exists")
			return
		}
	}
	home := ""
	if a.prov != nil {
		home = a.prov.siteDir(web.Domain)
		if err := a.prov.CreateFTPAccount(r.Context(), username, body.Password, home); err != nil {
			writeError(w, r, http.StatusBadGateway, "ftp_failed", err.Error())
			return
		}
	} else {
		if !ftpUserRe.MatchString(username) || len(body.Password) < 10 {
			writeError(w, r, http.StatusBadRequest, "validation", "Invalid FTP username or password too short (min 10)")
			return
		}
		home = "/var/www/" + web.Domain
	}
	rec := a.store.CreateResource("ftp_accounts", Resource{
		OrganizationID: actor.OrganizationID, OwnerID: web.OwnerID,
		Fields: map[string]any{"username": username, "website_id": web.ID,
			"domain": web.Domain, "home": home, "status": "active"}})
	writeJSON(w, http.StatusCreated, map[string]any{"data": publicResource(rec),
		"message": "FTP account created (chrooted to the website folder). Connect with FTPS if your client supports it; plain FTP sends the password unencrypted."})
}

func (a *app) handlePatchFTP(w http.ResponseWriter, r *http.Request) {
	rec, ok := a.resourceForActor(w, r, "ftp_accounts", r.PathValue("id"))
	if !ok {
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if a.prov != nil {
		if err := a.prov.SetFTPPassword(r.Context(), fieldStr(*rec, "username"), body.Password); err != nil {
			writeError(w, r, http.StatusBadGateway, "ftp_failed", err.Error())
			return
		}
	} else if len(body.Password) < 10 {
		writeError(w, r, http.StatusBadRequest, "validation", "Password must be at least 10 characters")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "FTP password updated"})
}

func (a *app) handleDeleteFTP(w http.ResponseWriter, r *http.Request) {
	rec, ok := a.resourceForActor(w, r, "ftp_accounts", r.PathValue("id"))
	if !ok {
		return
	}
	if a.prov != nil {
		if err := a.prov.DeleteFTPAccount(r.Context(), fieldStr(*rec, "username")); err != nil {
			writeError(w, r, http.StatusBadGateway, "ftp_failed", err.Error())
			return
		}
	}
	a.store.DeleteResource("ftp_accounts", rec.ID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true,
		"message": "FTP login deleted. Website files were not touched."})
}

// --- Security centre ---------------------------------------------------------

func (a *app) handleFail2ban(w http.ResponseWriter, r *http.Request) {
	if a.prov == nil {
		writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
			"status": "unknown (demo mode)", "jails": []any{}, "raw": ""}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": a.prov.Fail2banStatus(r.Context())})
}

func (a *app) handleFirewallRules(w http.ResponseWriter, r *http.Request) {
	if a.prov == nil {
		writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
			"status": "unknown", "rules": []any{},
			"raw": "Demo mode: firewall not queried. On the VPS the installer enables the OS firewall (ufw/firewalld) (22/80/443/2087/2083 + mail/ftp ports)."}})
		return
	}
	status, rules, raw := a.prov.FirewallRules(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"status": status, "rules": rules, "raw": raw}})
}

func (a *app) firewallChange(w http.ResponseWriter, r *http.Request, remove bool) {
	var body struct {
		Port   int    `json:"port"`
		Proto  string `json:"proto"`
		Action string `json:"action"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Proto == "" {
		body.Proto = "tcp"
	}
	if body.Action == "" {
		body.Action = "allow"
	}
	if a.prov == nil {
		if err := validateFirewallRule(body.Port, body.Proto, body.Action); err != nil {
			writeError(w, r, http.StatusBadRequest, "validation", err.Error())
			return
		}
		writeError(w, r, http.StatusServiceUnavailable, "demo_mode", "Firewall changes need the real server install")
		return
	}
	if err := a.prov.FirewallChange(r.Context(), body.Port, body.Proto, body.Action, remove); err != nil {
		writeError(w, r, http.StatusBadRequest, "firewall_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
func (a *app) handleAddFirewallRule(w http.ResponseWriter, r *http.Request) {
	a.firewallChange(w, r, false)
}
func (a *app) handleDeleteFirewallRule(w http.ResponseWriter, r *http.Request) {
	a.firewallChange(w, r, true)
}

func (a *app) handleListSSHKeys(w http.ResponseWriter, r *http.Request) {
	prov := a.prov
	if prov == nil {
		prov = NewProvisioner(provConfigFromEnv())
	}
	keys, err := prov.ListSSHKeys()
	if err != nil {
		writeError(w, r, http.StatusBadGateway, "ssh_keys_failed", err.Error())
		return
	}
	// Merge labels stored in state.
	labels := map[string]string{}
	for _, k := range a.store.Resources("ssh_keys") {
		labels[fieldStr(k, "fingerprint")] = fieldStr(k, "label")
	}
	for i := range keys {
		keys[i].Label = labels[keys[i].Fingerprint]
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": keys, "total": len(keys)})
}

func (a *app) handleAddSSHKey(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	var body struct {
		PublicKey string `json:"public_key"`
		Label     string `json:"label"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	prov := a.prov
	if prov == nil {
		writeError(w, r, http.StatusServiceUnavailable, "demo_mode", "SSH keys are managed on the real server install")
		return
	}
	info, err := prov.AddSSHKey(body.PublicKey)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "validation", err.Error())
		return
	}
	info.Label = strings.TrimSpace(body.Label)
	a.store.CreateResource("ssh_keys", Resource{OrganizationID: actor.OrganizationID,
		OwnerID: actor.ID, Fields: map[string]any{"fingerprint": info.Fingerprint,
			"type": info.Type, "comment": info.Comment, "label": info.Label}})
	writeJSON(w, http.StatusCreated, map[string]any{"data": info,
		"message": "SSH key authorized for the server admin account. Keep the private key safe — anyone with it can log in."})
}

func (a *app) handleDeleteSSHKey(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Fingerprint string `json:"fingerprint"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if a.prov == nil {
		writeError(w, r, http.StatusServiceUnavailable, "demo_mode", "SSH keys are managed on the real server install")
		return
	}
	if err := a.prov.RemoveSSHKey(strings.TrimSpace(body.Fingerprint)); err != nil {
		writeError(w, r, http.StatusNotFound, "not_found", err.Error())
		return
	}
	for _, k := range a.store.Resources("ssh_keys") {
		if fieldStr(k, "fingerprint") == body.Fingerprint {
			a.store.DeleteResource("ssh_keys", k.ID)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *app) handleAuditLog(collection string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor := userFrom(r.Context())
		var out []Resource
		for _, rec := range a.store.Resources(collection) {
			// Audit/login history: super_admin sees all; others only their own.
			if actor.Role == RoleSuperAdmin || rec.OwnerID == actor.ID {
				out = append(out, publicResource(rec))
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
		if len(out) > 200 {
			out = out[:200]
		}
		listResponse(w, r, out)
	}
}

// --- 2FA ---------------------------------------------------------------------

func (a *app) handle2FAStatus(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"enabled": user.TOTPEnabled, "recovery_codes_left": len(user.RecoveryCodeHashes)}})
}

func (a *app) handle2FAEnroll(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r.Context())
	if user.TOTPEnabled {
		writeError(w, r, http.StatusConflict, "already_enabled", "Two-factor authentication is already enabled. Disable it first to re-enroll.")
		return
	}
	secret := newTOTPSecret()
	a.store.UpdateUser(user.ID, map[string]any{"totp_secret": secret})
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"secret": secret, "otpauth_url": totpURL(secret, user.Email)},
		"message": "Add this secret to your authenticator app, then confirm with a 6-digit code. 2FA is not active until you confirm."})
}

func (a *app) handle2FAConfirm(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r.Context())
	var body struct {
		Code string `json:"code"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if user.TOTPSecret == "" {
		writeError(w, r, http.StatusBadRequest, "not_enrolled", "Start enrollment first")
		return
	}
	if !verifyTOTP(user.TOTPSecret, body.Code, time.Now()) {
		writeError(w, r, http.StatusUnauthorized, "invalid_code", "That code did not match. Check your authenticator app time and try again.")
		return
	}
	plain, hashes := newRecoveryCodes(8)
	a.store.UpdateUser(user.ID, map[string]any{"totp_enabled": true, "recovery_code_hashes": hashes})
	a.recordAudit(user, "auth.2fa.enable", user.Email, "TOTP 2FA enabled", clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"recovery_codes": plain},
		"message": "2FA enabled. Save these recovery codes somewhere safe — they are shown only once and each works one time."})
}

func (a *app) handle2FADisable(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r.Context())
	var body struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if !verifyPassword(body.Password, user.PasswordHash, user.Salt) {
		writeError(w, r, http.StatusUnauthorized, "invalid_credentials", "Password is incorrect")
		return
	}
	if user.TOTPEnabled && !verifyTOTP(user.TOTPSecret, body.Code, time.Now()) {
		if _, ok := consumeRecoveryCode(user.RecoveryCodeHashes, body.Code); !ok {
			writeError(w, r, http.StatusUnauthorized, "invalid_code", "Enter a valid authenticator or recovery code to disable 2FA")
			return
		}
	}
	a.store.UpdateUser(user.ID, map[string]any{"totp_enabled": false, "totp_secret": "",
		"recovery_code_hashes": []string{}})
	a.recordAudit(user, "auth.2fa.disable", user.Email, "TOTP 2FA disabled", clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "Two-factor authentication disabled"})
}
