# TraySpool Windows App Implementation Plan (plan 2 of 4)

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The installable Windows 10/11 app: a Flutter tray app with the Go core inside, real Windows
printing (raw, images, PDF, and HTML through WebView2), the "Allow this site?" and "Which printer?" prompts,
a setup script that makes a certificate on each PC, and updates that need no admin rights.

**Architecture:** The Go core is built as a C-ABI DLL (`trayspool_core.dll`) with one JSON channel each way:
calls from the UI and events to it. Behind the DLL, a pure-Go `host` package owns the bridge, job history
and the UI's API, so it is tested on Linux. Windows printing is a Go `winspool` package: winspool.drv for
raw bytes, GDI for pages, PDFium for PDF. Flutter owns the windows and prompts, and hosts an off-screen
WebView2 in C++ in the Windows runner that turns HTML into PDF. A small launcher and a signed update
manifest let the app update itself into a new folder without admin rights.

**Tech Stack:** Go 1.26+ with cgo and `golang.org/x/sys/windows`; Flutter stable 3.50 / Dart 3.14
(`dart:ffi`, `tray_manager`, `window_manager`); WebView2 SDK, linked statically, in C++; PDFium from
`bblanchon/pdfium-binaries`, pinned; Windows PowerShell 5.1 scripts; GitHub Actions `windows-latest` and
`ubuntu-latest`.

**Spec:** `docs/design.md`. The sections that apply: 2 anti-goals, 3, 5.1, 5.2, 5.2a, 5.3, 5.7, 5.8, 5.10
and 6. The public contract is `docs/PROTOCOL.md`. The core's ledger,
`docs/plans/2026-12-15-print-bridge-core-ledger.md`, lists two items this plan must honour: prompts and
`Pick` must close when their context ends, and the rules for `html` URLs.

**Plan series:**
1. Core (done).
2. Windows app (this plan).
3. Server route.
4. Clients and gopos.

## Global Constraints

**Repo and tools**
- Repo `/home/steadyahmad/Apps/projects/invent/printbridge`, module `github.com/hmmdlthf/trayspool`, product
  name **TraySpool**, binaries `trayspool*`. Work on branch `windows-app`. Git stays local unless the owner
  approves a remote.
- Run Go as `PATH=$HOME/sdk/go/bin:$PATH go …` and Flutter as `~/flutter/bin/flutter …`.

**Where things are tested**
- Linux: every Go package, except `winspool`'s Windows files, `autostart`, the cgo export and the launcher.
- Windows-only Go code must still pass `GOOS=windows go vet ./...` on Linux.
- Steps marked **(Windows)** run on the owner's Windows 10/11 x64 PC, not on the build machine. The
  implementer writes the code and tests for them, checks that they compile with `GOOS=windows`, and lists
  the exact commands and the expected result under "Windows checks" in the task report. The controller
  collects these into `docs/windows-checks.md`. They never block the Linux steps. The `windows` CI job
  (Task 13) is still written, for when a remote exists.

**Install, certificate and listening**
- The install is per user:
  - the app in `%LOCALAPPDATA%\Programs\TraySpool` (the "install root");
  - data in `%LOCALAPPDATA%\TraySpool\data`;
  - the certificate in `%LOCALAPPDATA%\TraySpool\tls`;
  - the WebView2 profile in `%LOCALAPPDATA%\TraySpool\webview`.
- The only admin prompt is the one that trusts the certificate. Updates never need admin.
- Never install a CA. The local certificate is a self-signed leaf:
  - CA:false;
  - SAN `IP:127.0.0.1` and `DNS:localhost`;
  - ECDSA P-256, valid 5 years;
  - private key file mode 0600, and the key is never copied off the PC.
- The local route listens on loopback only: 17890 for ws, and 17891 for wss only when the certificate
  files exist. Any address override must be a loopback IP.

**Behaviour**
- A site that was not allowed gets nothing.
- Blocking or removing a site closes its open connections at once (`Revoke`).
- Every prompt ("Allow this site?", "Which printer?") and every HTML render closes itself when the core
  cancels it. An answer that arrives after the cancel is ignored.
- One app instance per Windows session.
- User-facing text is plain English, for example: "TraySpool can't print to Kitchen: the printer is
  offline".
- The release zip stays under 60 MB.

## Review Focus

1. **A prompt while the app is hidden in the tray.** The window comes to the front, on top. If nobody
   answers, the prompt closes when the core gives up, and a late click does nothing. (Task 3 host test,
   Task 10 widget test.)
2. **A printer that is offline, paused or renamed, or whose driver refuses raw data.** The job fails,
   naming the printer and giving a plain reason, and the next job still prints. (Task 4 error test.)
3. **Port 17890 already taken, or the app launched a second time.**
   - Port taken: the app still opens and says so in Settings.
   - Second launch: it brings the first window forward and exits.
   (Task 3 and Task 8 tests; Task 8 Windows check.)
4. **An HTML page that never finishes loading, or that asks for `file://` or the bridge's own ports.** The
   job fails after 30 s with "the page took too long to load", and the blocked resources never load.
   (Task 3 timeout test, Task 11 Windows check.)
