# Print bridge: silent printing from any website (design)

Status: design, 15 Dec 2026. Not built. The working name is "the bridge"; the product name is still to be chosen.

## 1. What it is and why

A small, free, open-source desktop app that people install once on a PC and leave running, the way
they install WinRAR. It sits in the tray, starts at login, sees every printer the PC can see (thermal
receipt printers, inkjet, laser, label printers) and lets websites print to them **without the browser's
print dialog**.

Any website can use it: the protocol is public and documented, with a small JavaScript client. It is
not tied to GoPOS, gofilament or golaravel. Our own stack is its first user:

- **golaravel** gets a print package (the server side of the fallback route, and helpers to build jobs).
- **gofilament** builds on it: a print action that resources, pages and the Flutter client can use.
- **gopos** uses that: receipts, order slips, kitchen tickets and return receipts print silently from the
  web till, and this becomes the "terminal registration" item in `docs/PLAN.md`.

Why now: the GoPOS till prints receipts through the browser (`app/pos/print.go` builds receipt HTML;
the till fetches `/pos/bills/:id/receipt`), so every sale shows a print dialog. Shops expect a receipt
to come out when the sale is done. Existing tools that fix this (QZ Tray, PrintNode) are paid or closed.

## 2. Goals, non-goals, anti-goals

Goals:

- One install on Windows 10/11, macOS and Linux; after that, printing from an allowed site needs no clicks.
- Output matches what the browser print dialog would produce for the same page and printer.
- Works with any printer the OS can print to, because the OS driver does the printer-specific work.
- Keeps printing when the internet is down (the local route needs no server).
- A public protocol and guide good enough that a stranger's website can integrate in an afternoon.

Non-goals (v1):

- Printing before anyone logs in to the PC (no system service).
- Scanning, scales, card readers. (A cash drawer wired to the receipt printer is opened by the
  receipt document's `drawer` block; drawers on their own port are not covered.)
- Mobile (Android/iOS) bridges.
- Shipping our own browser engine.

Anti-goals (would make it a failure even if it prints):

- **Any website can print without the user agreeing.** A site the user never approved must not be
  able to print, list printers or learn anything about the PC.
- A heavy install (hundreds of MB) or one that needs admin rights to update.
- A protocol that only our stack can use in practice.

## 3. Constraints

- Built with **Go and Flutter** (the user's choice; matches the rest of the stack).
- HTML is laid out by the **web engine already on the OS**: Edge WebView2 on Windows 10/11, WKWebView
  on macOS, WebKitGTK on Linux (a package dependency there).
- Printing goes through the **OS print system**: the Windows print spooler; CUPS on macOS and Linux.
  The printer's driver converts pages to the printer's language.
- The web engine needs a logged-in desktop session, so the renderer runs as the user, not as a service.
- Browsers restrict public websites talking to `localhost` (Chrome's local network access prompt; Safari
  is stricter about `ws://` from `https://` pages). The local route must work under these rules and
  the JS client must explain failures clearly.
- golaravel's `pkg/broadcast` hub is in-memory, one process. Fine for one server; more than one server
  instance needs a shared bus later.

## 4. Approaches considered

How Go and Flutter fit together:

| | Approach | Trade-off |
| --- | --- | --- |
| **A (picked)** | One Flutter desktop app (tray, starts at login) with the Go core built in as a library | One install, one process, one update. Renders HTML because it runs in the user's session. Prints only while someone is logged in. |
| B | A Go background service from boot plus a separate Flutter settings app | Raw and PDF jobs work before login, but two programs to install and keep in step, and HTML still needs a helper in the user session: A plus an extra service. |
| C | Go only with a small tray and Go web-view bindings | Smallest, but drops Flutter, which the user wants and the stack already uses. |

How HTML is laid out: the OS's own web engine (picked) versus shipping Chromium (about 150 MB more,
its own update burden). The OS engine is the same kind of engine the browser's print dialog uses.

How jobs reach the bridge: **both routes, local first** (picked). Local only would lose phones,
back-office PCs and scheduled jobs; server only would stop printing when the internet drops.

## 5. Decided design

### 5.1 The app

- One Flutter desktop app. The Go core is compiled as a shared library and called from Flutter.
- Lives in the system tray; starts at login; one instance per user session.
- **Go core does:** the local WebSocket server, site approvals, the job queue and history, printer
  discovery, sending pages and files to the OS print system, raw byte jobs, the server fallback
  connections, settings storage.
- **Flutter does:** the windows (printers, allowed sites, connected servers, job history, test print,
  settings) and hosts the OS web engine off screen to turn HTML into pages.

### 5.2 Printing pipeline

Every job names its kind; the website never has to know which driver a printer uses.

| Kind | What the bridge does |
| --- | --- |
| `html` (markup or a URL) | Lays the page out with the OS web engine at the job's paper size (CSS `@page` honoured, as in the dialog), producing PDF, then prints it like `pdf`. |
| `pdf` | Hands the PDF to the OS print system for the chosen printer. |
| `image` (PNG/JPEG) | Placed on a page of the paper size and printed like `pdf`. |
| `receipt` | A receipt document in JSON (5.2a). The bridge draws it itself and sends it to a thermal printer as ESC/POS, or as a page through the driver to any other printer. **The main kind for tills.** |
| `raw` | Bytes sent straight to the printer (ESC/POS, ZPL…), bypassing the driver. For sites that already speak the printer's language. |

### 5.2a The receipt document (decided 15 Dec 2026: thermal roll printers come first)

HTML through a thermal printer's driver is fragile (page length must follow the content; some drivers
are slow or cut badly). So there is one universal format for receipts, tickets and labels that the
bridge turns into the right output for each printer:

