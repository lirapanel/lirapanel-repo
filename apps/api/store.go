// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"sync"
	"time"
)

// Store is the persistence interface. Milestone 1 ships an in-memory
// implementation seeded with clearly-labelled demo data so the panel runs
// standalone with no database. The PostgreSQL implementation lands with
// database/migrations (see docs/ARCHITECTURE.md); handlers only depend on
// this interface, so swapping stores does not change the API surface.
type Store interface {
	UserByEmail(email string) (*User, bool)
	UserByID(id string) (*User, bool)
	Organizations() []Organization
	Organization(id string) (*Organization, bool)
	CreateOrganization(o Organization) Organization
	UpdateOrganization(id string, patch map[string]any) (*Organization, bool)
	Servers() []Server
	Server(id string) (*Server, bool)
	CreateServer(s Server) Server
	UpdateServer(id string, patch map[string]any) (*Server, bool)
	DeleteServer(id string) bool
	Websites() []Website
	Website(id string) (*Website, bool)
	CreateWebsite(w Website) Website
	UpdateWebsite(id string, patch map[string]any) (*Website, bool)
	DeleteWebsite(id string) bool
	Jobs() []Job
	Job(id string) (*Job, bool)
	CreateJob(j Job) Job
	UpdateJob(id, status string) (*Job, bool)
	UpdateJobMessage(id, status, message string) (*Job, bool)
	Users() []*User
	CreateUser(u *User) *User
	UpdateUser(id string, patch map[string]any) (*User, bool)
	DeleteUser(id string) bool
	Plans() []Plan
	Plan(id string) (*Plan, bool)
	CreatePlan(p Plan) Plan
	UpdatePlan(id string, patch map[string]any) (*Plan, bool)
	DeletePlan(id string) bool
	Setting(key string) string
	SetSetting(key, value string)
	Settings() map[string]string
	Resources(collection string) []Resource
	Resource(collection, id string) (*Resource, bool)
	CreateResource(collection string, r Resource) Resource
	UpdateResource(collection, id string, fields map[string]any) (*Resource, bool)
	DeleteResource(collection, id string) bool
}

func newID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}

type memoryStore struct {
	mu sync.RWMutex
	// Persistence (state.go): onMutate fires after every mutation, after
	// the store lock is released (defer ordering in each mutator).
	onMutate  func()
	statePath string
	lockFile  *os.File
	users     []*User
	orgs      []Organization
	servers   []Server
	websites  []Website
	jobs      []Job
	resources map[string][]Resource
	plans     []Plan
	settings  map[string]string
}

