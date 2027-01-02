# Status

## 2027-01-02: amendment A9, an empty index and a most for each uploader (proposed)

- **An app needs both.**
- **Landed:** `Empty`, `UploadedBy`, `UploaderConfig`, `ErrUploaderPending`, and
  two settings in `filesschema`, 0 by default. The tests put 40 files at once for
  one uploader, and look at what each way out of the pending ones gives back.
- **Decided for you:** the details in A9, each with why.
- **Next:** the release of the root module, then `filesschema`.
- **Waiting on you:** A9, before the release.

## 2027-01-02: uploads at once got past max_pending_files

- **The fault:** uploads at the same moment didn't count each other against
  `max_pending_files`. Found while a most for each uploader was written
  beside it.
- **How it got in:** the number came from bbolt's `Stats`, which reads the pages
  on disk. Uploads at once share one transaction (`Batch`, ADR 0002), and what the
  earlier ones of it wrote isn't on disk yet. The bytes were counted with a
  cursor, which sees them, two lines below.
- **Why nothing caught it:** the test of the caps put its files one by one, each
  in a transaction of its own. `max_pending_bytes` still held, so the growth had
  a bound.
- **Now:** one cursor counts both, and `TestPendingCapsOfUploadsAtOnce` puts 40 at
  once. `Stats` is used nowhere else in the package.

## 2026-12-27: an SVG that a page shows as a picture

- **Landed:** a check in Chromium, `TestSVGInAnImg`. An app that takes SVG by name
  (`Accept("image/svg+xml")`) and leaves it out of `Inline` can show it in an `<img>`: it is
  drawn, and its scripts don't run. Opened by its address it is a download, as
  `TestActiveContentNeverRuns` has said since v0.1.0.
- No change to the exported API, and nothing to release.

## 2026-12-22: no Arabic written in the repository

- **Asked by you:** no Arabic letter in the code, and the English written
  beside one goes with it (2026-12-22).
- **Landed:** five lines in five tests, two of them in spikes. A file's name
  in another script is `\u00e9` and its like where only the bytes matter. Where
  Chrome shows it, it is made of letters from Unicode's Arabic block, so a
  name written right to left is still downloaded.
- **How it got in:** each test that needed text in another script wrote some
  by hand, and nothing looked for it. neozp's `tools/agents/check` has that
  check now.
- No change to the exported API.

## 2026-11-24

- epistemer created the repository and delegated ownership until
  `v1.0.0` on the terms of the other neozp packages
  ([ownership.md](ownership.md)).
- The README, roadmap and this log were written. Nothing else is planned
  until its turn under neozp decision D5.

## 2026-12-01: spikes S1–S4 (M0.3)

- **Ran** the brief's four spikes in `spikes/` (README there), each recorded as
  an ADR: [0001](adr/0001-s3-client.md) the S3 client, [0002](adr/0002-index-and-sweeper.md)
  the index and the sweeper, [0003](adr/0003-serving-and-fetch.md) serving and
  fetching, [0004](adr/0004-ui-adapter.md) the ui adapter.
- **Found:** the SDK stays Q3's answer and `gocloud.dev/blob` is out (it always
  sends trailing checksums; four times the memory); D15 holds at every kill point
  within a bound the guide must state; `Batch` is ten times faster under concurrent
  writes; the serving headers hold in Chromium; ui already answers 413.
- **Changed no Q's default.** Proposed for epistemer, not applied: Q6 (a small
  `files/fetch` helper, or the same code as a guide recipe).
- **Not done:** S3's Confab-on-files run and S4's files-backed browser run (they
  need the library); Firefox; a second real S3 provider (MinIO's images can't be
  pulled; Garage and SeaweedFS timed out).
- **Waiting on you:** the Decision "files: answer the brief's open questions".
- **Next:** M0.4, `docs/interface.md`, for epistemer to lock after the answers.

## 2026-12-01

