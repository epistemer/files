# Roadmap

The design is [brief.md](brief.md). 
Second of the three new packages (neozp decision D5), after message delivery.

## What the brief started from

- Confab's `internal/confab/files.go` (90 lines), and the cleanup every save does when it stores a file and the record then fails to commit.
- ui's uploads (`ui/forms/files`, ui ADR 0012), which carry stored files by key but store nothing.
- zp's file storage, read as a record of needs: local disk and S3, files from a path, bytes, an upload or a URL, and forced downloads for some content types.

## M0: the brief

| ✓ | Item | Done when |
|---|---|---|
| ☑ | M0.1 `docs/brief.md`: what the record of needs teaches, the idea, decisions (each marked epistemer or Claude), the API sketch, open questions with defaults | written (2026-12-01) |
| ☑ | M0.2 A review by the other model family | [review 0001](reviews/0001-brief.md) (Gemini 4 Carbon (High), 8 findings): fixed or answered in the brief (2026-12-01) |
| ☑ | M0.3 Spikes for the risky decisions | S1 to S4 recorded as [ADRs 0001–0004](adr/) (2026-12-01); two parts wait for a library to run against: S3's Confab-on-files run and S4's files-backed 413 in a browser (both become acceptance tests of the first build milestone), and Firefox |
| ☐ | M0.4 `docs/interface.md`, locked by epistemer | locked; build milestones planned here |

Ownership: [ownership.md](ownership.md), delegated by epistemer on
2026-11-24.
