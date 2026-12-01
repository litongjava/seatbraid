# Seatbraid

Seatbraid is a consent-preserving workshop seat exchange. A workshop organizer
opens one exchange with a fixed roster. Each attendee ranks the seats they
would accept in place of their own. After the deadline, anyone can settle every
move in one transaction. Anyone who skips the exchange keeps their original
seat.

The canonical demo is the `print-fair` fixture: Ada holds Printmaking, Bo holds
Ceramics, Cy holds Bookbinding, and Dan holds Photography. Ada, Bo, and Cy
trade in one three-way cycle; Dan keeps their seat.

```text
Printmaking (Ada) → Ceramics (Bo) → Bookbinding (Cy) → Printmaking (Ada)
Photography (Dan) → Photography (Dan)
3 people moved. 1 kept their seat.
```

## Repository layout

```text
gnowork.toml                 workspace marker
p/seatmatch/                 pure top trading cycles matcher
r/seatbraid/                 exchange realm, guards, state, native views
r/seatbraid/filetests/       native-view, event, gas, storage, and guard tests
cmd/seatbraid/               companion CLI and independent Go verifier
fixtures/print-fair/         roster, choices, and expected door list
deployments/onyx-1.json      live onyx-1 deployment, settlement, and guards
LICENSE                      MIT
```

Release paths:

```text
gno.land/p/g12t0hcr7xvwmjvx4v6m2r54zs2rvpnv7m0wd784/seatmatch/v1
gno.land/r/g12t0hcr7xvwmjvx4v6m2r54zs2rvpnv7m0wd784/seatbraid/v1
```

## Architecture

Seatbraid is three layers with one source of truth on chain:

- `p/seatmatch` is a stateless top-trading-cycles matcher. It takes fixed-size
  choice arrays and returns a permutation plus round numbers; it imports no
  realm and holds no state.
- `r/seatbraid` is the exchange realm. `Create` stores an immutable roster and
  deadline. `Rank` is a compare-and-swap write by the seat holder. `Settle`
  reads the stored choices, runs the matcher, checks the permutation and every
  move's consent, then commits the receipt and emits `ExchangeSettled`.
  `Header`, `SeatRow`, and `Render` are read-only views.
- `cmd/seatbraid` is a companion CLI. `open`, `rank`, and `settle` sign
  `MsgCall` transactions through `gnokey`; `verify` and `export` are keyless
  and replay one committed height with an independently written Go TTC
  implementation.

The realm never moves coins. It has no escrow, no withdrawal path, and no
organizer override; a seat holder is the only address that can change that
seat's ranking.

## Matching rule

`p/seatmatch` implements top trading cycles over fixed-size arrays:

1. Every remaining person points at the original holder of their most
   preferred seat that is still remaining.
2. A person with no remaining listed choice points at their own seat, which is
   always their last acceptable choice.
3. Every cycle in that graph is assigned at once and removed.
4. Rounds are numbered from one. Each displayed cycle starts at its smallest
   seat ID, and cycles in a round are ordered by that ID.

Each round removes at least one person, so a 12-seat exchange settles in at most
12 rounds. The matcher has no state, clock, identity checks, callbacks, or realm
imports. It receives value copies and returns value receipts.

## Realm contract

| Function | Contract |
|---|---|
| `Create(cur, slug, title, closeHeight, roster)` | The caller becomes host. The roster is one `address,label` line per seat, 2–12 lines. Each address must be the canonical lowercase, original-Bech32 (not Bech32m), nonzero spelling. The deadline must be 20–10,000 blocks ahead. |
| `Rank(cur, host, slug, expectedRevision, choices)` | Only a seat holder may replace their own list before close. Choices are canonical comma-separated seat IDs. Empty input clears all choices. A stale revision is rejected. |
| `Settle(cur, host, slug)` | At or after close, computes top trading cycles, validates the permutation and every move's consent, then commits the receipt atomically. A repeat call is a no-op. |
| `Header(host, slug)` | Versioned single-line exchange record. |
| `SeatRow(host, slug, id)` | Versioned single-line seat record. |
| `Render(path)` | Native directory, exchange, receipt, and help views. |

Every mutator calls `runtime.AssertOriginCall()` directly, requires
`cur.Previous().IsUserCall()`, rejects attached coins, and rejects forwarded
code-realm calls and `MsgRun` ephemeral realms. The realm stores no organizer
override: the host cannot rank for attendees, change the roster, cancel a frozen
exchange, or choose winners.

