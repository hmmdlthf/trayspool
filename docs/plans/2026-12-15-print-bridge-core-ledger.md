# SDD ledger — plan: /home/steadyahmad/Apps/projects/invent/printbridge/docs/plans/2026-12-15-print-bridge-core.md

Repo: /home/steadyahmad/Apps/projects/invent/printbridge, branch print-bridge-core (main has only an empty initial commit). Spec: docs/design.md. Go: PATH=$HOME/sdk/go/bin:$PATH.

## Pre-flight scan
| Rows | Produces vs consumes | Finding |
| --- | --- | --- |
| T1↔T9 | Target.Validate, Print, JobStatus | consistent |
| T1↔T8 | PrinterInfo, Options, kinds | consistent |
| T2↔T4 | receipt.Doc/Block (Image []byte base64 via encoding/json) | consistent |
| T3↔T4 | Shaper.Shape/Wrap/Draw; Render is a Shaper method in render | consistent |
| T4↔T5 | render.Page, DotsFor multiple of 8 | consistent |
| T5↔T8 | 58mm header 1D 76 30 00 30 00 (48 bytes) | consistent |
| T6↔T8, T6↔T9 | Store methods | consistent |
| T7↔T8 | queue.Runner = func(ctx, queue.Job) error; Dispatcher.Run matches | consistent |
| T7↔T9 | notify(origin, JobStatus) = Local.Notify | consistent |
| T8↔T9 | Printers() func; fake spooler in job/fake.go | consistent |
| T8↔T10 | Spooler, HTMLRenderer, PickPrinter, FileSpooler in job | consistent |
| T1 self | Step 1 git init/spec copy | already done in setup |
| T7 self | TestResumeAfterRestart says "close the queue" but no Close exists | see ruling |
| T9 self | TestPrintFlow expects queued then done; queue also notifies printing | see ruling |
| others self | tests match code | consistent |

Ruling: T1 step 1 (git init, spec copy, .gitignore) was done in setup; T1 adds go.mod and README only — the repo already existed — none.
Ruling: T7 "close the queue" = cancel Start's ctx while the runner blocks; New reloads jobs in state queued or printing — no Close in the interface — if wrong, a Close method is added later.
Ruling: T7 a job interrupted mid-print reruns after restart (at-least-once); the id rule still stops resends from senders — spec 5.8 says done only after spooler accepted — rare double print after a crash.
Ruling: T9 TestPrintFlow reads statuses until done, allowing printing in between — plan omitted it — none.

