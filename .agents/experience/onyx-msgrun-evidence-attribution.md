---
name: Onyx MsgRun evidence must decode to the final exchange
description: A valid signed MsgRun CheckTx rejection proves the policy gate, not the final exchange, unless the decoded script matches the committed forwarder and fixture bytes.
metadata:
  type: project
---

## Symptom

A published `live_guards.msg_run` entry had a genuine signed transaction, a
correct SHA-256, and an authentic CheckTx unauthorized error, but decoding the
bytes showed slug `print-fair-2026` (a rehearsal) while the settlement, receipt,
and committed `Forward` guard used `print-fair-2026b`. The final-exchange
evidence binding failed even though every individual hash and error was valid.

## Cause

The attempt was generated for the rehearsal slug and later attributed to the
final exchange. A hash plus a policy error identifies the transaction, but it
does not bind the uploaded script contents to the committed forwarder's host,
slug, revision, and choices. The two fixtures differ only in the slug literal,
so byte equality with the wrong fixture still looks convincing.

## Fix

Generate `main.gno` with `gno_fixtures.msg_run_source(realm, host,
"print-fair-2026b", 3, "2")`, sign and broadcast that exact source, capture the
raw signed bytes and the CheckTx JSON response, then decode the bytes and
require all of: one MsgRun, the deployer caller, one production `.gno` file,
byte equality with the generated fixture, decoded host/slug/revision/choices
equal to the committed `Forward` arguments, and the response hash equal to
SHA-256 of the raw bytes. Label any rehearsal capture separately with its own
decoded slug.

## Verification

The final capture is 457 bytes with SHA-256 base64
`ms6S1BMFWK+sRQpbFmf5XTuFAOEmzmICv3SqFhJi8Rs=`; its `main.gno` SHA-256 is
`4af69b4dee13631b786b5a59bcd5a69ee8d24fdd4ba04a76d7ff0cb1aa42344e`, equal to
the fixture. The CheckTx response reports `/std.UnauthorizedError`, height 0,
gas 0, and the same hash. The deployer's account sequence (13) and balance were
unchanged after the rejection. The earlier 456-byte rehearsal capture
`tmJYIczOxRB9p/E5XjeXN4L/NNGb6BcH3HxODU65zMA=` decodes to
`print-fair-2026` and is documented as distinct.