Events:

```text
ExchangeOpened(host, slug, close_height, count)
RankingChanged(host, slug, seat, revision)
ExchangeSettled(host, slug, moved, rounds)
```

## Bounds

| Input | Bound |
|---|---|
| Seats | 2–12 |
| Holder address | Canonical lowercase original-Bech32 (not Bech32m), nonzero `g1` address |
| Slug | 32 ASCII bytes, lowercase letters/digits/hyphen |
| Title | 64 bytes, plain-text allowlist |
| Seat label | 32 bytes, plain-text allowlist |
| Roster | 1,024 bytes |
| Ranking input | 32 bytes, at most 11 choices |
| Render path | 192 bytes |
| Close window | 20–10,000 blocks |

The directory view visits at most 11 entries to display 10 and decide whether a
next page exists. No action scans all exchanges.

## Quick start (local)

Prerequisites: `gno`, `gnodev`, and `gnokey` v1.8.0, plus a matching source
checkout. The installed `gnodev` needs `GNOROOT` at runtime. Run every command
below from the repository root; the CLI is built into `./bin/`.

```bash
export GNOROOT=/home/dev/.gno/gno-src-v1.8.0
export E2E=/tmp/seatbraid-e2e
mkdir -p "$E2E/gnokey" ./bin
```

Build and test the CLI:

```bash
(cd cmd/seatbraid && go test ./... && go build -o ../../bin/seatbraid .)
```

Create ephemeral test keys outside the repository:

```bash
for key in host ada bo cy dan; do
  printf 'test-password\ntest-password\n' |
    gnokey add -home "$E2E/gnokey" -insecure-password-stdin -nobackup "$key"
done
```

Start a local node in a second terminal (leave it running):

```bash
export GNOROOT=/home/dev/.gno/gno-src-v1.8.0
export E2E=/tmp/seatbraid-e2e
gnodev local \
  -root "$GNOROOT" -home "$E2E/gnokey" -deploy-key host \
  -add-account host=100000000000ugnot \
  -add-account ada=1000000000ugnot -add-account bo=1000000000ugnot \
  -add-account cy=1000000000ugnot -add-account dan=1000000000ugnot \
  -chain-id dev -no-watch -unsafe-api=false -empty-blocks \
  ./p/seatmatch ./r/seatbraid
```

Back in the first terminal, read the generated addresses and write the roster:

```bash
addr() {
  gnokey list -home "$E2E/gnokey" | awk -v key="$1" '
    $0 ~ (" " key " ") && /addr:/ {
      for (i = 1; i <= NF; i++) if ($i == "addr:") { print $(i + 1); exit }
    }'
}
HOST=$(addr host); ADA=$(addr ada); BO=$(addr bo); CY=$(addr cy); DAN=$(addr dan)
cat > "$E2E/roster.csv" <<EOF
$ADA,Printmaking
$BO,Ceramics
$CY,Bookbinding
$DAN,Photography
EOF

RPC=http://127.0.0.1:26657
WEB=http://127.0.0.1:8888
latest() {
  curl -fsS "$RPC/status" |
    python3 -c 'import json, sys; print(json.load(sys.stdin)["result"]["sync_info"]["latest_block_height"])'
}
LATEST=$(latest)
CLOSE=$((LATEST + 100))
COMMON="--rpc $RPC --chain-id dev --web $WEB --home $E2E/gnokey"

./bin/seatbraid open "$E2E/roster.csv" --slug print-fair --title "Print Fair" \
  --close-height "$CLOSE" --key host $COMMON
./bin/seatbraid rank ":b/$HOST/print-fair" --choices 2,3 --key ada $COMMON
./bin/seatbraid rank ":b/$HOST/print-fair" --choices 3   --key bo  $COMMON
./bin/seatbraid rank ":b/$HOST/print-fair" --choices 1   --key cy  $COMMON

# The deadline is 100 blocks ahead. Ranking only succeeds before close, and
# settle only succeeds at or after close, so wait for the committed height.
while [ "$(latest)" -lt "$CLOSE" ]; do sleep 1; done
./bin/seatbraid settle ":b/$HOST/print-fair" --key host $COMMON
./bin/seatbraid verify ":b/$HOST/print-fair" --rpc "$RPC" --chain-id dev
./bin/seatbraid export ":b/$HOST/print-fair" --rpc "$RPC" --chain-id dev \
  --out "$E2E/door-list.csv"
```