## Tasks
BASE T1: 5a78374
Task 1: complete (commits 5a78374..11ccad5, review clean)
Deferred minor (T1): Options omitempty ignored on struct value -> use `omitzero` (Go 1.24+) in final fix wave.
BASE T2: 11ccad5
Ruling: T2 doc-level errors (version, rollMM) carry no block index; explicit marginMM 0 becomes 2 — brief's defaults on plain fields — a site wanting 0 margin can't get it; revisit with omitzero/pointer if asked
Task 2: complete (commits 11ccad5..363ce32, review clean)
Deferred minor (T2): no cap on copies (cap at 100 in final wave); column Width / space Lines defaults untested.
BASE T3: 363ce32
Ruling: T3 mixed-direction lines use per-run reversal, not full Unicode bidi — matches go-text's wrapper; full bidi (x/text/unicode/bidi) is a later improvement — numbers inside Arabic text may order differently from a browser
Task 3: complete (commits 363ce32..35cc179, review clean)
Deferred minor (T3): Wrap emits a single cluster wider than maxWidth; no non-Latin Wrap test; uncovered glyphs (emoji/CJK) draw as .notdef silently.
BASE T4: 35cc179
Ruling: T4 barcode Height is in dots, default 64 — plan silent — if wrong, change one constant
Task 4: complete (commits 35cc179..73c417c, review clean)
Deferred (T4) for final wave — input bounds from websites: cap space Lines (<=50), barcode Height (<=400 dots), copies (<=100); image.DecodeConfig dims <=4096x4096 before decode. Also: row multi-line cell test; Render holds lock through image/QR work.
BASE T5: 73c417c
Ruling: T5 commit trailer names Haiku 5.5 (the model that wrote it) — accurate attribution — none
Task 5: complete (commits 73c417c..75439da, review clean). ⚠️ Page fields confirmed against T4 (Img *image.Gray, Cut, Drawer); go test passes.
BASE T6: 75439da
Task 6: complete (commits 75439da..c9affb0, review clean)
Deferred minor (T6): SetSite accepts any Decision (reject non Allowed/Blocked); TouchSite writes on no-op; TestConcurrent asserts nothing; SetReceipt RollMM unvalidated.
BASE T7: c9affb0
Ruling: T7 Start(ctx) blocks until ctx cancelled; callers use `go q.Start(ctx)` — fine for T9/T10 — none.
Ruling: T7 error reporting uses std log (New signature fixed by plan) — an app-level error hook can come in plan 2 — log noise only.
Task 7: minor (deferred): stranded job in active after cancel if Start is called again; Created-order ties after restart (persist a seq); stray .tmp files; remembered ids of idle origins never pruned; disk I/O under lock; tests ignore Submit/New errors; recorder.mu unused; cap test doesn't check oldest dropped.
Task 7: fix round 1/5 (3 addressed, 0 open — ordered notify, logged errors, corrupt files set aside; commits 76e9c4c..3faa3c6)
Task 7: complete (commits c9affb0..3faa3c6, review clean after 1 fix round)
Task 7: minor (deferred): single drainer head-of-line — T9's notify must not block (buffered send per connection, drop/close slow conn); "printing" event left in outbox on cancel; job file `{}` accepted as empty job; .tmp files not cleaned; log tests restore os.Stderr not previous writer.
BASE T8: 3faa3c6
Ruling: T8 added Store.RoleMap() (outside file list) — Printers() must fill Roles and the store had no lister — none.
Ruling: T8 a role mapped to a printer no longer installed fails naming it, no re-ask — spec only covers unmapped roles — user must remap in the bridge UI (plan 2).
Task 8: complete (commits 3faa3c6..fba6f8e, review clean)
Task 8: minor (deferred): image.Decode without DecodeConfig size check (same as T4 item); multi-copy failure doesn't say which copy; pickMu held over stored lookups; test ignores setter errors / slices Bytes[:8].
BASE T9: fba6f8e
Ruling: T9 sender sees `queued` twice (Submit reply + notify); code printers_error; empty id → bad_request — reasonable; documented in PROTOCOL.md (T10) — clients must tolerate repeats.
Ruling: T9 finding 1 — queue is the only status source; Submit notifies current status on dedupe resends too; server sends no success reply — keeps the planned Submit signature — touches T7's queue.go (allowed in this fix round).
Ruling: T9 minors 1 (revocation of an open connection) and 2 (prompt on non-upgrade request) upgraded to Important — spec anti-goal: an unapproved site must not print — none.
Task 9: minor (deferred): no read deadline/ping; ignored SetReadDeadline/io.Copy errors; full-buffer close untested; no tests for approver error / nil approver / cross-origin Notify isolation; single-flight test relies on 50ms sleep.
Check for T10: loopback-only bind (127.0.0.1) — reviewer could not verify in T9.
Task 9: fix round 1/5 (3 addressed, 0 open — status ordering via queue, revoke closes 1008, 400 for non-upgrade; commits 66b1e03..3871284)
Task 9: complete (commits fba6f8e..3871284, review clean after 1 fix round)
Task 9: minor (deferred): a blocked site's idle connection keeps receiving statuses until it next sends (close origin's conns on revoke — plan 2 UI hook); blocked-site test uses 50ms sleep.
BASE T10: 3871284
Ruling: T10 receipt Doc.rollMM is ignored when drawing; receipt printers use their configured roll, others 80mm — spec 5.2a: user sets roll width per printer in the bridge — a site can't force 58mm on an office printer
Task 10: complete (commits 3871284..072b57c, review clean). ⚠️ PNG viewed by controller: Sinhala, Tamil, Arabic, rows, totals, QR all readable.
Task 10: minor (deferred): PROTOCOL.md "-allow only" ignores stored sites; wss needs trusted cert note; 1000-id cap not documented; per-script ink not per line; loopback-constant test tautological; Serve errors discarded, Addrs doubles on 2nd Run; -receipt accepts empty / unknown names.
Final review: not ready — C1 input limits/quadratic wrap; I1 crash loop; I2 copies; I3 queue bound; I4 revoked sites still print; I5 role list + Pick timeout; I6 prompt flooding; minors M1-M6. One fix wave dispatched with all of them (final-findings.md). Base 072b57c.
Ruling: final-wave limits — 500 blocks, 2,000 chars/text, 50 lines, 400-dot barcode, 100 copies, 4 MiB/image, 4096×4096 px, 20,000-dot page, 100 pending/origin, 1,000 total — sized for receipts with headroom — a legitimate very long document (e.g. a 3 m report on roll paper) is refused.
Ruling: I1 a job interrupted twice is failed, not rerun — breaks crash loops while keeping one rerun (spec 5.8 at-least-once) — a job interrupted twice by unrelated power cuts doesn't print.
Ruling: I6 one prompt at a time across origins + 30 s cooldown — protects the anti-goal against prompt pressure — a second legitimate site waiting behind an open prompt is refused and must retry.
Final fix wave: commits 072b57c..e2dc9cc (C1, I1–I6, M1–M6 claimed fixed).
Ruling: a normal shutdown mid-job counts as an attempt (2 interrupted runs fail the job) — prevents a hang-until-quit loop — quitting twice during one job loses it.
Final re-review: all 13 addressed, no new Critical/Important. Deferred minors: Approver/Pick that ignore ctx can overlap prompts (plan 2 must honour ctx); row column count uncapped; barcode/QR value length uncapped (bounded by layout).