- A JSON document: an ordered list of blocks. First set: `text` (align, bold, size, wrap), `row`
  (columns with widths and alignment, for item lines and totals), `divider`, `space`, `image` (logo),
  `barcode`, `qr`, `cut`, `drawer` (open the cash drawer), plus document options (roll width, margins,
  font, copies). Versioned with the protocol.
- **Thermal printers:** the bridge lays the document out at the roll's width and dots per inch, draws
  it to a bitmap with its own Go renderer, and sends ESC/POS raster commands plus cut and drawer
  commands, as a RAW job through the printer's queue. The page is as long as the content.
- **Drawn, not sent as printer text.** Printer text modes cannot print Sinhala, Tamil, Arabic and many
  other scripts, so the bridge draws every glyph itself with bundled fonts. Output is the same on
  every ESC/POS printer.
- **Other printers:** the same layout is drawn onto a page and printed through the driver like `pdf`.
- The user marks a printer as a receipt printer (ESC/POS) and sets its roll width (58 / 80 mm) in the
  bridge; the bridge suggests it from the driver name.
- A preview in the bridge and a JS helper that renders the same document in the browser, so a site
  can show what will print.
- gopos builds its receipt, return receipt, order slip and kitchen ticket as this document, online
  (server, from the data `app/pos/print.go` uses today) and offline (the till, where it builds the
  offline receipt HTML today). HTML stays for A4 documents and as the browser-dialog fallback.

Options per job: printer (name or the user's default for a role, see 5.5), copies, paper size or roll
width, orientation, margins, scale.

### 5.3 Local route (the main one)

- The site's page opens a WebSocket to the bridge on a fixed loopback address and port.
- Messages: list printers, send a job, job status events (queued, printing, done, failed with a reason),
  bridge version.
- **Site approval:** the first time an origin connects, the bridge shows "*site* wants to print. Allow /
  Block" and remembers the answer. Until allowed, the site gets nothing, not even the printer list.
  The allowed-sites window lists them with last use and a remove button.

### 5.4 Server route (fallback)

- In the bridge the user adds a site's server address and pairs with a short code the site shows. The
  bridge then keeps an outbound WebSocket open to that server.
- The server sends jobs for that PC down the connection; the bridge sends status back.
- Used when the page can't reach the bridge locally (another device, a scheduled job, a browser that
  refuses localhost). Needs the internet.
- On our stack the server side is golaravel's `pkg/broadcast` WebSocket hub, with a private channel per
  paired bridge.

### 5.5 Roles

Sites ask for a printer by **role** ("receipt", "label", "A4") or by exact name. The user maps roles to
printers once in the bridge, so a site does not need to know printer names. (My call; see section 7.)

### 5.6 Our stack

- **golaravel:** a print package: job builders (html/pdf/image/raw), the pairing flow, the private channel
  for a paired bridge, sending a job to a paired bridge and collecting its status.
