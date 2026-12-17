// SPDX-License-Identifier: AGPL-3.0-only
package main

// Persistent JSON state store (v0.2.0 single-server release).
// Atomic writes (tmp+rename, 0600) after every mutation; a lock file guards
// against two API processes sharing one state file. PostgreSQL remains the
// roadmap store for multi-server (schema in database/migrations).

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

type storedUser struct {
	User
	PasswordHash       string   `json:"password_hash"`
	Salt               string   `json:"salt"`
	TOTPSecret         string   `json:"totp_secret,omitempty"`
	TOTPEnabled        bool     `json:"totp_enabled,omitempty"`
	RecoveryCodeHashes []string `json:"recovery_code_hashes,omitempty"`
}

type storedServer struct {
	Server
	EnrollmentTokenHash string `json:"enrollment_token_hash,omitempty"`
}

type stateFile struct {
	Version   int                   `json:"version"`
	Users     []storedUser          `json:"users"`
	Orgs      []Organization        `json:"organizations"`
	Servers   []storedServer        `json:"servers"`
	Websites  []Website             `json:"websites"`
	Jobs      []Job                 `json:"jobs"`
	Resources map[string][]Resource `json:"resources"`
	Plans     []Plan                `json:"plans,omitempty"`
	Settings  map[string]string     `json:"settings,omitempty"`
}

func (s *memoryStore) snapshot() stateFile {
	s.mu.RLock()
	defer s.mu.RUnlock()
	st := stateFile{Version: 5, Plans: s.plans, Settings: s.settings, Orgs: s.orgs,
		Websites: s.websites, Jobs: s.jobs, Resources: s.resources}
	for _, srv := range s.servers {
		st.Servers = append(st.Servers, storedServer{Server: srv, EnrollmentTokenHash: srv.EnrollmentTokenHash})
	}
	for _, u := range s.users {
		st.Users = append(st.Users, storedUser{User: *u, PasswordHash: u.PasswordHash, Salt: u.Salt, TOTPSecret: u.TOTPSecret, TOTPEnabled: u.TOTPEnabled, RecoveryCodeHashes: u.RecoveryCodeHashes})
	}
	if st.Resources == nil {
		st.Resources = map[string][]Resource{}
	}
	return st
}

func storeFromState(st stateFile) *memoryStore {
	s := &memoryStore{orgs: st.Orgs, websites: st.Websites,
		jobs: st.Jobs, resources: st.Resources, plans: st.Plans, settings: st.Settings}
	for _, ss := range st.Servers {
		srv := ss.Server
		srv.EnrollmentTokenHash = ss.EnrollmentTokenHash
		if srv.Kind == "" {
			if srv.ID == "srv_local" {
				srv.Kind = "local"
			} else {
				srv.Kind = "remote"
			}
		}
		s.servers = append(s.servers, srv)
	}
	// v0.2..v0.4 -> v0.5 migration (additive; old state loads unchanged) (additive; old state loads unchanged): defaults for new fields, seed default plans.
	if s.settings == nil {
		s.settings = map[string]string{}
	}
	if len(s.plans) == 0 {
		s.plans = defaultPlans(firstOrgID(st.Orgs))
	}
	if s.resources == nil {
		s.resources = map[string][]Resource{}
	}
	for i := range st.Users {
		u := st.Users[i].User
		u.PasswordHash, u.Salt = st.Users[i].PasswordHash, st.Users[i].Salt
		u.TOTPSecret, u.TOTPEnabled, u.RecoveryCodeHashes = st.Users[i].TOTPSecret, st.Users[i].TOTPEnabled, st.Users[i].RecoveryCodeHashes
		s.users = append(s.users, &u)
	}
	return s
}

