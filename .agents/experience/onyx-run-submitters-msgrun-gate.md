---
name: Onyx run_submitters MsgRun gate
description: Onyx restricts MsgRun to the vm run_submitters allowlist, so a public deployer cannot commit a MsgRun guard fixture.
metadata:
  type: project
---

## Symptom

`gnokey maketx run ... -simulate skip -broadcast=true` is rejected with
`g1... is not authorized to send MsgRun; see the vm run_submitters param`.
The rejection occurs at CheckTx, so there is no committed height or tx result
for the attempt.

## Cause

Onyx's current `vm` params keep `run_submitters` to the single chain operations
address (`g1aeddlftlfk27ret5rf750d7w5dume3kcsm8r8m`). The gate is enforced in
the application ante for every MsgRun, independently of the code submission
policy.

## Fix

Do not plan a public MsgRun guard on Onyx. Keep the forwarder guard (a MsgCall
that panics in `Rank`) and the native filetests as the origin-call evidence,
and document the signed MsgRun attempt plus its CheckTx rejection. If a chain
operator extends `run_submitters`, the same fixture can be submitted unchanged.

## Verification

`vm/qrender` of `gno.land/r/sys/params` showed one address in
`run_submitters`. A signed fixture was rejected at CheckTx with the
unauthorized error; the account sequence and balance were unchanged, so the
auth ante passed and no fee or delivery occurred. Round 11 captured the
final-exchange attempt: 457 bytes, SHA-256 base64
`ms6S1BMFWK+sRQpbFmf5XTuFAOEmzmICv3SqFhJi8Rs=`, decoded slug
`print-fair-2026b`, revision 3, choices `2`, byte-identical to
`gno_fixtures.msg_run_source`, CheckTx height 0. The earlier 456-byte capture
hash `tmJYIczOxRB9p/E5XjeXN4L/NNGb6BcH3HxODU65zMA=` decoded to the rehearsal
slug `print-fair-2026` and is not final-exchange evidence.