5. **An update download that is cut off, tampered with, or holds `..\` paths.** The running version keeps
   working and `current` is unchanged. (Task 12 tests.)

---

### Task 1: Core changes the app needs

**Files:** Modify `protocol/messages.go`, `server/local.go`, `job/dispatch.go`, `store/store.go`,
`bridge.go`, `docs/PROTOCOL.md`. Create `sample-receipt.json` (a copy of the PROTOCOL.md example receipt).
Tests go in the existing `_test.go` files.

**Interfaces (Produces):**
- `job.HTMLRenderer` changes to
  `RenderPDF(ctx context.Context, origin, html, url string, o protocol.Options) ([]byte, error)`. The
  renderer gets the site's origin so relative links resolve against it (Task 11).
- `func (d *Dispatcher) Print(ctx context.Context, origin string, m protocol.Print) error` is everything
  `Run` does after the site check. `Run` becomes the site check plus `Print`.
- `func (s *Store) UnsetRole(role string) error`.
- New `bridge.Config` fields:
  - `OnStatus func(origin string, s protocol.JobStatus)`, called after `local.Notify` for every status;
    nil is allowed.
  - `AskTimeout, PickTimeout time.Duration`, passed through; zero means the defaults.
  - `PlainAddr, TLSAddr string`; empty means the constants. `New` rejects any address whose host is not a
    loopback IP.
- `func (b *Bridge) Revoke(origin string)`.
- `func (b *Bridge) TestPrint(ctx context.Context, printer string) error`. It prints the embedded
  `sample-receipt.json` to that printer and skips the site check and the queue. A receipt printer gets
  ESC/POS; any other printer gets an image.
- `func (b *Bridge) PreviewReceipt(rollMM int) ([]byte, error)` returns the same sample receipt as a PNG at
  that roll width (spec 5.2a, "a preview in the bridge").
- `func protocol.ValidateHTML(origin string, data json.RawMessage) error`:
  - `data` is `{"html": …}` or `{"url": …}`, with exactly one of them non-empty;
  - `html` is at most 5 MiB;
  - `url` is absolute `http` or `https` with the same origin as `origin`, normalised the way the store
    does it.
  - The server calls it for `kind: "html"` and replies `bad_request` with the message.

- [ ] **Step 1: Write the failing tests.**
  - `TestValidateHTML`, a table. These are errors:
    - both fields set;
    - neither set;
    - html of 5 MiB + 1;
    - `file:///c:/x`;
    - `https://other.example/x` from `https://shop.example`.
    These are OK: `https://shop.example/r/1`, and `HTTPS://Shop.Example:443/r` from `https://shop.example`.
  - `TestPrintHTMLOtherOriginRejected` in server: the reply is `bad_request` and nothing is queued.
  - `TestUnsetRole`.
  - `TestOnStatusSeesEveryStatus`: one job gives `queued`, `printing` and `done`, in that order.
  - `TestBridgeRevokeClosesConnection`: close code 1008.
  - `TestTestPrintSkipsSiteCheck`: the FakeSpooler gets one raw job for a receipt printer, with no site
    stored.
  - `TestPreviewReceipt`: a 58 mm preview is a PNG 384 px wide, and 80 mm gives 576 px.
  - `TestNewRejectsNonLoopbackAddr`: `0.0.0.0:0` and `192.168.1.5:0` are rejected; `127.0.0.1:0` is
    accepted.
- [ ] **Step 2:** Run `go test ./...` → the new tests FAIL.
- [ ] **Step 3:** Implement it. Update every existing caller and fake of `RenderPDF`. In PROTOCOL.md's
  `html` section, document the shape rule, the same-origin URL rule and the 5 MiB limit.
- [ ] **Step 4:** Run `go test -race ./...` and `go vet ./...` → PASS.
- [ ] **Step 5:** Commit `core: html rules, test print, revoke and hooks for the app`.

### Task 2: Job history

**Files:** Create `history/history.go` and `history/history_test.go`.

**Interfaces (Produces):**
- `type Entry struct { Origin, ID, State, Error string; At time.Time }`, with JSON tags `origin`, `id`,
  `state`, `error` and `at`.
- `func Open(path string, max int) (*Log, error)`. The app passes `max` 500. A corrupt file is renamed to
  `.bad` and the log starts empty, with no error.
- `func (l *Log) Record(origin string, s protocol.JobStatus) error`:
  - one entry per (origin, id), holding the latest state; an update moves the entry to newest;
  - keeps the newest `max` entries;
  - writes atomically, mode 0600.
- `func (l *Log) List(limit int) []Entry` returns newest first.
- `func (l *Log) Clear() error`.

- [ ] **Step 1: Write the failing tests:**
  - `TestRecordKeepsLatestState`: queued, then printing, then failed "offline" gives one entry with state
    `failed` and error `offline`.
  - `TestCapDropsOldest`: 501 jobs with `max` 500 drop the first.
  - `TestPersists`.
  - `TestCorruptFileSetAside`.
  - `TestListNewestFirst`.
- [ ] **Step 2:** Run → FAIL. **Step 3:** Implement. **Step 4:** `go test -race ./history` → PASS.
- [ ] **Step 5:** Commit `history: capped job history`.

### Task 3: Host, the core behind the app

**Files:** Create:
- `host/host.go` (config, start, stop);
- `host/events.go` (events to the UI, pending requests, cancel);
- `host/api.go` (the `Call` methods);
- `host/suggest.go`;
- tests next to each.

**Interfaces:**
- **Consumes:**
  - from Task 1: `trayspool.New`, `Config` (including `OnStatus`, the timeouts and the addresses), `Run`,
    `Revoke`, `TestPrint`, `Printers` and `Store`;
  - from Task 2: `history.Open`, `Record`, `List` and `Clear`.
- **Produces (`Config`):**
  `type Config struct { DataDir, TLSDir, Version, PlainAddr, TLSAddr string; Spooler job.Spooler; Drivers func() (map[string]string, error); Emit func(event []byte); AutoStart AutoStart; Updates Updates; AskTimeout, PickTimeout, RenderTimeout time.Duration }`.
  - `Drivers` may be nil; it maps printer name to driver name.
  - `AutoStart` and `Updates` may be nil.
  - `RenderTimeout` defaults to 30 s.
- **Produces (interfaces for later tasks):**
  - `type AutoStart interface { Enabled() (bool, error); Set(on bool) error }` (Task 6).
  - `type Updates interface { Status() UpdateStatus; Check(ctx context.Context) error; Apply() error }`
    (Task 12).
  - `type UpdateStatus struct { State, Version, Error string; CheckedAt time.Time }`. `State` is one of
    `off`, `idle`, `checking`, `downloading`, `ready` or `error`.
- **Produces (lifecycle):**
  - `func New(c Config) (*Host, error)`.
  - `func (h *Host) Start() error` builds the bridge, with TLS when `cert.pem` and `key.pem` exist in
    `TLSDir`, and runs it. If a port can't be bound, `Start` returns that error, and `status.startError`
    reads "127.0.0.1:17890 is in use by another program".
  - The host stays usable for every other `Call` after a failed start. `retryStart` tries again.
  - `func (h *Host) Stop()` waits at most 10 s.
