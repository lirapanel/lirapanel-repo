<!-- SPDX-License-Identifier: AGPL-3.0-only -->
# plugins/official

Official LiraPanel plugins, shipped with the panel (AGPL-3.0-only, same
as the rest of the project).

| Plugin | Slug | Permissions | What it does |
| --- | --- | --- | --- |
| [Hello Status](hello-status/README.md) | `hello-status` | `read:status` | Sample status-summary widget; the reference plugin for install/checksum/token testing |

## Plugin package rules (v0.6.0)

- A plugin is a directory (or a flat zip) containing only
  `plugin.json`, `widget.html` and `README.md` — no other files, no
  subdirectories, no symlinks, no path traversal.
- `plugin.json` declares `name`, `slug`, `version` (semver-like),
  `description`, `permissions`, `checksum` and an optional `signature`.
- `checksum` is the lowercase hex SHA-256 of `widget.html` and is
  verified on zip install. `signature` is stored as declared;
  publisher-signature verification is **not** implemented yet — do not
  treat a present signature as verified.
- Permissions are allowlisted: `read:status`, `read:websites`,
  `write:websites` (reserved; no write endpoint in v0.6.0),
  `read:monitoring`. A plugin API token's scopes are exactly its
  manifest permissions and can never exceed them.
- No plugin code runs in the panel in v0.6.0: plugins are a manifest, a
  static widget and a scoped read token for `/api/v1/plugin-api/*`.
- Plugins install disabled under `LIRA_PLUGIN_DIR` (default
  `/var/lib/lirapanel/plugins/<slug>`); an admin enables them explicitly.

Install/enable/token flow and the security model:
`docs/MTLS-REMOTE-AGENTS.md`.
