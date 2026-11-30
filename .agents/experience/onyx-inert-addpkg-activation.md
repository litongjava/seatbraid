---
name: Onyx inert addpkg activation
description: Onyx parks MsgAddPackage as inert until the gpao approver enables it, so submit and activation heights differ.
metadata:
  type: project
---

## Symptom

`gnokey maketx addpkg` returns a committed tx and payload, but `vm/qfile` and
the realm render stay unavailable. A dependent package deployed immediately
after the first one would also park.

## Cause

Onyx runs with `code_submission_policy = "inert"`. `MsgAddPackage` stores the
payload in the parked key space without typechecking or activation; the gpao
approver later sends `MsgEnablePackage`. The submit height in
`vm/qpkgmeta_json.height` is therefore not the activation height, and the
active store answers only from activation onward.

## Fix

Poll `vm/qpkgmeta_json` (not `vm/qfile`) until `status` is `live`. Once live,
binary-search `vm/qfile` between the submit height and the tip to record the
first active height. Deploy dependents only after the import is live. Record
the two heights separately (`deploy_heights`, `activation_heights`).

## Verification

`p/seatmatch` submitted at 1529731 and activated at 1529740; the realm
submitted at 1529759 and activated at 1529767. At the submit height the
metadata is `inert` with `pending: true`, `vm/qfile` fails, and at the
activation height it is `live` with the original submit height and `vm/qfile`
succeeds.