- **Produces (`Call`):** `func (h *Host) Call(req []byte) []byte`. The request is
  `{"method":"…","params":{…}}` and the answer is `{"result":…}` or `{"error":"…"}`. An unknown method
  gives the error "unknown method". The methods:

  | Method | Params | Result or effect |
  | --- | --- | --- |
  | `status` | — | `{"version","addrs":[…],"secure":bool,"startError":""}` |
  | `retryStart` | — | tries to start again |
  | `printers` | — | `[{"name","default","receipt","rollMM","roles":[…],"driver","suggestReceipt":bool,"suggestRollMM":int}]` |
  | `setReceipt` | `{"name","rollMM"}` | |
  | `unsetReceipt` | `{"name"}` | |
  | `roles` | — | `{"receipt":"…","kitchen":"…","label":"…","document":"…"}`, with `""` when not set |
  | `setRole` | `{"role","printer"}` | a `printer` of `""` calls `UnsetRole` |
  | `sites` | — | `[{"origin","decision","decidedAt","lastUsedAt"}]` |
  | `setSite` | `{"origin","decision"}` | `blocked` also revokes |
  | `removeSite` | `{"origin"}` | also revokes |
  | `history` | `{"limit"}` | entries |
  | `clearHistory` | — | |
  | `testPrint` | `{"printer"}` | gives up after 60 s |
  | `previewReceipt` | `{"rollMM"}` | `{"png":"<base64>"}` |
  | `autostart` | — | bool |
  | `setAutostart` | `{"on"}` | |
  | `update` | — | `UpdateStatus` |
  | `checkUpdate` | — | |
  | `applyUpdate` | — | |

- **Produces (events):** `func (h *Host) Reply(id int64, payload []byte)` answers a pending request. An
  unknown or cancelled id is ignored. Events go out through `Emit` as JSON, from one goroutine, in order,
  and never while the host holds a lock. Replies are given in brackets:
  - `{"event":"ask","id":N,"origin":"…"}` (reply `{"decision":"allowed"}` or `{"decision":"blocked"}`).
  - `{"event":"pick","id":N,"role":"…","printers":[…]}` (reply `{"printer":"name"}` or `{}`). An empty
    reply fails the job with "no printer was chosen for kitchen jobs".
  - `{"event":"render","id":N,"origin","html","url","options":{…},"pdfPath":"<DataDir>/render/<N>.pdf"}`
    (reply `{"ok":true}` once the PDF is written, or `{"error":"…"}`).
  - `{"event":"cancel","id":N}` goes out when the request's context ends first.
  - `{"event":"job","origin","status":{…}}` goes out for every status, after history has recorded it.
  - `{"event":"sites"}` goes out when the site list changes.
  - `{"event":"update","status":{…}}` goes out when the updater's state changes.
- **Event buffer:** it holds 1024 events. When it is full, `job` and `sites` events are dropped (the UI
  refreshes later); the other events wait.
- **Render:**
  - It waits at most `RenderTimeout`, then reads the PDF (at most 50 MiB) and deletes it.
  - The site sees only "the page took too long to load" or "the page could not be rendered". The detail
    goes to the log.
  - With `TRAYSPOOL_KEEP_RENDER=1` the PDF is kept, for checks.
- **`func SuggestReceipt(name, driver string) (bool, int)`:** a case-insensitive match of name or driver
  against `pos`, `receipt`, `thermal`, `tm-`, `tsp`, `rp-`, `xp-`, `80mm`, `58mm`. The roll is 58 when
  the name or driver contains `58`, otherwise 80.

- [ ] **Step 1: Write the failing tests.** They use FakeSpooler, `127.0.0.1:0` and short timeouts.
  - `TestAskRoundTrip`: a WebSocket from an unknown origin raises `ask`; replying `allowed` delivers
    `hello`.
  - `TestAskCancelThenLateReplyIgnored`: with `AskTimeout` of 100 ms, `cancel` is emitted, a later
    `Reply` changes nothing, and the site is not stored.
  - `TestPickRoundTrip` and `TestPickEmptyReplyFails`.
  - `TestRenderTimeout`: with `RenderTimeout` of 100 ms, the job fails with "the page took too long to
    load" and `cancel` is emitted.
  - `TestRenderReadsAndDeletesPDF`.
  - `TestCallMethods`: a table over every method.
  - `TestStartReportsPortInUse`: listen on a port first; `Start` errors, `status.startError` names the
    port, and `sites` still works.
  - `TestRemoveSiteRevokes`: the open connection gets 1008.
  - `TestJobEventsAndHistory`.
  - `TestSuggestReceipt`, a table: `EPSON TM-T20II Receipt` gives (true, 80); `XP-58` gives (true, 58);
    `HP LaserJet` gives (false, 80).
- [ ] **Step 2:** Run → FAIL. **Step 3:** Implement. **Step 4:** `go test -race ./host` → PASS.
- [ ] **Step 5:** Commit `host: the core behind the app`.

### Task 4: Windows printers and raw printing

**Files:**
- Create `winspool/errors.go` (pure, every OS), `winspool/spooler_windows.go`, `winspool/spooler_other.go`
  (`New` returns "windows only") and `scripts/test-printers.ps1`.
- Tests: `winspool/errors_test.go`, and `winspool/spooler_windows_test.go`, which is skipped unless
  `TRAYSPOOL_PRINTER_TESTS=1`.

**Interfaces (Produces):**
- `type Spooler struct{…}` and `func New() (*Spooler, error)`. It implements `job.Spooler` (images and
  PDF come in Task 5) and adds `Drivers() (map[string]string, error)`.
- **`Printers`:** `EnumPrintersW(PRINTER_ENUM_LOCAL|PRINTER_ENUM_CONNECTIONS, 2)`. `Default` comes from
  `GetDefaultPrinterW`. All strings are UTF-16.
- **`PrintRaw`:**
  - `OpenPrinterW`, then `StartDocPrinterW` (level 1, datatype `RAW`, document name `doc`), then
    `StartPagePrinter`;
  - `WritePrinter` until every byte is written, checking `ctx` between writes;
  - then `EndPagePrinter` and `EndDocPrinter`; `ClosePrinter` always runs.
  - Success means `EndDocPrinter` succeeded.
- **`func describe(op, printer string, errno uint32, status uint32) error`** gives the job error text:
  - missing printer: `printer "X" is not installed`;
  - status bits offline, paused or error: `printer "X" is offline`, `printer "X" is paused` or
    `printer "X" has an error`;
  - `ERROR_INVALID_DATATYPE`: `printer "X" does not accept raw data; turn off "Receipt printer" for it in
    TraySpool`;
  - anything else: `printer "X": <op> failed (<errno text>)`.
- **`scripts/test-printers.ps1`** (idempotent) creates two printers, each on driver `Generic / Text Only`
  with a local port that is a file:
  - `TraySpool Test Raw`, writing to `C:\trayspool-test\raw.prn`;
  - `TraySpool Test Ünïcode කඩේ`, writing to `C:\trayspool-test\unicode.prn`.