To avoid the wait in a manual demo, pass `--close-height` with a shorter window
(20 blocks is the minimum). `settle` rejects an open exchange, so the height
check above is a convenience rather than the only guard.

`verify` and `export` need no signing key. The CLI uses `gnokey` for signing and
keeps password entry in `gnokey`'s terminal prompt; `--password-stdin` is for
scripted local tests only.

## Live deployment (onyx-1)

The deployment record is [`deployments/onyx-1.json`](deployments/onyx-1.json).
It binds the deployed code to commit `1faec1ed2db920be89244236b2ca22ed3372074d`.

| Item | Value |
|---|---|
| Chain | `onyx-1` |
| RPC | `https://rpc.onyx.testnets.gno.land:443` |
| Deployer / host | `g12t0hcr7xvwmjvx4v6m2r54zs2rvpnv7m0wd784` |
| Pure package | `gno.land/p/g12t0hcr7xvwmjvx4v6m2r54zs2rvpnv7m0wd784/seatmatch/v1` |
| Pure submit / active | 1529731 / 1529740 |
| Realm package | `gno.land/r/g12t0hcr7xvwmjvx4v6m2r54zs2rvpnv7m0wd784/seatbraid/v1` |
| Realm submit / active | 1529759 / 1529767 |
| Exchange | `g12t0hcr7xvwmjvx4v6m2r54zs2rvpnv7m0wd784/print-fair-2026b` |
| Settlement | height 1529970, tx `2Wgs7nn9lmbWwQv+djfx3JebmyGl2jdwZu6w3fbzKVk=` |

Open the live exchange and receipt:

- Exchange: https://onyx.testnets.gno.land/r/g12t0hcr7xvwmjvx4v6m2r54zs2rvpnv7m0wd784/seatbraid/v1:b/g12t0hcr7xvwmjvx4v6m2r54zs2rvpnv7m0wd784/print-fair-2026b
- Receipt: https://onyx.testnets.gno.land/r/g12t0hcr7xvwmjvx4v6m2r54zs2rvpnv7m0wd784/seatbraid/v1:b/g12t0hcr7xvwmjvx4v6m2r54zs2rvpnv7m0wd784/print-fair-2026b/receipt

The keyless `verify --height 1529970` call against the public Onyx RPC
produced:

```text
verified 4 seats at height 1529970
rounds: 1
moved: 3, kept: 1
```