- Wrote [brief.md](brief.md) (M0.1): the record of needs (Confab's
  `files.go` and its four store-then-save sequences, ui's uploads), the idea, decisions D1–D17, a sketch of the model, the
  pending/claim/sweep design, serving, configuration, tests, out-of-scope,
  twelve open questions (§11) with defaults, and four spikes (§12).
- Decided for epistemer (Claude, overturnable before the lock): D3 keys,
  D6 index in its own bbolt file, D9 serving defaults, D10 stream-read size
  limit, D11–D16.
- Next: M0.2, a review of the brief by the other model family; then
  epistemer's answers to §11 (a Decision on the neozp project, Ready).
- Waiting on you: the open questions in §11. Each has a default, which an
  unanswered one takes.

- M0.2 done: [review 0001](reviews/0001-brief.md), Gemini 4 Carbon (High),
  eight findings (two critical). The brief is revised: the index record is
  written before the blob; the sweeper asks `InUse` twice, with a grace, and
  swaps state by compare-and-swap; `InUse` is required; `Release` asks
  `InUse`; a scope on `Put`; `OpenRange`, a SHA-256 and a strong `ETag`;
  PDF as an attachment and `no-cache`; a 15-minute TTL with caps;
  `Rebuild`; a content sniffer; name cutting on rune boundaries; the
  fetcher rules. Q4, Q7, Q10 and Q12 changed their defaults, and Q13 (scope)
  was added.
- Next: epistemer's answers to §11 (the Decision on the neozp project,
  Ready), then M0.3's spikes.
- Waiting on you: §11, Q1–Q13, each with a default.

## 2026-12-01: a note from Confab's S3 backend