func (s *memoryStore) UserByEmail(email string) (*User, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, u := range s.users {
		if u.Email == email {
			return u, true
		}
	}
	return nil, false
}
func (s *memoryStore) UserByID(id string) (*User, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, u := range s.users {
		if u.ID == id {
			return u, true
		}
	}
	return nil, false
}
func (s *memoryStore) Organizations() []Organization {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]Organization(nil), s.orgs...)
}
func (s *memoryStore) Organization(id string) (*Organization, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := range s.orgs {
		if s.orgs[i].ID == id {
			return &s.orgs[i], true
		}
	}
	return nil, false
}
func (s *memoryStore) CreateOrganization(o Organization) Organization {
	defer s.notify()
	s.mu.Lock()
	defer s.mu.Unlock()
	o.ID, o.CreatedAt, o.UpdatedAt = newID("org"), time.Now().UTC(), time.Now().UTC()
	if o.Status == "" {
		o.Status = "active"
	}
	s.orgs = append(s.orgs, o)
	return o
}
func (s *memoryStore) UpdateOrganization(id string, patch map[string]any) (*Organization, bool) {
	defer s.notify()
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.orgs {
		if s.orgs[i].ID == id {
			if v, ok := patch["name"].(string); ok {
				s.orgs[i].Name = v
			}
			if v, ok := patch["plan"].(string); ok {
				s.orgs[i].Plan = v
			}
			if v, ok := patch["status"].(string); ok {
				s.orgs[i].Status = v
			}
			s.orgs[i].UpdatedAt = time.Now().UTC()
			return &s.orgs[i], true
		}
	}
	return nil, false
}
func (s *memoryStore) Servers() []Server {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]Server(nil), s.servers...)
}
func (s *memoryStore) Server(id string) (*Server, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := range s.servers {
		if s.servers[i].ID == id {
			return &s.servers[i], true
		}
	}
	return nil, false
}
func (s *memoryStore) CreateServer(v Server) Server {
	defer s.notify()
	s.mu.Lock()
	defer s.mu.Unlock()
	v.ID, v.CreatedAt, v.UpdatedAt = newID("srv"), time.Now().UTC(), time.Now().UTC()
	if v.Status == "" {
		v.Status = "provisioning"
	}
	s.servers = append(s.servers, v)
	return v
}
func (s *memoryStore) UpdateServer(id string, patch map[string]any) (*Server, bool) {
	defer s.notify()
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.servers {
		if s.servers[i].ID == id {
			if v, ok := patch["name"].(string); ok {
				s.servers[i].Name = v
			}
			if v, ok := patch["status"].(string); ok {
				s.servers[i].Status = v
			}
			if v, ok := patch["region"].(string); ok {
				s.servers[i].Region = v
			}
			if v, ok := patch["hostname"].(string); ok {
				s.servers[i].Hostname = v
			}
			if v, ok := patch["ip"].(string); ok {
				s.servers[i].IP = v
			}
			if v, ok := patch["os"].(string); ok {
				s.servers[i].OS = v
			}
			if v, ok := patch["ssh_user"].(string); ok {
				s.servers[i].SSHUser = v
			}
			if v, ok := patch["ssh_port"].(int); ok {
				s.servers[i].SSHPort = v
			}
			if v, ok := patch["kind"].(string); ok {
				s.servers[i].Kind = v
			}
			if v, ok := patch["web_server"].(string); ok {
				s.servers[i].WebServer = v
			}
			if v, ok := patch["agent_version"].(string); ok {
				s.servers[i].AgentVersion = v
			}
			if v, ok := patch["enrolled"].(bool); ok {
				s.servers[i].Enrolled = v
			}
			if v, ok := patch["enrollment_token_hash"].(string); ok {
				s.servers[i].EnrollmentTokenHash = v
			}
			if v, ok := patch["last_seen_at"].(time.Time); ok {
				s.servers[i].LastSeenAt = v
			}
			if v, ok := patch["cpu_percent"].(float64); ok {
				s.servers[i].CPUPercent = v
			}
			if v, ok := patch["memory_percent"].(float64); ok {
				s.servers[i].MemoryPercent = v
			}
			if v, ok := patch["disk_percent"].(float64); ok {
				s.servers[i].DiskPercent = v
			}
			if v, ok := patch["uptime_seconds"].(int64); ok {
				s.servers[i].UptimeSeconds = v
			}
			s.servers[i].UpdatedAt = time.Now().UTC()
			return &s.servers[i], true
		}
	}
	return nil, false
}
func (s *memoryStore) DeleteServer(id string) bool {
	defer s.notify()
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.servers {
		if s.servers[i].ID == id {
			s.servers = append(s.servers[:i], s.servers[i+1:]...)
			return true
		}
	}
	return false
}
func (s *memoryStore) Websites() []Website {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]Website(nil), s.websites...)
}
func (s *memoryStore) Website(id string) (*Website, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := range s.websites {
		if s.websites[i].ID == id {
			return &s.websites[i], true
		}
	}
	return nil, false
}
func (s *memoryStore) CreateWebsite(v Website) Website {
	defer s.notify()
	s.mu.Lock()
	defer s.mu.Unlock()
	v.ID, v.CreatedAt, v.UpdatedAt = newID("web"), time.Now().UTC(), time.Now().UTC()
	if v.Status == "" {
		v.Status = "provisioning"
	}
	if v.DocumentRoot == "" {
		v.DocumentRoot = "/var/www/" + v.Domain + "/public_html"
	}
	s.websites = append(s.websites, v)
	return v
}
func (s *memoryStore) UpdateWebsite(id string, patch map[string]any) (*Website, bool) {
	defer s.notify()
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.websites {
		if s.websites[i].ID == id {
			if v, ok := patch["status"].(string); ok {
				s.websites[i].Status = v
			}
			if v, ok := patch["php_version"].(string); ok {
				s.websites[i].PHPVersion = v
			}
			if v, ok := patch["ssl"].(bool); ok {
				s.websites[i].SSL = v
			}
			if v, ok := patch["disk_mb"].(int64); ok {
				s.websites[i].DiskMB = v
			}
			if v, ok := patch["owner_id"].(string); ok {
				s.websites[i].OwnerID = v
			}
			if v, ok := patch["aliases"].([]string); ok {
				s.websites[i].Aliases = v
			}
			if v, ok := patch["wordpress"].(bool); ok {
				s.websites[i].WordPress = v
			}
			if v, ok := patch["php_memory_mb"].(int); ok {
				s.websites[i].PHPMemoryMB = v
			}
			if v, ok := patch["php_upload_mb"].(int); ok {
				s.websites[i].PHPUploadMB = v
			}
			if v, ok := patch["php_max_execution_seconds"].(int); ok {
				s.websites[i].PHPMaxExecSec = v
			}
			if v, ok := patch["php_post_mb"].(int); ok {
				s.websites[i].PHPPostMB = v
			}
			if v, ok := patch["php_max_input_seconds"].(int); ok {
				s.websites[i].PHPMaxInputSec = v
			}
			if v, ok := patch["phpinfo"].(bool); ok {
				s.websites[i].PHPInfo = v
			}
			if v, ok := patch["ip_address"].(string); ok {
				s.websites[i].IPAddress = v
			}
			if v, ok := patch["ip_id"].(string); ok {
				s.websites[i].IPID = v
			}
			s.websites[i].UpdatedAt = time.Now().UTC()
			return &s.websites[i], true
		}
	}
	return nil, false
}
func (s *memoryStore) DeleteWebsite(id string) bool {
	defer s.notify()
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.websites {
		if s.websites[i].ID == id {
			s.websites = append(s.websites[:i], s.websites[i+1:]...)
			return true
		}
	}
	return false
}
func (s *memoryStore) Jobs() []Job {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]Job(nil), s.jobs...)
}
func (s *memoryStore) Job(id string) (*Job, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := range s.jobs {
		if s.jobs[i].ID == id {
			return &s.jobs[i], true
		}
	}
	return nil, false
}
func (s *memoryStore) CreateJob(j Job) Job {
	defer s.notify()
	s.mu.Lock()
	defer s.mu.Unlock()
	j.ID, j.CreatedAt, j.UpdatedAt = newID("job"), time.Now().UTC(), time.Now().UTC()
	if j.Status == "" {
		j.Status = "queued"
	}
	s.jobs = append([]Job{j}, s.jobs...)
	return j
}
func (s *memoryStore) UpdateJobMessage(id, status, message string) (*Job, bool) {
	defer s.notify()
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.jobs {
		if s.jobs[i].ID == id {
			s.jobs[i].Status = status
			if message != "" {
				s.jobs[i].Message = message
			}
			s.jobs[i].UpdatedAt = time.Now().UTC()
			return &s.jobs[i], true
		}
	}
	return nil, false
}

