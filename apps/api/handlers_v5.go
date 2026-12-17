// SPDX-License-Identifier: AGPL-3.0-only
package main

// v0.5.0 endpoints: Docker, monitoring history + alert rules/events +
// notifications + website uptime checks, app marketplace, billing
// (invoices/subscriptions/manual payments/gateway settings/auto-suspend),
// multi-server registry + agent heartbeat, support tickets.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// --- shared helpers ---

func fieldFloat(r Resource, key string) float64 {
	switch v := r.Fields[key].(type) {
	case float64:
		return v
	case int64:
		return float64(v)
	case int:
		return float64(v)
	}
	return 0
}

func (a *app) requireProv(w http.ResponseWriter, r *http.Request, what string) bool {
	if a.prov == nil {
		writeError(w, r, http.StatusBadRequest, "demo_mode",
			what+" needs a real install — demo mode has no provisioning. Install on a test VPS to use it.")
		return false
	}
	return true
}

// --- Docker ---

func (a *app) handleDockerStatus(w http.ResponseWriter, r *http.Request) {
	prov := a.prov
	if prov == nil {
		prov = NewProvisioner(provConfigFromEnv())
	}
	containers, images, volumes, err := prov.DockerList(r.Context())
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
			"installed": false, "error": err.Error(),
			"containers": []any{}, "images": []any{}, "volumes": []any{},
			"hint": "Install Docker with: curl -fsSL https://lirapanel.com/release/install.sh | sudo bash -s -- --with-docker",
		}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"installed": true, "containers": containers, "images": images, "volumes": volumes,
	}})
}

