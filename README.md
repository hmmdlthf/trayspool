# TraySpool

A small desktop app that lets websites print silently (receipts, PDFs, images, HTML, raw ESC/POS)
to local printers over a loopback WebSocket.

This repository holds the Go core (protocol, receipt renderer, ESC/POS encoder, job queue and the
local route) and the Windows app (`app/`, Flutter). See [docs/design.md](docs/design.md) for the
design and [docs/PROTOCOL.md](docs/PROTOCOL.md) for the WebSocket protocol.

## Install (Windows 10 and 11)

1. Download `trayspool-X.Y.Z-windows-x64.zip` from the
   [releases](https://github.com/hmmdlthf/trayspool/releases) and unzip it (right-click > Extract
   All).
2. Double-click **Install TraySpool**. TraySpool is not code-signed yet, so Windows may say
   "Windows protected your PC": click **More info**, then **Run anyway**.
3. Windows asks once for admin permission. That is the only thing TraySpool needs admin rights
   for: the installer has just made a certificate on this PC, for the address `127.0.0.1` (this PC
   only), and Windows is asked to trust that one certificate, so that `https` sites can reach
   TraySpool over `wss://127.0.0.1:17891`. It is **not** a certificate authority: it can't vouch
   for any other site, and its private key never leaves this PC. If you say No, TraySpool still
   works over `ws://127.0.0.1:17890`, which Chrome and Edge allow from most sites; run the
   installer again to turn secure connections on.

TraySpool installs for the current Windows user only, in `%LOCALAPPDATA%\Programs\TraySpool`, with
its settings in `%LOCALAPPDATA%\TraySpool`. It starts at sign-in, hidden in the notification area,
and is in the Start menu. It updates itself, without admin rights. Running the installer again
repairs or upgrades it.

## Uninstall

Double-click **Uninstall TraySpool**, in the unzipped folder or in
`%LOCALAPPDATA%\Programs\TraySpool`. Windows asks once for admin permission, to stop trusting
TraySpool's certificate. Your settings, allowed sites and job history are kept in
`%LOCALAPPDATA%\TraySpool`; to remove them too, run this in the unzipped folder:

```powershell
powershell -ExecutionPolicy Bypass -File uninstall.ps1 -RemoveData
```

## Building from source

The Go packages build and test anywhere:

```sh
go vet ./... && go test -race ./...
GOOS=windows go vet ./...
```

The Windows release is built on Windows 10 or 11 x64 with Go 1.26+, MinGW-w64 gcc (for cgo; for
example `winget install BrechtSanders.WinLibs.POSIX.UCRT`), and Flutter 3.50 with Visual Studio
2022's "Desktop development with C++":

```powershell
powershell -ExecutionPolicy Bypass -File scripts\build-windows.ps1 -Version 1.2.0 -UpdateKey <base64 public key>
```

It builds the core DLL (`trayspool_core.dll`), fetches the pinned PDFium build
(`scripts\pdfium.lock`), builds the launcher, the certificate tool and the Flutter app, and writes
`dist\trayspool-1.2.0-windows-x64.zip` (at most 60 MB), with the licences of everything it bundles
in `app-1.2.0\licenses`. Without `-UpdateKey` the build never updates itself.

The app on Linux, for development: build the core with
`go build -buildmode=c-shared -o app/linux/core/libtrayspool_core.so ./cmd/trayspool-core`, then
from `app/`: `flutter analyze`, `flutter test`, and
`TRAYSPOOL_CORE_LIB=$PWD/linux/core/libtrayspool_core.so flutter test --tags ffi`.

CI (`.github/workflows/ci.yml`) runs all of this on Linux and Windows, including the printer
tests against file-backed test printers and `cmd/trayspool-smoke`, an end-to-end check of the
built app. The checks that need a real Windows PC are in
[docs/windows-checks.md](docs/windows-checks.md) and, for a release with a thermal printer,
[docs/windows-checklist.md](docs/windows-checklist.md).

## Releasing

1. Once: make the update signing key on a machine you trust, and keep the private key offline and
   out of git. `go run ./cmd/trayspool-release keygen <folder>` writes
   `<folder>/update-key.private` and prints the public key. Put the public key in the repository
   variable `TRAYSPOOL_UPDATE_KEY`. CI only ever sees the public key.
2. Push a tag `vX.Y.Z`. CI builds and tests `trayspool-X.Y.Z-windows-x64.zip` and uploads it as
   the run's artifact. Run [docs/windows-checklist.md](docs/windows-checklist.md) with it.
3. Create the GitHub release `vX.Y.Z` and attach the zip.
4. Sign the update manifest with the private key, and attach it to the same release as
   `latest.json`:

   ```sh
   go run ./cmd/trayspool-release manifest -key <folder>/update-key.private -version X.Y.Z \
     -url https://github.com/hmmdlthf/trayspool/releases/download/vX.Y.Z/trayspool-X.Y.Z-windows-x64.zip \
     -zip trayspool-X.Y.Z-windows-x64.zip -out latest.json
   ```

   Installed copies read `https://github.com/hmmdlthf/trayspool/releases/latest/download/latest.json`,
   so they find the new version once this is the latest release.
