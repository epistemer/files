# ADR 0004: `StoredOf` is twenty lines, and ui already answers 413

| | |
|---|---|
| Status | Accepted by Claude (2026-12-01) |
| Date | 2026-12-01 |
| Roadmap item | M0.3 (spike S4, the parts that need no library) |
| Brief | §9, D10, Q11 |

## Context

Spike S4 asks for the `StoredOf` adapter on a talk form, and a 413 on a body
past `//h:body`, in the browser.

## What the spike showed

- `spikes/s4-ui` writes `StoredOf(File, Link) files.Stored` against ui v0.9.0's
  `forms/files.Stored{Key, Name, Href, Image}`: the key, the name, the link to the
  app's `Serve` route, and `Image` true for a raster image only (SVG false, a
  parameterised type read through `mime.ParseMediaType`). Five cases pass. It
  needs nothing from ui that isn't there.
- **413 is already handled.** ui's `upload.js` shows `bodyTooLarge` when an htmx
  request answers 413 and clears it on the next change (ui v0.4.0's changelog), and ui's own toyshop test
  posts a body past a `http.MaxBytesHandler` and expects 413. handlers
  carries a route's own limit as `//h:body` (A5, `Route.MaxBody`) and the
  generated registration applies it. What files adds is the cap of D10 on a
  stream-read size, which answers with a public error, not a second limit.

## Decision

No change to §9. The adapter ships in `files` as `StoredOf`, in a nested module
only if importing ui into the root would make files depend on ui (it must not:
D11's interface keeps the dependency pointing from ui to files; the adapter then
lives in ui as `ui/forms/files.StoredOf(files.File)` against files' getter
interface, which is what Q11 proposes).

## Not done

The 413 end to end **through a files-backed talk form** in a browser: it needs the
library. It is an acceptance test of the first build milestone together with
ADR 0003's Confab run.
