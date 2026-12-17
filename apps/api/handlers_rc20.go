// SPDX-License-Identifier: AGPL-3.0-only
package main

// rc20 backend: IP address management.
//
// Server IPs are auto-detected from the host interfaces
// (net.Interfaces) and recorded in the "ip_addresses" resource
// collection (detected:true). rc24: only PUBLIC addresses on real
// interfaces are detected — private/CGNAT/loopback/link-local/
// documentation ranges and overlay/virtual interfaces (Tailscale,
// Docker, bridges, veth, WireGuard/tun/tap, ZeroTier, CNI/Flannel,
// dummy, loopback) are excluded, so e.g. a Tailscale 100.x address
// or docker0 172.17.0.1 never appears as a hosting IP. Stale
// detected records that fail the filter are cleaned up on
// list/ensure (see cleanupBadDetectedIPs). Admins can also add
// public IP records by hand, label them, set rDNS/mode, and assign
// them to users as dedicated (one user only) or shared (many
// users). A user may hold many IPs.
//
// Honest limit: adding an IP record does NOT configure the OS
// interface (no ip addr add / netplan change). Records that are not
// detected on an interface are reported configured:false; the admin
// must add the address on the server (provider panel / netplan)
// before traffic can use it. Website vhosts keep listening on all
// addresses (listen 80 / [::]:80) — the assigned IP is stored on the
// website and reported in access details, it does not yet pin the
// vhost to listen <ip>:80.

import (
	"net"
	"net/http"
	"net/netip"
	"sort"
	"strings"
	"sync"
)

const ipCollection = "ip_addresses"

const ipNote = "Only public IPs on real network interfaces are detected — private, CGNAT, Tailscale, Docker/bridge and other overlay/virtual addresses are excluded. Adding an IP record here does not configure the OS interface — add the address on the server/provider first (configured:false until it is detected on an interface). Dedicated IPs belong to one user; shared IPs can be assigned to many. A website's assigned IP is stored and shown in its access details; vhosts still listen on all addresses."

// rc20IPMu serialises IP record mutations (detect-create, assign,
// unassign) so concurrent requests cannot create duplicates or race
// a dedicated assignment.
var rc20IPMu sync.Mutex

type detectedIP struct {
	Address   string
	Interface string
}

// excludedInterfacePrefixes are overlay/virtual interface name
// prefixes whose addresses are never hosting IPs (rc24): Tailscale,
// Docker + bridges/veth, libvirt, WireGuard/tun/tap, ZeroTier,
// CNI/Flannel and other container/overlay plumbing, dummy. Real
// interfaces (eth*, ens*, enp*, bond*, vlan*, ppp*, wwan*) are kept.
var excludedInterfacePrefixes = []string{
	"tailscale", "docker", "br-", "veth", "virbr", "wg", "tun",
	"tap", "zt", "cni", "flannel", "dummy",
	// Other well-known virtual/overlay plumbing.
	"kube", "cali", "weave", "podman", "lxcbr", "vnet", "macvtap",
	"vxlan", "genev", "ovs", "ip6tnl", "sit", "gre", "erspan",
	"vmnet", "vboxnet",
}

func isExcludedInterface(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	if n == "" {
		return false // unknown interface: judge by address only
	}
	if n == "lo" {
		return true
	}
	for _, p := range excludedInterfacePrefixes {
		if strings.HasPrefix(n, p) {
			return true
		}
	}
	return false
}

// nonPublicV4 are IPv4 ranges that are never public hosting IPs:
// "this host", RFC1918 private, CGNAT, loopback, link-local, IETF
// special-purpose, documentation (TEST-NET-1/2/3), deprecated 6to4
// relay, benchmarking, multicast, and reserved/broadcast (240/4).
var nonPublicV4 = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("224.0.0.0/4"),
	netip.MustParsePrefix("240.0.0.0/4"),
}

