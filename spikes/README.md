# Spikes (M0.3)

Throwaway code for [brief §12](../docs/brief.md). Each directory is its own
module and nothing in the library imports it. Results are in
[docs/adr](../docs/adr).

| Spike | Directory | Run |
|---|---|---|
| S1, S3 clients | `s1-s3` | `docker run -d --rm --name files-spike-s3 -p 127.0.0.1:7070:7070 -v $(mktemp -d):/data -e ROOT_ACCESS_KEY=spikekey -e ROOT_SECRET_KEY=spikesecret versity/versitygw:latest --port :7070 posix /data`, then `S3_ENDPOINT=http://127.0.0.1:7070 go test -v ./...`; `./measure.sh` for binary size and cold build time |
| S2 index and sweeper | `s2-index` | `go test -race ./...`; `go test -run xxx -bench .` (a few minutes: every transaction fsyncs) |
| S3 serving and fetch | `s3-serve` | `go test -v ./...` (needs Chrome; headless, no sandbox) |
| S4 ui | `s4-ui` | `go test ./...` |

MinIO's images could not be pulled on 2026-12-01 (`pull access denied` for
`minio/minio`, `quay.io/minio/minio` unauthorized, ghcr denied), so S1 ran
against versitygw's POSIX gateway, a real S3 implementation, and against
`httptest` servers for what a gateway can't show.
