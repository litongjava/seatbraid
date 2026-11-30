---
name: Historical replay height and null transaction code
description: verify/export must replay an explicit recorded height, and a null tx code must not confirm an unknown delivery.
metadata:
  type: project
---

## Symptom

`seatbraid verify` and `export` always read the node's latest height, so a
published receipt could not be reproduced after the chain advanced. A tx result
of `{"code":null}` was accepted as an explicit outcome and returned code 0, so
`settle` could print `confirmed in block` for an unknown delivery.

## Cause

Both commands called `latestHeight()` unconditionally, and
`hasDeliveryOutcome` counted any `code`/`Code` key even when its value was JSON
null.

## Fix

`verify` and `export` accept `--height H`. Positive `H` is validated before any
RPC call, `/status` still binds the configured chain ID, `H` may not exceed the
committed tip, and every `Header`/`SeatRow` query uses exactly `H`. Export
reports the height on stderr. `hasDeliveryOutcome` now requires `Error`,
`Events`, or `Log`, or a non-null numeric `code`; a non-null `Error` still
overrides a zero code as a rejection.

## Verification

`cmd/seatbraid` unit tests replay at 150 with tip 151 for `verify` and `export`,
reject `--height 0`, `-1`, and `abc`, and show `settle` reports an unknown
outcome for `{"code":null}` with no `confirmed in block`. Go tests, vet, build,
and `gno test -root-dir /home/dev/.gno/gno-src-v1.8.0 ./...` pass.