// nonPublicV6 are special ranges inside global unicast 2000::/3:
// documentation, benchmarking, ORCHID. (ULA fc00::/7, link-local
// fe80::/10, loopback and multicast are outside 2000::/3 already.)
var nonPublicV6 = []netip.Prefix{
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("3fff::/20"),
	netip.MustParsePrefix("2001:2::/48"),
	netip.MustParsePrefix("2001:10::/28"),
	netip.MustParsePrefix("2001:20::/28"),
}

var globalUnicastV6 = netip.MustParsePrefix("2000::/3")

// isPublicIPAddr reports whether addr is a routable public address:
// IPv4 outside every non-public range, or IPv6 global unicast
// (2000::/3) outside the special ranges above. IPv4-mapped IPv6 is
// judged by its IPv4 address.
func isPublicIPAddr(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	addr = addr.Unmap()
	if addr.Is4() {
		for _, p := range nonPublicV4 {
			if p.Contains(addr) {
				return false
			}
		}
		return true
	}
	if !globalUnicastV6.Contains(addr) {
		return false
	}
	for _, p := range nonPublicV6 {
		if p.Contains(addr) {
			return false
		}
	}
	return true
}

// isPublicPanelIP is the rc24 detection filter: a public address on
// a real (non-overlay/virtual) interface. An empty interface name
// judges the address only (manual-add validation).
func isPublicPanelIP(ip net.IP, ifaceName string) bool {
	if ip == nil || isExcludedInterface(ifaceName) {
		return false
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	return isPublicIPAddr(addr)
}

// rc20DetectIPs lists public addresses on real host interfaces
// (rc24 filter above). Stubbable in tests — stubs bypass the OS
// scan, so ensureDetectedIPs re-applies the filter to stub output
// exactly as it does to real output.
var rc20DetectIPs = func() []detectedIP {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []detectedIP
	for _, iface := range ifaces {
		if iface.Flags&net.FlagLoopback != 0 || isExcludedInterface(iface.Name) {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			var ip net.IP
			switch v := addr.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if !isPublicPanelIP(ip, iface.Name) {
				continue
			}
			canon := ip.String()
			if seen[canon] {
				continue
			}
			seen[canon] = true
			out = append(out, detectedIP{Address: canon, Interface: iface.Name})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Address < out[j].Address })
	return out
}

type ipAssignment struct {
	UserID string
	Mode   string // dedicated | shared
}

func ipAssignments(rec Resource) []ipAssignment {
	raw, _ := rec.Fields["assignments"].([]any)
	out := []ipAssignment{}
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		uid, _ := m["user_id"].(string)
		if uid == "" {
			continue
		}
		mode, _ := m["mode"].(string)
		if mode != "dedicated" {
			mode = "shared"
		}
		out = append(out, ipAssignment{UserID: uid, Mode: mode})
	}
	return out
}

func ipAssignmentsField(list []ipAssignment) []any {
	out := []any{}
	for _, as := range list {
		out = append(out, map[string]any{"user_id": as.UserID, "mode": as.Mode})
	}
	return out
}

func ipMode(rec Resource) string {
	if fieldStr(rec, "mode") == "dedicated" {
		return "dedicated"
	}
	return "shared"
}

// cleanupBadDetectedIPs removes stale auto-detected records that
// fail the rc24 public-IP filter (private/CGNAT/Tailscale/Docker/
// documentation addresses recorded by older versions). A bad record
// that is still assigned to a user or used by a website is KEPT —
// silently dropping it would break that assignment/website IP
// reference; once unassigned/unused, the next list/ensure removes
// it, and the admin can also delete it by hand. Manually added
// records (detected:false) are never cleaned up: the admin put
// them there deliberately. Caller holds rc20IPMu.
func (a *app) cleanupBadDetectedIPs() {
	for _, rec := range a.store.Resources(ipCollection) {
		if !fieldBool(rec, "detected") {
			continue
		}
		if isPublicPanelIP(net.ParseIP(fieldStr(rec, "address")),
			fieldStr(rec, "interface")) {
			continue
		}
		if len(ipAssignments(rec)) > 0 || len(a.ipWebsites(rec)) > 0 {
			continue
		}
		a.store.DeleteResource(ipCollection, rec.ID)
	}
}

