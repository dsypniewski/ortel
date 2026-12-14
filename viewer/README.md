# Viewer

The static viewer: `index.html`, `app.js` and `style.css`, plain JavaScript with no build step, plus the layout
engine in `vendor/`. It reads only `window.ORTEL_DATA` from `data.js` (built by `internal/view`, shape in
`schemas/view.schema.json`), never workspace files. `ortel build-site` writes it as a static site; `ortel serve`
serves it. This README is not part of the site.