func (a *app) handleDockerCreate(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	var body struct {
		Name    string            `json:"name"`
		Image   string            `json:"image"`
		Restart string            `json:"restart"`
		Ports   []string          `json:"ports"`
		Env     map[string]string `json:"env"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	body.Name, body.Image = strings.TrimSpace(body.Name), strings.TrimSpace(body.Image)
	if err := validateContainerSpec(body.Name, body.Image, body.Restart, body.Ports, body.Env); err != nil {
		writeError(w, r, http.StatusBadRequest, "validation", err.Error())
		return
	}
	if !a.requireProv(w, r, "Docker") {
		return
	}
	id, err := a.prov.DockerCreate(r.Context(), body.Name, body.Image, body.Restart, body.Ports, body.Env)
	if err != nil {
		a.job(actor.OrganizationID, "docker.create", body.Name, "failed", err.Error())
		writeError(w, r, http.StatusBadGateway, "provision_failed", err.Error())
		return
	}
	a.job(actor.OrganizationID, "docker.create", body.Name, "succeeded", "Container "+body.Name+" ("+body.Image+") started")
	writeJSON(w, http.StatusCreated, map[string]any{
		"data":    map[string]any{"id": id, "name": body.Name, "image": body.Image},
		"message": "Container " + body.Name + " started. Note: containers run with no-new-privileges and all capabilities dropped; privileged/host-network modes are not offered."})
}

func (a *app) handleDockerAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor := userFrom(r.Context())
		if !a.requireProv(w, r, "Docker") {
			return
		}
		id := r.PathValue("id")
		var out string
		var err error
		if action == "remove" {
			var body struct {
				Force bool `json:"force"`
			}
			_ = decodeJSON(w, r, &body)
			out, err = a.prov.DockerRemove(r.Context(), id, body.Force)
		} else {
			out, err = a.prov.DockerAction(r.Context(), id, action)
		}
		if err != nil {
			writeError(w, r, http.StatusBadGateway, "provision_failed", err.Error())
			return
		}
		a.job(actor.OrganizationID, "docker."+action, id, "succeeded", strings.TrimSpace(out))
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "Container " + id + ": " + action + " done"})
	}
}

func (a *app) handleDockerLogs(w http.ResponseWriter, r *http.Request) {
	if !a.requireProv(w, r, "Docker") {
		return
	}
	tail, _ := strconv.Atoi(r.URL.Query().Get("tail"))
	out, err := a.prov.DockerLogs(r.Context(), r.PathValue("id"), tail)
	if err != nil {
		writeError(w, r, http.StatusBadGateway, "provision_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"logs": out}})
}

// --- Monitoring history, alerts, notifications, uptime ---

const metricsRingMax = 1440 // 24h of 1-minute samples

// recordMetricsSample appends one sample to the persisted ring buffer and
// evaluates alert rules. Called by the background goroutine and by tests.
func (a *app) recordMetricsSample(m SystemMetrics) {
	fields := map[string]any{
		"at": m.CollectedAt.Format(time.RFC3339), "cpu": m.CPUPercent,
		"memory": m.MemoryPercent, "disk": m.DiskPercent,
		"load1": m.Load1, "uptime_seconds": float64(m.UptimeSeconds),
	}
	// rc2 rates only when measured (nil on the first sample).
	if m.NetworkInMbps != nil {
		fields["network_in_mbps"] = *m.NetworkInMbps
	}
	if m.NetworkOutMbps != nil {
		fields["network_out_mbps"] = *m.NetworkOutMbps
	}
	if m.DiskIOMbps != nil {
		fields["disk_io_mbps"] = *m.DiskIOMbps
	}
	a.store.CreateResource("metrics_history", Resource{
		OrganizationID: firstOrgID(a.store.Organizations()),
		Fields:         fields,
	})
	// Trim ring buffer (oldest first).
	all := a.store.Resources("metrics_history")
	for len(all) > metricsRingMax {
		a.store.DeleteResource("metrics_history", all[0].ID)
		all = all[1:]
	}
	a.evaluateAlerts(m)
}

func (a *app) handleMetricsHistory(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > metricsRingMax {
		limit = 240
	}
	all := a.store.Resources("metrics_history")
	if len(all) > limit {
		all = all[len(all)-limit:]
	}
	out := make([]map[string]any, 0, len(all))
	for _, s := range all {
		row := map[string]any{
			"at": fieldStr(s, "at"), "cpu": fieldFloat(s, "cpu"),
			"memory": fieldFloat(s, "memory"), "disk": fieldFloat(s, "disk"),
			"load1": fieldFloat(s, "load1"),
		}
		for _, k := range []string{"network_in_mbps", "network_out_mbps", "disk_io_mbps"} {
			if _, ok := s.Fields[k]; ok {
				row[k] = fieldFloat(s, k)
			}
		}
		out = append(out, row)
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": out, "total": len(out),
		"note": "One sample per minute, kept for 24 hours (persisted in panel state)."})
}

// startMonitoringLoop samples metrics every minute (LIRA_METRICS_INTERVAL_SEC
// override for tests) and runs uptime checks every 5 minutes.
func (a *app) startMonitoringLoop() {
	interval := 60 * time.Second
	if v, err := strconv.Atoi(getenv("LIRA_METRICS_INTERVAL_SEC")); err == nil && v >= 5 {
		interval = time.Duration(v) * time.Second
	}
	go func() {
		a.recordMetricsSample(collectMetrics())
		tick := time.NewTicker(interval)
		defer tick.Stop()
		n := 0
		for range tick.C {
			n++
			a.recordMetricsSample(collectMetrics())
			if n%5 == 0 {
				a.runUptimeChecks(context.Background())
				a.runBillingSweep(context.Background())
			}
		}
	}()
}

var alertMetrics = map[string]bool{"cpu": true, "memory": true, "disk": true, "service": true}

func (a *app) handleListAlertRules(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"data": a.visibleResources(userFrom(r.Context()), "alert_rules")})
}

func (a *app) handleCreateAlertRule(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	var body struct {
		Name      string  `json:"name"`
		Metric    string  `json:"metric"` // cpu, memory, disk, service
		Threshold float64 `json:"threshold"`
		Service   string  `json:"service"`
		Enabled   *bool   `json:"enabled"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	body.Metric = strings.ToLower(strings.TrimSpace(body.Metric))
	if !alertMetrics[body.Metric] {
		writeError(w, r, http.StatusBadRequest, "validation", "metric must be cpu, memory, disk or service")
		return
	}
	if body.Metric == "service" {
		if _, ok := (&Provisioner{}).allowedService(body.Service); !ok {
			writeError(w, r, http.StatusBadRequest, "validation", "service must be one of the managed services (nginx, php-fpm, mariadb, postfix, dovecot, fail2ban, docker…)")
			return
		}
	} else if body.Threshold <= 0 || body.Threshold > 100 {
		writeError(w, r, http.StatusBadRequest, "validation", "threshold must be 1–100 (percent)")
		return
	}
	if strings.TrimSpace(body.Name) == "" {
		if body.Metric == "service" {
			body.Name = body.Service + " down"
		} else {
			body.Name = fmt.Sprintf("%s above %.0f%%", body.Metric, body.Threshold)
		}
	}
	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	res := a.store.CreateResource("alert_rules", Resource{
		OrganizationID: actor.OrganizationID, OwnerID: actor.ID,
		Fields: map[string]any{"name": body.Name, "metric": body.Metric,
			"threshold": body.Threshold, "service": body.Service, "enabled": enabled, "firing": false},
	})
	writeJSON(w, http.StatusCreated, map[string]any{"data": publicResource(res)})
}

func (a *app) handlePatchAlertRule(w http.ResponseWriter, r *http.Request) {
	res, ok := a.resourceForActor(w, r, "alert_rules", r.PathValue("id"))
	if !ok {
		return
	}
	patch, ok := decodeMap(w, r)
	if !ok {
		return
	}
	allowed := map[string]any{}
	for _, k := range []string{"name", "threshold", "enabled"} {
		if v, exists := patch[k]; exists {
			allowed[k] = v
		}
	}
	updated, _ := a.store.UpdateResource("alert_rules", res.ID, allowed)
	writeJSON(w, http.StatusOK, map[string]any{"data": publicResource(*updated)})
}

func (a *app) handleDeleteAlertRule(w http.ResponseWriter, r *http.Request) {
	res, ok := a.resourceForActor(w, r, "alert_rules", r.PathValue("id"))
	if !ok {
		return
	}
	a.store.DeleteResource("alert_rules", res.ID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *app) handleListAlertEvents(w http.ResponseWriter, r *http.Request) {
	events := a.visibleResources(userFrom(r.Context()), "alert_events")
	sort.Slice(events, func(i, j int) bool { return events[i].CreatedAt.After(events[j].CreatedAt) })
	if len(events) > 100 {
		events = events[:100]
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": events})
}

// evaluateAlerts fires/resolves rules against one sample. A rule fires once
// when it crosses, then stays quiet until it resolves and crosses again.
func (a *app) evaluateAlerts(m SystemMetrics) {
	values := map[string]float64{"cpu": m.CPUPercent, "memory": m.MemoryPercent, "disk": m.DiskPercent}
	for _, rule := range a.store.Resources("alert_rules") {
		if !fieldBool(rule, "enabled") {
			continue
		}
		metric := fieldStr(rule, "metric")
		firing := fieldBool(rule, "firing")
		breached := false
		detail := ""
		if metric == "service" {
			if a.prov == nil {
				continue
			}
			svc := fieldStr(rule, "service")
			status := "unknown"
			for _, s := range a.prov.ServiceStatuses(context.Background()) {
				if s["name"] == svc {
					status, _ = s["status"].(string)
				}
			}
			breached = status != "active" && status != "running"
			detail = fmt.Sprintf("service %s is %s", svc, status)
		} else {
			v := values[metric]
			breached = v >= fieldFloat(rule, "threshold")
			detail = fmt.Sprintf("%s at %.1f%% (threshold %.0f%%)", metric, v, fieldFloat(rule, "threshold"))
		}
		if breached && !firing {
			a.store.UpdateResource("alert_rules", rule.ID, map[string]any{"firing": true})
			a.raiseAlert(rule, "firing", detail)
		} else if !breached && firing {
			a.store.UpdateResource("alert_rules", rule.ID, map[string]any{"firing": false})
			a.raiseAlert(rule, "resolved", detail)
		}
	}
}

func (a *app) raiseAlert(rule Resource, state, detail string) {
	ev := a.store.CreateResource("alert_events", Resource{
		OrganizationID: rule.OrganizationID, OwnerID: rule.OwnerID,
		Fields: map[string]any{"rule_id": rule.ID, "rule_name": fieldStr(rule, "name"),
			"state": state, "detail": detail, "at": time.Now().UTC().Format(time.RFC3339)},
	})
	// Trim events to the last 500.
	all := a.store.Resources("alert_events")
	for len(all) > 500 {
		a.store.DeleteResource("alert_events", all[0].ID)
		all = all[1:]
	}
	a.notifyChannels(map[string]any{
		"event": "alert." + state, "rule": fieldStr(rule, "name"), "detail": detail,
		"at": fieldStr(ev, "at"), "panel": appName(),
	}, appName()+" alert "+state+": "+fieldStr(rule, "name"), detail)
}

// notifyChannels sends to the configured webhook and/or email. Failures are
// recorded as jobs, never silently swallowed.
func (a *app) notifyChannels(payload map[string]any, subject, body string) {
	org := firstOrgID(a.store.Organizations())
	if hook := a.store.Setting("notify_webhook_url"); hook != "" {
		if err := postWebhook(context.Background(), hook, payload); err != nil {
			a.job(org, "notify.webhook", hook, "failed", err.Error())
		} else {
			a.job(org, "notify.webhook", hook, "succeeded", subject)
		}
	}
	if email := a.store.Setting("notify_email"); email != "" {
		if err := sendLocalMail(context.Background(), email, subject, body); err != nil {
			a.job(org, "notify.email", email, "failed", err.Error())
		} else {
			a.job(org, "notify.email", email, "succeeded", subject)
		}
	}
}

// postWebhook POSTs JSON to an http(s) URL. rc2 SSRF guard:
// private/loopback targets are blocked by default; an operator with
// a trusted self-hosted receiver (e.g. n8n on the same box) opts in
// with LIRA_ALLOW_PRIVATE_OUTBOUND=1. Cloud-metadata endpoints are
// always blocked. See security_rc2.go.
func postWebhook(ctx context.Context, rawURL string, payload map[string]any) error {
	if err := validateOutboundURL(rawURL, allowPrivateOutbound()); err != nil {
		return fmt.Errorf("webhook %w", err)
	}
	data, _ := json.Marshal(payload)
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodPost, rawURL, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "LiraPanel/"+version)
	resp, err := guardedHTTPClient(15*time.Second, allowPrivateOutbound()).Do(req)
	if err != nil {
		return fmt.Errorf("webhook POST failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("webhook receiver answered HTTP %d", resp.StatusCode)
	}
	return nil
}

func (a *app) handleGetNotifySettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"webhook_url": a.store.Setting("notify_webhook_url"),
		"email":       a.store.Setting("notify_email"),
		"note":        "Webhook receives JSON {event, rule, detail, at}. Email uses the local Postfix sendmail — needs the email stack installed.",
	}})
}