// ensureDetectedIPs cleans stale bad detected records, then creates
// ip_addresses records for public interface IPs that have none yet.
// Caller holds rc20IPMu.
func (a *app) ensureDetectedIPs(actor *User) {
	a.cleanupBadDetectedIPs()
	existing := map[string]bool{}
	for _, rec := range a.store.Resources(ipCollection) {
		existing[fieldStr(rec, "address")] = true
	}
	for _, d := range rc20DetectIPs() {
		// Re-apply the filter here so detection can never record a
		// non-public/overlay address, whatever the source.
		if !isPublicPanelIP(net.ParseIP(d.Address), d.Interface) {
			continue
		}
		if existing[d.Address] {
			continue
		}
		existing[d.Address] = true
		a.store.CreateResource(ipCollection, Resource{
			OrganizationID: actor.OrganizationID, OwnerID: "",
			Fields: map[string]any{
				"address": d.Address, "label": "", "mode": "shared",
				"rdns": "", "interface": d.Interface, "detected": true,
				"configured": true, "assignments": []any{},
			},
		})
	}
}

func (a *app) ipRecordByID(id string) (Resource, bool) {
	rec, ok := a.store.Resource(ipCollection, id)
	if !ok {
		return Resource{}, false
	}
	return *rec, true
}

func (a *app) ipRecordByAddress(canon string) (Resource, bool) {
	for _, rec := range a.store.Resources(ipCollection) {
		if fieldStr(rec, "address") == canon {
			return rec, true
		}
	}
	return Resource{}, false
}

// ipWebsites returns domains of websites using this IP record.
func (a *app) ipWebsites(rec Resource) []string {
	addr := fieldStr(rec, "address")
	domains := []string{}
	for _, site := range a.store.Websites() {
		if site.IPID == rec.ID || (addr != "" && site.IPAddress == addr) {
			domains = append(domains, site.Domain)
		}
	}
	sort.Strings(domains)
	return domains
}

func (a *app) ipPublic(rec Resource) map[string]any {
	addr := fieldStr(rec, "address")
	family := "ipv4"
	if ip := net.ParseIP(addr); ip != nil && ip.To4() == nil {
		family = "ipv6"
	}
	detected := fieldBool(rec, "detected")
	assigned := []map[string]any{}
	assignedIDs := []string{}
	for _, as := range ipAssignments(rec) {
		entry := map[string]any{"user_id": as.UserID, "email": "",
			"name": "", "role": "", "mode": as.Mode}
		if u, ok := a.store.UserByID(as.UserID); ok {
			entry["email"], entry["name"], entry["role"] = u.Email, u.Name, string(u.Role)
		}
		assigned = append(assigned, entry)
		assignedIDs = append(assignedIDs, as.UserID)
	}
	websites := a.ipWebsites(rec)
	return map[string]any{
		"id": rec.ID, "address": addr, "family": family,
		"label": fieldStr(rec, "label"), "mode": ipMode(rec),
		"rdns": fieldStr(rec, "rdns"), "interface": fieldStr(rec, "interface"),
		"detected": detected, "configured": detected || fieldBool(rec, "configured"),
		"assigned": assigned, "assigned_user_ids": assignedIDs,
		"websites": websites, "usage_count": len(websites),
		"created_at": rec.CreatedAt, "updated_at": rec.UpdatedAt,
	}
}

// ipVisibleTo: admin sees all; reseller sees IPs assigned to self or
// own customers; customer sees only IPs assigned to self. Unassigned
// (incl. shared-unassigned) IPs are admin-only.
func (a *app) ipVisibleTo(actor *User, rec Resource) bool {
	if actor.Role == RoleSuperAdmin {
		return true
	}
	for _, as := range ipAssignments(rec) {
		if as.UserID == actor.ID {
			return true
		}
		if actor.Role == RoleReseller {
			if u, ok := a.store.UserByID(as.UserID); ok && u.ParentID == actor.ID {
				return true
			}
		}
	}
	return false
}

