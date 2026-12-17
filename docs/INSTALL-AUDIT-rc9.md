# Marketplace / Docker install audit (rc9)

Ready CMS: WordPress (true one-click, admin created), Drupal,
Joomla, Matomo, Nextcloud, Ghost (Docker), OpenCart, MediaWiki
(files + database placed, finish the web wizard promptly — the
wizard is public until the admin is created, so complete it
immediately after install). PrestaShop/Moodle: honestly "coming"
with blockers in the catalog description.

Fixed in rc9: Ghost vhost filename + enable symlink; Docker
basic-auth UI endpoint (/access); marketplace DB full-domain
naming; Ghost DB quota/credentials; installed-app site/admin URL
+ pending_setup status; archive zero-file/truncation errors.

Known limits (not faked): non-WordPress CMS admin creation is via
the app web wizard; marketplace install is synchronous (large
downloads can be slow); Docker /apps/<stack>/ sub-path proxy does
not suit every app (WordPress/Nextcloud/Uptime Kuma/n8n prefer a
public port or subdomain — preserved public binds keep working);
Joomla recipe pins 5.2.3, check for a newer pinned release before
production use. Parent live-installs Drupal + a Docker app on the
test VPS after upgrade and records the result.