- [ ] **Step 1: Write the failing tests:**
  - `TestDescribe`, a table that runs on every OS;
  - **(Windows)** `TestWindowsPrinters`: both test printers are listed, with driver
    `Generic / Text Only`, and the Unicode name round-trips;
  - **(Windows)** `TestWindowsPrintRaw`: bytes `1B 40 … 1D 56 42 00` land in `raw.prn` exactly;
  - **(Windows)** `TestWindowsMissingPrinter` checks the error text.
- [ ] **Step 2:** Run → FAIL. **Step 3:** Implement with `golang.org/x/sys/windows`, without cgo.
- [ ] **Step 4:** On Linux, `go test ./winspool` and `GOOS=windows go vet ./winspool` → PASS.
  **(Windows)** After `scripts/test-printers.ps1`, run
  `TRAYSPOOL_PRINTER_TESTS=1 go test ./winspool` → PASS.
- [ ] **Step 5:** Commit `winspool: printers and raw printing`.

### Task 5: Windows pages: images and PDF

**Files:**
- Create `winspool/layout.go` (pure), `winspool/gdi_windows.go`, `winspool/pdfium_windows.go`,
  `scripts/pdfium.lock`, `scripts/fetch-pdfium.ps1` and `third_party/pdfium/LICENSE`.
- Tests: `winspool/layout_test.go` and the Windows tests, with fixture `winspool/testdata/two-pages.pdf`.

**Interfaces (Produces):** `PrintImage` and `PrintPDF` on `Spooler`.

**Rules (pure, tested on Linux):**
- **`devmodeFields(o protocol.Options)`:**
  - `paperMM [w,h]` sets `dmPaperWidth` and `dmPaperLength` in tenths of a mm, with `DM_PAPERWIDTH` and
    `DM_PAPERLENGTH`;
  - orientation `portrait` is 1 and `landscape` is 2, with `DM_ORIENTATION`;
  - copies are never set in the DEVMODE; TraySpool repeats the pages itself.
- **`imagePlacement(imgW, imgH int, area Rect, dpiX, dpiY int, marginMM float64) []Slice`:**
  - Image pixels are dots at 203 dpi, so the drawn width is `imgW*dpiX/203` device pixels.
  - It is shrunk to fit the printable width less the margins, and never enlarged.
  - The image is drawn at the top left of the margin box.
  - Anything taller than one page continues on further pages, in page-height bands.
- **`fitPage(wPt, hPt float64, area Rect) Rect`:** fit each PDF page into the printable area, keeping its
  aspect ratio, centred across and starting at the top.
  - With no orientation given, the DEVMODE orientation follows the first page (landscape when wider than
    tall).
  - A PDF's own margins are kept; `marginMM` is ignored for PDF.

**Windows side:**
- `CreateDCW("WINSPOOL", name, nil, devmode)`, with the DEVMODE from
  `DocumentPropertiesW(DM_IN_BUFFER|DM_OUT_BUFFER)`.
- `StartDocW`, then for each copy and each page `StartPage`, draw, `EndPage`; then `EndDoc` and
  `DeleteDC`.
- Gray bitmaps go out through `StretchDIBits` with an 8-bit gray palette.
- PDF:
  - `pdfium.dll` is loaded from the executable's folder; `FPDF_InitLibrary` runs once.
  - Each page goes through `FPDF_LoadMemDocument`, `FPDF_LoadPage`, `FPDF_GetPageWidthF` and
    `FPDF_GetPageHeightF`, then `FPDF_RenderPage(hdc, page, x, y, w, h, 0, FPDF_ANNOT|FPDF_PRINTING)`.
  - The PDF bytes stay referenced until `FPDF_CloseDocument`.
  - One mutex guards all PDFium calls.
  - A document that won't load fails with "the PDF could not be read".
- `scripts/pdfium.lock` holds `tag=` and `sha256=` for the newest `pdfium-win-x64.tgz` release at the
  time of implementation. `fetch-pdfium.ps1 -Dest <dir>` downloads it, checks the sha256, and extracts
  `bin/pdfium.dll`.

- [ ] **Step 1: Write the failing tests:**
  - `TestDevmodeFields`.
  - `TestImagePlacement`:
    - a 576-px receipt at 600 dpi on A4 is 1702 px wide on one page;
    - a 3000-px-wide photo is shrunk to the printable width;
    - an image 3 pages tall gives 3 slices.
  - `TestFitPage`.
  - **(Windows)** `TestWindowsPrintImage` and `TestWindowsPrintPDF`: each goes to `TraySpool Test Raw`,
    succeeds, and leaves a non-empty port file.
  - **(Windows)** `TestWindowsBadPDF`.
- [ ] **Step 2:** Run → FAIL. **Step 3:** Implement.
- [ ] **Step 4:** On Linux, `go test ./winspool` and `GOOS=windows go vet ./...` → PASS. **(Windows)** Run
  the gated tests after `fetch-pdfium.ps1 -Dest winspool` → PASS.
- [ ] **Step 5:** Commit `winspool: images and PDF through the driver`.

### Task 6: Certificate tool and start at login

**Files:** Create:
- `tlscert/tlscert.go` and its test;
- `cmd/trayspool-cert/main.go` and its test;
- `autostart/autostart_windows.go` and `autostart/autostart_other.go`, with a Windows-gated test.

**Interfaces (Produces):**
- **`tlscert.Make(dir string, now time.Time) (Info, error)`** writes `cert.pem`, `key.pem` (0600) and
  `cert.cer` (DER, for `Import-Certificate`). It keeps an existing certificate unless `NeedsNew`.
  - The certificate:
    - subject CN `TraySpool local (127.0.0.1)`;
    - a random 128-bit serial;
    - NotBefore of now − 1 h and NotAfter of now + 5 y;
    - KeyUsage DigitalSignature and ExtKeyUsage ServerAuth;
    - `IsCA` false, with BasicConstraintsValid.
  - `Info{Thumbprint string; NotAfter time.Time; Created bool}`. The thumbprint is SHA-1, upper-case hex,
    as Windows shows it.
- `tlscert.Load(dir string) (Info, error)`.
- `tlscert.NeedsNew(dir string, now time.Time) bool` is true when the files are missing, unreadable or
  expire within 30 days.
- **`trayspool-cert make <dir>`** prints the `Info` as JSON. `trayspool-cert show <dir>` prints the
  current one. Either exits 1 with a plain message on error.
- **`autostart`:**
  - `autostart.Adapter{Exe string; Args []string}` implements `host.AutoStart`.
  - It reads and writes `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`, value `TraySpool`, set to
    `"<Exe>" --background`.
  - On other systems it returns `errors.ErrUnsupported`.