func (s *memoryStore) UpdateJob(id, status string) (*Job, bool) {
	defer s.notify()
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.jobs {
		if s.jobs[i].ID == id {
			s.jobs[i].Status = status
			s.jobs[i].UpdatedAt = time.Now().UTC()
			return &s.jobs[i], true
		}
	}
	return nil, false
}
func (s *memoryStore) Resources(c string) []Resource {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]Resource(nil), s.resources[c]...)
}
func (s *memoryStore) Resource(c, id string) (*Resource, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := range s.resources[c] {
		if s.resources[c][i].ID == id {
			return &s.resources[c][i], true
		}
	}
	return nil, false
}
func (s *memoryStore) CreateResource(c string, r Resource) Resource {
	defer s.notify()
	s.mu.Lock()
	defer s.mu.Unlock()
	r.ID, r.CreatedAt, r.UpdatedAt = newID("res"), time.Now().UTC(), time.Now().UTC()
	s.resources[c] = append(s.resources[c], r)
	return r
}
func (s *memoryStore) UpdateResource(c, id string, fields map[string]any) (*Resource, bool) {
	defer s.notify()
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.resources[c] {
		if s.resources[c][i].ID == id {
			if s.resources[c][i].Fields == nil {
				s.resources[c][i].Fields = map[string]any{}
			}
			for k, v := range fields {
				s.resources[c][i].Fields[k] = v
			}
			s.resources[c][i].UpdatedAt = time.Now().UTC()
			return &s.resources[c][i], true
		}
	}
	return nil, false
}
func (s *memoryStore) DeleteResource(c, id string) bool {
	defer s.notify()
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.resources[c] {
		if s.resources[c][i].ID == id {
			s.resources[c] = append(s.resources[c][:i], s.resources[c][i+1:]...)
			return true
		}
	}
	return false
}

