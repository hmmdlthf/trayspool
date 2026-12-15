# Print Bridge Core Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The Go core of the print bridge: the receipt document, its renderer and ESC/POS encoder, the
job queue, settings, and the local WebSocket route, runnable headless with a dev printer.

**Architecture:** A Go module with one package per responsibility. Printing hardware and the HTML engine
sit behind interfaces (`Spooler`, `HTMLRenderer`, `Approver`) so the Windows app (plan 2) plugs real ones
in; this plan ships fakes and a file-writing dev spooler. Everything here runs and is tested on Linux.

**Tech Stack:** Go 1.26+ (toolchain at `~/sdk/go/bin`), `github.com/gorilla/websocket` v1.5.3 (as in
golaravel), `github.com/go-text/typesetting` (pure-Go text shaping for complex scripts), embedded Noto fonts
(SIL OFL).

**Spec:** `docs/superpowers/specs/2026-12-15-print-bridge-design.md` (in the gopos repo; copy it into the
new repo's `docs/` in Task 1).

**Plan series:** 1 core (this) · 2 Windows app (Flutter tray app, Go via FFI, Windows spooler, WebView2
HTML, approval prompts, setup script, installer) · 3 server route (golaravel print package, pairing,
bridge outbound client) · 4 clients and gopos (Dart client for gofilament, JS client, gopos receipt
documents, terminal registration, silent print with dialog fallback).

## Global Constraints

- New repo at `/home/steadyahmad/Apps/projects/invent/printbridge`, module `github.com/hmmdlthf/printbridge`
  (working name; the product name is still open, rename before the first public release). Local git only:
  creating the public GitHub repo is a separate step the owner approves.
- Run Go as `PATH=$HOME/sdk/go/bin:$PATH go …`.
- Local route listens on loopback only: `ws://127.0.0.1:17890` (plain) and `wss://127.0.0.1:17891` when a
  certificate is configured. Never bind `0.0.0.0`.
- A site that was not allowed by the user gets nothing: not the printer list, not the version.
- Every job has a sender-chosen `id`; a resent id prints once. A job is `done` only after the spooler
  accepted it.
- Receipts are drawn by the bridge (every glyph rasterised with bundled fonts); printer text modes are never
  used. Thermal output is ESC/POS raster, as long as the content.
- Roll widths: 58 mm → 384 dots, 80 mm → 576 dots, at 203 dpi.
- Protocol version string: `"1"`. Messages are JSON objects with a `type` field.

## Review Focus

1. A receipt line wider than the roll wraps onto the next line; it is never clipped. (Task 4)
2. One line mixing English and Sinhala/Tamil/Arabic prints every script, no empty boxes. (Task 3)
3. A spooler error (printer offline) fails that job with the reason and the queue goes on with the next. (Task 7)
4. A user who never answers the "Allow this site?" prompt: the connection is refused after 60 s and nothing
   is remembered, so the site can ask again later. (Task 9)
5. An oversized message (over 10 MiB) is refused with an error, not read into memory. (Task 9)

---

### Task 1: Repo and protocol messages

**Files:**
- Create: `go.mod`, `README.md`, `docs/design.md` (copy of the spec), `protocol/messages.go`
- Test: `protocol/messages_test.go`

**Interfaces:**
- Produces:
  - `const Version = "1"`
  - `type Envelope struct { Type string \`json:"type"\`; Raw json.RawMessage \`json:"-"\` }` with `Decode(b []byte) (Envelope, error)`
  - `type Hello struct { Type, Version, Bridge string }` (`type:"hello"`)
  - `type PrintersList struct{ Type string }` (`printers.list`) and `type Printers struct { Type string; Printers []PrinterInfo }` (`printers`)
  - `type PrinterInfo struct { Name string; Default bool; Receipt bool; RollMM int; Roles []string }`
  - `type Print struct { Type, ID, Kind string; Printer Target; Data json.RawMessage; Options Options }` (`print`)
  - `type Target struct { Role, Name string }` (exactly one set)
  - `type Options struct { Copies int; PaperMM [2]int; Orientation string; MarginMM float64 }`
  - `type JobStatus struct { Type, ID, State, Error string }` (`job.status`; states `queued|printing|done|failed`)
  - `type Error struct { Type, Code, Message string }` (`error`)
  - Kinds: `KindReceipt="receipt"`, `KindPDF="pdf"`, `KindImage="image"`, `KindHTML="html"`, `KindRaw="raw"`.
    `pdf`/`image`/`raw` carry base64 strings in `Data`; `receipt` carries the document object; `html` carries
    `{"html": "...", "url": "..."}` (one of them).

- [ ] **Step 1:** `git init` the repo, `go mod init github.com/hmmdlthf/printbridge`, copy the spec to `docs/design.md`, a README of a few lines (what it is, working name, link to the design).
- [ ] **Step 2: Write the failing test** `TestPrintRoundTrip`: decode `{"type":"print","id":"a1","kind":"raw","printer":{"role":"receipt"},"data":"G0A="}`, assert `Type=="print"`, `ID=="a1"`, `Printer.Role=="receipt"`, `Data` unmarshals to `"G0A="`; marshal back and decode again equal. `TestTargetExactlyOne`: `Validate()` on `Target{}` and `Target{Role:"x",Name:"y"}` errors, on `{Role:"receipt"}` is nil.
- [ ] **Step 3:** Run `go test ./protocol/` → FAIL (undefined).
- [ ] **Step 4:** Implement the types and `func (t Target) Validate() error` in `protocol/messages.go`.
- [ ] **Step 5:** Run `go test ./protocol/` → PASS.
- [ ] **Step 6:** Commit `protocol: message types`.

### Task 2: Receipt document

**Files:**
- Create: `receipt/doc.go`
- Test: `receipt/doc_test.go`

**Interfaces:**
- Produces:
  - `type Doc struct { Version string; RollMM int; MarginMM float64; Font string; Copies int; Blocks []Block }`
  - `type Block struct { Type string; Text string; Align string; Bold bool; Size int; Columns []Column; Lines int; Image []byte; Value string; Symbology string; Height int }`
    (`Size` is 1–3, a multiple of the base 24-dot line; `Lines` is for `space`; `Image` is base64 PNG for `image`)
  - `type Column struct { Text string; Width int; Align string; Bold bool }` (`Width` is a share; widths of a row are proportions)
  - Block types: `text`, `row`, `divider`, `space`, `image`, `barcode` (symbology `code128|ean13`), `qr`, `cut`, `drawer`.
  - `func Parse(b []byte) (Doc, error)`: defaults `RollMM=80`, `MarginMM=2`, `Copies=1`, `Size=1`, `Align="left"`.

- [ ] **Step 1: Write the failing tests** `TestParseDefaults` (minimal `{"version":"1","blocks":[{"type":"text","text":"Hi"}]}` → `RollMM==80`, `Blocks[0].Size==1`, `Align=="left"`); `TestParseRejects` table: unknown block type `"marquee"`, `version` `"2"`, `rollMM` 70 (only 58 and 80), a `row` with zero columns, `size` 4 — each returns an error naming the block index (`"block 0: …"`).
- [ ] **Step 2:** Run `go test ./receipt/` → FAIL.
- [ ] **Step 3:** Implement `Parse` with the defaults and checks above.
- [ ] **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `receipt: document format`.

### Task 3: Fonts and text shaping

**Files:**
- Create: `render/fonts/` (Noto Sans Regular/Bold, Noto Sans Sinhala Regular/Bold, Noto Sans Tamil Regular/Bold, Noto Naskh Arabic Regular/Bold, plus `OFL.txt`), `render/text.go`
- Test: `render/text_test.go`

**Interfaces:**
- Produces:
  - `type Shaper struct{…}`; `func NewShaper() (*Shaper, error)` (loads the embedded fonts once)
  - `type Run struct { … }` (shaped glyphs with advances, opaque to callers)
  - `func (s *Shaper) Shape(text string, px int, bold bool) []Run` — splits text into runs by script, picks the first font that covers the run, shapes with `go-text/typesetting` (right-to-left for Arabic)
  - `func Width(runs []Run) int` (pixels)
  - `func (s *Shaper) Draw(dst *image.Gray, runs []Run, x, baseline int)` (black on white, anti-aliased then thresholded at 50 %)
  - `func (s *Shaper) Wrap(text string, px int, bold bool, maxWidth int) [][]Run` (breaks at spaces; a single word wider than `maxWidth` is broken between glyphs)

- [ ] **Step 1: Write the failing tests**
  - `TestShapeMixedScripts`: `Shape("Rice ශ්‍රී சோறு خبز", 24, false)` → no glyph is `.notdef` (glyph id 0), and runs come from at least 4 different fonts.
  - `TestWrapNeverOverflows`: a 200-character sentence wrapped at 384 px → every line's `Width` ≤ 384 and the joined text equals the input minus break spaces.
  - `TestWrapLongWord`: `"Xxxxxxxx…"` (80 x's) at 100 px → several lines, each ≤ 100.
- [ ] **Step 2:** Run `go test ./render/` → FAIL.
- [ ] **Step 3:** Implement with `go-text/typesetting` (`shaping.HarfbuzzShaper`, `language` script detection, `fontscan`-free: fonts come from `embed.FS`).
- [ ] **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `render: shaping with bundled fonts`.

### Task 4: Receipt layout to a bitmap

**Files:**
- Create: `render/receipt.go`
- Test: `render/receipt_test.go`

**Interfaces:**
- Consumes: `receipt.Doc`, `Shaper` (Task 3)
- Produces:
  - `func DotsFor(rollMM int) int` → 384 for 58, 576 for 80
  - `type Page struct { Img *image.Gray; Cut bool; Drawer bool }`
  - `func (s *Shaper) Render(d receipt.Doc, widthDots int) (Page, error)` — margins from `MarginMM` at 203 dpi (8 dots/mm); base line height 24 dots × `Size`; `row` columns split the inner width by their share, each cell wrapped in its own width and the row as tall as its tallest cell; `divider` is a 2-dot line; `space` is `Lines` × 24 dots; `image` is scaled down to fit the inner width (never up) and dithered (Floyd–Steinberg) to black/white; `barcode` and `qr` are centred; `cut`/`drawer` set the flags (they only make sense at the end; a `cut` mid-document is honoured as the end-of-document cut, the rest still prints).
  - The image height is exactly the content height plus the bottom margin.

- [ ] **Step 1: Write the failing tests**
  - `TestRenderWidthAndGrowth`: one `text` block → `Img.Bounds().Dx()==576`; ten blocks → taller than one block.
  - `TestRowRightAlignedPrice`: row `[{Text:"Tea",Width:3},{Text:"120.00",Width:1,Align:"right"}]` → the right-most black pixel on those rows is within 2 dots of `576 - margin`.
  - `TestLongLineWraps` (Review Focus 1): a text block of 300 characters → no black pixel in the right margin and the height is at least 5 × 24.
  - `TestImageScaledDown`: a 2000×500 PNG → occupies at most the inner width.
  - `TestCutDrawerFlags`: blocks ending `cut`, `drawer` → `Page.Cut && Page.Drawer`.
- [ ] **Step 2:** Run → FAIL.
- [ ] **Step 3:** Implement `DotsFor` and `Render`. QR via `github.com/skip2/go-qrcode` (bitmap, scale to an integer module size ≤ half the inner width); Code 128 / EAN-13 via `github.com/boombuler/barcode`.
- [ ] **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `render: receipt layout`.

### Task 5: ESC/POS raster encoder

**Files:**
- Create: `escpos/encode.go`
- Test: `escpos/encode_test.go`

**Interfaces:**
- Consumes: `render.Page`
- Produces: `func Encode(p render.Page) []byte`

Exact bytes:
- Start: `1B 40` (initialise).
- Image in bands of at most 256 rows, each `1D 76 30 00 xL xH yL yH` + data, where `x = width/8` bytes, `y` = band rows, little-endian; pixels packed MSB first, black (gray < 128) = 1. Width is a multiple of 8 (`DotsFor` guarantees it).
- Then feed `1B 64 04` (4 lines) so the cut is below the content.
- If `Drawer`: `1B 70 00 19 FA`.
- If `Cut`: `1D 56 42 00` (feed and partial cut).

- [ ] **Step 1: Write the failing tests**
  - `TestEncodeHeaderAndBand`: an 8×2 page with the first pixel black → bytes are exactly `1B 40 1D 76 30 00 01 00 02 00 80 00 1B 64 04`.
  - `TestEncodeBands`: 576×600 page → three `1D 76 30 00` headers with `yL yH` = 256, 256, 88.
  - `TestEncodeCutDrawer`: flags on → output ends with `1B 70 00 19 FA 1D 56 42 00`.
- [ ] **Step 2:** Run → FAIL.
- [ ] **Step 3:** Implement `Encode`.
- [ ] **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `escpos: raster encoder`.

### Task 6: Settings store

**Files:**
- Create: `store/store.go`
- Test: `store/store_test.go`

**Interfaces:**
- Produces:
  - `type Decision string` with `Allowed="allowed"`, `Blocked="blocked"`, `Unknown=""`
  - `type Site struct { Origin string; Decision Decision; DecidedAt, LastUsedAt time.Time }`
  - `type ReceiptPrinter struct { Name string; RollMM int }`
  - `type Store struct{…}`; `func Open(path string) (*Store, error)` (missing file = empty)
  - `Site(origin string) Site`, `SetSite(origin string, d Decision) error`, `TouchSite(origin string) error`, `Sites() []Site`, `RemoveSite(origin string) error`
  - `RolePrinter(role string) (string, bool)`, `SetRolePrinter(role, printer string) error`
  - `Receipt(printer string) (ReceiptPrinter, bool)`, `SetReceipt(p ReceiptPrinter) error`, `UnsetReceipt(name string) error`
  - Every setter writes the whole file atomically (temp file + rename), mode 0600. Origins are normalised to `scheme://host[:port]`, lower case.

- [ ] **Step 1: Write the failing tests** `TestStorePersists` (set a site, a role, a receipt printer; reopen; all there), `TestOriginNormalised` (`HTTPS://Shop.Example.com/` and `https://shop.example.com` are the same site), `TestAtomicWrite` (after a setter the directory holds only the settings file, no temp files).
- [ ] **Step 2:** Run → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `store: settings`.

### Task 7: Job queue

**Files:**
- Create: `queue/queue.go`
- Test: `queue/queue_test.go`

**Interfaces:**
- Consumes: `protocol.Print`, `protocol.JobStatus`
- Produces:
  - `type Job struct { Origin string; Msg protocol.Print; State string; Error string; Created time.Time }`
  - `type Runner func(ctx context.Context, j Job) error`
  - `type Queue struct{…}`; `func New(dir string, run Runner, notify func(origin string, s protocol.JobStatus)) (*Queue, error)` — loads unfinished jobs from `dir` (one JSON file per job, named by a hash of origin + id) and queues them again
  - `func (q *Queue) Submit(origin string, m protocol.Print) (protocol.JobStatus, error)` — a known `(origin, id)` returns that job's current status and is not queued again; ids are remembered for 24 h (most recent 1000 per origin)
  - `func (q *Queue) Start(ctx context.Context)` — one worker, jobs in order; `queued → printing → done|failed`; the job file is deleted when it reaches `done` or `failed`, and the id moves to the remembered list

- [ ] **Step 1: Write the failing tests**
  - `TestDuplicateIDPrintsOnce`: submit the same id twice → runner called once; second `Submit` returns the first job's state.
  - `TestFailureDoesNotStopQueue` (Review Focus 3): runner fails job A with `"printer offline"`, succeeds B → notifications `A failed "printer offline"`, `B done`.
  - `TestResumeAfterRestart`: submit with a runner that blocks; close the queue without finishing; `New` on the same dir with a working runner → the job runs and reaches `done`.
  - `TestSameIDDifferentOrigins`: id `"1"` from two origins → both print.
- [ ] **Step 2:** Run → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `queue: persistent job queue`.

### Task 8: Dispatcher (kinds, roles, printers)

**Files:**
- Create: `job/dispatch.go`, `job/fake.go` (fake spooler for tests and the dev runner)
- Test: `job/dispatch_test.go`

**Interfaces:**
- Consumes: `protocol`, `receipt.Parse`, `render.Shaper.Render`, `render.DotsFor`, `escpos.Encode`, `store.Store`, `queue.Job`
- Produces:
  - `type Spooler interface { Printers() ([]protocol.PrinterInfo, error); PrintRaw(ctx context.Context, printer, doc string, b []byte) error; PrintImage(ctx context.Context, printer, doc string, img image.Image, o protocol.Options) error; PrintPDF(ctx context.Context, printer, doc string, pdf []byte, o protocol.Options) error }`
  - `type HTMLRenderer interface { RenderPDF(ctx context.Context, html, url string, o protocol.Options) ([]byte, error) }` (nil until plan 2 provides one)
  - `type PickPrinter func(ctx context.Context, role string, printers []protocol.PrinterInfo) (string, error)` (asks the user; plan 2's UI)
  - `type Dispatcher struct { Spooler Spooler; HTML HTMLRenderer; Store *store.Store; Shaper *render.Shaper; Pick PickPrinter }`
  - `func (d *Dispatcher) Run(ctx context.Context, j queue.Job) error` (a `queue.Runner`)
  - `func (d *Dispatcher) Printers() ([]protocol.PrinterInfo, error)` — the spooler's list with `Receipt`, `RollMM` and `Roles` filled from the store

Rules:
- Target by name must be in `Printers()`; by role uses `Store.RolePrinter`, else `Pick` once and `SetRolePrinter`.
- `receipt` on a receipt printer → `Render` at `DotsFor(RollMM)` → `Encode` → `PrintRaw`, `Copies` times. On any other printer → `Render` at 576 dots → `PrintImage`.
- `pdf` → `PrintPDF`; `image` → decode PNG/JPEG → `PrintImage`; `raw` → `PrintRaw`; `html` → `HTML.RenderPDF` then `PrintPDF`, or the error `"html printing is not available"` when `HTML` is nil.
- Base64 decode errors and unknown printers fail the job with a message naming the problem.

- [ ] **Step 1: Write the failing tests** with the fake spooler (records calls):
  - `TestReceiptOnThermalIsRaw`: printer marked receipt 58 mm, role `receipt` mapped → one `PrintRaw` whose bytes start `1B 40 1D 76 30 00 30 00` (x = 48 bytes).
  - `TestReceiptOnOfficePrinterIsImage`: not a receipt printer → `PrintImage`.
  - `TestUnmappedRoleAsksOnce`: two jobs for role `kitchen` → `Pick` called once, second job uses the stored answer.
  - `TestHTMLWithoutRenderer`: fails with `"html printing is not available"`.
  - `TestUnknownPrinterName`: fails, message contains the name.
- [ ] **Step 2:** Run → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `job: dispatcher`.

### Task 9: Local WebSocket route

**Files:**
- Create: `server/local.go`
- Test: `server/local_test.go`

**Interfaces:**
- Consumes: `store.Store`, `queue.Queue`, `job.Dispatcher.Printers`, `protocol`
- Produces:
  - `type Approver interface { Ask(ctx context.Context, origin string) (store.Decision, error) }` (plan 2's "Allow / Block" prompt)
  - `type Local struct { Store *store.Store; Queue *queue.Queue; Printers func() ([]protocol.PrinterInfo, error); Approver Approver; BridgeVersion string; AskTimeout time.Duration /* default 60s */ }`
  - `func (l *Local) Handler() http.Handler`
  - `func (l *Local) Notify(origin string, s protocol.JobStatus)` (wire as the queue's `notify`; sends to that origin's open connections)

Rules:
- Before upgrading: no `Origin` header → HTTP 403. `Blocked` → 403. `Unknown` → `Approver.Ask` with `AskTimeout`; timeout or error → 403 and nothing stored (Review Focus 4); an answer is stored with `SetSite`. `Allowed` → upgrade.
- Read limit 10 MiB per message (`conn.SetReadLimit`); a bigger message closes the connection with code 1009 (Review Focus 5).
- On connect the server sends `hello` first. `printers.list` → `printers`. `print` → `Target.Validate`, then `Queue.Submit`, reply with the returned `job.status`. Anything else → `error` with code `bad_request`.
- `TouchSite` on each `print`.

- [ ] **Step 1: Write the failing tests** (httptest server, gorilla client, fake approver and fake spooler from Task 8):
  - `TestNoOriginRefused`, `TestBlockedOriginRefused` → 403.
  - `TestUnknownOriginAskedThenRemembered`: approver answers `Allowed` → connected and `hello` received with `Version=="1"`; second connection does not call the approver.
  - `TestAskTimeoutNotRemembered`: approver never answers, `AskTimeout` 50 ms → 403 and `Store.Site(origin).Decision == Unknown`.
  - `TestPrintFlow`: send `print` (kind `raw`, role mapped) → receive `job.status` `queued`, then `done`; fake spooler got the bytes once. Send the same id again → `job.status` `done`, spooler still called once.
  - `TestOversizedMessageClosed`: 11 MiB message → close code 1009.
- [ ] **Step 2:** Run → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `server: local route`.

### Task 10: Bridge assembly, dev runner and protocol guide

**Files:**
- Create: `bridge.go`, `cmd/printbridge-dev/main.go`, `job/filespooler.go`, `docs/PROTOCOL.md`
- Test: `bridge_test.go`

**Interfaces:**
- Consumes: everything above
- Produces:
  - `type Config struct { DataDir string; Spooler job.Spooler; HTML job.HTMLRenderer; Approver server.Approver; Pick job.PickPrinter; Version string; CertFile, KeyFile string }`
  - `type Bridge struct{…}`; `func New(c Config) (*Bridge, error)`; `func (b *Bridge) Run(ctx context.Context) error` (listens on `127.0.0.1:17890`, and `127.0.0.1:17891` with TLS when `CertFile`/`KeyFile` are set; stops on `ctx`); `func (b *Bridge) Store() *store.Store`; `func (b *Bridge) Printers() ([]protocol.PrinterInfo, error)`
  - `job.FileSpooler{Dir string; Names []string}`: lists `Names` as printers; writes raw jobs as `<n>-<printer>.bin`, images as PNG, PDFs as PDF.
  - Dev runner flags: `-data`, `-out`, `-printers "Receipt58,Office"`, `-receipt "Receipt58=58"`, `-allow "http://localhost:8080"` (pre-allowed origins; others are refused, no prompt).

- [ ] **Step 1: Write the failing test** `TestBridgeEndToEnd`: `New` with a `FileSpooler`, a pre-allowed origin and `Receipt58` as a 58 mm receipt printer mapped to role `receipt`; run on the real ports in the test (skip with `t.Skip` if 17890 is in use); connect, send a `receipt` job with a text, a row, `cut` → a `.bin` file appears whose bytes start `1B 40` and end `1D 56 42 00`.
- [ ] **Step 2:** Run → FAIL.
- [ ] **Step 3:** Implement `bridge.go`, `FileSpooler` and the dev runner.
- [ ] **Step 4:** Run `go test ./...` → PASS; `go vet ./...` clean.
- [ ] **Step 5:** Write `docs/PROTOCOL.md`: connecting (address, ports, what a refused site sees), every message with a JSON example, job states, the receipt document's blocks with an example receipt, error codes, the id rule. A stranger should be able to print a receipt from this page alone.
- [ ] **Step 6:** Manual check: run the dev runner, connect with `websocat ws://127.0.0.1:17890 -H 'Origin: http://localhost:8080'` (or a 10-line Go client), send the example receipt from `PROTOCOL.md`, and confirm the `.bin` file appears. Also render the same document through `FileSpooler`'s image path to a PNG and look at it: Sinhala, Tamil and Arabic text are readable.
- [ ] **Step 7:** Commit `bridge: assembly, dev runner, protocol guide`.