- [ ] **Step 1: Write the failing tests:**
  - `TestMakeCertificate` parses the result and checks: CA false, both SANs, P-256, 5 years, and key mode
    0600 on Unix.
  - `TestMakeKeepsGoodCertificate`.
  - `TestNeedsNew`: 29 days left gives true.
  - `TestCertificateServesWSS`: a bridge on `TLSAddr` `127.0.0.1:0` with these files; a wss dial trusting
    only `cert.pem` succeeds for `127.0.0.1` and for `localhost`.
  - `TestCertCLI`.
  - **(Windows)** `TestAutostartRoundTrip`.
- [ ] **Step 2:** Run → FAIL. **Step 3:** Implement. **Step 4:** Tests and the Windows vet → PASS.
- [ ] **Step 5:** Commit `tlscert, autostart: local certificate and start at login`.

### Task 7: The core as a DLL, and its Dart binding

**Files:**
- Create `cmd/trayspool-core/main.go` (cgo, `//export`), `cmd/trayspool-core/config.go` (pure) and
  `include/trayspool_core.h`.
- Run `flutter create --platforms=windows,linux --org dev.trayspool --project-name trayspool app`.
- Create `app/lib/core/core.dart`, `app/lib/core/ffi_core.dart` and `app/lib/core/fake_core.dart`.
- Tests: `cmd/trayspool-core/config_test.go` and `app/test/ffi_core_test.dart` (tag `ffi`).

**Interfaces:**
- **Consumes:** `host` (Task 3), `winspool.New` (Tasks 4 and 5), `tlscert` and `autostart` (Task 6), and
  `job.FileSpooler`.
- **Produces (the C ABI):**

  ```c
  typedef void (*ts_emit_fn)(char *event_json);              /* receiver frees with TS_Free */
  int   TS_Start(const char *config_json, ts_emit_fn emit);  /* 0 ok, 1 already started, 2 bad config */
  char *TS_Call(const char *request_json);                   /* never NULL; free with TS_Free */
  void  TS_Reply(long long id, const char *reply_json);
  void  TS_Stop(void);
  void  TS_Free(char *p);
  ```

- **The `TS_Start` config JSON:** `{"dataDir","tlsDir","version","installRoot","plainAddr","tlsAddr"}`.
  The last three are optional.
  - On Windows the spooler is `winspool.New()`.
  - Elsewhere it is a `FileSpooler` writing to `<dataDir>/out`, with printers `Office` and `Receipt`; this
    is the dev mode.
  - `TS_Start` returns 0 even when the bind fails; the failure shows in `status.startError`.
  - `AutoStart` is `autostart.Adapter` with `Exe` set to `<installRoot>\trayspool-launch.exe` when that
    file exists, and to the running executable otherwise.
  - `emit` is called from the host's event goroutine through a C trampoline. The string is `C.CString`
    and the Dart side frees it.
- **Produces (Dart):** `abstract class Core` with:
  - `Future<void> start(CoreConfig c)`;
  - `Future<dynamic> call(String method, [Map<String, dynamic>? params])`, which throws
    `CoreException(message)` on `{"error"}`;
  - `void reply(int id, Map<String, dynamic> payload)`;
  - `Stream<CoreEvent> get events`;
  - `Future<void> stop()`.
- **`sealed class CoreEvent`:** `AskEvent(id, origin)`, `PickEvent(id, role, printers)`,
  `RenderEvent(id, origin, html, url, options, pdfPath)`, `CancelEvent(id)`, `JobEvent(origin, status)`,
  `SitesChanged()`, `UpdateEvent(status)`.
- **`FfiCore(String libraryPath)`:**
  - `emit` is a `NativeCallable.listener`;
  - `call` runs `TS_Call` inside `Isolate.run`, which opens the library again there, so the UI thread
    never blocks.
- **`FakeCore`:** results per method, `fail(method, message)`, `emit(CoreEvent)` and a `replies` list.

- [ ] **Step 1: Write the failing tests:**
  - `TestParseConfig`: a missing `dataDir` gives 2, and a non-loopback `plainAddr` gives 2.
  - In `ffi_core_test.dart` (skipped unless `TRAYSPOOL_CORE_LIB` is set), against the dev-mode library on
    `127.0.0.1:0`:
    - `status` reports the version;
    - a `dart:io` WebSocket with `Origin: https://shop.example` raises `AskEvent`;
    - `reply(allowed)` delivers `hello`;
    - a receipt sent to printer `Receipt` gives `JobEvent` `done`, and the `out` file starts `1B 40`.
- [ ] **Step 2:** Run → FAIL.
- [ ] **Step 3:** Implement. Install the library in the Flutter build:
  - `app/linux/CMakeLists.txt` installs `app/linux/core/libtrayspool_core.so`;
  - `app/windows/CMakeLists.txt` installs `app/windows/core/trayspool_core.dll` and `pdfium.dll`.
- [ ] **Step 4:** Run:
  - `go test ./cmd/...`;
  - `go build -buildmode=c-shared -o app/linux/core/libtrayspool_core.so ./cmd/trayspool-core`;
  - `TRAYSPOOL_CORE_LIB=$PWD/app/linux/core/libtrayspool_core.so flutter test --tags ffi` (from `app/`).

  All → PASS. **(Windows)** The same with `trayspool_core.dll`, built with MinGW-w64 gcc
  (`CGO_ENABLED=1`) → PASS.
- [ ] **Step 5:** Commit `core dll and dart binding`.

### Task 8: App shell: tray, window, single instance, settings

**Files:**
- Create `app/lib/main.dart`, `app/lib/app.dart`, `app/lib/args.dart`, `app/lib/paths.dart`,
  `app/lib/tray.dart`, `app/lib/pages/settings_page.dart` and `app/assets/tray.ico` and `tray.png`.
- Modify `app/windows/runner/main.cpp`, `app/windows/runner/flutter_window.cpp` and `app/pubspec.yaml`.
- Tests: `app/test/args_test.dart` and `app/test/settings_page_test.dart`.

**Interfaces (Produces):**
- **`AppArgs parseArgs(List<String> args)`** understands:
  - `--background`: start hidden in the tray;
  - `--data-dir <path>`: overrides data, TLS and render folders for tests;
  - `--after-update`.
- **`AppPaths defaultPaths()`:** the folders from the Global Constraints on Windows, and
  `~/.local/share/trayspool/...` on Linux.