- **gofilament:** a print action for resources and pages; the Flutter client tries the local route first,
  then asks the server to use the server route.
- **gopos:** `pos_terminals` already has `receipt_printer_name`, `paper_width_mm`, `public_key`,
  `registered_at`, `last_seen_at` (migration `20261110000300_organisation_and_access.sql`). Terminal
  registration links a till to its bridge and receipt printer; receipts, order slips, kitchen tickets
  and return receipts print without a dialog; the browser dialog stays as the fallback when no bridge
  answers.

### 5.7 Delivery (decided 15 Dec 2026)

- New public GitHub repo for the bridge (name to be chosen), with the protocol guide and the JS client.
- **First release: Windows 10/11 only**, local route and server route, receipt documents, gopos receipts
  printing silently. macOS and Linux follow.
- **Install by a setup script.** The user runs one PowerShell script (one admin prompt). It makes a
  certificate for the bridge's local secure address **on that PC** (its private key never leaves the
  machine), trusts it there, then installs and starts the app. With it, `https` sites, Safari included,
  can use `wss://` locally. Without it, the bridge still listens on plain `ws://` loopback for Chrome
  and Edge.
- **Code signing later.** Until a code-signing certificate is bought, the installer is unsigned and
  Windows shows a "More info → Run anyway" warning. We do **not** ask users to trust a root certificate
  of ours: whoever got its key could sign anything those PCs would trust.
- The app updates itself without admin rights.

### 5.8 Jobs are never lost or printed twice

- Every job carries an id chosen by the sender. The bridge acknowledges on receipt and remembers recent
  ids, so a job resent after a dropped connection prints once.
- Queued jobs survive a bridge restart. A job is reported done only after the OS print system accepted it.
- gopos does not retry silently: when a job fails or no bridge answers, the till shows "Not printed:
  reprint?" with the browser dialog as the other choice.

### 5.9 Who is trusted

- The threat is **websites**. Other programs on the PC are not in the threat model: a local program can
  already print without the bridge. Origin checks plus the user's approval are enough for the local route.
- A paired bridge proves who it is on the server route with a keypair it generates; pairing registers
  its public key with the site (gopos stores it in `pos_terminals.public_key`). One bridge can be paired
  with several sites.
- GoPOS production is a single process (`deploy/README.md`), so golaravel's in-memory hub is enough; a
  shared bus is only needed if that changes.

### 5.10 Printer choice

- Roles are a short fixed list to start: `receipt`, `kitchen`, `label`, `document` (A4/Letter), plus any
  exact printer name. A role nobody has mapped yet makes the bridge ask the user once, then remember.
- The bridge's mapping wins. gopos stops asking staff to type a printer name; `receipt_printer_name` is
  filled in from what the bridge reports, for display.

### 5.11 Linux packaging

- A `.deb` (depends on WebKitGTK) and an AppImage. The "updates without admin rights" rule applies to
  Windows and macOS; on Linux the package manager updates the `.deb`, and the AppImage updates itself.

## 6. Left to the builder

- Exact port number and the WebSocket message schema (versioned from the first release).
- How Flutter loads the Go library (FFI with a C ABI) and the build per OS.
- How the HTML engine is driven off screen on each OS and how its output becomes PDF.
- Where settings and the allowed-sites list are stored, and how the job history is capped.
- Installer tooling per OS and the update channel.
- Test strategy, including a virtual/PDF printer in CI.

## 7. Calls made in writing this (not yet confirmed)

- Site approval on first connect, remembered per origin (5.3).
- Pairing code for the server route (5.4).
- Printer roles (5.5).
- The browser dialog stays as gopos's fallback when no bridge answers (5.6).
- No scanner, scale or mobile in v1 (section 2).
- Job ids, acknowledgements and a queue that survives restarts; no silent retry in gopos (5.8).
- Websites are the threat, not local programs; keypair identity on the server route (5.9).
- Fixed role list; the bridge's mapping wins over gopos's printer name (5.10).
- `.deb` plus AppImage on Linux (5.11).

- The receipt document's block list and drawing every glyph as a bitmap (5.2a).
- The setup script makes the local certificate on each PC; no shared root of ours is trusted (5.7).

## 8. Still open

- The product name (also sets the app id and installer names).
- Code-signing certificate: when, and under whose name.
