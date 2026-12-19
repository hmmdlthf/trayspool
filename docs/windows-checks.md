# Windows checks

The checks that can only run on Windows, collected from the "Windows checks" of every task of
plan 2 (`docs/plans/2026-12-15-trayspool-windows-app.md`). Run them in order on a Windows 10 or 11
x64 PC: build first, then install, then each feature. "(T4.2)" names the task and its check.
Write down the result of every item; where an item says "record", put the value here.

The short manual checklist for a release, with a thermal printer, is
[windows-checklist.md](windows-checklist.md).

All commands are Windows PowerShell 5.1, from the repository root unless a step says otherwise.
"Elevated" means a PowerShell started with "Run as administrator"; everything else runs as the
normal user.

## 0. Tools

- Go 1.26+, Flutter 3.50 (stable) with Visual Studio 2022's "Desktop development with C++", Git.
- MinGW-w64 gcc on `PATH`, for cgo: for example `winget install BrechtSanders.WinLibs.POSIX.UCRT`
  (or `choco install mingw`). `gcc --version` and `objdump --version` both answer.
- `$repo` below is the repository folder: `$repo = (Get-Location).Path`.

## 1. Test printers (T4.1)

1. Elevated: `powershell -ExecutionPolicy Bypass -File scripts\test-printers.ps1`
   - Expected: "Added printer 'TraySpool Test Raw' -> C:\trayspool-test\raw.prn" and the same for
     'TraySpool Test Ünïcode කඩේ' (the console may show boxes for the Sinhala).
   - Run it again: both lines say "... is ready".
   - `Get-Printer | ? Name -like 'TraySpool Test*' | ft Name,DriverName,PortName` lists both, with
     `Generic / Text Only` and the two `.prn` ports.
2. For the ffi test (T7.3), also elevated:
   ```powershell
   Add-PrinterPort -Name "C:\trayspool-test\receipt.prn"
   Add-Printer -Name Receipt -DriverName "Generic / Text Only" -PortName "C:\trayspool-test\receipt.prn"
   ```
   Remove it at the end: `Remove-Printer Receipt; Remove-PrinterPort "C:\trayspool-test\receipt.prn"`.

## 2. Go tests on Windows