- **The window:**
  - title "TraySpool", 900×640, minimum 720×520;
  - closing hides it to the tray (`window_manager` `setPreventClose`).
- **The tray:**
  - tooltip "TraySpool";
  - menu "Open TraySpool" and "Quit";
  - a left click opens the window;
  - "Quit" stops the core, then exits.
- **Navigation:** a rail with Printers, Sites, History and Settings. The first three are placeholders
  until Task 9.
- **Single instance:** C++ in `main.cpp`.
  - Mutex `Local\TraySpool.SingleInstance`. When it is held, find the existing window (class
    `FLUTTER_RUNNER_WIN32_WINDOW`, title "TraySpool"), send it `WM_COPYDATA` "show", and exit 0.
  - With `--after-update`, retry the mutex every 250 ms for up to 45 s first (raised from 15 s in the final review: stopping the old version can take 10 s).
  - The receiving window forwards "show" to Dart on MethodChannel `trayspool/instance`, method `show`.
- **The Settings page:**
  - version and listening addresses;
  - "Secure connections (wss): On" or "Off". When off: "Run the TraySpool setup again to turn this on."
  - the "Start TraySpool when I sign in" switch (`autostart` and `setAutostart`);
  - an updates line from `update`;
  - when `startError` is set, a banner "TraySpool can't receive print jobs: <startError>" with a
    "Try again" button (`retryStart`).

- [ ] **Step 1: Write the failing tests** with `FakeCore`:
  - `parseArgs` cases;
  - the status shows the addresses and the wss off text;
  - the start error banner shows, and "Try again" calls `retryStart`;
  - toggling the switch calls `setAutostart {"on": true}`.
- [ ] **Step 2:** Run `flutter test` → FAIL. **Step 3:** Implement. **Step 4:** `flutter analyze` and
  `flutter test` → PASS.
- [ ] **(Windows)** Check:
  - a second launch brings the first window forward and only one process remains;
  - closing the window keeps the tray icon and the process.
- [ ] **Step 5:** Commit `app: tray, window, single instance, settings`.

### Task 9: Printers, sites and history pages

**Files:** Create `app/lib/pages/printers_page.dart`, `sites_page.dart` and `history_page.dart`, with a
widget test for each.

**Behaviour:**
- **Printers.** One row per printer:
  - name, a "Default" chip and the driver in small text;
  - a "Receipt printer" switch. When it is on, a 58 mm / 80 mm choice, starting from `suggestRollMM`. The
    switch calls `setReceipt` or `unsetReceipt`.
  - When `suggestReceipt` is true and the printer is not a receipt printer: "Looks like a receipt printer".
  - "Test print" calls `testPrint`, then shows "Test page sent to X" or the error.
  - For a receipt printer, "Preview" calls `previewReceipt` and shows the image at that roll width.

  A "Printer for each kind of job" card has Receipts, Kitchen tickets, Labels and Documents, each with a
  dropdown of printers plus "Not set"; changes call `setRole`. Lists refresh on window focus and on the
  refresh button.
- **Sites.** Rows sorted by last use:
  - origin, "Allowed" or "Blocked", and "Last used 5 minutes ago" or "Never";
  - Block / Allow calls `setSite`;
  - Remove asks first ("Remove shop.example? It will have to ask again before it can print.") and then
    calls `removeSite`;
  - the list refreshes on `SitesChanged`;
  - when empty: "No websites have asked to print yet."
- **History.** The newest 100 entries:
  - time, site, job id, and the state in words: Waiting, Printing, Printed, or "Failed: <reason>";
  - it updates live on `JobEvent`;
  - "Clear history" asks first.

- [ ] **Step 1: Write the failing tests:**
  - turning on the receipt switch for `POS-80` calls `setReceipt {"name":"POS-80","rollMM":80}`;
  - a role dropdown calls `setRole`;
  - a test print error is shown;
  - Preview shows the image from `previewReceipt`;
  - Remove → confirm → `removeSite`;
  - Block → `setSite blocked`;
  - history updates on `JobEvent`;
  - the empty states.
- [ ] **Step 2–4:** FAIL → implement → `flutter analyze` and `flutter test` PASS.
- [ ] **Step 5:** Commit `app: printers, sites and history`.

### Task 10: The prompts

**Files:** Create `app/lib/prompts.dart` (`PromptController`, the dialogs and the queue) and
`app/test/prompts_test.dart`.

**Behaviour:**
- **Allow this site (`AskEvent`):**
  - Show and focus the window, always on top while a prompt is open.
  - Text: "**shop.example** wants to print on this computer", with the full origin in small text, then
    "Only allow websites you trust. An allowed website can print without asking again."
  - Buttons "Block" and "Allow". Closing the prompt or pressing Esc sends nothing; the core times out.
- **Which printer (`PickEvent`):**
  - Text: "Which printer should print <receipts | kitchen tickets | labels | documents>?"
  - A radio list of printers with none chosen. "Use this printer" is enabled once one is chosen and
    replies `{"printer": name}`. "Not now" replies `{}`.
- **Order and cancel:** prompts show one at a time in arrival order.
  - `CancelEvent(id)` closes that prompt, or drops it from the queue; it then sends nothing.
  - Once the queue is empty, the window goes back to its earlier state (hidden again if it was hidden),
    with always-on-top off.

- [ ] **Step 1: Write the failing tests:**
  - Allow sends `{"decision":"allowed"}`;
  - a cancel closes the open prompt, and a tap after it sends nothing;
  - pick needs a choice first;
  - Not now sends `{}`;
  - two asks show in order;
  - a cancel of the queued one drops it.
- [ ] **Step 2–4:** FAIL → implement → PASS.
- [ ] **(Windows)** Check: with the app hidden in the tray, a new site connecting brings the prompt in front
  of the browser.
- [ ] **Step 5:** Commit `app: allow-site and choose-printer prompts`.

### Task 11: HTML through WebView2

**Files:**
- Create `app/lib/html_render.dart` with its test, `app/windows/runner/html_renderer.h` and `.cpp`, and
  `app/windows/webview2.cmake`.
- Modify `app/windows/runner/CMakeLists.txt`, `flutter_window.cpp` and `docs/PROTOCOL.md`.