// openStore loads state from path, or bootstraps a fresh install:
// demo seed when LIRAPANEL_DEMO=1, otherwise one organization + admin from
// LIRAPANEL_ADMIN_EMAIL / LIRAPANEL_ADMIN_PASSWORD + the local server record.
func openStore(path string) (*memoryStore, bool, error) {
	demo := getenv("LIRAPANEL_DEMO") == "1"
	if path == "" {
		if demo {
			return seedStore(), true, nil
		}
		path = "/var/lib/lirapanel/state.json"
	}
	if data, err := os.ReadFile(path); err == nil {
		var st stateFile
		if err := json.Unmarshal(data, &st); err != nil {
			return nil, false, fmt.Errorf("state file %s is corrupt: %w", path, err)
		}
		s := storeFromState(st)
		if err := attachPersistence(s, path); err != nil {
			return nil, false, err
		}
		return s, demo, nil
	} else if !os.IsNotExist(err) {
		return nil, false, err
	}

	var s *memoryStore
	if demo {
		s = seedStore()
	} else {
		s = bootstrapStore()
	}
	if err := attachPersistence(s, path); err != nil {
		return nil, false, err
	}
	if err := s.persist(); err != nil {
		return nil, false, err
	}
	return s, demo, nil
}

func bootstrapStore() *memoryStore {
	now := time.Now().UTC()
	email := strings.ToLower(envOr("LIRAPANEL_ADMIN_EMAIL", "admin@lirapanel.local"))
	password := getenv("LIRAPANEL_ADMIN_PASSWORD")
	if password == "" {
		password = randomPassword()
		fmt.Fprintf(os.Stderr, "\n*** LiraPanel first install: admin %s password %s (set LIRAPANEL_ADMIN_PASSWORD to choose your own) ***\n\n", email, password)
	}
	hash, salt := hashPassword(password)
	m := collectMetrics()
	hostname := m.Hostname
	if hostname == "" {
		hostname = "localhost"
	}
	s := &memoryStore{resources: map[string][]Resource{}}
	s.orgs = []Organization{{ID: "org_main", Name: "My Hosting", Slug: "my-hosting",
		Plan: "community", Status: "active", CreatedAt: now, UpdatedAt: now}}
	s.users = []*User{{ID: "usr_admin", OrganizationID: "org_main", Email: email, Status: "active",
		MustChangePassword: getenv("LIRAPANEL_ADMIN_PASSWORD") == "",
		Name:               "Administrator", Role: RoleSuperAdmin, PasswordHash: hash, Salt: salt,
		CreatedAt: now, UpdatedAt: now}}
	s.plans = defaultPlans("org_main")
	s.settings = map[string]string{}
	s.servers = []Server{{ID: "srv_local", OrganizationID: "org_main", Name: hostname,
		Hostname: hostname, IP: m.IP, OS: m.OS, Region: "This server",
		Status: "online", AgentVersion: version, Kind: "local", Enrolled: true, LastSeenAt: now, CreatedAt: now, UpdatedAt: now}}
	return s
}

func attachPersistence(s *memoryStore, path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	// Advisory lock: fail loudly if another API process owns this state.
	lockPath := path + ".lock"
	lf, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	if err := syscall.Flock(int(lf.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lf.Close()
		return fmt.Errorf("state file %s is locked by another lirapanel-api process", path)
	}
	// rc2: state holds password hashes/TOTP secrets — force 0600
	// even if a previous install or manual copy loosened it.
	_ = os.Chmod(path, 0o600)
	s.statePath = path
	s.lockFile = lf
	s.onMutate = func() {
		if err := s.persist(); err != nil {
			fmt.Fprintf(os.Stderr, "lirapanel: persist state failed: %v\n", err)
		}
	}
	return nil
}

func (s *memoryStore) persist() error {
	if s.statePath == "" {
		return nil
	}
	data, err := json.MarshalIndent(s.snapshot(), "", "  ")
	if err != nil {
		return err
	}
	tmp := s.statePath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.statePath)
}

func firstOrgID(orgs []Organization) string {
	if len(orgs) > 0 {
		return orgs[0].ID
	}
	return "org_main"
}
func defaultPlans(org string) []Plan {
	now := time.Now().UTC()
	mk := func(id, name string, disk, bw int64, web, db, mail int) Plan {
		return Plan{ID: id, OrganizationID: org, Name: name, DiskMB: disk, BandwidthMB: bw,
			MaxWebsites: web, MaxDatabases: db, MaxEmail: mail, CreatedAt: now, UpdatedAt: now}
	}
	return []Plan{
		mk("plan_starter", "Starter", 5120, 51200, 1, 2, 5),
		mk("plan_growth", "Growth", 25600, 256000, 10, 20, 50),
		mk("plan_business", "Business", 102400, 1024000, 50, 100, 250),
		mk("plan_unlimited", "Unlimited", 0, 0, 0, 0, 0),
	}
}