func (a *app) handleListIPs(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	rc20IPMu.Lock()
	a.ensureDetectedIPs(actor)
	records := a.store.Resources(ipCollection)
	rc20IPMu.Unlock()
	ips := []map[string]any{}
	summary := map[string]any{"total": 0, "dedicated": 0, "shared": 0,
		"assigned": 0, "unassigned": 0}
	for _, rec := range records {
		if !a.ipVisibleTo(actor, rec) {
			continue
		}
		pub := a.ipPublic(rec)
		ips = append(ips, pub)
		summary["total"] = summary["total"].(int) + 1
		summary[ipMode(rec)] = summary[ipMode(rec)].(int) + 1
		if len(ipAssignments(rec)) > 0 {
			summary["assigned"] = summary["assigned"].(int) + 1
		} else {
			summary["unassigned"] = summary["unassigned"].(int) + 1
		}
	}
	sort.Slice(ips, func(i, j int) bool {
		return ips[i]["address"].(string) < ips[j]["address"].(string)
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"data": map[string]any{"ips": ips, "summary": summary, "note": ipNote},
		"ips":  ips, "summary": summary, "note": ipNote,
	})
}

// validateIPInput parses + sanity-checks an address for IP records.
// rc24: only public addresses may be added (same filter as
// detection, address-only) — private/CGNAT (incl. Tailscale 100.x),
// loopback, link-local, documentation and other non-public ranges
// are rejected with a clear error. Existing manually added records
// are untouched; this only gates new input.
func validateIPInput(raw string) (string, string) {
	ip := net.ParseIP(strings.TrimSpace(raw))
	if ip == nil {
		return "", "address must be a valid IPv4 or IPv6 address"
	}
	if !isPublicPanelIP(ip, "") {
		return "", ip.String() + " is not a public IP address — private, CGNAT/Tailscale, Docker/bridge, loopback, link-local and documentation ranges cannot be managed as hosting IPs. Enter a public IPv4 or IPv6 address."
	}
	return ip.String(), ""
}

func validIPMode(mode string) bool { return mode == "shared" || mode == "dedicated" }