**Interfaces:**
- **Dart.** On `RenderEvent`, call MethodChannel `trayspool/html` method `render` with
  `{id, origin, html, url, pageWidthIn, pageHeightIn, marginIn, landscape, pdfPath, timeoutMs: 30000}`.
  - Success replies `{"ok":true}`; a `PlatformException` replies `{"error": message}`.
  - `CancelEvent` calls `cancel {id}`.
  - When the channel is missing (Linux), reply `{"error":"html printing is not available on this system"}`.
- **`renderArgs(options)` (pure):**
  - `paperMM` is converted to inches; absent means A4 (8.27 × 11.69 in);
  - `marginMM` above 0 is used as given; otherwise 10 mm;
  - `landscape` is set from `orientation`.
- **C++.**
  - **Setup:**
    - One hidden popup window, never shown, hosts one WebView2 controller, created on first use with its
      user data folder in `…\TraySpool\webview`. Use `IsVisible(FALSE)`.
    - One render at a time; a second one gets "busy".
    - Settings: scripts on; script dialogs, dev tools, context menus and the status bar off.
  - **Blocking:** a `WebResourceRequested` filter `*` answers 403 for:
    - any scheme other than `http` and `https`;
    - `127.0.0.1`, `localhost` and `[::1]` on ports 17890 and 17891.

    `NavigationStarting` cancels every navigation after the job's first.
  - **Markup:** write it to `…\webview\pages\<id>\index.html`. Insert `<base href="<origin>/">` when the
    markup has none. Map the `pages` folder to the virtual host `trayspool-page.invalid` and navigate to
    `https://trayspool-page.invalid/<id>/index.html`. Delete the folder afterwards.
  - **URL:** `Navigate(url)`.
  - **Printing:** on a successful `NavigationCompleted`, call `PrintToPdf(pdfPath, settings)` with:
    - page width and height and the four margins in inches, and the orientation;
    - backgrounds on, header and footer off.
  - **Errors and cancel:**
    - a navigation failure gives "the page could not be loaded";
    - the timeout stops the page, goes to `about:blank`, and gives "the page took too long to load";
    - cancel does the same without a reply.
  - **No WebView2 Runtime:** "html printing needs the Microsoft Edge WebView2 Runtime". The Settings page
    then shows a notice with the download link `https://go.microsoft.com/fwlink/p/?LinkId=2124703`.
  - **The SDK:** `webview2.cmake` downloads the `Microsoft.Web.WebView2` NuGet package (pinned version and
    SHA-256) and links `WebView2LoaderStatic.lib`. Callbacks use WRL.
- **PROTOCOL.md** `html` section:
  - a URL is fetched without the user's browser cookies, so send markup for pages behind a login;
  - relative links in markup resolve against the site;
  - scripts run;
  - 30 s load limit;
  - default A4 with 10 mm margins;
  - the WebView2 Runtime requirement.

- [ ] **Step 1: Write the failing Dart tests:**
  - `renderArgs` cases;
  - success and failure reply payloads, with a mocked channel;
  - the Linux "not available" reply.
- [ ] **Step 2–4:** FAIL → implement → `flutter test` PASS.
- [ ] **(Windows)** Checks. Send `html` jobs with the Task 13 smoke tool, or the dev client built for
  Windows, with `TRAYSPOOL_KEEP_RENDER=1`:
  1. Markup with Sinhala text prints to `TraySpool Test Raw` → `done`.
  2. Markup with `@page { size: 80mm 150mm }` and no `paperMM`: record the kept PDF's first page size. If
     WebView2 ignores `@page`, PROTOCOL.md says sites must send `paperMM`.
  3. Markup with `<img src="file:///C:/Windows/win.ini">` and `<img src="http://127.0.0.1:17890/">` →
     `done`, with both requests blocked (as logged).
  4. A URL on the job's origin that never answers → `failed` "the page took too long to load" after
     about 30 s.
- [ ] **Step 5:** Commit `app: html printing through webview2`.

### Task 12: Updates and the launcher

**Files:**
- Create `update/update.go`, `update/layout.go` (pure launcher logic) and their tests;
  `cmd/trayspool-launch/main.go` (`-H windowsgui` build); and `cmd/trayspool-release/main.go` with its
  test.
- Modify `cmd/trayspool-core/main.go` (wire the updater), `app/lib/pages/settings_page.dart` and
  `.gitignore` (add `*.private`).

**Interfaces (Produces):**
- **The manifest `latest.json`:**
  `{"version":"0.2.0","url":"https://…/trayspool-0.2.0-windows-x64.zip","sha256":"<hex>","signature":"<base64>"}`.
  The signature is ed25519 over the bytes `"trayspool-update\n" + version + "\n" + url + "\n" + sha256`.
- **The updater:** `update.New(Config{Root, Current, ManifestURL string; PublicKey ed25519.PublicKey; Client *http.Client}) *Updater`,
  implementing `host.Updates`.
- **When it is off:** `Status` is `off` when the key is empty, `Root` is empty, or the running exe is not
  inside `<Root>\app-*`.
- **The key:** `update.PublicKeyBase64` is set with `-ldflags -X` on the DLL build.
- **`Check`:**
  1. Fetch the manifest (≤ 64 KiB) and check the signature; continue only when its version is newer
     (semver).
  2. Download to `<Root>\download\<version>.zip` (≤ 150 MiB) and check the sha256.
  3. Extract to `<Root>\app-<version>.tmp`. Refuse `..`, absolute paths and links; the total extracted size
     must stay ≤ 400 MiB; the folder must hold `trayspool.exe`.
  4. Rename it to `app-<version>` and set state `ready`.

  `Check` never touches `current`.
- **`Apply`** writes `<Root>\current` atomically as `app-<version>`, starts
  `<Root>\trayspool-launch.exe --after-update` detached, and returns; the UI then quits.
- **The host schedule:** the first check runs 1 minute after start, then every 24 h. `checkUpdate` runs one
  now.
- **The launcher** (`update/layout.go`):
  - `ReadCurrent(root) (string, error)` requires `^app-\d+\.\d+\.\d+$` and an existing `trayspool.exe`.
    Otherwise it falls back to the newest valid `app-*`.
  - `Cleanup(root, keep string)` deletes the other `app-*` folders, `*.tmp` folders and old downloads, and
    ignores files that are in use.
  - `trayspool-launch.exe` starts `<root>\<current>\trayspool.exe` with its own arguments, runs Cleanup,
    and exits.
- **The release tool:**
  - `trayspool-release keygen <dir>` writes `update-key.private` (0600) and prints the public key in
    base64.
  - `trayspool-release manifest -key … -version … -url … -zip …` writes `latest.json`.
  - The private key stays with the owner and is never committed.
