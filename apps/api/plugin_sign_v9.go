// SPDX-License-Identifier: AGPL-3.0-only
package main

// v0.9.0 plugin manifest signing (ed25519).
//
// Canonical signed payload (versioned, fixed field order):
//
//	lirapanel-plugin-v1\n{"name":...,"version":...,"author":...,"checksum":...}
//
// author is the publisher name. The manifest's existing `signature`
// field carries the result as:
//
//	ed25519:<publisher>:<base64 signature>
//
// so no manifest schema change is needed. Publishers (name -> ed25519
// public key, base64) are registered by an admin in settings
// (plugins.publishers) via /api/v1/plugins/publishers. Private keys are
// never stored: the keypair endpoint returns a fresh private key once,
// and the sign endpoint takes a private key in the request body over
// admin auth, signs, and forgets it.
//
// Install enforcement (v9 middleware intercepts POST
// /api/v1/plugins/install, since that handler predates signing):
//   - signature present but invalid / unknown publisher -> blocked (403)
//   - signature absent and plugins.require_signed on    -> blocked (403)
//   - signature absent and toggle off                   -> allowed, with
//     an X-LiraPanel-Plugin-Warning response header
//   - signature valid                                   -> allowed, with
//     X-LiraPanel-Plugin-Signature: verified:<publisher>

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
)

const (
	settingPluginPublishers   = "plugins.publishers"
	settingPluginRequireSign  = "plugins.require_signed"
	pluginSignaturePrefix     = "ed25519:"
	pluginCanonicalVersionTag = "lirapanel-plugin-v1"
	// Signatures made before the rc2 rename used this tag; they must
	// keep verifying or every already-signed plugin breaks on upgrade.
	pluginCanonicalLegacyTag = "velopanel-plugin-v1"
)

var publisherNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,63}$`)

// pluginSignFields is the signed subset of the manifest.
type pluginSignFields struct {
	Name     string `json:"name"`
	Version  string `json:"version"`
	Author   string `json:"author"`
	Checksum string `json:"checksum"`
}

func canonicalPluginManifestWithTag(f pluginSignFields, tag string) []byte {
	f.Name = strings.TrimSpace(f.Name)
	f.Version = strings.TrimSpace(f.Version)
	f.Author = strings.TrimSpace(f.Author)
	f.Checksum = strings.ToLower(strings.TrimSpace(f.Checksum))
	raw, _ := json.Marshal(f)
	return []byte(tag + "\n" + string(raw))
}

// canonicalPluginManifest is the exact byte string that gets signed.
// Struct marshaling keeps field order fixed; values are trimmed and the
// checksum lowercased so equivalent manifests sign identically.
func canonicalPluginManifest(f pluginSignFields) []byte {
	return canonicalPluginManifestWithTag(f, pluginCanonicalVersionTag)
}

// signPluginManifest returns the manifest signature string for fields.
// The author field doubles as the publisher name in the signature.
func signPluginManifest(f pluginSignFields, priv ed25519.PrivateKey) (string, error) {
	if !publisherNameRe.MatchString(f.Author) {
		return "", fmt.Errorf("author/publisher must match %s", publisherNameRe)
	}
	if len(priv) != ed25519.PrivateKeySize {
		return "", fmt.Errorf("ed25519 private key must be %d bytes (base64 of seed or full key)", ed25519.PrivateKeySize)
	}
	sig := ed25519.Sign(priv, canonicalPluginManifest(f))
	return pluginSignaturePrefix + f.Author + ":" + base64.StdEncoding.EncodeToString(sig), nil
}

// parsePluginSignature splits "ed25519:<publisher>:<base64 sig>".
func parsePluginSignature(signature string) (publisher string, sig []byte, err error) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(signature), pluginSignaturePrefix)
	if !ok {
		return "", nil, fmt.Errorf("signature must start with %q", pluginSignaturePrefix)
	}
	publisher, sigB64, ok := strings.Cut(rest, ":")
	if !ok || !publisherNameRe.MatchString(publisher) {
		return "", nil, fmt.Errorf("signature must look like ed25519:<publisher>:<base64>")
	}
	sig, err = base64.StdEncoding.DecodeString(sigB64)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return "", nil, fmt.Errorf("signature is not a base64 ed25519 signature")
	}
	return publisher, sig, nil
}

// verifyPluginSignature checks a manifest signature against a publisher
// public key. fields.Author is forced to the publisher named in the
// signature, so a signature cannot be transplanted to another author.
func verifyPluginSignature(f pluginSignFields, signature string, pub ed25519.PublicKey) (string, error) {
	publisher, sig, err := parsePluginSignature(signature)
	if err != nil {
		return "", err
	}
	if len(pub) != ed25519.PublicKeySize {
		return "", fmt.Errorf("publisher %q has an invalid public key", publisher)
	}
	f.Author = publisher
	if !ed25519.Verify(pub, canonicalPluginManifest(f), sig) &&
		!ed25519.Verify(pub, canonicalPluginManifestWithTag(f, pluginCanonicalLegacyTag), sig) {
		return "", fmt.Errorf("plugin signature does not verify for publisher %q (manifest was changed after signing, or wrong key)", publisher)
	}
	return publisher, nil
}

// parseEd25519PrivateKey accepts base64 of a 32-byte seed or 64-byte key.
func parseEd25519PrivateKey(b64 string) (ed25519.PrivateKey, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil {
		return nil, fmt.Errorf("private_key is not valid base64")
	}
	switch len(raw) {
	case ed25519.SeedSize:
		return ed25519.NewKeyFromSeed(raw), nil
	case ed25519.PrivateKeySize:
		return ed25519.PrivateKey(raw), nil
	}
	return nil, fmt.Errorf("private_key must be base64 of a %d-byte seed or %d-byte ed25519 key",
		ed25519.SeedSize, ed25519.PrivateKeySize)
}

// --- publisher registry (settings) --------------------------------------------

type pluginPublisher struct {
	Name      string `json:"name"`
	PublicKey string `json:"public_key"` // base64 ed25519 public key
	CreatedAt string `json:"created_at,omitempty"`
}

func (a *app) pluginPublishers() []pluginPublisher {
	raw := a.store.Setting(settingPluginPublishers)
	if raw == "" {
		return []pluginPublisher{}
	}
	var out []pluginPublisher
	if json.Unmarshal([]byte(raw), &out) != nil {
		return []pluginPublisher{}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (a *app) savePluginPublishers(list []pluginPublisher) {
	raw, _ := json.Marshal(list)
	a.store.SetSetting(settingPluginPublishers, string(raw))
}

func (a *app) pluginPublisherKey(name string) (ed25519.PublicKey, bool) {
	for _, p := range a.pluginPublishers() {
		if p.Name == name {
			raw, err := base64.StdEncoding.DecodeString(p.PublicKey)
			if err != nil || len(raw) != ed25519.PublicKeySize {
				return nil, false
			}
			return ed25519.PublicKey(raw), true
		}
	}
	return nil, false
}

func (a *app) pluginsRequireSigned() bool {
	return a.store.Setting(settingPluginRequireSign) == "true"
}

// checkPluginInstallSignature applies the install policy to a manifest.
// Returns (publisher, warning, blockReason): blockReason != "" means
// refuse the install; warning != "" means allow but tell the admin.
func (a *app) checkPluginInstallSignature(m pluginManifest) (publisher, warning, blockReason string) {
	if strings.TrimSpace(m.Signature) == "" {
		if a.pluginsRequireSigned() {
			return "", "", "This panel requires signed plugins (plugins.require_signed is on) " +
				"and the manifest has no signature. Sign it with a registered publisher key " +
				"(POST /api/v1/plugins/sign) or turn the requirement off in plugin signing settings."
		}
		return "", "unsigned plugin: manifest has no publisher signature", ""
	}
	pubName, _, err := parsePluginSignature(m.Signature)
	if err != nil {
		return "", "", "Invalid plugin signature: " + err.Error()
	}
	key, ok := a.pluginPublisherKey(pubName)
	if !ok {
		return "", "", fmt.Sprintf("Plugin signature names publisher %q, who is not registered on this panel. "+
			"Register the publisher public key first (POST /api/v1/plugins/publishers).", pubName)
	}
	fields := pluginSignFields{Name: m.Name, Version: m.Version, Checksum: m.Checksum}
	publisher, err = verifyPluginSignature(fields, m.Signature, key)
	if err != nil {
		return "", "", err.Error()
	}
	return publisher, "", ""
}

// interceptPluginInstall is the v9 middleware hook for the pre-existing
// install handler: it reads the manifest, applies the signature policy,
// then restores the body for the real handler.
func (a *app) interceptPluginInstall(w http.ResponseWriter, r *http.Request, next http.Handler) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 12<<20))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "bad_request", "Cannot read request body")
		return
	}
	var body struct {
		Manifest pluginManifest `json:"manifest"`
	}
	// A body the real handler would reject anyway (bad JSON, unknown
	// fields) is passed through untouched so its error stays canonical.
	if json.Unmarshal(raw, &body) == nil && body.Manifest.Slug != "" {
		publisher, warning, block := a.checkPluginInstallSignature(body.Manifest)
		if block != "" {
			writeError(w, r, http.StatusForbidden, "plugin_signature", block)
			return
		}
		if publisher != "" {
			w.Header().Set("X-LiraPanel-Plugin-Signature", "verified:"+publisher)
		}
		if warning != "" {
			w.Header().Set("X-LiraPanel-Plugin-Warning", warning)
		}
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	r.ContentLength = int64(len(raw))
	next.ServeHTTP(w, r)
}