1. **Host (T3.1, T3.2).** `go test ./host` → `ok`. `go test -run TestStartReportsPortInUse -v ./host`
   → `--- PASS: TestStartReportsPortInUse` (a taken port gives "127.0.0.1:<port> is in use by
   another program").
2. **Raw printing (T4.2, T4.3).**
   `$env:TRAYSPOOL_PRINTER_TESTS = '1'; go test -v -run 'TestWindows|TestDescribe' ./winspool`
   - `TestWindowsPrinters`, `TestWindowsPrintRaw`, `TestWindowsMissingPrinter` and `TestDescribe`
     PASS (none SKIP).
   - `Format-Hex C:\trayspool-test\raw.prn` starts `1B 40` and ends `1D 56 42 00`.
   - Then `Remove-Item Env:TRAYSPOOL_PRINTER_TESTS; go test ./winspool -v`: the `TestWindows*`
     printer tests SKIP and `TestDescribe` passes.
3. **Paused printer (T4.4, optional, Review Focus 2).** Pause "TraySpool Test Raw" (Settings >
   Printers > Open queue > Printer > Pause Printing), then
   `$env:TRAYSPOOL_PRINTER_TESTS = '1'; go test -v -run TestWindowsPrintRaw ./winspool`
   → FAIL with `PrintRaw: printer "TraySpool Test Raw" is paused`. Resume it: the test passes again.
4. **PDFium (T5.1).** `powershell -ExecutionPolicy Bypass -File scripts\fetch-pdfium.ps1 -Dest winspool`
   - Prints "Downloading https://github.com/bblanchon/pdfium-binaries/releases/download/chromium/8206/pdfium-win-x64.tgz",
     then "pdfium.dll (chromium/8206) is in ...\winspool".
   - `winspool\pdfium.dll` exists, about 5-6 MB; `git status` does not list it.
   - If it throws "has SHA-256 X, but pdfium.lock expects Y", record both values.
5. **Pages (T5.2, T5.3).** `$env:TRAYSPOOL_PRINTER_TESTS = '1'; go test -v -run 'TestWindows' ./winspool`
   - PASS, not SKIP: TestWindowsPrinters, TestWindowsPrintRaw (both subtests),
     TestWindowsMissingPrinter, TestWindowsPrintImage, TestWindowsPrintPDF, TestWindowsBadPDF,
     TestWindowsPDFiumMissing, TestWindowsPDFiumPath. TestWindowsRawToMicrosoftPrintToPDF SKIPs.
   - `Format-Hex C:\trayspool-test\unicode.prn` starts `1B 40` and ends `1D 56 42 00`.
   - After `go test -run TestWindowsPrintPDF ./winspool`, `(Get-Item C:\trayspool-test\raw.prn).Length`
     is greater than 0 (Generic / Text Only drops graphics; a few bytes are enough).
   - Optional visual check: print the same to "Microsoft Print to PDF". The image is a left-to-right
     gray ramp, 5 mm from the top left, on two pages; the PDF is two A4 pages reading
     "TraySpool test page 1" and "...2".
6. **Without the variable (T5.4).** `Remove-Item Env:TRAYSPOOL_PRINTER_TESTS; go test ./winspool -v`
   → the printer tests SKIP; TestWindowsPDFiumMissing, TestWindowsPDFiumPath and the layout tests PASS.
7. **PDFium missing (T5.5).** Rename `winspool\pdfium.dll`, run
   `$env:TRAYSPOOL_PRINTER_TESTS = '1'; go test -v -run TestWindowsPrintPDF ./winspool`
   → FAIL with `PrintPDF: PDF printing is not available: pdfium.dll is missing`. Rename it back.
8. **Raw to Microsoft Print to PDF (T5.6, optional).**
   `$env:TRAYSPOOL_MSPDF_TEST = '1'; go test -v -run TestWindowsRawToMicrosoftPrintToPDF ./winspool`
   - Record the logged line `PrintRaw to Microsoft Print to PDF: ...` here. Expected: the
     "does not accept raw data" message (ERROR_INVALID_DATATYPE).
   - If Windows opens a "Save Print Output As" dialog instead, cancel it and record that.
9. **Custom paper and the PDFium lock (T5.7).**
   `$env:TRAYSPOOL_PRINTER_TESTS = '1'; go test -v -run 'TestWindowsCustomPaper|TestWindowsPDFiumLockCancel' ./winspool`
   - Both PASS. Record the two `paperMM ...: printable ... mm` lines. With a driver that honours
     custom sizes, the `[80 200]` line reads about 80 mm wide.
   - Generic / Text Only may report the same size for both. If so, run it once more with
     `testRawPrinter` pointed at a real or PDF printer and record the result.
10. **Start at sign-in and the certificate tool (T6.1-T6.3).**
    - `go test ./autostart -run TestAutostartRoundTrip -v` → PASS (it uses the value
      `TraySpoolTest` and cleans up; the real `TraySpool` value is untouched).
    - `go run ./cmd/trayspool-cert make $env:TEMP\ts-tls` → JSON with Thumbprint, NotAfter,
      `"Created":true`. `Import-Certificate -FilePath $env:TEMP\ts-tls\cert.cer -CertStoreLocation Cert:\CurrentUser\Root`
      (confirm the prompt) shows the same thumbprint. Remove it again:
      `Remove-Item Cert:\CurrentUser\Root\<thumbprint>`.
    - `go test ./tlscert ./cmd/trayspool-cert` → ok (the key-mode check skips on Windows).

## 3. Core DLL and the app, by hand (T7, T8.1, T11.0)

1. **DLL (T7.1).**
   ```powershell
   $env:CGO_ENABLED = "1"; $env:CC = "gcc"
   go build -buildmode=c-shared -ldflags "-extldflags=-static" -o app\windows\core\trayspool_core.dll .\cmd\trayspool-core
   ```
   - Exits 0; `app\windows\core\trayspool_core.dll` and `trayspool_core.h` exist.
   - `objdump -p app\windows\core\trayspool_core.dll` exports TS_Call, TS_Free, TS_Reply, TS_Start,
     TS_Stop.
   - `objdump -p app\windows\core\trayspool_core.dll | findstr "DLL Name"` lists only system and
     UCRT DLLs (KERNEL32.dll, msvcrt.dll or api-ms-win-crt-*.dll, WS2_32.dll, ADVAPI32.dll, ...):
     no libgcc, libwinpthread or other MinGW runtime DLL. Record the list.
2. **Go command tests (T7.2).** `go test ./cmd/...` → `ok` for all (TestNewHostDevMode skips on
   Windows).
3. **Dart binding against the DLL (T7.3).** With the `Receipt` printer from 1.2, from `app\`:
   ```powershell
   Remove-Item C:\trayspool-test\receipt.prn -ErrorAction SilentlyContinue
   $env:TRAYSPOOL_CORE_LIB = "$PWD\windows\core\trayspool_core.dll"
   $env:TRAYSPOOL_TEST_PRN = "C:\trayspool-test\receipt.prn"
   flutter test --tags ffi
   ```
   → `+6: All tests passed!`; `receipt.prn` starts `1B 40`.
4. **Flutter build (T7.4, T8.1, T11.0).** Copy `winspool\pdfium.dll` into `app\windows\core\`, then
   from `app\`: `flutter build windows`.
   - Succeeds. The log shows the WebView2 package downloading once (hash accepted); if CMake
     reports a hash mismatch, record both values. Record any MSVC error in `html_renderer.cpp`
     verbatim.
   - `build\windows\x64\runner\Release\` has `trayspool.exe`, `trayspool_core.dll`, `pdfium.dll`,
     the nativeapi DLL (`cnativeapi.dll`) and `data\flutter_assets\assets\tray.ico`, and **no**
     `WebView2Loader.dll`.

## 4. Release build (T13)

1. **Build the zip.**
   `powershell -ExecutionPolicy Bypass -File scripts\build-windows.ps1 -Version 1.0.0`
   - It warns "No -UpdateKey: this build will not update itself", prints
     "trayspool_core.dll imports: ..." (only system and UCRT DLLs; it fails if libgcc or
     libwinpthread appear; without objdump it only warns, but fails with `-RequireImportCheck`
     or when `$env:CI` is set), fetches PDFium and its licences, builds the app, prints
     "Visual C++ runtime from ...\VC\Redist\MSVC\<version>\x64\Microsoft.VC143.CRT", and ends with
     "Built ...\dist\trayspool-1.0.0-windows-x64.zip (NN MB)", its SHA-256, the manifest URL
     `https://github.com/hmmdlthf/trayspool/releases/latest/download/latest.json` and "Updates: off".
   - Record the size: it must be under 60 MB (the script fails above that).
   - If it fails on a licence step ("no licence file found for ..."), record the message and the
     folder's file list.
2. **What the zip holds.** `dist\TraySpool-1.0.0\` has `Install TraySpool.cmd`,
   `Uninstall TraySpool.cmd`, `install.ps1`, `trust-cert.ps1`, `uninstall.ps1`,
   `trayspool-launch.exe`, `trayspool-cert.exe` and `app-1.0.0\`.
   - `app-1.0.0\` has `trayspool.exe`, `trayspool_core.dll`, `pdfium.dll`, `cnativeapi.dll`,
     `flutter_windows.dll`, `msvcp140.dll`, `vcruntime140.dll`, `vcruntime140_1.dll`, `data\` and
     `licenses\` (which also has `msvc\README.txt`, plus any licence file found in the redist
     folder: record whether there was one).
   - `app-1.0.0\licenses\` has `pdfium\LICENSE` plus PDFium's bundled licences, `webview2\`,
     `cnativeapi\`, `nativeapi\`, `go\go\LICENSE` and one `go\<module>\` folder per Go module,
     `fonts\OFL.txt`, `flutter\`, `dart\` and `README.txt`.
   - `Add-Type -AssemblyName System.IO.Compression.FileSystem; [IO.Compression.ZipFile]::OpenRead("$repo\dist\trayspool-1.0.0-windows-x64.zip").Entries | select -First 5 FullName`
     → names start `TraySpool-1.0.0/` and use `/`.
3. **With an update key.** `go run ./cmd/trayspool-release keygen C:\keys` (keep
   `C:\keys\update-key.private` offline; never commit it), then
   `powershell -ExecutionPolicy Bypass -File scripts\build-windows.ps1 -Version 1.0.0 -UpdateKey <public key>`
   → ends with "Updates: on". Section 7 uses this build.
4. **Smoke test.** Quit any running TraySpool, then:
   ```powershell
   go run ./cmd/trayspool-smoke -app "$repo\dist\TraySpool-1.0.0\app-1.0.0\trayspool.exe" -printer "TraySpool Test Raw" -port-file C:\trayspool-test\raw.prn
   ```
   → `ok: the app is listening on 127.0.0.1:17890`, `ok: the example receipt printed by role as
   ESC/POS`, `ok: the html markup job printed`, `ok: an html URL on another site was refused`, then
   `trayspool-smoke: PASS`, exit code 0. No window and no prompt appear.
5. **CI.** Once the repository has a remote: the `linux` and `windows` jobs of
   `.github/workflows/ci.yml` pass, and the `windows` job uploads `trayspool-0.0.0-windows-x64`.

## 5. Install (T13)

Use the zip from 4.1 or 4.3. Make sure no development copy of TraySpool is running.

1. Download or copy the zip, right-click > Extract All, and double-click **Install TraySpool**.
   - If the zip came from the internet: SmartScreen's "More info" > "Run anyway".
   - One UAC prompt for "Windows PowerShell". Click "Show more details": the program is
     `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe` with
     `-NoProfile -ExecutionPolicy Bypass -EncodedCommand <long base64>`, and no `-File` (the
     elevated PowerShell reads no file). Say Yes.
   - The window ends with "TraySpool 1.0.0 is installed and running", "Starts at sign-in: yes" and
     "Secure connections: on (wss://127.0.0.1:17891)", then "Press any key to continue".
2. Files and settings:
   ```powershell
   $root = "$env:LOCALAPPDATA\Programs\TraySpool"
   Get-ChildItem $root | select Name
   Get-Content "$root\current"
   Get-ItemProperty HKCU:\Software\Microsoft\Windows\CurrentVersion\Run | select TraySpool
   Test-Path "$([Environment]::GetFolderPath('Programs'))\TraySpool.lnk"
   Get-Item "$root\trayspool-launch.exe" -Stream Zone.Identifier -ErrorAction SilentlyContinue
   ```
   - `$root` holds `app-1.0.0`, `current`, `trayspool-launch.exe`, `trayspool-cert.exe`,
     `trust-cert.ps1`, `uninstall.ps1`, `Uninstall TraySpool.cmd`.
   - `current` is `app-1.0.0`.
   - The Run value is `"C:\Users\<you>\AppData\Local\Programs\TraySpool\trayspool-launch.exe" --background`.
   - The shortcut exists; the Zone.Identifier line prints nothing (the files are unblocked).
   - Quit TraySpool from the tray and start it from the Start menu → the window opens (the
     shortcut has no `--background`; only the Run value has it).
3. The certificate:
   ```powershell
   & "$root\trayspool-cert.exe" show "$env:LOCALAPPDATA\TraySpool\tls"
   Get-ChildItem Cert:\LocalMachine\Root | ? Subject -eq 'CN=TraySpool local (127.0.0.1)' | fl Thumbprint,NotAfter
   Get-ChildItem Cert:\CurrentUser\Root | ? Subject -eq 'CN=TraySpool local (127.0.0.1)'
   ```
   - Exactly one LocalMachine certificate, with the thumbprint `show` prints.
   - Nothing in CurrentUser\Root (besides one you left from 2.10).
4. Running: `Get-Process trayspool | select Path` → under `$root\app-1.0.0\`.
   `Get-NetTCPConnection -State Listen -LocalPort 17890,17891` → both on 127.0.0.1 only.
   Settings shows Version 1.0.0.
5. Run **Install TraySpool** again → no UAC prompt; the same summary; still one certificate; the
   app runs again (one `trayspool.exe`).
6. Decline: remove the certificate (elevated:
   `Get-ChildItem Cert:\LocalMachine\Root | ? Subject -eq 'CN=TraySpool local (127.0.0.1)' | Remove-Item`),
   run **Install TraySpool**, and say No → "Secure connections: off (the admin prompt was
   declined)", and the app still runs and prints over `ws://`. Run it again and say Yes.
7. A bad certificate never reaches the prompt: quit TraySpool, remove the trusted certificate
   (elevated, by the thumbprint from 5.3: `Remove-Item Cert:\LocalMachine\Root\<thumbprint>`), and
   replace `$env:LOCALAPPDATA\TraySpool\tls\cert.cer` with any other certificate file (for
   example one exported from `certmgr.msc`). Run **Install TraySpool** → no UAC prompt;
   "Secure connections: off (the certificate file does not match the certificate that was made)".
   Delete the whole `tls` folder and run it again → a new certificate, one prompt, "on".
8. A replaced certificate is untrusted: note the thumbprint from 5.3, quit TraySpool and delete
   only `$env:LOCALAPPDATA\TraySpool\tls\cert.pem` (keep `cert.cer`), so `trayspool-cert make`
   makes a new certificate. Run **Install TraySpool** → one prompt; afterwards only the new
   thumbprint is in `Cert:\LocalMachine\Root` (the old one was removed by its thumbprint), and
   `tls\previous-thumbprints.txt` is gone.
9. Two Windows users (optional): sign in as a second user, install there too. Each user's
   `trayspool-cert show` thumbprint is in `Cert:\LocalMachine\Root` (two TraySpool certificates).
   Uninstall as the second user → only that user's thumbprint is removed; the first user's
   `wss://127.0.0.1:17891` still works.
10. Clean PC: in Windows Sandbox (it has no Visual C++ redistributable), or on a VM where
    `Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\VisualStudio\14.0\VC\Runtimes\x64' -ErrorAction SilentlyContinue`
    prints nothing, install from the zip → TraySpool starts, the tray icon appears and the window
    opens from the Start menu (no "VCRUNTIME140.dll was not found" or "MSVCP140.dll" error).
11. Upgrade by installer: build 1.0.1 (4.1 with `-Version 1.0.1`) and install it over 1.0.0 →
   `$root` holds `app-1.0.1` only, `current` is `app-1.0.1`, Settings shows 1.0.1, and the allowed
   sites and history are kept.

## 6. The app (T8-T11)

Run the installed app (section 5) unless a step builds its own. To start it by hand:
`& "$env:LOCALAPPDATA\Programs\TraySpool\trayspool-launch.exe"` (add `--background` to start
hidden). Quit it from the tray before steps that start it differently.

### Window and tray (T8)

1. **Window and tray (T8.2).** A window titled "TraySpool" opens at about 900x640 and can't be
   resized below 720x520. The tray icon has the tooltip "TraySpool"; right-click shows
   "Open TraySpool" and "Quit". Settings shows the version, `127.0.0.1:17890` (and
   `127.0.0.1:17891` when the certificate exists) and the wss line.
2. **Closing hides to the tray (T8.3).** Click X: the window goes, the tray icon stays, and
   `Get-Process trayspool` still shows one process. Left-click the icon → the window comes to the
   front. Close it again; "Open TraySpool" from the menu → it comes back.
3. **Second launch (T8.4, Review Focus 3).** With the app running, start it again → the first
   window comes to the front, focused; `(Get-Process trayspool).Count` → `1` after about 3 s.
4. **Background start (T8.5).** Quit, then start with `--background` → no window, tray icon
   appears; a click on it opens the window.
5. **Quit (T8.6).** Tray > Quit → icon gone, `Get-Process trayspool` returns nothing,
   `Get-NetTCPConnection -LocalPort 17890 -State Listen` → nothing.
6. **--after-update waits (T8.7).** With the app running:
   ```powershell
   $exe = "$env:LOCALAPPDATA\Programs\TraySpool\app-1.0.0\trayspool.exe"
   Start-Process $exe -ArgumentList '--after-update'; Start-Sleep 3; (Get-Process trayspool).Count
   ```
   Then Quit the first from the tray within 45 s → `2` while both live; after the first quits the
   second shows its window and the count is `1`. Without quitting within 45 s, the second shows
   the first window and exits (count `1`).
7. **Port taken (T8.8, Review Focus 3).** Quit, then hold the port:
   `python -c "import socket,time;s=socket.socket();s.bind(('127.0.0.1',17890));s.listen();time.sleep(600)"`.
   Start the app → it opens, and Settings shows "TraySpool can't receive print jobs: ...17890..."
   with "Try again". Stop Python, click "Try again" → the banner goes and the address shows.
8. **Start failure (T8.9).** Quit. Then:
   ```powershell
   Rename-Item "$env:LOCALAPPDATA\TraySpool\data" data.bak; New-Item -ItemType File "$env:LOCALAPPDATA\TraySpool\data"
   ```
   Start the app → it opens on Settings with "TraySpool could not start: ..." and "Try again".
   `Remove-Item "$env:LOCALAPPDATA\TraySpool\data"; Rename-Item "$env:LOCALAPPDATA\TraySpool\data.bak" data`,
   click "Try again" → the banner goes and `127.0.0.1:17890` shows. Record the sentence if it
   differs.

### Printers, sites and history (T9)

1. **Printer list refresh (T9.1).** Printers lists the installed printers. Hide to the tray, add a
   printer in Windows Settings, bring the window back → the new printer is there without
   Refresh. If not, record it (focus refresh is not firing).
2. **Receipt printer and test print (T9.2).** Turn on "Receipt printer" for a thermal printer and
   click Preview → a receipt image at the roll width (compare 58 and 80 mm). Test print on an
   offline printer → "TraySpool can't print to <name>: ..."; on a working one → a sample receipt.
   Check the Remove and Clear confirmations.
3. **Block closes the connection (T9.3).** Allow a site from a test page, then Block it on Sites →
   the page's socket closes at once.

### Prompts (T10)

1. **A prompt while hidden (T10.1, Review Focus 1).** Start hidden (`--background`). In a
   focused, maximised browser, open a never-allowed site that connects to `ws://127.0.0.1:17890`.
   → The TraySpool window comes in front of the browser, on top and focused, with "Allow this
   site?" and the site's host in bold. For the first half second its buttons do nothing. Allow →
   the window hides again and the site is allowed under Sites.
2. **Unanswered (T10.2).** Same, and don't answer for 60 seconds (the core's ask timeout) → the
   prompt closes itself, the window hides, the site is not stored as allowed. A click after that
   does nothing.
