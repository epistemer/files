# ADR 0003: Serving headers hold in Chromium; fetching refuses private addresses in the dialer

| | |
|---|---|
| Status | Accepted by Claude (2026-12-01) |
| Date | 2026-12-01 |
| Roadmap item | M0.3 (spike S3, the parts that need no library) |
| Brief | §6, §10, D8, D9, Q6, Q10, [review 0001](../reviews/0001-brief.md) findings 5 and 8 |

## Context

Spike S3 asks for Confab on files. The library doesn't exist, so
`spikes/s3-serve` checks what §6 and §10 claim without it: a `Serve` header
policy, driven in headless Chrome (the installed `google-chrome`, through
chromedp), and a fetch helper for a user-supplied URL.

## What the spike showed

- **HTML and SVG** are `attachment` by default: Chrome downloads `x.html` and
  `x.svg` and renders nothing. An app that lists them as inline gets the page
  rendered under `Content-Security-Policy: default-src 'none'; style-src
  'unsafe-inline'; sandbox`, and the script inside (`<script>`, `onload`) doesn't
  run (`document.title` and a window flag stay unset).
- **SVG in an `<img>`** (added 2026-12-27, `internal/chrometest`): Chrome draws a stored SVG that
  `Serve` sends as `attachment`, and neither its scripts nor what it links to is asked for.
- **Names:** an Arabic name and a 296-character one arrive as the download's name
  unchanged (`mime.FormatMediaType` writes `filename*=utf-8''…`). A name with a
  double quote becomes `quote_.pdf`: Chrome's own sanitising, and the header
  stays well-formed.
- **PDF:** by default Chrome downloads it (`a.pdf`). Under `Inline("application/pdf")`
  with `default-src 'none'; object-src 'self'`, `Cross-Origin-Resource-Policy:
  same-origin` and `X-Permitted-Cross-Domain-Policies: none`, Chrome opens its
  viewer. Review finding 5 and the brief's Q10 stand: PDF is not in the default
  list, and the opt-in has its own headers.
- **Fetch** (`FetchClient`): the address check runs in the dialer's `Control`,
  after DNS, on every connection. A direct fetch of a loopback address, a
  redirect from one server to an internal one, `::1`, `0.0.0.0`, the metadata
  address `169.254.169.254` and `::ffff:127.0.0.1` (an IPv4-mapped address that
  an app-level allowlist reads as an IPv6 name) are all refused at the dial.
  Decimal and hex forms of 127.0.0.1 don't resolve. DNS rebinding can't pass,
  because the check sees the connected address, not the name. A test with every
  address allowed shows the redirect followed, which is the case an URL-level
  check leaves open.

## Decision

§6's header policy is confirmed with no change. §10's "an app can fetch and
`Put`" becomes a small helper, `files/fetch` (or the guide's recipe if
epistemer prefers to keep the package without it), with exactly `FetchClient`'s
rules: the dialer check, a redirect cap and scheme check, no cookies, no proxy, a
caller-set body cap, and a client timeout. This is a **proposal for Q6**, not a
change of its default (no fetching in v0.1 stands): if v0.1 stays without it, the
guide carries the helper as a recipe and Confab's importer uses it.

## Not done, and why

- **Firefox** isn't installed here; the inline-PDF and sandbox claims are checked
  in Chromium only.
- **Confab on files** (replace `files.go` and the four store-then-save
  sequences, run the forced-commit-failure test and `AssertNoOrphans`) needs the
  library. S2's model checks the semantics those tests exercise; the Confab run
  belongs to the first build milestone, where the sequences are the acceptance
  test.
