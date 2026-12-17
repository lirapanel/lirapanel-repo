<!-- SPDX-License-Identifier: AGPL-3.0-only -->
# Hello Status (official sample plugin)

The reference LiraPanel plugin: a static status widget plus a
`read:status` permission, used to exercise the plugin install, checksum,
enable/disable and plugin-API-token flow end to end.

## Files

| File | Purpose |
| --- | --- |
| `plugin.json` | Manifest: name, slug, version, permissions, checksum |
| `widget.html` | The widget fragment. Its SHA-256 **is** the manifest `checksum` |
| `README.md` | This file |

Only these three file names are accepted in a plugin zip, at the zip
root. No plugin code is executed by the panel in v0.6.0 — a plugin is a
manifest, a static widget and (optionally) a scoped API token.

## Checksum

`plugin.json` → `checksum` is the lowercase hex SHA-256 of
`widget.html`. Verify it yourself:

```sh
sha256sum widget.html
# must equal the "checksum" value in plugin.json
```

If you edit `widget.html`, recompute the checksum and update
`plugin.json`, or installation from a zip will be refused with
`checksum_mismatch`. The `signature` field is stored as declared;
publisher-signature verification is not implemented in v0.6.0 (the
checksum is the integrity check that is enforced).

## Install

Zip the three files at the zip root, then as a super admin:

```http
POST /api/v1/plugins/install
{
  "manifest": { ...contents of plugin.json... },
  "zip_base64": "<base64 of the zip>",
  "source": "official"
}
POST /api/v1/plugins/{id}/enable
POST /api/v1/plugins/{id}/token        -> token shown once, scope read:status
GET  /api/v1/plugin-api/status         Authorization: Bearer <token>
```

Plugins install **disabled**; enabling is an explicit admin action.
Disabling or deleting a plugin immediately revokes its API access
(deleting also revokes its tokens and removes its files from
`LIRA_PLUGIN_DIR`, default `/var/lib/lirapanel/plugins`).

See `docs/MTLS-REMOTE-AGENTS.md` in the repository root for the full
plugin permission model.