func (s *memoryStore) notify() {
	if s.onMutate != nil {
		s.onMutate()
	}
}

func (s *memoryStore) Users() []*User {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]*User(nil), s.users...)
}
func (s *memoryStore) CreateUser(u *User) *User {
	defer s.notify()
	s.mu.Lock()
	defer s.mu.Unlock()
	if u.ID == "" {
		u.ID = newID("usr")
	}
	u.CreatedAt, u.UpdatedAt = time.Now().UTC(), time.Now().UTC()
	if u.Status == "" {
		u.Status = "active"
	}
	s.users = append(s.users, u)
	return u
}
func (s *memoryStore) UpdateUser(id string, patch map[string]any) (*User, bool) {
	defer s.notify()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, u := range s.users {
		if u.ID == id {
			if v, ok := patch["name"].(string); ok {
				u.Name = v
			}
			if v, ok := patch["email"].(string); ok && v != "" {
				u.Email = v
			}
			if v, ok := patch["status"].(string); ok {
				u.Status = v
			}
			if v, ok := patch["plan_id"].(string); ok {
				u.PlanID = v
			}
			if v, ok := patch["custom_role_id"].(string); ok {
				u.CustomRoleID = v
			}
			if v, ok := patch["parent_id"].(string); ok {
				u.ParentID = v
			}
			if v, ok := patch["must_change_password"].(bool); ok {
				u.MustChangePassword = v
			}
			if v, ok := patch["password_hash"].(string); ok {
				u.PasswordHash = v
			}
			if v, ok := patch["salt"].(string); ok {
				u.Salt = v
			}
			if v, ok := patch["totp_secret"].(string); ok {
				u.TOTPSecret = v
			}
			if v, ok := patch["totp_enabled"].(bool); ok {
				u.TOTPEnabled = v
			}
			if v, ok := patch["recovery_code_hashes"].([]string); ok {
				u.RecoveryCodeHashes = v
			}
			u.UpdatedAt = time.Now().UTC()
			return u, true
		}
	}
	return nil, false
}
func (s *memoryStore) DeleteUser(id string) bool {
	defer s.notify()
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, u := range s.users {
		if u.ID == id {
			s.users = append(s.users[:i], s.users[i+1:]...)
			return true
		}
	}
	return false
}
func (s *memoryStore) Plans() []Plan {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]Plan(nil), s.plans...)
}
func (s *memoryStore) Plan(id string) (*Plan, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := range s.plans {
		if s.plans[i].ID == id {
			return &s.plans[i], true
		}
	}
	return nil, false
}
func (s *memoryStore) CreatePlan(v Plan) Plan {
	defer s.notify()
	s.mu.Lock()
	defer s.mu.Unlock()
	v.ID, v.CreatedAt, v.UpdatedAt = newID("plan"), time.Now().UTC(), time.Now().UTC()
	s.plans = append(s.plans, v)
	return v
}
func (s *memoryStore) UpdatePlan(id string, patch map[string]any) (*Plan, bool) {
	defer s.notify()
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.plans {
		if s.plans[i].ID == id {
			if v, ok := patch["name"].(string); ok {
				s.plans[i].Name = v
			}
			if v, ok := patch["disk_mb"].(int64); ok {
				s.plans[i].DiskMB = v
			}
			if v, ok := patch["bandwidth_mb"].(int64); ok {
				s.plans[i].BandwidthMB = v
			}
			if v, ok := patch["max_websites"].(int); ok {
				s.plans[i].MaxWebsites = v
			}
			if v, ok := patch["max_databases"].(int); ok {
				s.plans[i].MaxDatabases = v
			}
			if v, ok := patch["max_email"].(int); ok {
				s.plans[i].MaxEmail = v
			}
			s.plans[i].UpdatedAt = time.Now().UTC()
			return &s.plans[i], true
		}
	}
	return nil, false
}
func (s *memoryStore) DeletePlan(id string) bool {
	defer s.notify()
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.plans {
		if s.plans[i].ID == id {
			s.plans = append(s.plans[:i], s.plans[i+1:]...)
			return true
		}
	}
	return false
}
func (s *memoryStore) Setting(key string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.settings[key]
}
func (s *memoryStore) SetSetting(key, value string) {
	defer s.notify()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.settings == nil {
		s.settings = map[string]string{}
	}
	s.settings[key] = value
}
func (s *memoryStore) Settings() map[string]string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := map[string]string{}
	for k, v := range s.settings {
		out[k] = v
	}
	return out
}