func (a *app) handleSetNotifySettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		WebhookURL string `json:"webhook_url"`
		Email      string `json:"email"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	body.WebhookURL, body.Email = strings.TrimSpace(body.WebhookURL), strings.TrimSpace(body.Email)
	if body.WebhookURL != "" {
		u, err := url.Parse(body.WebhookURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			writeError(w, r, http.StatusBadRequest, "validation", "webhook_url must be a valid http(s) URL")
			return
		}
	}
	if body.Email != "" && !emailRe.MatchString(body.Email) {
		writeError(w, r, http.StatusBadRequest, "validation", "email is not a valid address")
		return
	}
	a.store.SetSetting("notify_webhook_url", body.WebhookURL)
	a.store.SetSetting("notify_email", body.Email)
	a.handleGetNotifySettings(w, r)
}

func (a *app) handleTestNotify(w http.ResponseWriter, r *http.Request) {
	results := map[string]any{}
	hook, email := a.store.Setting("notify_webhook_url"), a.store.Setting("notify_email")
	if hook == "" && email == "" {
		writeError(w, r, http.StatusBadRequest, "validation", "Set a webhook URL and/or notification email first")
		return
	}
	if hook != "" {
		err := postWebhook(r.Context(), hook, map[string]any{
			"event": "alert.test", "rule": "test", "detail": "Test notification from " + appName(),
			"at": time.Now().UTC().Format(time.RFC3339), "panel": appName()})
		if err != nil {
			results["webhook"] = "failed: " + err.Error()
		} else {
			results["webhook"] = "sent"
		}
	}
	if email != "" {
		err := sendLocalMail(r.Context(), email, appName()+" test notification",
			"This is a test notification from your "+appName()+" panel.")
		if err != nil {
			results["email"] = "failed: " + err.Error()
		} else {
			results["email"] = "sent via local sendmail"
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": results})
}

// --- Website uptime checks ---

func (a *app) handleListUptime(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"data": a.visibleResources(userFrom(r.Context()), "uptime_checks")})
}

func (a *app) handleCreateUptime(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	var body struct {
		WebsiteID string `json:"website_id"`
		URL       string `json:"url"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	target := strings.TrimSpace(body.URL)
	ownerID := actor.ID
	if body.WebsiteID != "" {
		site, ok := a.store.Website(body.WebsiteID)
		if !ok || !a.canAccessWebsite(actor, *site) {
			writeError(w, r, http.StatusNotFound, "not_found", "Website not found")
			return
		}
		ownerID = site.OwnerID
		if target == "" {
			scheme := "http"
			if site.SSL {
				scheme = "https"
			}
			target = scheme + "://" + site.Domain + "/"
		}
	}
	if err := validateOutboundURL(target, allowPrivateOutbound()); err != nil {
		writeError(w, r, http.StatusBadRequest, "validation", err.Error()+" (or pick a website)")
		return
	}
	res := a.store.CreateResource("uptime_checks", Resource{
		OrganizationID: actor.OrganizationID, OwnerID: ownerID,
		Fields: map[string]any{"url": target, "website_id": body.WebsiteID,
			"status": "pending", "last_code": float64(0), "last_checked_at": "",
			"history": []any{}},
	})
	a.checkUptimeOne(r.Context(), res)
	updated, _ := a.store.Resource("uptime_checks", res.ID)
	writeJSON(w, http.StatusCreated, map[string]any{"data": publicResource(*updated)})
}