func (a *app) handleCreateIP(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	var body struct {
		Address   string `json:"address"`
		Label     string `json:"label"`
		Mode      string `json:"mode"`
		RDNS      string `json:"rdns"`
		Interface string `json:"interface"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	canon, msg := validateIPInput(body.Address)
	if msg != "" {
		writeError(w, r, http.StatusBadRequest, "validation", msg)
		return
	}
	mode := strings.ToLower(strings.TrimSpace(body.Mode))
	if mode == "" {
		mode = "shared"
	}
	if !validIPMode(mode) {
		writeError(w, r, http.StatusBadRequest, "validation", "mode must be shared or dedicated")
		return
	}
	label := strings.TrimSpace(body.Label)
	rdns := strings.ToLower(strings.TrimSpace(body.RDNS))
	iface := strings.TrimSpace(body.Interface)
	if len(label) > 200 || len(iface) > 64 {
		writeError(w, r, http.StatusBadRequest, "validation", "label/interface too long")
		return
	}
	if rdns != "" && !validDomain(rdns) {
		writeError(w, r, http.StatusBadRequest, "validation", "rdns must be a hostname like host.example.com")
		return
	}
	detected, detectedIface := false, ""
	for _, d := range rc20DetectIPs() {
		if d.Address == canon {
			detected, detectedIface = true, d.Interface
			break
		}
	}
	if iface == "" {
		iface = detectedIface
	}
	rc20IPMu.Lock()
	defer rc20IPMu.Unlock()
	if _, exists := a.ipRecordByAddress(canon); exists {
		writeError(w, r, http.StatusConflict, "conflict",
			"IP "+canon+" is already in IP Management")
		return
	}
	rec := a.store.CreateResource(ipCollection, Resource{
		OrganizationID: actor.OrganizationID, OwnerID: "",
		Fields: map[string]any{
			"address": canon, "label": label, "mode": mode, "rdns": rdns,
			"interface": iface, "detected": detected, "configured": detected,
			"assignments": []any{},
		},
	})
	note := ipNote
	if !detected {
		note = "Record added, but " + canon + " is not detected on any server interface (configured:false). Adding a record does not configure the OS interface — add the address on the server/provider (netplan/ip addr) before using it for traffic."
	}
	pub := a.ipPublic(rec)
	a.job(actor.OrganizationID, "ip.create", canon, "succeeded", "IP record added ("+mode+")")
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "data": pub,
		"ip": pub, "message": "IP " + canon + " added.", "note": note})
}

func (a *app) handlePatchIP(w http.ResponseWriter, r *http.Request) {
	rc20IPMu.Lock()
	defer rc20IPMu.Unlock()
	rec, ok := a.ipRecordByID(r.PathValue("id"))
	if !ok {
		writeError(w, r, http.StatusNotFound, "not_found", "IP not found")
		return
	}
	var body struct {
		Label     *string `json:"label"`
		RDNS      *string `json:"rdns"`
		Mode      *string `json:"mode"`
		Interface *string `json:"interface"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	fields := map[string]any{}
	if body.Label != nil {
		if len(strings.TrimSpace(*body.Label)) > 200 {
			writeError(w, r, http.StatusBadRequest, "validation", "label too long")
			return
		}
		fields["label"] = strings.TrimSpace(*body.Label)
	}
	if body.RDNS != nil {
		rdns := strings.ToLower(strings.TrimSpace(*body.RDNS))
		if rdns != "" && !validDomain(rdns) {
			writeError(w, r, http.StatusBadRequest, "validation", "rdns must be a hostname like host.example.com")
			return
		}
		fields["rdns"] = rdns
	}
	if body.Interface != nil {
		if len(strings.TrimSpace(*body.Interface)) > 64 {
			writeError(w, r, http.StatusBadRequest, "validation", "interface too long")
			return
		}
		fields["interface"] = strings.TrimSpace(*body.Interface)
	}
	if body.Mode != nil {
		mode := strings.ToLower(strings.TrimSpace(*body.Mode))
		if !validIPMode(mode) {
			writeError(w, r, http.StatusBadRequest, "validation", "mode must be shared or dedicated")
			return
		}
		if mode == "dedicated" && len(ipAssignments(rec)) > 1 {
			writeError(w, r, http.StatusConflict, "conflict",
				"This IP is assigned to more than one user — unassign the others before making it dedicated")
			return
		}
		fields["mode"] = mode
	}
	updated, _ := a.store.UpdateResource(ipCollection, rec.ID, fields)
	pub := a.ipPublic(*updated)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": pub, "ip": pub,
		"message": "IP " + fieldStr(rec, "address") + " updated.", "note": ipNote})
}

func (a *app) handleDeleteIP(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	rc20IPMu.Lock()
	defer rc20IPMu.Unlock()
	rec, ok := a.ipRecordByID(r.PathValue("id"))
	if !ok {
		writeError(w, r, http.StatusNotFound, "not_found", "IP not found")
		return
	}
	if sites := a.ipWebsites(rec); len(sites) > 0 {
		writeError(w, r, http.StatusConflict, "conflict",
			"IP "+fieldStr(rec, "address")+" is used by website(s) "+
				strings.Join(sites, ", ")+" — move them to another IP first")
		return
	}
	a.store.DeleteResource(ipCollection, rec.ID)
	a.job(actor.OrganizationID, "ip.delete", fieldStr(rec, "address"),
		"succeeded", "IP record removed (OS interface unchanged)")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true,
		"message": "IP " + fieldStr(rec, "address") + " removed from IP Management. The OS interface was not changed.",
		"note":    ipNote})
}