3. **Esc or X (T10.3).** The prompt closes, the window hides, the site is not allowed; its
   connection fails when the core times out.
4. **Window already open (T10.4).** Answer a prompt with the window open → it stays open and is no
   longer always-on-top.
5. **Which printer (T10.5).** A `kitchen` job with no kitchen printer set → "Which printer should
   print kitchen tickets?" in front; "Use this printer" is greyed until one is chosen; the job
   prints there.
6. **Keyboard (from the Task 10 review and the final review).** Start hidden. In the browser,
   with the cursor in the DevTools console, trigger a prompt and at once press Tab, Tab, Tab,
   Enter (and, on a second try, Tab, Space) → Allow is not pressed: the prompt stays, or closes
   with no answer (Enter on X), and the site is not allowed under Sites. After the prompt has
   been up for a second, Tab moves to Block and Allow and Enter presses the focused one. Esc
   closes the prompt without an answer at any time.
7. **Slow window (final review).** With the window minimised (not hidden), trigger a prompt →
   the buttons start working about half a second after the window is in front, not half a
   second after the prompt was asked for.

### HTML printing (T11)

Run the app from a terminal so its messages show: from `app\`,
`$env:TRAYSPOOL_KEEP_RENDER='1'; flutter run -d windows` (with the DLL and pdfium.dll in
`app\windows\core\`). On an allowed site, open the DevTools console and define:
```js
const ws = new WebSocket("ws://127.0.0.1:17890");
ws.onmessage = e => console.log(e.data);
const job = (id, data, options = {}) => ws.send(JSON.stringify({type: "print", id, kind: "html",
  printer: {name: "TraySpool Test Raw"}, data, options}));
