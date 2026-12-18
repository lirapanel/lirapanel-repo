// SPDX-License-Identifier: AGPL-3.0-only
package main

import "time"

// Demo seed data. Everything here is fictional demo data so the panel can be
// explored without a database; it is labelled "demo" in the UI and README.
// Demo password for all three seeded accounts: LiraDemo!2026
const DemoPassword = "LiraDemo!2026"

func seedStore() *memoryStore {
	now := time.Now().UTC()
	mkUser := func(id, org, email, name string, role Role) *User {
		hash, salt := hashPassword(DemoPassword)
		return &User{ID: id, OrganizationID: org, Email: email, Name: name, Role: role, Status: "active", PlanID: "plan_growth",
			PasswordHash: hash, Salt: salt, CreatedAt: now, UpdatedAt: now}
	}
	s := &memoryStore{resources: map[string][]Resource{}, settings: map[string]string{"panel_hostname": ""}}
	s.plans = defaultPlans("org_demo")
	s.orgs = []Organization{
		{ID: "org_demo", Name: "Demo Hosting Co.", Slug: "demo-hosting", Plan: "community", Status: "active", CreatedAt: now, UpdatedAt: now},
		{ID: "org_acme", Name: "Acme Studio (demo)", Slug: "acme-studio", Plan: "community", Status: "active", CreatedAt: now, UpdatedAt: now},
	}
	s.users = []*User{
		mkUser("usr_admin", "org_demo", "admin@lirapanel.local", "Demo Admin", RoleSuperAdmin),
		mkUser("usr_reseller", "org_demo", "reseller@lirapanel.local", "Demo Reseller", RoleReseller),
		mkUser("usr_customer", "org_acme", "customer@lirapanel.local", "Demo Customer", RoleCustomer),
	}
	s.servers = []Server{
		{ID: "srv_fra1", OrganizationID: "org_demo", Name: "fra-web-01", Hostname: "fra-web-01.demo.lirapanel.local", IP: "203.0.113.10", OS: "Ubuntu 24.04 LTS", Region: "Frankfurt (demo)", Status: "online", AgentVersion: version, CPUPercent: 34, MemoryPercent: 58, DiskPercent: 47, UptimeSeconds: 864000, CreatedAt: now, UpdatedAt: now},
		{ID: "srv_lon1", OrganizationID: "org_demo", Name: "lon-web-02", Hostname: "lon-web-02.demo.lirapanel.local", IP: "203.0.113.11", OS: "Debian 12", Region: "London (demo)", Status: "online", AgentVersion: version, CPUPercent: 61, MemoryPercent: 72, DiskPercent: 63, UptimeSeconds: 432000, CreatedAt: now, UpdatedAt: now},
		{ID: "srv_sgp1", OrganizationID: "org_acme", Name: "sgp-app-01", Hostname: "sgp-app-01.demo.lirapanel.local", IP: "203.0.113.12", OS: "AlmaLinux 9", Region: "Singapore (demo)", Status: "maintenance", AgentVersion: version, CPUPercent: 12, MemoryPercent: 29, DiskPercent: 81, UptimeSeconds: 172800, CreatedAt: now, UpdatedAt: now},
	}
	s.websites = []Website{
		{ID: "web_1", OrganizationID: "org_demo", OwnerID: "usr_reseller", Kind: "primary", ServerID: "srv_fra1", Domain: "demo-shop.example.com", DocumentRoot: "/var/www/demo-shop.example.com/public_html", PHPVersion: "8.3", Status: "active", SSL: true, DiskMB: 1240, CreatedAt: now, UpdatedAt: now},
		{ID: "web_2", OrganizationID: "org_demo", OwnerID: "usr_reseller", Kind: "primary", ServerID: "srv_fra1", Domain: "demo-blog.example.com", DocumentRoot: "/var/www/demo-blog.example.com/public_html", PHPVersion: "8.2", Status: "active", SSL: true, DiskMB: 860, CreatedAt: now, UpdatedAt: now},
		{ID: "web_3", OrganizationID: "org_demo", OwnerID: "usr_reseller", Kind: "primary", ServerID: "srv_lon1", Domain: "demo-agency.example.com", DocumentRoot: "/var/www/demo-agency.example.com/public_html", PHPVersion: "8.3", Status: "active", SSL: true, DiskMB: 2310, CreatedAt: now, UpdatedAt: now},
		{ID: "web_4", OrganizationID: "org_acme", OwnerID: "usr_customer", Kind: "primary", ServerID: "srv_sgp1", Domain: "acme-portfolio.example.com", DocumentRoot: "/var/www/acme-portfolio.example.com/public_html", PHPVersion: "8.1", Status: "suspended", SSL: false, DiskMB: 410, CreatedAt: now, UpdatedAt: now},
	}
	s.jobs = []Job{
		{ID: "job_demo1", OrganizationID: "org_demo", Type: "website.provision", Status: "succeeded", Target: "demo-shop.example.com", Message: "Demo job — no real provisioning in Milestone 1", CreatedAt: now, UpdatedAt: now},
		{ID: "job_demo2", OrganizationID: "org_demo", Type: "ssl.issue", Status: "queued", Target: "demo-blog.example.com", Message: "Demo job — ACME issuance lands in Milestone 3", CreatedAt: now, UpdatedAt: now},
		{ID: "job_demo3", OrganizationID: "org_acme", Type: "backup.create", Status: "succeeded", Target: "acme-portfolio.example.com", Message: "Demo job", CreatedAt: now, UpdatedAt: now},
	}
	// rc5: demo resources carry an OwnerID (org_demo -> demo reseller,
	// org_acme -> demo customer) so the user dashboard shows real usage
	// for both accounts instead of legacy no-owner records.
	res := func(id, org string, f map[string]any) Resource {
		owner := "usr_reseller"
		if org == "org_acme" {
			owner = "usr_customer"
		}
		return Resource{ID: id, OrganizationID: org, OwnerID: owner, Fields: f, CreatedAt: now, UpdatedAt: now}
	}
	s.resources["domains"] = []Resource{
		res("dom_1", "org_demo", map[string]any{"name": "demo-shop.example.com", "registrar": "Demo Registrar", "expires_at": "2027-01-15", "status": "active"}),
		res("dom_2", "org_demo", map[string]any{"name": "demo-blog.example.com", "registrar": "Demo Registrar", "expires_at": "2026-11-02", "status": "active"}),
		res("dom_3", "org_acme", map[string]any{"name": "acme-portfolio.example.com", "registrar": "Demo Registrar", "expires_at": "2026-09-20", "status": "active"}),
	}
	s.resources["databases"] = []Resource{
		res("db_1", "org_demo", map[string]any{"name": "demo_shop_wp", "engine": "mariadb", "server_id": "srv_fra1", "size_mb": 184, "status": "active"}),
		res("db_2", "org_demo", map[string]any{"name": "demo_blog_wp", "engine": "mariadb", "server_id": "srv_fra1", "size_mb": 96, "status": "active"}),
		res("db_3", "org_acme", map[string]any{"name": "acme_portfolio", "engine": "postgresql", "server_id": "srv_sgp1", "size_mb": 42, "status": "active"}),
	}
	s.resources["mailboxes"] = []Resource{
		res("mb_1", "org_demo", map[string]any{"address": "hello@demo-shop.example.com", "quota_mb": 2048, "used_mb": 312, "status": "active"}),
		res("mb_2", "org_demo", map[string]any{"address": "support@demo-shop.example.com", "quota_mb": 2048, "used_mb": 88, "status": "active"}),
		res("mb_3", "org_acme", map[string]any{"address": "studio@acme-portfolio.example.com", "quota_mb": 1024, "used_mb": 501, "status": "active"}),
	}
	s.resources["dns_zones"] = []Resource{
		res("zone_1", "org_demo", map[string]any{"name": "demo-shop.example.com", "status": "active", "records": 9}),
		res("zone_2", "org_acme", map[string]any{"name": "acme-portfolio.example.com", "status": "active", "records": 6}),
	}
	s.resources["dns_records"] = []Resource{
		res("rec_1", "org_demo", map[string]any{"zone_id": "zone_1", "type": "A", "name": "@", "value": "203.0.113.10", "ttl": 3600}),
		res("rec_2", "org_demo", map[string]any{"zone_id": "zone_1", "type": "MX", "name": "@", "value": "mail.demo-shop.example.com", "ttl": 3600}),
		res("rec_3", "org_demo", map[string]any{"zone_id": "zone_1", "type": "TXT", "name": "@", "value": "v=spf1 mx -all", "ttl": 3600}),
	}
	s.resources["ssl"] = []Resource{
		res("ssl_1", "org_demo", map[string]any{"domain": "demo-shop.example.com", "issuer": "Let's Encrypt (demo)", "expires_at": "2027-02-01", "status": "active"}),
		res("ssl_2", "org_demo", map[string]any{"domain": "demo-blog.example.com", "issuer": "Let's Encrypt (demo)", "expires_at": "2027-01-18", "status": "active"}),
	}
	s.resources["backups"] = []Resource{
		res("bak_1", "org_demo", map[string]any{"target": "demo-shop.example.com", "kind": "full", "size_mb": 1480, "status": "completed", "destination": "local (demo)"}),
		res("bak_2", "org_acme", map[string]any{"target": "acme-portfolio.example.com", "kind": "incremental", "size_mb": 220, "status": "completed", "destination": "s3 (demo)"}),
	}
	s.resources["announcements"] = []Resource{
		{ID: "ann_demo1", OrganizationID: "org_demo", OwnerID: "usr_admin",
			Fields: map[string]any{"title": "Welcome to the LiraPanel demo (demo)",
				"body":  "This is a demo announcement. Admins can post info, warning and maintenance notices that every account sees on their dashboard.",
				"level": "info"},
			CreatedAt: now, UpdatedAt: now},
	}
	s.resources["containers"] = []Resource{
		res("ctr_1", "org_demo", map[string]any{"name": "demo-redis", "image": "redis:7-alpine", "server_id": "srv_lon1", "status": "running"}),
		res("ctr_2", "org_demo", map[string]any{"name": "demo-worker", "image": "node:22-alpine", "server_id": "srv_lon1", "status": "running"}),
	}
	return s
}