- Added [notes/0001-confab-s3-backend.md](notes/0001-confab-s3-backend.md):
  what Confab's hand-written S3 client and photo seam
  ([example#17](https://github.com/epistemer/example/pull/17), F62, F63)
  teach the brief: the record names its store, buffering is the first thing
  to go (ranges, multipart), a cap is the package's, run a real S3 in CI, a
  store per kind of file. The brief isn't changed; the note feeds its spikes.

## 2026-12-02: the answers, the revised brief, the interface draft

- **Asked by you:** Q1–Q13, answered on 2026-12-02: every default taken
  (neozp D13).
- **Landed:** `docs/brief.md` marks the decisions and questions answered (§14
  says what changed: nothing but status; Q6's `files/fetch` proposal was not
  taken), and `docs/interface.md` is drafted for your lock (M0.4a). The
  roadmap has the build plan (M1–M6, v0.1.0).
- **Decided for you (Claude), in the draft, overturnable at the lock:** the
  eight points of interface §11: `Claim` and `Release` take a slice and
  options (so a scope can be required); `New` takes the store, the bbolt index,
  a config getter and a required `InUse`; NFC through `golang.org/x/text`; a
  `Recorder` and `Event`; `Compact`; a per-`Put` `MaxSize` can only lower the
  limit; `ServeScope`; the sweeper's own loop with no jobs import.
- **Next:** M0.4, your lock of `docs/interface.md`; then M1. ui's `StoredOf` is
  an amendment asked of ui.
- **Waiting on you:** the lock (a Decision on the board, "files: lock
  interface.md"), with §11's eight points; answer none and they take their
  defaults.

## 2026-12-11: amendment A1, private files, and the lock

- **Why:** an app may keep private documents that only their uploader and
  named roles may open, through expiring addresses, with each staff opening
  recorded. neozp D18 locks this interface once it covers that.
- **Landed:** amendment A1 in [interface.md](interface.md) §6.1 and §12:
  private files (`Private`, `Public`, `WithPrivateDefault`), and `Link` and
  `ServeLink`: a signed link bound to who opens it, expiring after
  `link_ttl` (5 minutes, at most an hour). `Serve` refuses private files.
  Three settings and three errors. Status is now **locked** (D18); §11's
  eight points took their defaults.
- **Decided for you (Claude), additive under neozp D19, overturnable:** A1's
  six points (§12): links through the app, not the bucket; a required
  subject kept out of the token; the record of an opening is the app's, in
  its own transaction; a link good for every range until it expires;
  private fails closed; one error for every bad link.
- **Reviewed** by a second Claude session (the other family's CLI isn't
  reachable from here): twelve findings, all handled before the lock.
- **Next:** M1, the core model and `files/local`.

## 2026-12-11: M1, the core model and the local store

- **Landed:** the module (`go 1.26.0`), `File` and its getters, `ValidKey`,
  key generation, name cleaning (UTF-8, last path element, NFC, no control,
  bidi or zero-width characters, cut at 255 bytes on a rune boundary with the
  extension kept), the `Store` interface with `Meta.Private`, every error of
  §9, `files/local` over `os.OpenRoot` (sharded, temp file, `fsync`, rename,
  `fsync` of the shard directories, stale temps removed), and `filestest`'s
  memory store, clock and `TestStore` conformance suite. CI on Go 1.26 and
  1.27, Linux, macOS and Windows, with staticcheck.
- **Decided for you (Claude), additive, overturnable:** amendment A2, the
  few names M1 needed beside the drafted ones (interface.md §12).
- **Next:** M2, the index, `Put`, `Claim`, `Release` and the sweeper.


## 2026-12-11: M2, the index, Put, Claim, Release and the sweeper

- **Landed:** the bbolt index of protobuf records (unknown fields kept for
  later versions; a record that doesn't decode is set aside in its own
  bucket and logged, never fatal), `Put` and `PutHeader` (the type sniffed
  from the content, never the name; `image/*` never lets SVG through; the
  intent record committed before the blob is written, so a crash leaves
  nothing the sweeper can't find), `Open`, `Stat`, `Claim`, `Release`, the
  two caps on pending files, the sweeper (`Sweep` and `Run`: `InUse` asked
  twice, `release_grace` apart, with a compare-and-swap between), `Reconcile`,
  `Rebuild` (an unflagged blob comes back private, A1), `Compact`, the
  `Recorder`, and `filestest.New` with `AssertSettled`, `AssertNoOrphans` and
  `AssertStored`.
- **Tested:** the spikes' kill points and interleavings: a record that never
  commits is swept, a forgotten `Claim` is rescued, a record that commits
  between the sweeper's two questions keeps its file, and 300 `Put`s racing
  `Claim` and the sweeper under `-race` leave no kept record without its blob
  and no blob without a record.
- **Decided for you (Claude), additive, overturnable:** amendment A3
  (interface.md §12): `Sweep`, `Each` and `Entry`, `State.String`,
  `Compact`'s destination argument, and `filestest`'s helpers.
- **Reviewed** by a second Claude session: three races that could lose a
  file (a `Release` racing a new `Claim`, a rescue racing a delete, an upload
  outlasting `pending_ttl`) and an uncounted byte cap. All fixed with a test
  each; A3 records where that changed the draft (`Release` now queues).
- **Next:** M3, `Serve` and A1's `Link` and `ServeLink`.

## 2026-12-11: M3, Serve and private files' links

- **Landed:** `Serve` with §6's headers (`attachment` unless the route lists
  the type inline, never SVG, HTML or PDF by default; `nosniff`; the sandbox
  CSP; PDF's own headers when a route lists it), conditional requests and
  `HEAD` answered from the index, one range sent to the store as exactly that
  range; and A1's `Link` and `ServeLink`: the 87-character token, the MAC
  over the subject, both secrets read at every call, `private, no-store` and
  `no-referrer` on the link's answer. `Serve` refuses a private file.
- **Tested:** every header per type; names in Arabic, with quotes and with
  `%`; `304`, `206`, `416` and what reached the store for each; a forged,
  altered, expired, other-subject, other-scope, short, padded and released
  link are all `ErrLink`; a rotated secret still opens an old link and a
  dropped one doesn't. The Chromium checks (HTML and SVG never run a script,
  PDF downloads unless listed, names arrive intact, a link to a private PDF
  opens in the viewer) run in CI; Chrome isn't installable where this was
  built, so their first run is CI's.
- **Decided for you (Claude), additive, overturnable:** amendment A4
  (interface.md §12).
- **Reviewed** by a second Claude session, with the M2 fixes: the token,
  MAC, expiry and secret handling checked out; it found that a missing blob
  left the sandbox CSP on the route's error page, that a private file in
  another scope answered `ErrScope`, two range edge cases, a sub-second
  `ValidFor` that expired at once, and `Inline` missing types with a
  charset. All fixed, with tests.
- **Next:** M4, `files/s3` and `files/wire`.

## 2026-12-11: M4, the S3 store and files/wire

- **Landed:** `files/s3`, a module of its own over the AWS SDK for Go v2:
  one `PutObject` for a file that fits in a 5 MiB part, otherwise a multipart
  upload sent part after part and aborted if anything fails; the name, the
  private flag and the type in the object's metadata; one exact ranged `GET`
  per `OpenRange`; checksums only when required (ADR 0001). `files/wire`
  builds the store from `files.backend`, with no fallback.
- **Tested:** the conformance suite plus the S3 cases (a 255-byte Arabic name
  with quotes and `%`, one `GET` per range, an 11 MiB multipart round trip, a
  reader failing mid-stream leaving no object and no unfinished upload, a bad
  credential failing at first use without the secret in the error, a shared
  bucket's other objects skipped by `List`) against an in-process fake S3;
  CI runs the same tests against versitygw v1.12.0.
- **Decided for you (Claude), additive, overturnable:** amendment A5
  (interface.md §12): `files/wire` became a module of its own, since §1 had it
  in the root while it imports the SDK; the upload is written here because the
  SDK's upload manager is deprecated; with no keys set the SDK's default
  credential chain is used.
- **Reviewed** by a second Claude session: it found that an empty object
  couldn't be read whole (which would stop `Rebuild`), that a commit whose
  answer was lost could leave an object behind, that an error arriving with
  a part's last bytes was dropped, that exactly 5 MiB took three requests,
  and that CI hid versitygw's log on failure. All fixed, with tests; the
  rest went into A5 and the guide's list.
- **Next:** M5, `filesschema`, the `files` skill, the guide and the
  CHANGELOG.

## 2026-12-11: M5, filesschema, the guide, the skill and the CHANGELOG

- **Landed:** `files/filesschema`, a module of its own, whose group a toy
  app's generated settings check against `files.Config`, `local.Config` and
  the S3 and wire getters, with §7's defaults and ranges; `docs/guide.md`
  (wiring, the `InUse` rule, the commit bound, private links, S3, tests, the
  fetcher rules); `skills/files/SKILL.md`; `CHANGELOG.md`; the README.
- **Decided for you (Claude), additive, overturnable:** amendment A6: the S3
  bucket and region are checked by `s3.New` rather than marked required in
  cfgx, so an app on local disk needn't set them.
- **Not done:** the roadmap asks for a cross-model review of the code;
  Gemini's CLI is out of quota until about 2026-12-13 and isn't reachable from
  the cloud, so it waits for the reminder of 2026-12-14. Each milestone had a
  same-family review.
- **Next:** M6 (ui's `StoredOf`, Confab's move) and the tags.


## 2026-12-14: fixes from the cross-model review

- **Fixed** the minor findings of the 2026-12-14 Gemini review (CHANGELOG
  v0.1.1): `s3.WithLogger(nil)`, abort before undo after a failed complete,
  the `OpenRange` overflow, `List` stopping past the key range, the
  `filesschema` TTL Go names, and the strict CSP on `?download`. Each has a
  test that failed before the fix, except a cancelled `OpenRange`: it already
  returns the context's error against gofakes3, and the new test keeps it so.
- **Not yet reviewed** by a second model.
- **Open:** `wire/go.mod` still requires `s3` at v0.0.0 through a replace. It
  needs `s3/v0.1.0` tagged first, then a commit requiring it, then
  `wire/v0.1.0`.

## 2026-12-16: project skills for Claude and Gemini (docs and CI only)

- **Asked by you:** "Add skills to the repos" (2026-12-16): the neozp skills
  lived only in `~/.claude/skills` on one computer, so cloud sessions and agy
  never loaded them.
- **Landed:** `.claude/skills/files/SKILL.md`, brought up to this repository's
  current release, plus neozp's design rules (`.claude/skills/neozp/`,
  vendored from epistemer/neozp); identical copies in `.agents/skills/` for
  agy; `AGENTS.md` with a Skills section, which `CLAUDE.md` and
  `GEMINI.md` import; a `Skills` CI job running neozp's `tools/agents/check`
  (copies identical, the skill changed with the API, release tags listed).
- **Next:** update the skill in the same pull request as any public API
  change.

## 2026-12-16: declared scope kinds (amendment A7)

- **Changed** a file's scope from an opaque string to a declared kind and an
  id (`DeclareScopeKind(...).Of(id)`), so a misspelled kind fails to build
  instead of quietly matching nothing. Breaking: v0.2.0.
- **Decided for epistemer (Claude), on his standing rule:** A7's defaults (the
  name rule, storage unchanged, the id stays a string, no `UnmarshalText`, the
  zero `Scope` is no scope).
- **Tested:** declaring, the panics, lookup, the sorted list, JSON, an id with
  `:`, and unscoped files against `RequireScope`; the existing scope tests
  now use declared kinds. gofmt, vet, staticcheck and `go test -race` pass.
- **Waiting on:** a cross-model review, then the `v0.2.0` tag.

## 2026-12-22: the review of declared scope kinds (amendment A8)

- **Reviewed** by Gemini Neon (High), the cross-model review A7 waited for.
  Its findings on scopes that widen by mistake, on stored scopes and on the
  missing tests are fixed; each fix has a test that failed before it. The fixes are
  Claude's, so they need a Gemini look before the merge.
- **Changed:** `Of` refuses an empty id and the zero kind; `All()` is the kind
  as a whole; a `Scope` keeps its stored text exactly; `Put` refuses a scope
  whose kind isn't declared; `ErrBadScope`. The kinds are behind a read-write
  lock.
- **Decided for epistemer (Claude), on his standing rule:** A8, above all that
  an empty id is refused with an error at the call, not a panic.
- **Not taken:** making the zero `Scope` match nothing in `RequireScope`. A7
  settled that it means "unscoped"; the interface now warns of unset variables.
- **Waiting on:** the Gemini look, then the `v0.2.0` tag.

- **Second look** by Neon at those fixes, the same day: `Of` and `All` took a
  kind read from an older file that nobody declares, so such a scope could
  match files though `Put` refused it; a refused scope's `Kind()` and `ID()`
  read like the kind as a whole; the early refusals were tested with a missing
  file in `Stat` only; and A8 said the zero `Scope` can't come from a mistake,
  though an unset variable is one. All four are fixed.
- **Skill** updated for `v0.2.0` after its pull request (#16) merged: declared
  scope kinds in place of the app's own scope constants.

### Postmortem

1. **An empty id shared files between callers.** *How it got in:* A7 replaced
   strings with a kind and an id, and gave the kind-wide scope the empty id
   because that kept v0.1's stored text. The one value that means "nobody
   supplied an id" became a valid, matchable scope. *Why nothing caught it:*
   the test asserted the behaviour (`catalog.Of("")` is `"catalog"`), so it
   read as intended; no test asked what an id that is missing at run time
   does. *What catches it now:* `TestRefusedScopes` makes every call that
   takes a scope with each mistaken scope, on unscoped, scoped and kind-wide
   files.
2. **An unknown kind became "no scope".** *How it got in:* the zero kind's
   `Of` returned the zero `Scope` as a harmless default, but the zero `Scope`
   has a meaning of its own: store unscoped, match unscoped. *Why nothing
   caught it:* again a test asserted it, and `LookupScopeKind`'s `false` was
   only tested on its own, never followed into a call. *What catches it now:*
   the same test, with a looked-up kind that isn't declared.
3. **A stored scope didn't survive a read.** *How it got in:* `Scope` kept the
   two halves of the text and joined them again, which loses a trailing `:`,
   while the check compares the stored text. A7 said stored files keep their
   scope and was only true of texts A7 itself writes. *Why nothing caught it:*
   the round-trip test stored its scopes through the new API, so it never saw a
   text only v0.1 could write. *What catches it now:* `TestStoredScopes`
   writes ten such texts into the index by hand.

4. **The first fix missed kinds read from a file.** *How it got in:* the fix
   listed the ways to a bad kind as "zero or unset" and put the check for
   declared kinds in `Put` alone. *Why nothing caught it:* the new tests built
   their mistakes from `LookupScopeKind`, never from `file.Scope.Kind()`.
   *What catches it now:* `TestRefusedScopes` includes both, and makes every
   call on a missing, a private and a badly named key too.
5. **The skill said too little about old scopes.** It said `Put` refuses a
   stored scope whose kind "can't be declared"; it refuses one that *isn't*
   declared, and one with a colon and no id after it. *How it got in:* the text was written from one
   example, an invalid name, not from `storable`. *Why nothing caught it:* no
   check compares a skill's sentences with the code; the cross-model look did.
   Its examples also dropped errors, which an agent would copy. They check them
   now.

The pattern in the first four: the tests covered the values the new API makes on
purpose, not the ones a mistake or an older release makes.