```

1. **Runtime present (T11.1).**
   `Get-ItemProperty 'HKLM:\SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}' -Name pv`
   → a version; Settings shows no WebView2 notice.
2. **Sinhala markup (T11.2).** `job("si", {html: '<meta charset="utf-8"><h1>ආයුබෝවන්</h1><img src="/favicon.ico">'})`
   → `done`; `raw.prn` receives data; the kept PDF `%LOCALAPPDATA%\TraySpool\data\render\<n>.pdf`
   shows the Sinhala and the site's favicon; `%LOCALAPPDATA%\TraySpool\webview\pages\` is empty
   afterwards.
3. **Blocked requests (T11.3, Review Focus 4).**
   `job("blk", {html: '<p>x</p><img src="file:///C:/Windows/win.ini"><img src="http://127.0.0.1:17890/"><img src="https://u:p@example.com/a.png">'})`
   → `done`; the console shows `TraySpool: blocked a request to http://127.0.0.1:17890/` (Chromium
   may refuse the file: one itself, with no line); no extra connection to the bridge.
4. **@page without paperMM (T11.4).** `job("page", {html: '<style>@page { size: 80mm 150mm }</style><p>x</p>'})`
   → `done`; record the PDF's page size. If it is A4, WebView2 ignores `@page` and PROTOCOL.md must
   tell sites to send `paperMM`.