That call requested block height 1529970, but the public endpoint at
`rpc.onyx.testnets.gno.land:443` is not height-pinned for execution queries:
`vm/qeval` and `vm/qrender` execute the current package against the current
chain tip even when a historical height is supplied. The output above therefore
agrees with the committed `ExchangeSettled` event at 1529970 and the recorded
door list (`moved: 3, kept: 1`), but it is not an isolated read of historical
state. Independent historical replay requires an archival or height-pinned node,
such as a local `gnodev`; see [Independent verification](#independent-verification)
and [Limitations](#limitations).

Guard transactions are committed rejections that leave the settled record
unchanged:

| Guard | Height | Committed rejection |
|---|---:|---|
| Public forwarder `Forward(...)` | 1529934 | `invalid non-origin call` |
| `Rank` with attached coins | 1529931 | `Rank: attached coins are not accepted` |
| `Rank` with a stale revision | 1529925 | `Rank: stale revision` |

Onyx's `vm` params restrict `MsgRun` to the single address in
`run_submitters` (`g1aeddlftlfk27ret5rf750d7w5dume3kcsm8r8m`); the deployer is
not listed. The deployment record keeps the exact signed transaction for the
final `print-fair-2026b` exchange: the raw Amino bytes, the recomputed
transaction hash `ms6S1BMFWK+sRQpbFmf5XTuFAOEmzmICv3SqFhJi8Rs=`, the decoded
`Rank(..., "print-fair-2026b", 3, "2")` call, the byte-for-byte match with the
canonical MsgRun fixture, and the authentic CheckTx response (`height` 0,
`not authorized to send MsgRun; see the vm run_submitters param`). It is a
policy rejection at CheckTx, not a committed transaction. Locally, `gnodev`
executes the same fixture and the realm rejects it inside `Rank` with
`invalid non-origin call` through `runtime.AssertOriginCall`; the native guard
filetests cover the same guard. The record labels the earlier rehearsal
attempt separately: that 456-byte signed transaction hashes to
`tmJYIczOxRB9p/E5XjeXN4L/NNGb6BcH3HxODU65zMA=` and decodes to the superseded
`print-fair-2026` slug. The final-exchange attempt above is a distinct 457-byte
signed transaction with hash `ms6S1BMFWK+sRQpbFmf5XTuFAOEmzmICv3SqFhJi8Rs=`,
decoding to `print-fair-2026b`; only that capture is evidence for this exchange.

Demo video walkthrough (release asset):
https://github.com/litongjava/seatbraid/releases/download/v1.0.0/seatbraid-demo.mp4

## Fixture walkthrough

[`fixtures/print-fair/roster.csv`](fixtures/print-fair/roster.csv) fixes the
seat IDs:

```text
1  Ada   Printmaking
2  Bo    Ceramics
3  Cy    Bookbinding
4  Dan   Photography
```

[`fixtures/print-fair/choices.csv`](fixtures/print-fair/choices.csv):

```text
Ada   2,3
Bo    3
Cy    1
Dan   (abstains)
```

Settlement:

| Seat | Holder | Label | Final | Round | Reason |
|---|---|---|---|---|---|
| 1 | Ada | Printmaking | #2 Ceramics | 1 | moved |
| 2 | Bo | Ceramics | #3 Bookbinding | 1 | moved |
| 3 | Cy | Bookbinding | #1 Printmaking | 1 | moved |
| 4 | Dan | Photography | #4 Photography | 1 | kept seat |

The native receipt shows the cycle arrows and the same door list. The CLI
`export` produces the same row set as CSV.

## Independent verification

`seatbraid verify` reads `Header` and every `SeatRow` at one committed height,
runs a separately written Go implementation of top trading cycles, and compares
every final seat and round. It reports the first discrepancy and exits nonzero
on mismatch.

Pass `--height H` to `verify` or `export` to request the snapshot at a recorded
committed height instead of the node's latest height. This reproduces a
published receipt after the chain has advanced; `/status` still binds the
configured chain ID, `H` must not exceed the node's committed tip, and every
query carries `H`. On a height-pinned node, including a local archival
`gnodev`, `vm/qeval` resolves the requested height and the command replays the
historical snapshot.

The public Onyx RPC (`rpc.onyx.testnets.gno.land:443`) is not height-pinned for
execution queries: `vm/qeval` and `vm/qrender` execute the current package
against current state even when `H` is supplied. A `verify --height 1529970`
against that endpoint therefore returns output consistent with the committed
settlement event and door list, but the endpoint itself does not independently
attest the state read at 1529970. Storage-boundary queries are pinned:
`vm/qpkgmeta_json` and `vm/qfile` show `absent -> inert -> live` at the recorded
submit and activation heights, and those are the historical proof retained in
`deployments/onyx-1.json`. Use a height-pinned node or local archival `gnodev`
when independent historical replay is required.

Replay is bound to the selected exchange: `/status` must report the configured
nonempty chain ID and a positive committed height, every query requests that
height, a full link's realm prefix must match one exact supported spelling of
the configured realm, and the returned header must name the requested host and
slug.

`verify` and `export` establish consistency with the selected RPC node's
committed state. They also reject an impossible settled snapshot: the queried
height must be at or after `closeHeight`, and every nonempty ranking must have
revision 1 or greater. They do not cryptographically authenticate an untrusted
RPC node; without light-client proofs, a node that fabricates a self-consistent
history can still pass. Use a trusted RPC endpoint or add independent block
proofs before relying on the result for a disputed settlement.

The Go matcher and the Gno matcher are also compared exhaustively over all
**65,536** four-seat profiles (every ordered subset of the other three seats for
each of four people). Both compute the same polynomial digest:

```text
403603339
```

The Gno test is `p/seatmatch.TestFourSeatExhaustiveDigest`; the Go test is
`cmd/seatbraid.TestTTCFourSeatExhaustive`. Every profile settles within four
rounds, assigns each seat exactly once, and gives each person either a listed
seat or their original seat.

## Reproduction

From a clean checkout of `1faec1ed2db920be89244236b2ca22ed3372074d`:

```bash
export GNOROOT=/home/dev/.gno/gno-src-v1.8.0
(cd cmd/seatbraid && GOTOOLCHAIN=local go test ./... && GOTOOLCHAIN=local go build -o ../../bin/seatbraid .)
gno test -root-dir "$GNOROOT" -p 1 ./p/seatmatch ./r/seatbraid
```

The recorded live snapshot can be replayed without a key. The Onyx endpoint
executes `vm/qeval` and `vm/qrender` at current state, so this checks the output
against the recorded settlement; use a height-pinned node for independent
historical replay:

```bash
LINK=https://onyx.testnets.gno.land/r/g12t0hcr7xvwmjvx4v6m2r54zs2rvpnv7m0wd784/seatbraid/v1:b/g12t0hcr7xvwmjvx4v6m2r54zs2rvpnv7m0wd784/print-fair-2026b/receipt
./bin/seatbraid verify "$LINK" --rpc https://rpc.onyx.testnets.gno.land:443 \
  --chain-id onyx-1 --realm gno.land/r/g12t0hcr7xvwmjvx4v6m2r54zs2rvpnv7m0wd784/seatbraid/v1 \
  --height 1529970
./bin/seatbraid export "$LINK" --rpc https://rpc.onyx.testnets.gno.land:443 \
  --chain-id onyx-1 --realm gno.land/r/g12t0hcr7xvwmjvx4v6m2r54zs2rvpnv7m0wd784/seatbraid/v1 \
  --height 1529970 --out door-list.csv
```

## Measured costs

Local `gnodev` (chain ID `dev`, 1-second empty blocks), 100,000,000 gas wanted.
These signed measurements predate Round 05's stricter roster validation, which
adds original-Bech32 checksum verification to `Create`:

| Transaction | Gas used | Storage delta |
|---|---:|---:|
| `Create` 4 seats | 24,165,763 | 138,738 bytes |
| `Rank` 4 seats, 2 choices | 48,049,068 | 197 bytes |
| `Rank` 4 seats, 1 choice | 48,005,497 | 836 bytes |
| `Create` 12 seats | 36,833,955 | 139,470 bytes |
| `Rank` 12 seats, 1 choice | 47,745,024 | — |
| `Settle` 4 seats | 48,469,618 | — |
| `Settle` 12 seats, 12 rounds | 51,320,428 | — |

The 100,000,000 gas setting leaves more than 25% headroom over the measured
maximum. The worst-case realm measurement is 57,781,728 gas cycles; a 25%
allowance is 72,227,160 gas, well within the 100,000,000 release gas setting.
The 4-seat open/rank/settle filetest uses 29,668,614 gas. The CLI defaults to
100,000,000 gas.

`gno test -print-runtime-metrics` on the pure matcher (test harness included,
rounded):

| Test | Gas |
|---|---:|
| Abstention | 2.5M |
| Two-way trade | 2.4M |
| Print-fair three-way | 2.6M |
| Disjoint cycles | 2.6M |
| Competition for one seat | 2.6M |
| Fallback chain, four rounds | 2.9M |
| Twelve-seat cycle | 3.1M |
| Twelve-round single elimination | 4.9M |

Realm metric tests (test harness included, rounded):

| Test | Gas |
|---|---:|
| Maximum 12-seat roster creation | 51.2M |
| Maximum 11-choice ranking | 53.5M |
| Twelve-seat cycle settlement | 56.3M |
| Twelve-round single-elimination settlement | 57.7M |

Filetest goldens:

- `z_print_fair_filetest.gno`: full open/rank/settle flow, Gas `29,668,614`,
  storage `+139,957b`, and all five events.
- `z_storage_filetest.gno`: two-seat `Create`, storage
  `gno.land/r/g12t0.../seatbraid/v1: 138576`.

### Onyx (`onyx-1`) measurements

Signed transactions from the live deployment (gas used, `1ugnot/1000gas`):

| Transaction | Gas used | Storage delta |
|---|---:|---:|
| `addpkg` p/seatmatch | 20,605,269 | — |
| `addpkg` r/seatbraid | 84,113,234 | — |
| `addpkg` forwarder | 3,107,386 | — |
| `Create` 4 seats | 28,504,112 | 141,002 bytes |
| `Rank` 4 seats, 2 choices | 48,442,517 | — |
| `Settle` 4 seats | 49,205,637 | — |

`Create` locked 14,100,200ugnot of storage deposit on this exchange. The
forwarder submit height, activation heights, and guard transactions are in
`deployments/onyx-1.json`.

## Security notes

- Every mutator rejects attached coins. There is no escrow, balance credit, or
  withdrawal path. Omit `-send` in client transactions.
- A seat holder is the only address that can change that seat's choices.
- `expectedRevision` is a compare-and-swap. A stale client must reload.
- Settlement validates a full permutation and checks that every moved person
  listed the seat they receive before any state is written.
- A failed transaction leaves the prior record intact. A repeat settlement
  returns without a second event.
- Addresses, reservations, and choices are public, including replaced choices
  in earlier transactions. The CLI prints this warning before signing.

## Limitations

- `verify` and `export` trust the selected RPC node's committed state. They
  re-run the matcher and reject an inconsistent receipt, but they do not verify
  light-client proofs; a node that fabricates a self-consistent history can
  still pass. Use a trusted RPC or add proofs for a disputed settlement.
- Onyx's `vm/qeval` and `vm/qrender` endpoints are not height-pinned in the
  node build used for this deployment: they execute the current package against
  the current state even when a historical height is requested. The deployment
  record keeps a live probe of this behavior: a pre-deployment `qrender`
  returns the current home and a pre-creation `qeval` returns the settled
  exchange, while `vm/qpkgmeta_json` and `vm/qfile` resolve the historical
  `absent -> inert -> live` boundary. Local archival `gnodev` replays
  `verify --height` at the requested height.
- Onyx restricts `MsgRun` to the single address in `run_submitters`; a public
  submitter cannot commit the MsgRun guard fixture. The record retains the
  final-exchange signed bytes, decoded fixture equality, and the CheckTx
  rejection. Locally, `gnodev` executes the same fixture and `Rank` rejects it
  with `invalid non-origin call` through `runtime.AssertOriginCall`. The
  forwarder, attached coin, and stale revision guards are committed.
- Deployment uses Onyx's inert submission policy: the packages were parked
  until the gpao approver enabled them. Activation heights in the record are the
  first heights where the packages were callable.
- This release has not been independently security-reviewed. The local suites,
  the gno.land end-to-end flow, and the live Onyx transactions above are the
  evidence provided.

## Local end-to-end evidence

Round 04 re-ran the following against `gnodev local` with signed `gnokey`
transactions:

- `Create`, three `Rank` calls, and `Settle` for the four-seat fixture.
- `verify` at one committed height: 4 seats, 1 round, 3 moved, 1 kept.
- `export` produced the same four-row door list as the native receipt.
- Native gnoweb rendered the settled receipt with its summary and door list.
- A 12-seat, 12-round fallback exchange settled and verified at 51,320,428 gas.
- A simulated `Rank` used 48,049,078 gas without broadcasting.
- `verify` rejected a wrong chain ID and a foreign-realm full link.
- `rank` aborted on interactive EOF with no signing attempt.
- A rejected `export` left the existing door list byte-for-byte unchanged.

Earlier rounds also exercised these guard cases:

- A repeat `Settle` succeeded with no events; a `Settle` with `-send 1ugnot`
  was rejected; a `MsgRun` and a forwarded code-realm call were rejected.
- A `Rank` with 1,000,000 gas failed out of gas and left revision 0 unchanged.

## Status

Round 10 deployed the source commit on Onyx (`onyx-1`) under
`gno.land/{p,r}/g12t0.../.../v1`, settled the four-seat `print-fair-2026b`
exchange, published the receipt, and committed three guard rejections. Round 11
republished the same deployed code with corrected evidence attribution: the
record now carries the final `print-fair-2026b` MsgRun signed bytes, its
decoded byte-identical fixture, and the authentic Onyx CheckTx rejection, plus
a live probe of height-pinned package metadata/file queries against unpinned
execution renders. The local suites pass. `MsgRun` remains policy-blocked on
Onyx; see Limitations. The full deployment record, including package
submit/activation heights and the settlement transaction, is
[`deployments/onyx-1.json`](deployments/onyx-1.json).

## License

MIT. See [LICENSE](LICENSE).
