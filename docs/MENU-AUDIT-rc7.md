# LiraPanel rc7 — menu / tool audit

Method: every frontend API path extracted and checked against the
334 registered backend routes; every admin (29), customer (16) and
reseller (17) menu opened in headless Chromium (light + dark);
File Manager exercised end-to-end against a real (non-demo) API
instance with a temp docroot: list, recursive search, properties,
paste copy, trash, list trash, restore.

## File Manager (rebuilt, pages-rc7.tsx)
| Feature | Status |
|---|---|
| Sidebar websites/shortcuts/bookmarks/Trash + disk bar | ✅ new |
| Toolbar copy/cut/paste/rename/compress/trash | ✅ new |
| Breadcrumb + typed path + bookmark folder | ✅ new |
| Recursive search (backend, bounded, skips Trash) | ✅ new, E2E verified |
| List/grid, sortable name/size/type/modified/permissions, owner | ✅ |
| Multi-select shift/ctrl, select-all, status bar | ✅ |
| Right-click context menu + empty-area menu | ✅ screenshot verified |
| Keyboard Ctrl+A/C/X/V, Delete→Trash, F2, Enter, Backspace, Esc | ✅ |
| Upload drag-drop multi + per-file progress queue | ✅ XHR progress |
| Download, new file/folder, inline rename prompt | ✅ |
| Copy/cut/paste batch with conflict rename | ✅ backend paste, E2E verified |
| Move to…, zip, unzip, chmod (no setuid) | ✅ rc3 ops kept |
| Trash: move/list/restore/permanent/empty | ✅ new backend, E2E verified |
| Code editor line numbers/syntax/find/Ctrl+S/unsaved warning | ✅ screenshot verified |
| Image preview, properties panel (size/mode/owner/children) | ✅ |
| Empty states, toasts, confirm dialogs, skeletons | ✅ |

Backend safety: all paths through the docroot sandbox; traversal and
symlink escape rejected; Trash cannot trash itself or the root;
restore never overwrites (409); search never follows symlinks and
skips `.lira-trash`. Covered by rc7_files_test.go.

## All other menus
Dashboard (105 tiles, 7/line), Websites, Databases, Email, DNS,
Docker Stacks, WordPress, Applications, Marketplace, FTP, Backups,
Cache, Cron, Servers, Service Monitor, Monitoring, Security,
Customers, Resellers, Billing, Support, Plugins, AI, Settings —
opened light + dark, no dead buttons found; frontend API paths all
resolve to registered routes (backup schedule/destination aliases
registered in a loop, verified). Design system deep pass: loading
skeletons, modal/toast animation, consistent cards/tables/forms,
light/day default, dark only on user select, real stock icons.

## Bugs fixed in rc7
See BUGFIX-rc7.md: acceptance DNS 409; phpMyAdmin/Webmail 502
php-fpm socket; permanent delete → Trash; search/trash response
shapes unwrapped correctly in the client (found by E2E).

## Known limits
Demo-seed mode has no provisioner, so File Manager shows its honest
"needs the real server install" error there. Upload is single-request
per file with progress (no chunked resume). Editor is a lightweight
syntax colouriser, not full Monaco. Real-VPS proof is the parent's
root-SSH install + live verification.