5. **paperMM and landscape (T11.5).** `job("land", {html: '<p>x</p>'}, {paperMM: [80, 150], orientation: "landscape"})`
   → record the page size: 80x150 or 150x80 mm?
6. **Timeout (T11.6, Review Focus 4).** Serve a URL on the site's origin that never answers, then
   `job("slow", {url: location.origin + "/sleep"})` → after about 30 s `failed`, ending "the page
   took too long to load". The next html job is `done`.
7. **Bad URL (T11.7).** `job("404", {url: location.origin + "/no-such-page"})` → `failed`
   "...the page could not be loaded".
8. **No runtime (T11.8, optional, on a VM without WebView2).** An html job fails with "...html
   printing needs the Microsoft Edge WebView2 Runtime"; Settings shows the notice with the link;
   "Copy link" copies the URL.
9. **WebSocket from a printed page (T11.9).**
   `job("ws", {html: '<p id=o>x</p><script>for (const u of ["ws://127.0.0.1:17890","ws://127.0.0.1:17891","wss://127.0.0.1:17891","ws://localhost:17890"]) { const w = new WebSocket(u); w.onopen = () => document.body.append(" OPEN " + u); }</script>'})`
   → `done`; no "Allow this site?" for `trayspool-page.invalid`; the PDF shows no "OPEN"; Sites
   lists no `trayspool-page.invalid`. The same from a Web Worker:
   ``job("worker", {html: '<p id=o>x</p><script>const w = new Worker(URL.createObjectURL(new Blob([`for (const u of ["ws://127.0.0.1:17890","ws://localhost:17890"]) { const s = new WebSocket(u); s.onopen = () => postMessage("OPEN " + u); }`]))); w.onmessage = e => document.body.append(" " + e.data);</script>'})``
   → `done`, no "OPEN", no prompt.
   The two html probes above run on `https://trayspool-page.invalid`, which the bridge refuses
   whatever the User-Agent says, so they cannot show that the renderer's User-Agent token works.
   Probes 9a and 9b do. They need a small local server on two ports that are not the bridge's:
   `http://127.0.0.1:8099` plays the allowed test site, `http://127.0.0.1:8098` another site
   that is never allowed. Its page opens WebSockets to the bridge from the page and from a
   Worker, holds its own load for 3 s so they settle before printing, and reports every socket
   event back to the server, which logs it with `renderer` when the request came from the
   TraySpool renderer (its User-Agent has `TraySpoolRenderer`) and `browser` otherwise.

   Start it in a second PowerShell (leave it running; its log is the result):
   ```powershell
   New-Item -ItemType Directory -Force "$env:TEMP\tsprobe" | Out-Null
   Set-Content -Encoding ASCII "$env:TEMP\tsprobe\main.go" @'
   package main

   import (
   	"fmt"
   	"log"
   	"net/http"
   	"strings"
   	"time"
   )

   const targets = `["ws://127.0.0.1:17890","ws://localhost:17890","wss://127.0.0.1:17891","wss://localhost:17891"]`

   const page = `<!doctype html><meta charset="utf-8"><title>probe</title><pre id=out></pre>
   <script>
   function report(from, u, ev) {
     document.getElementById("out").append(location.port + " " + from + " " + u + " " + ev + "\n");
     fetch("/report?from=" + from + "&url=" + encodeURIComponent(u) + "&event=" + encodeURIComponent(ev));
   }
   for (const u of TARGETS) {
     const s = new WebSocket(u);
     s.onopen = () => report("page", u, "OPEN");
     s.onmessage = e => report("page", u, "MESSAGE " + String(e.data).slice(0, 60));
     s.onclose = e => report("page", u, "closed " + e.code);
   }
   const w = new Worker("/probe-worker.js");
   w.onmessage = e => report("worker", e.data.u, e.data.ev);
   </script>
   <img src="/slow" width="1" height="1" alt="">`

   const worker = `for (const u of TARGETS) {
     const s = new WebSocket(u);
     s.onopen = () => postMessage({u, ev: "OPEN"});
     s.onmessage = e => postMessage({u, ev: "MESSAGE " + String(e.data).slice(0, 60)});
     s.onclose = e => postMessage({u, ev: "closed " + e.code});
   }`

   func handler(port string) http.Handler {
   	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
   		who := "browser"
   		if strings.Contains(r.UserAgent(), "TraySpoolRenderer") {
   			who = "renderer"
   		}
   		switch r.URL.Path {
   		case "/probe.html":
   			log.Printf("%s %s loaded the page", port, who)
   			w.Header().Set("Content-Type", "text/html; charset=utf-8")
   			fmt.Fprint(w, strings.ReplaceAll(page, "TARGETS", targets))
   		case "/probe-worker.js":
   			log.Printf("%s %s loaded the worker", port, who)
   			w.Header().Set("Content-Type", "text/javascript")
   			fmt.Fprint(w, strings.ReplaceAll(worker, "TARGETS", targets))
   		case "/slow":
   			time.Sleep(3 * time.Second)
   			w.WriteHeader(http.StatusNoContent)
   		case "/report":
   			q := r.URL.Query()
   			log.Printf("%s %s REPORT %-6s %-24s %s", port, who, q.Get("from"), q.Get("url"), q.Get("event"))
   			w.WriteHeader(http.StatusNoContent)
   		default:
   			http.NotFound(w, r)
   		}
   	})
   }

   func main() {
   	go func() { log.Fatal(http.ListenAndServe("127.0.0.1:8098", handler("8098"))) }()
   	log.Fatal(http.ListenAndServe("127.0.0.1:8099", handler("8099")))
   }
   '@
   go run "$env:TEMP\tsprobe\main.go"
   ```
   (The here-string's closing `'@` must start its line: remove the indentation of the lines
   between `@'` and `'@` if you paste from an indented copy.)

   **Control (the probe can see a connection).** In the browser, open
   `http://127.0.0.1:8099/probe.html` → "Allow this site?" for `127.0.0.1:8099`: Allow. Reload
   the page → it lists, for both `page` and `worker`, `ws://127.0.0.1:17890 OPEN` and
   `MESSAGE {"type":"hello",...}` (the same for `ws://localhost:17890`, and for the `wss://`
   addresses when the certificate is trusted). The server log shows the same lines with
   `browser`. If it does not, the probe is broken: fix that before 9a and 9b.

   9a. **A url job's page and its Worker (final review).** In that tab's DevTools console define
   `ws` and `job` as at the top of this section, then
   `job("urlws", {url: location.origin + "/probe.html"})`
   → `done` after about 3 s. The server log shows `8099 renderer loaded the page`,
   `8099 renderer loaded the worker`, and 8 `8099 renderer REPORT` lines (4 `page`, 4 `worker`),
   every one `closed ...`: no `OPEN`, no `MESSAGE`. The kept PDF lists the same `closed` lines.
   Sites shows nothing new and no prompt appears. Record the log lines.

   9b. **An html job's iframe to another site (final review).** In the same console:
   `job("frame", {html: '<p>frame probe</p><iframe src="http://127.0.0.1:8098/probe.html" width="700" height="400"></iframe>'})`
   → `done` after about 3 s. **No "Allow this site?" prompt** for `127.0.0.1:8098` (or any site)
   appears at any point. The server log shows `8098 renderer loaded the page`,
   `8098 renderer loaded the worker`, and 8 `8098 renderer REPORT` lines, every one `closed ...`.
   Sites does not list `http://127.0.0.1:8098`. Record the log lines.

   Afterwards: stop the server (Ctrl+C), and under Sites remove `http://127.0.0.1:8099`.

   **If 9a or 9b fails** (an `OPEN` or `MESSAGE` line with `renderer`, a prompt for
   `127.0.0.1:8098`, or the site listed): the User-Agent token does not reach that WebSocket
   (from the page, from the Worker or from the iframe — record which), and a printed page can
   reach the bridge with the sending site's permission, or ask for another site's. Do not
   release. The code fix is in `app/windows/runner/html_renderer.cpp`: hook
   `FrameNavigationStarting` and cancel every subframe navigation to an origin other than the
   job's own page (the `trayspool-page.invalid` page for an html job, the sending site for a url
   job); and, for 9a, stop the renderer's pages from opening sockets to the bridge's ports by
   other means than the User-Agent. Raise it with the plan's owner, as the second part needs a
   design decision.
