# LiraPanel full offline package — no CDN, no third party (rc17)

the project owner asked (2026-12-16): after login the folder icons come with some
delay — is an external CDN, filler or third party used? He needs the
full package.

## Short answer

No CDN or third party was ever used at runtime. The icons were always
self-hosted PNG files inside the package. The delay was simpler: the
admin dashboard has 105 tiles, and every tile was its own
`/icons/<slug>.png` HTTP request — 105 requests after login, served
with no cache headers and no compression, so the icons popped in one
by one and repeated on every visit.

## What rc17 changed

| Before (rc16) | After (rc17) |
| --- | --- |
| 108 separate icon PNGs, 945,945 bytes total | One sprite atlas: `icons-sprite-v17.webp` 422,122 bytes (PNG fallback 171,028) |
| 105 icon requests after login | 1 icon request, preloaded with the login page — already cached before login finishes |
| No `Cache-Control` on static files | Hashed `/assets/*` + sprite: `public, max-age=31536000, immutable`; `index.html`: `no-cache` |
| No compression | gzip for JS/CSS/HTML/SVG (API server + nginx panel vhost) |
| CSP `img-src 'self' data: https:` | CSP `img-src 'self' data: blob:` — external images are now blocked by the browser |
| CSS named the "Inter" web font (never loaded; system fallback) | System font stack only, nothing to download |
| `loading="lazy"` on tile icons | Sprite background, fixed size, no layout shift |

Icons keep full quality: the atlas cell is 128px and icons display at
most 64px, so they stay sharp on retina screens. Source PNGs remain in
the package under `apps/web/icons-src/`; rebuild the atlas any time
with `python3 scripts/build-icon-sprite.py` (build-time only).

## External-request audit (proof)

Checked in the rc17 source and in the built bundle:

- `index.html` references only `/favicon.svg`, the sprite preload and
  the hashed local JS/CSS. Zero `http://`/`https://` references.
- No `@font-face`, no Google Fonts, no CDN script/style tags anywhere
  in `apps/web/src` or the built CSS/JS. The only URLs in the bundle
  are inert text: example placeholders (`example.com`,
  `panel.example.com`, `YOUR_VPS_IP`), user-configured integration
  endpoints (OpenAI/SSO/S3 fields the admin fills in), XML namespace
  identifiers, and React's error-message link string. None of them is
  fetched by the panel UI.
- The Content-Security-Policy now forbids the browser from loading
  scripts, styles, fonts or images from anywhere except the panel
  itself (`default-src 'self'`), so even a future mistake cannot
  silently pull from a CDN.
- Acceptance test section 16 re-checks this on the live server:
  sprite served + immutable, CSP self-only, index preloads the sprite,
  index contains no external URL, hashed JS immutable + gzip.

## Offline behaviour

With external network blocked, the panel UI, dashboard icons, fonts
and all features load from the package alone. Features that inherently
need the internet (Let's Encrypt issuance, CMS/Docker downloads,
cloud provider APIs, AI assistant with the admin's own key) still need
it, and say so honestly when it is unavailable — but the panel itself
never depends on a third party to render.