func (a *app) handleAssignIP(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	var body struct {
		UserID string `json:"user_id"`
		Mode   string `json:"mode"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	body.UserID = strings.TrimSpace(body.UserID)
	user, ok := a.store.UserByID(body.UserID)
	if !ok {
		writeError(w, r, http.StatusBadRequest, "validation", "user_id does not exist")
		return
	}
	rc20IPMu.Lock()
	defer rc20IPMu.Unlock()
	rec, ok := a.ipRecordByID(r.PathValue("id"))
	if !ok {
		writeError(w, r, http.StatusNotFound, "not_found", "IP not found")
		return
	}
	mode := strings.ToLower(strings.TrimSpace(body.Mode))
	if mode == "" {
		mode = ipMode(rec)
	}
	if !validIPMode(mode) {
		writeError(w, r, http.StatusBadRequest, "validation", "mode must be dedicated or shared")
		return
	}
	assignments := ipAssignments(rec)
	others := []ipAssignment{}
	for _, as := range assignments {
		if as.UserID != body.UserID {
			others = append(others, as)
		}
	}
	if len(others) > 0 {
		// Dedicated on either side blocks a second user.
		if mode == "dedicated" || ipMode(rec) == "dedicated" {
			writeError(w, r, http.StatusConflict, "conflict",
				"IP "+fieldStr(rec, "address")+" is dedicated to another user — unassign them first or use a shared IP")
			return
		}
		for _, as := range others {
			if as.Mode == "dedicated" {
				writeError(w, r, http.StatusConflict, "conflict",
					"IP "+fieldStr(rec, "address")+" is dedicated to another user — unassign them first or use a shared IP")
				return
			}
		}
	}
	assignments = append(others, ipAssignment{UserID: body.UserID, Mode: mode})
	fields := map[string]any{"assignments": ipAssignmentsField(assignments)}
	if len(assignments) == 1 {
		// Sole assignment drives the record mode.
		fields["mode"] = mode
	}
	updated, _ := a.store.UpdateResource(ipCollection, rec.ID, fields)
	pub := a.ipPublic(*updated)
	a.job(actor.OrganizationID, "ip.assign", fieldStr(rec, "address"), "succeeded",
		"Assigned ("+mode+") to "+user.Email)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": pub, "ip": pub,
		"message": "IP " + fieldStr(rec, "address") + " assigned (" + mode + ") to " + user.Email + ".",
		"note":    ipNote})
}

func (a *app) handleUnassignIP(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	var body struct {
		UserID string `json:"user_id"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	body.UserID = strings.TrimSpace(body.UserID)
	rc20IPMu.Lock()
	defer rc20IPMu.Unlock()
	rec, ok := a.ipRecordByID(r.PathValue("id"))
	if !ok {
		writeError(w, r, http.StatusNotFound, "not_found", "IP not found")
		return
	}
	kept := []ipAssignment{}
	found := false
	for _, as := range ipAssignments(rec) {
		if as.UserID == body.UserID {
			found = true
			continue
		}
		kept = append(kept, as)
	}
	if !found {
		writeError(w, r, http.StatusNotFound, "not_found",
			"That user is not assigned to IP "+fieldStr(rec, "address"))
		return
	}
	updated, _ := a.store.UpdateResource(ipCollection, rec.ID,
		map[string]any{"assignments": ipAssignmentsField(kept)})
	pub := a.ipPublic(*updated)
	a.job(actor.OrganizationID, "ip.unassign", fieldStr(rec, "address"),
		"succeeded", "Unassigned user "+body.UserID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": pub, "ip": pub,
		"message": "User unassigned from IP " + fieldStr(rec, "address") + ".",
		"note":    ipNote})
}

