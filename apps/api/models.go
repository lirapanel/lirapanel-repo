// SPDX-License-Identifier: AGPL-3.0-only
package main

import "time"

type Role string

const (
	RoleSuperAdmin Role = "super_admin"
	RoleReseller   Role = "reseller"
	RoleCustomer   Role = "customer"
)

type User struct {
	ID                 string    `json:"id"`
	OrganizationID     string    `json:"organization_id"`
	ParentID           string    `json:"parent_id,omitempty"` // reseller who owns a customer
	PlanID             string    `json:"plan_id,omitempty"`
	CustomRoleID       string    `json:"custom_role_id,omitempty"` // v0.8.0 custom RBAC role
	Status             string    `json:"status"`                   // active, suspended
	MustChangePassword bool      `json:"must_change_password,omitempty"`
	Email              string    `json:"email"`
	Name               string    `json:"name"`
	Role               Role      `json:"role"`
	PasswordHash       string    `json:"-"`
	Salt               string    `json:"-"`
	TOTPSecret         string    `json:"-"` // pending or active TOTP secret (base32)
	TOTPEnabled        bool      `json:"totp_enabled,omitempty"`
	RecoveryCodeHashes []string  `json:"-"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

type Organization struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Slug      string    `json:"slug"`
	Plan      string    `json:"plan"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type Server struct {
	ID             string    `json:"id"`
	OrganizationID string    `json:"organization_id"`
	Name           string    `json:"name"`
	Hostname       string    `json:"hostname"`
	IP             string    `json:"ip"`
	OS             string    `json:"os"`
	Region         string    `json:"region"`
	Status         string    `json:"status"` // online, offline, maintenance, provisioning
	AgentVersion   string    `json:"agent_version"`
	CPUPercent     float64   `json:"cpu_percent"`
	MemoryPercent  float64   `json:"memory_percent"`
	DiskPercent    float64   `json:"disk_percent"`
	UptimeSeconds  int64     `json:"uptime_seconds"`
	Kind           string    `json:"kind,omitempty"`       // local, remote
	WebServer      string    `json:"web_server,omitempty"` // v0.8.0 nginx|apache|openlitespeed
	SSHUser        string    `json:"ssh_user,omitempty"`
	SSHPort        int       `json:"ssh_port,omitempty"`
	LastSeenAt     time.Time `json:"last_seen_at,omitempty"`
	Enrolled       bool      `json:"enrolled,omitempty"`
	// Enrollment token is stored only as a SHA-256 hash; never serialised.
	EnrollmentTokenHash string    `json:"-"`
	CreatedAt           time.Time `json:"created_at"`
	UpdatedAt           time.Time `json:"updated_at"`
}

// Plan is a hosting package. Zero quota = unlimited. Website/database/email
// quotas are enforced as counts; disk/bandwidth are reported + checked at
// creation where measurable (see handlers_v3 quota checks).
type Plan struct {
	ID             string    `json:"id"`
	OrganizationID string    `json:"organization_id"`
	Name           string    `json:"name"`
	DiskMB         int64     `json:"disk_mb"`
	BandwidthMB    int64     `json:"bandwidth_mb"`
	MaxWebsites    int       `json:"max_websites"`
	MaxDatabases   int       `json:"max_databases"`
	MaxEmail       int       `json:"max_email"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type Website struct {
	ID             string    `json:"id"`
	OrganizationID string    `json:"organization_id"`
	OwnerID        string    `json:"owner_id,omitempty"` // customer user id
	Kind           string    `json:"kind,omitempty"`     // primary, subdomain, addon, redirect
	ParentID       string    `json:"parent_id,omitempty"`
	Aliases        []string  `json:"aliases,omitempty"`
	RedirectTo     string    `json:"redirect_to,omitempty"`
	RedirectCode   int       `json:"redirect_code,omitempty"`
	WordPress      bool      `json:"wordpress,omitempty"`
	PHPMemoryMB    int       `json:"php_memory_mb,omitempty"`
	PHPUploadMB    int       `json:"php_upload_mb,omitempty"`
	PHPMaxExecSec  int       `json:"php_max_execution_seconds,omitempty"`
	PHPPostMB      int       `json:"php_post_mb,omitempty"`
	PHPMaxInputSec int       `json:"php_max_input_seconds,omitempty"`
	PHPInfo        bool      `json:"phpinfo,omitempty"`
	ServerID       string    `json:"server_id"`
	IPAddress      string    `json:"ip_address,omitempty"` // rc20 assigned IP (see ip_addresses)
	IPID           string    `json:"ip_id,omitempty"`      // rc20 ip_addresses resource id
	Domain         string    `json:"domain"`
	DocumentRoot   string    `json:"document_root"`
	PHPVersion     string    `json:"php_version"`
	Status         string    `json:"status"` // active, suspended, provisioning
	SSL            bool      `json:"ssl"`
	DiskMB         int64     `json:"disk_mb"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type Job struct {
	ID             string    `json:"id"`
	OrganizationID string    `json:"organization_id"`
	Type           string    `json:"type"`
	Status         string    `json:"status"` // queued, running, succeeded, failed, cancelled
	Target         string    `json:"target"`
	Message        string    `json:"message"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// Resource is a generic tenant-owned record for modules whose typed
// provisioning logic lands in later milestones (domains, databases,
// mailboxes, DNS, SSL, backups, containers). Fields are validated
// per-collection in handlers.go.
type Resource struct {
	ID             string         `json:"id"`
	OrganizationID string         `json:"organization_id"`
	OwnerID        string         `json:"owner_id,omitempty"`
	Fields         map[string]any `json:"fields"`
	CreatedAt      time.Time      `json:"created_at"`
	UpdatedAt      time.Time      `json:"updated_at"`
}

type session struct {
	ID        string
	UserID    string
	ExpiresAt time.Time
	CreatedAt time.Time
	IP        string
	UserAgent string
	// rc5 impersonation: set when an admin/reseller signed in as this
	// user via POST /accounts/{id}/impersonate. Empty for normal logins.
	ImpersonatorID    string
	ImpersonatorEmail string
	ImpersonatorName  string
}
