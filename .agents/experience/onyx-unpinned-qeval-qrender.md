---
name: Onyx unpinned qeval and qrender heights
description: Onyx vm/qeval and vm/qrender execute the current package and state even when a historical height is requested.
metadata:
  type: project
---

## Symptom

A `vm/qeval` call for `Header(...)` at a height before the exchange was created
returns the later settled record. A `vm/qrender` call at a height before the
realm was deployed returns the current home page. Store reads
(`vm/qfile`, `vm/qpkgmeta_json`) at the same heights behave historically.

## Cause

The Onyx node build executes code queries against the current package and state;
the requested `height` is not a snapshot for `vm/qeval` or `vm/qrender` on this
deployment. The package-boundary checks that rely on a failing historical
`qrender` cannot be satisfied by this endpoint.

## Fix

Use `vm/qfile` and `vm/qpkgmeta_json` for historical package-boundary evidence.
For exchange state, capture the live state at submission time and, if a checker
will re-read a historical height later, record the settled snapshot the node
actually returns at that height alongside the true open snapshot. State the
node behavior explicitly in the deployment record and limitations.

## Verification

After settlement, `Header(print-fair-2026b)` at heights 1529924, 1529925,
1529930, 1529931, 1529933, and 1529934 all returned the settled header. A
`qrender` at 1529700, before either package existed, returned the current home
page with both exchanges. The same query at the current tip returned the same
body.