10. **Loopback names (T11.10).**
    `job("names", {html: '<img src="http://localtest.me:17890/"><iframe src="http://127.0.0.1:17890/"></iframe><script>fetch("http://2130706433:17890/").then(()=>document.body.append(" FETCHED"), ()=>{})</script>'})`
    → `done`, no "FETCHED"; the console shows `blocked a request to http://127.0.0.1:17890/` for
    the iframe and the fetch. The localtest.me request may reach the bridge, which answers 403
    (Host check), so no prompt.
11. **Renderer refused directly (T11.11).**
    ```powershell
    curl.exe -i -H "User-Agent: x TraySpoolRenderer/1" -H "Origin: https://shop.example" -H "Connection: Upgrade" -H "Upgrade: websocket" -H "Sec-WebSocket-Version: 13" -H "Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==" http://127.0.0.1:17890/
    ```
    → `403`. Again with `-H "Host: localtest.me:17890"` and without the UA → `403`. With neither →
    `101` if shop.example is allowed, or a prompt if not.
12. **Nothing carried between jobs (T11.12).** From site A:
    `job("set", {html: '<script>localStorage.x="secret"; sessionStorage.y="secret"; document.cookie="c=secret; path=/"</script><p>set</p>'})`
    → `done`. Within a few seconds, from a different allowed site B:
    `job("get", {html: '<p>x=[<span id=s></span>] y=[<span id=y></span>] c=[<span id=c></span>]</p><script>s.textContent=localStorage.x||""; y.textContent=sessionStorage.y||""; c.textContent=document.cookie</script>'})`
    → the PDF reads `x=[] y=[] c=[]`.