// resolveWebsiteIP validates an optional ip_id/ip_address pair from a
// website-create payload. Returns the record (nil when neither given)
// or an HTTP status + message. Non-admins may only use an IP assigned
// to themselves or to the website's owner; admins may use any.
func (a *app) resolveWebsiteIP(actor *User, ownerID, ipID, ipAddress string) (*Resource, int, string) {
	ipID = strings.TrimSpace(ipID)
	ipAddress = strings.TrimSpace(ipAddress)
	if ipID == "" && ipAddress == "" {
		return nil, 0, ""
	}
	rc20IPMu.Lock()
	a.ensureDetectedIPs(actor)
	rc20IPMu.Unlock()
	var rec Resource
	var ok bool
	if ipID != "" {
		rec, ok = a.ipRecordByID(ipID)
		if !ok {
			return nil, http.StatusBadRequest, "ip_id does not exist in IP Management"
		}
	}
	if ipAddress != "" {
		canon, msg := validateIPInput(ipAddress)
		if msg != "" {
			return nil, http.StatusBadRequest, msg
		}
		byAddr, found := a.ipRecordByAddress(canon)
		if !found {
			return nil, http.StatusBadRequest,
				"ip_address " + canon + " is not in IP Management — add/assign it there first"
		}
		if ipID != "" && byAddr.ID != rec.ID {
			return nil, http.StatusBadRequest, "ip_id and ip_address do not match"
		}
		rec = byAddr
	}
	if actor.Role != RoleSuperAdmin {
		allowed := false
		for _, as := range ipAssignments(rec) {
			if as.UserID == actor.ID || (ownerID != "" && as.UserID == ownerID) {
				allowed = true
				break
			}
		}
		if !allowed {
			return nil, http.StatusForbidden,
				"IP " + fieldStr(rec, "address") + " is not assigned to you — ask the admin to assign it (dedicated or shared) before using it for a website"
		}
	}
	return &rec, 0, ""
}

// --- PHP manager aliases (rc20) ----------------------------------------------
// The frontend calls POST /php/rebuild and /php/manager/rebuild with
// {} (no version) and /php/manager/... action paths; canonical routes
// stay /php/versions/{v}/... . Aliases delegate to the same handlers.

// defaultPHPManagerVersion picks the version for a body-less rebuild:
// the provisioner default when installed, else any installed version,
// else the provisioner default (handler then reports not_installed).
func (a *app) defaultPHPManagerVersion() string {
	def := "8.3"
	if a.prov != nil {
		def = a.prov.defaultPHPVersion()
	}
	if !validPHPManagerVersion(def) {
		def = "8.3"
	}
	if a.phpVersionInstalledRC8(def) {
		return def
	}
	for _, v := range phpManagerVersions {
		if a.phpVersionInstalledRC8(v) {
			return v
		}
	}
	return def
}

func (a *app) handlePHPRebuildAlias(w http.ResponseWriter, r *http.Request) {
	body := readJSONBody(r)
	v := bodyStr(body, "version", "php_version")
	if v == "" {
		v = a.defaultPHPManagerVersion()
	}
	r.SetPathValue("v", v)
	a.handlePHPRebuild(w, r)
}

// handlePHPExtensionActionByBody serves
// POST /php/manager/extensions/{install|enable|disable}
// with {"version":"8.3","extension":"redis"}.
func (a *app) handlePHPExtensionActionByBody(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body := readJSONBody(r)
		v := bodyStr(body, "version", "php_version")
		if v == "" {
			v = a.defaultPHPManagerVersion()
		}
		r.SetPathValue("v", v)
		r.SetPathValue("ext", bodyStr(body, "extension", "ext", "name"))
		a.handlePHPExtensionAction(action)(w, r)
	}
}

// handlePHPVersionInstallByBody serves POST /php/manager/install
// with {"version":"8.4"}.
func (a *app) handlePHPVersionInstallByBody(w http.ResponseWriter, r *http.Request) {
	body := readJSONBody(r)
	r.SetPathValue("v", bodyStr(body, "version", "php_version"))
	a.handlePHPVersionInstall(w, r)
}

// --- CMS async install job (rc20) ---------------------------------------------

func (a *app) handleCMSInstallJob(w http.ResponseWriter, r *http.Request) {
	job, ok := a.jobForActor(w, r, "cms_")
	if !ok {
		return
	}
	data := job.public(userFrom(r.Context()))
	out := map[string]any{"data": data, "job": data,
		"job_id": data["job_id"], "status": data["status"],
		"stage": data["stage"], "percent": data["percent"],
		"log": data["log"], "error": data["error"]}
	if creds, ok := data["credentials"]; ok {
		out["credentials"] = creds
		out["access"] = creds
	}
	writeJSON(w, http.StatusOK, out)
}