func (a *app) handleDeleteUptime(w http.ResponseWriter, r *http.Request) {
	res, ok := a.resourceForActor(w, r, "uptime_checks", r.PathValue("id"))
	if !ok {
		return
	}
	a.store.DeleteResource("uptime_checks", res.ID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *app) handleRunUptime(w http.ResponseWriter, r *http.Request) {
	res, ok := a.resourceForActor(w, r, "uptime_checks", r.PathValue("id"))
	if !ok {
		return
	}
	a.checkUptimeOne(r.Context(), *res)
	updated, _ := a.store.Resource("uptime_checks", res.ID)
	writeJSON(w, http.StatusOK, map[string]any{"data": publicResource(*updated)})
}

// checkUptimeOne GETs the URL (10s timeout, no redirect following beyond 5)
// and records status + a 50-entry history ring.
func (a *app) checkUptimeOne(ctx context.Context, check Resource) {
	target := fieldStr(check, "url")
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// Re-validate at check time too (stored checks predate the rc2
	// guard, and DNS may have changed); the guarded dialer enforces
	// the resolved IP. Private targets need the operator opt-in.
	err := validateOutboundURL(target, allowPrivateOutbound())
	var req *http.Request
	if err == nil {
		req, err = http.NewRequestWithContext(cctx, http.MethodGet, target, nil)
	}
	status, code, detail := "down", 0, ""
	start := time.Now()
	if err == nil {
		req.Header.Set("User-Agent", "LiraPanel-Uptime/"+version)
		resp, err := guardedHTTPClient(10*time.Second, allowPrivateOutbound()).Do(req)
		if err != nil {
			detail = err.Error()
		} else {
			code = resp.StatusCode
			resp.Body.Close()
			if code >= 200 && code < 400 {
				status = "up"
			}
			detail = fmt.Sprintf("HTTP %d in %dms", code, time.Since(start).Milliseconds())
		}
	} else {
		detail = err.Error()
	}
	prev := fieldStr(check, "status")
	history, _ := check.Fields["history"].([]any)
	history = append(history, map[string]any{
		"at": time.Now().UTC().Format(time.RFC3339), "status": status, "code": float64(code)})
	if len(history) > 50 {
		history = history[len(history)-50:]
	}
	a.store.UpdateResource("uptime_checks", check.ID, map[string]any{
		"status": status, "last_code": float64(code), "last_detail": detail,
		"last_checked_at": time.Now().UTC().Format(time.RFC3339), "history": history,
	})
	if (prev == "up" && status == "down") || (prev == "down" && status == "up") {
		state := "firing"
		if status == "up" {
			state = "resolved"
		}
		a.store.CreateResource("alert_events", Resource{
			OrganizationID: check.OrganizationID, OwnerID: check.OwnerID,
			Fields: map[string]any{"rule_name": "Uptime " + target, "state": state,
				"detail": detail, "at": time.Now().UTC().Format(time.RFC3339)},
		})
		a.notifyChannels(map[string]any{"event": "uptime." + status, "url": target,
			"detail": detail, "at": time.Now().UTC().Format(time.RFC3339), "panel": appName()},
			appName()+" uptime "+status+": "+target, detail)
	}
}

func (a *app) runUptimeChecks(ctx context.Context) {
	for _, check := range a.store.Resources("uptime_checks") {
		a.checkUptimeOne(ctx, check)
	}
}
