# TraySpool on a real Windows PC: release checklist

Run this on a Windows 10 or 11 x64 PC with a thermal receipt printer (80 mm, with a cash drawer on
its drawer port) and an ordinary office printer, before a release. Use the release zip
(`trayspool-X.Y.Z-windows-x64.zip`) from CI or `scripts\build-windows.ps1`, not a development build.
Tick each item; write down anything that differs.

The developer checks, item by item with commands, are in [windows-checks.md](windows-checks.md).

## Install

- [ ] Download the zip in Edge or Chrome, unzip it (right-click > Extract All) and double-click
      **Install TraySpool**. Windows SmartScreen shows "Windows protected your PC": click
      **More info**, then **Run anyway**. (The app is not code-signed yet.)
- [ ] Exactly **one** admin prompt appears (User Account Control, "Windows PowerShell"). Click Yes.
      (On a PC that never had Visual Studio or the Visual C++ redistributable, TraySpool still
      starts: it brings its own runtime.)
- [ ] The installer window ends with "TraySpool X.Y.Z is installed and running" and
      "Secure connections: on (wss://127.0.0.1:17891)", then "Press any key".
- [ ] `certlm.msc` > Trusted Root Certification Authorities > Certificates holds one
      "TraySpool local (127.0.0.1)" certificate. Open it: Basic Constraints says
      "Subject Type=End Entity", and the Subject Alternative Name is `IP Address=127.0.0.1` and
      `DNS Name=localhost`.
- [ ] Run **Install TraySpool** again: no admin prompt this time (the certificate is already
      trusted), and it ends the same way. Still one certificate in `certlm.msc`.
- [ ] Optional: on another account or PC, say **No** to the admin prompt. The installer still
      finishes and says "Secure connections: off (the admin prompt was declined)"; `ws://` printing
      works.

## Tray icon

- [ ] The TraySpool icon is in the notification area (it may be under the ^ arrow). Its tooltip is
      "TraySpool".
- [ ] Left-click opens the window; closing the window hides it to the tray; right-click shows
      "Open TraySpool" and "Quit".
- [ ] TraySpool is in the Start menu. Starting it from there opens the window: when it is not
      running, it starts with its window open; when it runs, the window comes forward, and there is
      still one `trayspool.exe` in Task Manager.

## The prompt comes in front of the browser

- [ ] Hide TraySpool to the tray. In a maximised browser, open a site never allowed before that
      connects to `ws://127.0.0.1:17890` (for example gopos, or a test page). The "Allow this site?"
      prompt appears **in front of the browser**, naming the site.
- [ ] Click Allow: the window hides again, and the site is listed as allowed under Sites.
- [ ] From an `https://` site, `wss://127.0.0.1:17891` connects without a certificate warning.

## Receipts

- [ ] On Printers, mark the thermal printer as a receipt printer, 80 mm, and give it the role
      "receipt". Send PROTOCOL.md's example receipt, with `"rollMM": 80` and a
      `{"type": "drawer"}` block added before the `cut`, by role.
- [ ] The receipt prints 80 mm wide, with the Sinhala, Tamil and Arabic lines shaped correctly
      (joined Arabic letters, read right to left; Sinhala and Tamil vowel signs in place) and the QR
      code scannable.
- [ ] The paper is cut after the receipt, and the cash drawer opens.
- [ ] Send the same receipt by name to the office printer (not marked as a receipt printer). It
      prints as an image, about 72 mm wide (an 80 mm receipt less margins), with the same text.

## HTML invoice

- [ ] Send an `html` job with an A4 invoice from an allowed site (a table, a logo image, a web font,
      page numbers in CSS if the site uses them) to the office printer.
- [ ] Print the same page from Chrome (Ctrl+P, A4, default margins). Lay the two printouts side by
      side: same text, images and page breaks; the TraySpool margins are 10 mm.

## Sites

- [ ] On Sites, click **Block** for an allowed site that is connected. Its page sees the connection
      close, and connecting again is refused (HTTP 403: in the browser console, a failed
      WebSocket).
- [ ] Allow it again, connect, then click **Remove**. The open connection is closed at once, and the
      next connection shows the "Allow this site?" prompt again.

## A printer that is unplugged

- [ ] Unplug the thermal printer (USB or power) and send a receipt to it. The job ends as
      **failed**, and the error names the printer and says why, for example
      "TraySpool can't print to Receipt80: the printer is offline". History shows the same.
- [ ] Plug it back in and send another receipt: it prints.

## Restart

- [ ] Restart Windows and sign in. TraySpool starts hidden: the tray icon is there, no window
      opens, and a site that was allowed can print at once.

## Update

- [ ] Install version X.Y.Z, then publish X.Y.(Z+1) with a signed `latest.json` (see
      README "Releasing"). In Settings > Updates, "Check now" shows "Downloading version ...",
      then "Version ... is ready to install." Click "Restart to update".
- [ ] The app restarts within about 15 s and Settings shows the new version. Sites, roles and
      history are unchanged. No admin prompt appeared.
- [ ] Restart Windows: the new version starts at sign-in.

## Uninstall

- [ ] Double-click **Uninstall TraySpool** (in the unzipped folder or in
      `%LOCALAPPDATA%\Programs\TraySpool`). One admin prompt appears; click Yes.
- [ ] The tray icon is gone, TraySpool is gone from the Start menu, and
      `%LOCALAPPDATA%\Programs\TraySpool` is gone (within a minute of closing the window).
- [ ] `certlm.msc` > Trusted Root Certification Authorities has **no** TraySpool certificate.
- [ ] Restart Windows: TraySpool does not start.
- [ ] `%LOCALAPPDATA%\TraySpool` is still there (settings kept). Running
      `powershell -ExecutionPolicy Bypass -File uninstall.ps1 -RemoveData` from the unzipped folder
      removes it.