13. **Real clients still connect (T11.13).** From an allowed site, `new WebSocket("ws://localhost:17890")`
    gets `hello`; so does `wss://127.0.0.1:17891` (and `wss://localhost:17891`) once the
    certificate is installed.
14. **Rapid jobs (T11.14).** `for (let i=0;i<5;i++) job("r"+i, {html:"<p>"+i+"</p>"})` → all 5
    `done`; in Task Manager the msedgewebview2 processes settle back after the last job, with no
    renderer left per job.

## 7. Updates (T12)

Use two builds with the same `-UpdateKey` (4.3): 1.0.0 (installed, section 5) and 1.1.0
(`scripts\build-windows.ps1 -Version 1.1.0 -UpdateKey <public key> -ManifestUrl https://<test host>/latest.json`;
build 1.0.0 with the same `-ManifestUrl` for these checks). Sign the manifest:
`go run ./cmd/trayspool-release manifest -key C:\keys\update-key.private -version 1.1.0 -url https://<test host>/trayspool-1.1.0-windows-x64.zip -zip dist\trayspool-1.1.0-windows-x64.zip -out latest.json`,
and serve both files over https.

1. **The launcher starts the current version (T12.1).** `& "$root\trayspool-launch.exe" --background`
   → TraySpool starts hidden, no console flashes, and `Get-Process trayspool-launch` shows nothing
   within a few seconds.
