# ADR 0001: The S3 client is the AWS SDK for Go v2, in a nested module

| | |
|---|---|
| Status | Accepted by Claude (2026-12-01); epistemer may overturn with Q3 |
| Date | 2026-12-01 |
| Roadmap item | M0.3 (spike S1) |
| Brief | §5, §11 Q3, §12 S1, [review 0001](../reviews/0001-brief.md) finding 4 |

## Context

Q3: which S3 client does `files/s3` use? The brief leaned to the SDK in a nested
module. Spike S1 (`spikes/s1-s3`) tested three behind one interface (put, ranged
get, delete, list, metadata): the AWS SDK for Go v2 (`service/s3` and its
upload manager, with and without `RequestChecksumCalculation: WhenRequired`),
`gocloud.dev/blob` over its `s3blob` driver, and a small Signature V4 client of
our own (about 250 lines with multipart, grown from Confab's `s3.go`). The server
was versitygw's POSIX gateway (MinIO's images can't be pulled today; see
[spikes/README.md](../../spikes/README.md)); what a gateway can't show used
`httptest` servers.

## What the spike measured

| | small client | AWS SDK | gocloud.dev/blob |
|---|---|---|---|
| put, ranged get, open-ended range, delete twice, list | pass | pass | pass |
| One `Range` request is | one `GET`, no `HEAD` | one `GET`, no `HEAD` | one `GET`, no `HEAD` |
| 20 ranged reads against a keep-alive server | 1 connection | 1 connection | 1 connection |
| Peak heap, 8 concurrent 20 MiB uploads | 43 MiB | 144 MiB (136 with concurrency 1; 170 with `WhenRequired`) | 543 MiB (342 with concurrency 1) |
| Request checksums over TLS, a small put | payload hash, no trailer | `UNSIGNED-PAYLOAD`, no trailer, either setting | **`aws-chunked` and an `x-amz-trailer: x-amz-checksum-crc32` always, also with `WhenRequired`** |
| A 604-byte Arabic name in object metadata | passes | passes | **`MetadataTooLarge`** (it percent-encodes a value already encoded: double the size of the 2 KiB metadata limit); a 250-byte name passes |
| Stripped binary of a program that puts one object | 6.1 MB, 21 s cold build | 8.5 MB, 33 s | 23.0 MB, 49 s |

`versitygw` answers `Connection: close`, so connection reuse can only be seen
against a server that keeps connections: a provider property the guide should
state.

## Decision

`files/s3` uses the AWS SDK for Go v2 (`service/s3` and `feature/s3/manager`),
in a nested module so apps that don't use S3 don't build it. Settings the
package sets and tests: path-style addressing and a custom endpoint, request and
response checksums `WhenRequired` (the setting that decides whether a strict
provider accepts the put), `PartSize` 5 MiB, the upload manager's concurrency 1
or 2, and a package-wide semaphore on parts in flight (the manager alone buffers
about 17 MiB per upload, not the 5 MiB of a part, so eight uploads cost 136 MiB).
The name goes into object metadata percent-encoded once, after the package's
255-byte cut on a rune boundary.

`gocloud.dev/blob` is rejected: it sends trailing checksums with no setting to
stop them (the failure zp's header workaround exists for), takes four times the
memory of the SDK alone, and adds 15 MB to a binary. The hand-written client
stays the fallback if a provider breaks the SDK, since it passes every check
above in a quarter of the size; but its multipart, retries and credential
chain would be ours to keep, and Confab's I4 showed how much of S3 hides behind
three calls.

## Not done

A second real provider: Garage's and SeaweedFS's images timed out. The guide
should carry the provider matrix only after someone runs one. Direct
`PutObject` of the SDK with the default checksum setting over TLS wasn't
exercised (only the upload manager's path was), so `WhenRequired` is set
regardless.

## Consequences

Brief §5 and Q3 stand (the SDK, nested module); §5 gains the settings above.
`Store.Put` takes `Meta.Size` (review finding 4): the manager doesn't need it,
a future small client would. The conformance suite adds two checks: a name of
255 bytes round-trips through metadata, and a ranged read is one `GET`.
