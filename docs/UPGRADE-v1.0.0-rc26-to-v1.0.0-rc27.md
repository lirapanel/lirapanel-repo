# Upgrade rc26 -> rc27

the project owner rc27: rich Email/Database create, Change Password for
mailboxes and databases, database export (.sql/.sql.gz) + import
with progress, and upload-limit controls.

Upgrade install as usual; no data migration. New settings
(panel upload limits, per-PHP-version limits, per-website
post_max_size/max_input_time) start from defaults and persist in
panel state, so they survive later upgrades and pool rebuilds.
Hard-refresh (Ctrl+F5) after upgrading so the new bundle loads.

Notes:

- The panel nginx vhost now allows `client_max_body_size 2048m`
  so database imports are governed by the panel setting
  (PHP Manager -> Upload limits, default 256 MiB), not nginx.
  If you raise the import limit above the nginx value in an
  existing hand-edited vhost, edit it and reload nginx.
- Per-website PHP limits re-apply on save and on pool rebuild:
  php-fpm pool `php_admin_value` lines plus the site vhost
  `client_max_body_size` follow post_max_size/upload.
- Changing a database password does not update app config files
  (e.g. wp-config.php) — update them with the shown-once password.
- Changing a mailbox password signs out nothing automatically;
  update mail apps/devices with the new password.

Still a release candidate for the test VPS only.