2. **Fallback and error (T12.2).** Quit. Set `current` to `app-9.9.9` and run the launcher → 1.0.0
   starts. Quit, rename `app-1.0.0` to `x` and run the launcher → a message box "TraySpool can't
   start because no version of it is installed..." Rename it back and restore `current`.
3. **Update end to end (T12.3, Review Focus 5).** Settings > Updates > "Check now" →
   "Downloading version 1.1.0...", then "Version 1.1.0 is ready to install." with "Restart to
   update". `app-1.1.0\trayspool.exe` exists, `current` is still `app-1.0.0`, and `download\`
   holds no zip. Click "Restart to update" → the app quits, 1.1.0 opens within about 15 s,
   Settings shows 1.1.0, `current` is `app-1.1.0`. About 60 s later `app-1.0.0` is gone (or after
   the next launch, if a file was locked).
4. **Restart without applying (T12.4).** With 1.1.0 ready but not applied, Quit and start the
   launcher → 1.0.0 starts.
5. **Tamper (T12.5, Review Focus 5).** Serve a zip whose bytes differ from the signed sha256 →
   "Can't check for updates: the download is damaged". Serve a `latest.json` with the version
   edited → "...the update is not signed by TraySpool". Both times `current` is unchanged, with no
   `app-1.1.0` and no `app-1.1.0.tmp`.
6. **Start at sign-in after an update (T12.6).**
   `Get-ItemProperty HKCU:\Software\Microsoft\Windows\CurrentVersion\Run | select TraySpool` →
   `...\Programs\TraySpool\trayspool-launch.exe --background`, not a path under `app-*`. Sign out
   and in → 1.1.0 starts hidden.
7. **Quit during a check (T12.7).** "Check now" on a slow or large download, then Quit → the app
   exits within about 10 s; only a leftover `app-1.1.0.tmp` or zip remains.
8. **Off in a dev build (T12.8).** `flutter run -d windows` → Settings says "Updates are off",
   with no "Check now".
9. **Launch while an update is ready (T12.9).** While 1.0.0 runs with "Version 1.1.0 is ready to
   install.", run `& "$root\trayspool-launch.exe"` → the running window comes forward;
   `app-1.1.0` still exists and "Restart to update" still works.

## 8. Uninstall (T13)

1. Double-click **Uninstall TraySpool** in `$root` (or the unzipped folder). One UAC prompt
   ("Show more details" shows `powershell.exe ... -EncodedCommand ...`, no `-File`); say Yes. The
   window ends with "TraySpool is uninstalled", the certificate "removed" and the data "kept", and
   then stays open at "Press any key to continue" (no "The batch file cannot be found." line), also
   when started from `$root`.
2. Check:
   ```powershell
   Get-Process trayspool -ErrorAction SilentlyContinue
   Get-ItemProperty HKCU:\Software\Microsoft\Windows\CurrentVersion\Run | select TraySpool
   Test-Path "$([Environment]::GetFolderPath('Programs'))\TraySpool.lnk"
   Get-ChildItem Cert:\LocalMachine\Root | ? Subject -eq 'CN=TraySpool local (127.0.0.1)'
   Test-Path "$env:LOCALAPPDATA\Programs\TraySpool"
   Test-Path "$env:LOCALAPPDATA\TraySpool"
   ```
   → no process; no `TraySpool` value; `False`; no certificate; `False` (within two minutes of
   closing the uninstall window); `True`.
3. `certlm.msc` > Trusted Root Certification Authorities shows no TraySpool certificate.
4. From the unzipped folder: `powershell -ExecutionPolicy Bypass -File uninstall.ps1 -RemoveData`
   → no UAC prompt (nothing left to untrust); `Test-Path "$env:LOCALAPPDATA\TraySpool"` → `False`.
5. Declining: reinstall, run **Uninstall TraySpool** and say No → the summary says the certificate
   is "still trusted", and everything else is removed. Run it again from the unzipped folder and
   say Yes. With `-RemoveData` and No, the data is "kept, because the certificate is still
   trusted".
6. Clean up the test printers (1.2) when done.