- **Settings page:** the update state in words, "Check now", and, when an update is ready,
  "Restart to update" (`applyUpdate`, then quit).

- [ ] **Step 1: Write the failing tests** (they use `httptest`):
  - `TestCheckDownloadsAndVerifies`;
  - `TestBadSignature`, `TestBadSHA`, `TestZipSlip`, `TestZipTooBig`, `TestInterruptedDownload` and
    `TestNotNewer`: each leaves `current` unchanged;
  - `TestOffWithoutKey`;
  - `TestApplyWritesCurrent`;
  - `TestReadCurrentFallback` and `TestCleanupKeepsCurrent`;
  - `TestReleaseSignVerifyRoundTrip`;
  - a Settings widget test for the "Restart to update" button.
- [ ] **Step 2–4:** FAIL → implement → `go test -race ./...`, `GOOS=windows go vet ./...` and
  `flutter test` PASS.
- [ ] **Step 5:** Commit `update: signed self-update and launcher`.

### Task 13: Build, install scripts, CI and docs

**Files:** Create:
- `scripts/build-windows.ps1`;
- `install/install.ps1`, `install/trust-cert.ps1`, `install/uninstall.ps1`,
  `install/Install TraySpool.cmd` and `install/Uninstall TraySpool.cmd`;
- `cmd/trayspool-smoke/main.go`;
- `.github/workflows/ci.yml`;
- `docs/windows-checklist.md`.

Modify `README.md`.

**Behaviour:**
- **`build-windows.ps1 -Version X [-UpdateKey <base64>]`:**
  1. Build the DLL (version and key through ldflags) and fetch PDFium into `app/windows/core`.
  2. Build `trayspool-launch.exe` (`-H windowsgui`) and `trayspool-cert.exe`.
  3. Run `flutter build windows --release`.
  4. Assemble `dist/TraySpool-X/`: the install files, the launcher, the cert tool, and `app-X/` (the
     Flutter Release folder).
  5. Zip it to `dist/trayspool-X-windows-x64.zip`. The build fails when the zip is over 60 MB.
- **`install.ps1`** runs as the user. It is safe to run again to repair or upgrade, and it prints a
  plain-English summary at the end. Steps:
  1. Stop a running TraySpool from the install root.
  2. Copy the files into the install root, write `current`, and run `Unblock-File` on them.
  3. Run `trayspool-cert make` into the TLS folder.
  4. If the thumbprint is not already in `Cert:\LocalMachine\Root`, run `trust-cert.ps1` through
     `Start-Process powershell -Verb RunAs -Wait`. This is the one admin prompt. If it is declined, go on
     and report "Secure connections: off".
  5. Write the Run value and a Start-menu shortcut, both pointing at the launcher with `--background`.
  6. Start the launcher.
- **`trust-cert.ps1 -CerPath`** imports the certificate into `LocalMachine\Root`. It removes older
  certificates with subject `CN=TraySpool local (127.0.0.1)` and a different thumbprint.
- **`uninstall.ps1`:**
  - stops the app;
  - removes the Run value, the shortcut and the install root;
  - removes the certificates with that subject (elevated, one prompt);
  - removes data only with `-RemoveData`.
- **The `.cmd` wrappers** run `powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0….ps1"`, then
  `pause`.
- **`trayspool-smoke -app <exe> -printer "TraySpool Test Raw" -port-file C:\trayspool-test\raw.prn`:**
  1. Make a temporary `--data-dir` whose `settings.json` allows `https://smoke.test`, maps role `receipt`
     to the printer, and marks it an 80 mm receipt printer.
  2. Start the app with `--background` and wait for the port.
  3. Send the PROTOCOL.md example receipt by role → `done` within 30 s. The port file starts `1B 40` and
     ends `1D 56 42 00`.
  4. Send an `html` markup job → `done`.
  5. Send an `html` URL on another origin → `bad_request`.
  6. Stop the app. Exit non-zero on any failure.
- **CI (`ci.yml`):**
  - Job `linux`:
    - `go vet ./...` and `go test -race ./...`;
    - `GOOS=windows go vet ./...`;
    - `flutter analyze` and `flutter test`;
    - build the `.so` and run `flutter test --tags ffi`.
  - Job `windows`:
    - Go, Flutter (stable 3.50) and MinGW gcc (install it with `choco install mingw` when it is not on
      the runner);
    - `test-printers.ps1`;
    - `TRAYSPOOL_PRINTER_TESTS=1 go test ./...`;
    - `build-windows.ps1`;
    - the DLL `ffi` test and `trayspool-smoke`;
    - upload the zip as an artifact.
- **`docs/windows-checklist.md`** lists the manual checks on a real PC with a thermal printer:
  - installing from the zip: the "More info → Run anyway" warning, then one admin prompt;
  - the tray icon;
  - the prompt in front of the browser;
  - receipts:
    - an 80 mm receipt with Sinhala, Tamil and Arabic, the cut, and the drawer opening;
    - the same receipt on an office printer, about 72 mm wide;
  - an HTML invoice compared with Chrome's print dialog;
  - sites:
    - Block → 403;
    - Remove → the open connection is closed;
  - an unplugged printer → "failed", naming the printer;
  - a restart → the app starts hidden at sign-in;
  - an update from one version to the next;
  - uninstall → no TraySpool certificate in `certlm.msc` Trusted Root.
- **README:**
  - **Install:** unzip, double-click "Install TraySpool". Explain what the one admin prompt does: it trusts
    a certificate made on this PC for `127.0.0.1` only, never a certificate authority.
  - **Uninstall.**
  - **Building from source.**
  - **Releasing:** build in CI, then the owner signs `latest.json` with `trayspool-release` and attaches it
    to the release.

- [ ] **Step 1:** Write the smoke tool and its pure helpers, with a test that builds `settings.json` in the
  store's format. Run → FAIL, then implement → PASS.
- [ ] **Step 2:** Write the scripts, the workflow, the checklist and the README.
- [ ] **Step 3: Check.**
  - On Linux: `go test ./...`, `GOOS=windows go vet ./...`, and the PowerShell files parse with
    `pwsh -NoProfile -Command "[ScriptBlock]::Create((Get-Content -Raw <file>))"` when `pwsh` is available.
  - **(Windows)** The whole `windows` CI job passes; the zip is under 60 MB; a clean install and uninstall
    on Windows 10 or 11 pass the checklist's install and uninstall items.
- [ ] **Step 4:** Commit `build, install scripts, ci and docs for windows`.
