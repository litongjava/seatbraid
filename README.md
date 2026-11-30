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
LICENSE                      MIT
```

Release paths:

```text
gno.land/p/g12t0hcr7xvwmjvx4v6m2r54zs2rvpnv7m0wd784/seatmatch/v1
gno.land/r/g12t0hcr7xvwmjvx4v6m2r54zs2rvpnv7m0wd784/seatbraid/v1
```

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
| `Create(cur, slug, title, closeHeight, roster)` | The caller becomes host. The roster is one `address,label` line per seat, 2–12 lines. Each address must be the canonical lowercase, nonzero bech32 spelling. The deadline must be 20–10,000 blocks ahead. |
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
| Holder address | Canonical lowercase nonzero bech32 `g1` address |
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
LATEST=$(curl -fsS "$RPC/status" | sed -n 's/.*"latest_block_height":"\([0-9]*\)".*/\1/p')
CLOSE=$((LATEST + 100))
COMMON="--rpc $RPC --chain-id dev --web $WEB --home $E2E/gnokey"

./bin/seatbraid open "$E2E/roster.csv" --slug print-fair --title "Print Fair" \
  --close-height "$CLOSE" --key host $COMMON
./bin/seatbraid rank ":b/$HOST/print-fair" --choices 2,3 --key ada $COMMON
./bin/seatbraid rank ":b/$HOST/print-fair" --choices 3   --key bo  $COMMON
./bin/seatbraid rank ":b/$HOST/print-fair" --choices 1   --key cy  $COMMON
./bin/seatbraid settle ":b/$HOST/print-fair" --key host $COMMON
./bin/seatbraid verify ":b/$HOST/print-fair" --rpc "$RPC" --chain-id dev
./bin/seatbraid export ":b/$HOST/print-fair" --rpc "$RPC" --chain-id dev \
  --out "$E2E/door-list.csv"
```

`verify` and `export` need no signing key. The CLI uses `gnokey` for signing and
keeps password entry in `gnokey`'s terminal prompt; `--password-stdin` is for
scripted local tests only.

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

Replay is bound to the selected exchange: `/status` must report the configured
chain ID and a positive committed height, every query uses that height, a full
link's realm prefix must match the configured realm, and the returned header
must name the requested host and slug.

`verify` and `export` establish consistency with the selected RPC node's
committed state. They do not cryptographically authenticate an untrusted RPC
node; without light-client proofs, a node that fabricates a self-consistent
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

## Measured costs

Local `gnodev` (chain ID `dev`, 1-second empty blocks), 100,000,000 gas wanted:

| Transaction | Gas used | Storage delta |
|---|---:|---:|
| `Create` 4 seats | 24,165,763 | 138,738 bytes |
| `Rank` 4 seats, 2 choices | 48,049,068 | 197 bytes |
| `Rank` 4 seats, 1 choice | 48,005,497 | 836 bytes |
| `Create` 12 seats | 36,833,955 | 139,470 bytes |
| `Rank` 12 seats, 1 choice | 47,745,024 | — |
| `Settle` 4 seats | 48,469,618 | — |
| `Settle` 12 seats, 12 rounds | 51,320,428 | — |

The 100,000,000 gas setting leaves about 1.9× headroom over the measured maximum
of 51.3M. The CLI defaults to 100,000,000 gas.

`gno test -print-runtime-metrics` on the pure matcher (test harness included):

| Test | Gas |
|---|---:|
| Abstention | 483,614 |
| Two-way trade | 492,272 |
| Print-fair three-way | 600,678 |
| Disjoint cycles | 602,546 |
| Competition for one seat | 593,249 |
| Fallback chain, four rounds | 821,890 |
| Twelve-seat cycle | 1,032,165 |
| Twelve-round single elimination | 3,059,157 |

Realm metric tests (test harness included):

| Test | Gas |
|---|---:|
| Maximum 12-seat roster creation | 42,424,395 |
| Maximum 11-choice ranking | 44,800,264 |
| Twelve-seat cycle settlement | 47,550,832 |
| Twelve-round single-elimination settlement | 49,243,067 |

Filetest goldens:

- `z_print_fair_filetest.gno`: full open/rank/settle flow, Gas `26,251,712`,
  storage `+139,957b`, and all five events.
- `z_storage_filetest.gno`: two-seat `Create`, storage
  `gno.land/r/g12t0.../seatbraid/v1: 138549`.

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

Round 04 preserves the full HTTPS RPC endpoint in the signing adapter, requires
canonical lowercase nonzero roster addresses, binds keyless replay to the
requested realm, chain, height, and exchange, validates a complete snapshot
before exporting, aborts interactive ranking on read errors, reconciles
uncertain settlement broadcasts, and shows the public-data and transaction
terms before signing. Local suites and the `gnodev` end-to-end flow pass; live
Onyx deployment is the next round.

## License

MIT. See [LICENSE](LICENSE).
