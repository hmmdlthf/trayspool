# TraySpool protocol

The bridge is a desktop app that prints for websites. A page in the browser talks to it over a
WebSocket on the same computer. This page is everything you need to print a receipt.

Protocol version: `"1"`. Every message is one JSON object in one WebSocket text frame, and has a
`type` field.

## Connecting

```js
const ws = new WebSocket("ws://127.0.0.1:17890");
```

| Address | When |
| --- | --- |
| `ws://127.0.0.1:17890` | always |
| `wss://127.0.0.1:17891` | only when the user has configured a certificate; otherwise nothing listens there |

The bridge listens on the loopback address `127.0.0.1` only. It is never reachable from another
computer. Use the address, not `localhost`, so the name cannot resolve elsewhere. A page served over
`https://` may need the `wss://` address, because browsers can refuse a plain `ws://` connection from
a secure page (most treat `127.0.0.1` as a secure destination, but not all). `wss://` works only with a
certificate for `127.0.0.1` that the browser trusts; the bridge's setup script makes one on each
computer.

### Who may connect

The bridge decides by the `Origin` header the browser sends (for example `https://shop.example`).
The user decides once per site, in a prompt the bridge shows: "Allow this site?". The answer is
remembered.

| What the bridge sees | Answer |
| --- | --- |
| A `Host` other than `127.0.0.1`, `localhost` or `[::1]` with the port connected to (for example a name that resolves to `127.0.0.1`, such as `localtest.me`) | HTTP `403`, without a prompt |
| A request from the bridge's own HTML renderer (a page being printed), or an `Origin` on a `.invalid` host | HTTP `403`, without a prompt |
| Not a WebSocket upgrade request (a plain `GET`) | HTTP `400` |
| No `Origin` header, or one that cannot be parsed | HTTP `403` |
| Origin the user blocked | HTTP `403` |
| Origin not decided yet | the prompt is shown and the handshake waits for the answer, **up to 60 seconds** |
| Origin the user allowed | the connection is accepted |
| Prompt answered "block", or not answered in 60 seconds, or the bridge has no one to ask | HTTP `403` |
| Origin not decided yet while another site's prompt is open | HTTP `403` at once, without a prompt |
| Origin whose prompt timed out or failed less than 30 seconds ago | HTTP `403` at once, without a prompt |

A refused site learns nothing: no printer list, no version. From a page, a refusal is only a
failed connection (`onerror`, then `onclose`; the browser hides the status code). An unanswered
prompt stores nothing, so the site may connect again later and the prompt appears again. A "block"
answer is remembered. Only one prompt is shown at a time, for all sites together: more connections
from the site being asked about wait for the same prompt, any other undecided site is refused until
it closes. After a prompt times out or fails, that site is refused without a prompt for 30 seconds,
then may ask again. Origins are compared as `scheme://host[:port]` in lower case, without the
default port.

If the user blocks or removes a site while it is connected, the bridge closes its connections with
close code `1008`: at once when the bridge's site list does it, and in any case when the site sends
its next `printers.list` or `print` message. Jobs of that site still waiting fail with
"site is not allowed".

Messages larger than 10 MiB close the connection with code `1009`. Base64 data grows by a third, so
keep a PDF or image under about 7 MB.

## Messages

### `hello` (bridge to site)

The first message after the connection opens.

```json
{"type": "hello", "version": "1", "bridge": "0.1.0", "features": ["models", "labels", "preview", "styles"]}
```

`version` is the protocol version. `bridge` is the app's own version. `features` names what was added
to version 1 since: `models` ([`models.list`](#modelslist-site-to-bridge) and
[`printer.setup`](#printersetup-site-to-bridge)), `labels` (the `label` kind), `preview` and `styles`. An older
bridge has no `features`; check for one before you use it.

### `printers.list` (site to bridge)

```json
{"type": "printers.list"}
```

### `printers` (bridge to site)

The answer to `printers.list`.

```json
{
  "type": "printers",
  "printers": [
    {"name": "Receipt58", "default": true, "receipt": true, "rollMM": 58, "roles": ["receipt"]},
    {"name": "TSC TE200", "label": true, "model": "tsc-te200", "density": 10, "roles": ["label"]},
    {"name": "Till 2", "suggestModel": "epson-tm-t20iii"},
    {"name": "Office"}
  ]
}
```

Only `name` is always present. `default` marks the system default printer; `receipt` and `rollMM`
(58 or 80) say the user set the printer up as a thermal receipt printer; `roles` lists the roles the
user has assigned to it. `label` says it is set up as a label printer. `model` is its model from
`models.list` (empty on a receipt printer set up without one), and the other settings of
[`printer.setup`](#printersetup-site-to-bridge) are there when set. `suggestModel` is the model the
printer's name or driver looks like, when it is not set up yet: a guess to offer the user.

### `models.list` (site to bridge)

`{"type": "models.list"}` is answered with every printer model the bridge knows:

```json
{
  "type": "models",
  "models": [
    {"id": "epson-tm-t88v", "vendor": "Epson", "name": "TM-T88V", "kind": "receipt", "language": "escpos",
     "dpi": 180, "rolls": {"80": 512}, "raster": "gsv0", "cut": "partial"},
    {"id": "tsc-te200", "vendor": "TSC", "name": "TE200", "kind": "label", "language": "tspl", "dpi": 203, "dots": 864}
  ]
}
```

`rolls` maps the paper rolls a receipt printer takes, in millimetres, to the dots in one line. The
models of the vendor `Generic` are for printers that are not in the list.

### `printer.setup` (site to bridge)

Sets a printer up by its model, so nobody types widths or resolutions. It is the same setting the
user has in the app, and it is shared by every site.

```json
{"type": "printer.setup", "name": "Till 2", "model": "epson-tm-t20iii", "rollMM": 80, "roles": ["receipt"]}
```

| Field | Meaning |
| --- | --- |
| `name` | Required, an installed printer |
| `model` | An id from `models.list`. Empty makes it an ordinary printer again |
| `rollMM` | Receipt printers: the roll in it, one of the model's `rolls`. Default: the widest |
| `dots` | Receipt printers: dots in a line, 100 to 1000, when the printer differs from the model |
| `density` | Label printers: darkness, 1 to 15 (0: the printer's own) |
| `speed` | Label printers: inches a second, 1 to 12 (0: the printer's own) |
| `offsetXMM`, `offsetYMM` | Label printers: moves the print right and down, -20 to 20 mm |
| `upsideDown` | Label printers: prints the other way up |
| `roles` | The roles this printer serves from now on; it gives up the others. Leave it out to change none |

Every setting is replaced: send all of them each time. The answer is a `printers` message, or an
`error` with the code `setup_error`.

### `preview` (site to bridge, and back)

Draws what a receipt or a label would look like on paper, without printing. The bridge makes the
printer's commands and reads them back, so the picture has the printer's real width, resolution and
cuts, and shows what would be cut off.

```json
{"type": "preview", "id": "p1", "kind": "receipt", "printer": {"role": "receipt"}, "data": { }}
```

`kind` is `receipt` or `label` and `data` is its document. `printer` is one of the user's printers;
or give a `model` (and `rollMM`, `dots`) to draw for a printer that is not there. With neither, a
generic printer is used. The answer:

```json
{"type": "preview", "id": "p1", "sheets": [{"png": "iVBO...", "widthMM": 80, "heightMM": 112.4, "copies": 1}],
 "drawer": true, "warnings": ["the right side is cut off: the content is wider than this printer prints"]}
```

A sheet is a receipt up to its cut, or one row of labels, including the edges the printer cannot
reach. A preview shows at most 20 sheets; `more` is how many were left out. If it cannot be drawn,
`error` says why and `sheets` is empty. The blank strip above a receipt is the distance between a
printer's head and its cutter; it differs a little between printers. An offset set on a label printer
is not shown, because it corrects the printer.

### `print` (site to bridge)

```json
{
  "type": "print",
  "id": "order-1042-receipt",
  "kind": "receipt",
  "printer": {"role": "receipt"},
  "data": { },
  "options": {"copies": 1}
}
```

| Field | Meaning |
| --- | --- |
| `id` | Required. You choose it. See [the id rule](#the-id-rule). |
| `kind` | `receipt`, `label`, `pdf`, `image`, `html` or `raw` |
| `printer` | Exactly one of `{"role": "receipt"}` or `{"name": "Receipt58"}` |
| `data` | Depends on `kind`, see below |
| `options` | Optional |

`printer` by **name** must be an installed printer. `printer` by **role** is one of `receipt`,
`kitchen`, `label` or `document`; any other role is a `bad_request`. The first time a role is used
and the user has not assigned it, the bridge asks them which printer should serve it, and remembers
the answer. If they do not choose within 60 seconds, the job fails and nothing is remembered. Roles
let your site avoid knowing printer names.

`data` per `kind`:

| `kind` | `data` |
| --- | --- |
| `receipt` | the receipt document object, see [Receipt document](#receipt-document) |
| `label` | the label document object, see [Label document](#label-document) |
| `pdf` | a base64 string of the PDF file |
| `image` | a base64 string of a PNG or JPEG file |
| `raw` | a base64 string of bytes sent to the printer unchanged (for example ESC/POS you built yourself) |
| `html` | `{"html": "<p>...</p>"}` or `{"url": "https://..."}`; the bridge draws the page to a PDF and prints that. Not every bridge build can print HTML; if not, the job fails with "html printing is not available" |

Rules for `html` data, checked when the message arrives (a broken one is answered with a `bad_request` error and is not queued):

- It is an object with exactly one of `html` and `url`, and that one is not empty.
- `html` is at most 5 MiB.
- `url` is an absolute `http` or `https` URL on the same origin as the page that sent the job (same scheme, host and port; `HTTPS://Shop.Example:443/r` matches `https://shop.example`). `file://` and other-site URLs are refused.

How an `html` page is drawn (the Windows app draws it with Microsoft Edge WebView2, off screen):

- A `url` is fetched by the bridge, without the user's browser cookies or logins. For a page behind
  a login, send the markup in `html` instead.
- Relative links in `html` markup (images, stylesheets, scripts) resolve against your site's
  origin, unless the markup has its own `<base href>`.
- Scripts run. Dialogs, new windows and downloads do not.
- The page cannot load `file:` URLs, URLs with a user name or password, or the bridge's own ports
  on the computer (17890 and 17891, and any port the bridge listens on). Those requests fail, and
  the bridge refuses any connection from a page being printed, so a printed page can never send
  jobs or open a WebSocket to the bridge.
- Each page is drawn in a new browser view that is closed when the job ends, and the bridge clears
  its cookies, local storage, IndexedDB and cache before each page loads. Nothing a page stores
  (including `sessionStorage`) is meant to reach a later page. Do not rely on storage between
  jobs.
- The page has 30 seconds to load and be printed to PDF. After that the job fails with "the page
  took too long to load". A page that fails to load fails the job with "the page could not be
  loaded".
- Without `paperMM` the page is A4; without `marginMM` (or with 0) the margins are 10 mm.
- The PC needs the Microsoft Edge WebView2 Runtime, which Windows 10 and 11 usually have. Without
  it the job fails with "html printing needs the Microsoft Edge WebView2 Runtime".

`options` (all optional):

| Field | Meaning |
| --- | --- |
| `copies` | copies to print, 0 to 100, default 1. For `receipt` the document's own `copies` is used instead |
| `paperMM` | `[width, height]` in millimetres, each 10 to 1000 (or 0 for unset), for `pdf`, `image` and `html` |
| `orientation` | `"portrait"` or `"landscape"`, for `pdf`, `image` and `html` |
| `marginMM` | margin in millimetres, 0 to 50, for `pdf`, `image` and `html` |

Options outside these ranges are a `bad_request`.

A receipt sent to a printer the user set up as a receipt printer is drawn at that printer's roll
width and sent as ESC/POS raster, with a cut at the end if the document has a `cut` block. A receipt
sent to any other printer is drawn 80 mm wide and printed as an image.

There is **no direct reply** to `print`. Its progress arrives as `job.status` messages.

### `job.status` (bridge to site)

```json
{"type": "job.status", "id": "order-1042-receipt", "state": "queued"}
{"type": "job.status", "id": "order-1042-receipt", "state": "printing"}
{"type": "job.status", "id": "order-1042-receipt", "state": "done"}
{"type": "job.status", "id": "order-1042-receipt", "state": "failed", "error": "printer \"Receipt58\" is not installed"}
```

States, in order: `queued`, `printing`, then `done` or `failed` (one exception below: after a
restart a job can go back from `printing` to `queued`). `error` is present only with
`failed` and says why (printer offline, receipt not valid, ...). `done` means the operating system's
print spooler accepted the job; it does not mean paper has come out.

Jobs run one at a time, in the order they were sent. A failed job does not stop the ones behind it.
Jobs wait on disk, so they survive the bridge restarting. A job that was printing at that moment is
`queued` again and may print a second time. If the bridge stops while printing the same job a second
time (it crashed or hung on it), that job is not tried again: it fails with
"bridge stopped while printing".

At most 100 jobs per site, and 1,000 in all, can wait or print at once. A `print` beyond that is
refused with `queue_error` "queue full"; send it again once some of your jobs are done.

Every status goes to **every open connection of the same origin**, not only the one that sent the
`print`. A page with two tabs sees both tabs' jobs. Ignore ids you did not send.

### `error` (bridge to site)

```json
{"type": "error", "code": "bad_request", "message": "print message needs an id"}
```

The connection stays open after an error.

| `code` | Meaning |
| --- | --- |
| `bad_request` | The message is not a JSON object with a `type`, has an unknown `type`, a `print` is malformed, has an empty `id`, `printer` does not have exactly one of `role` and `name`, the role is not one of the four, or an option is out of range |
| `queue_error` | Nothing was queued. `message` is "queue full" (too many of your jobs are waiting, see above) or "could not queue the job" (the bridge could not save it); send it again later |
| `printers_error` | The bridge could not list the printers |
| `setup_error` | `printer.setup` changed nothing; `message` says why |

Problems found while printing (unknown printer, unparseable receipt, offline printer) are not
`error` messages: they arrive as `job.status` with `failed`, because the check happens when the job
runs.

## The id rule

Every `print` has an `id` you choose, and it must not be empty. The bridge prints a given
(site, `id`) once. Sending the same `id` again does not print it again: the bridge replies with
that job's current status instead (`queued`, `printing`, `done` or `failed`), as a `job.status`
message. It remembers finished ids for 24 hours, and at most the last 1,000 per site.

Use this to retry safely after a dropped connection: derive the id from what you are printing
(`order-1042-receipt`), resend, and wait for `done`. Because a resend produces another `job.status`
for the same id, **your code must accept repeated statuses**, including `done` twice. For one id the
statuses only move forward, except `printing` back to `queued` after a bridge restart. A job that failed stays failed under its id: a resend answers `failed`
again and does not try again. To print on purpose again (a reprint, or a retry after a failure), use
a new id (`order-1042-receipt-2`).

## Receipt document

The `data` of a `receipt` job. The bridge draws every glyph itself with bundled fonts, so Latin,
Sinhala, Tamil and Arabic print on any receipt printer, even a line mixing them. The printer's own
text modes and code pages are never used. A character none of the bundled fonts has (emoji, Chinese,
Japanese, Korean...) prints as an empty box.

```json
{
  "version": "1",
  "rollMM": 58,
  "marginMM": 2,
  "copies": 1,
  "blocks": [ ]
}
```

| Field | Meaning |
| --- | --- |
| `version` | Required, `"1"` |
| `rollMM` | `58` or `80`, default `80`. Accepted for your own bookkeeping: the width actually used comes from the printer's model (usually 384 dots for 58 mm and 576 for 80 mm) |
| `marginMM` | left and right margin and bottom margin, default 2 |
| `copies` | default 1 |
| `font` | reserved; ignored for now |
| `blocks` | the content, top to bottom |

Text that is wider than the roll wraps onto the next line; it is never cut off.

Blocks. Every block has `type`. `align` is `left` (default), `center` or `right`; `size` is 1, 2 or
3 (a multiple of the base text height, default 1); `bold` is `true` or `false`. A `text` or `row` can
also have `invert` (white on a black bar) and `strike` (crossed out); a bridge without `styles` in its
`hello.features` ignores both.

| `type` | Fields | Notes |
| --- | --- | --- |
| `text` | `text`, `align`, `size`, `bold` | `\n` starts a new line |
| `row` | `columns`: list of `{"text", "width", "align", "bold"}`; `size`, `bold` apply to the row | Columns share the roll in proportion to `width` (default 1 each). Use it for item lines and totals |
| `divider` | none | a thin line across the roll |
| `space` | `lines` (default 1) | blank lines |
| `image` | `image` (base64 PNG, JPEG or GIF), `align`, `maxWidthMM`, `maxHeightMM` | scaled down to fit the roll and the two limits, never up; printed in black and white |
| `barcode` | `symbology` (`code128`, `ean13`, `ean8` or `upca`), `value`, `height` in dots of 1/8 mm (default 64) | |
| `qr` | `value` | |
| `cut` | none | cut the paper after printing |
| `drawer` | none | open the cash drawer after printing |

An unknown block type, a `row` with no columns, a bad `align` or `symbology`, or a `size` outside
1 to 3 makes the job fail with the reason.

### Limits

A receipt over any of these limits makes the job fail with the reason (a block's error names its
index, counting from 0). Nothing is printed.

| What | Limit |
| --- | --- |
| blocks in one document | 2,000 |
| `text` of one block, or of one column | 2,000 characters |
| `lines` of one `space` block | 50 |
| `height` of a `barcode` | 400 dots |
| `copies` of the document | 100 |
| `image` of one block | 4 MiB (after base64 decoding) |
| width or height of an image (also a `kind: "image"` job) | 4096 pixels |
| height of the drawn receipt | 20,000 dots (2.5 m of paper) |

Sizes follow the printer's resolution, so a receipt has the same height in millimetres on every
printer.

### Example

A complete `print` message. Send it as it is (the bridge must have a printer for the role `receipt`).

<!-- example:print -->
```json
{
  "type": "print",
  "id": "order-1042-receipt",
  "kind": "receipt",
  "printer": {"role": "receipt"},
  "data": {
    "version": "1",
    "rollMM": 58,
    "blocks": [
      {"type": "text", "text": "Corner Shop", "align": "center", "bold": true, "size": 2},
      {"type": "text", "text": "12 Main Street", "align": "center"},
      {"type": "divider"},
      {"type": "text", "text": "ආයුබෝවන් / வணக்கம் / مرحبا"},
      {"type": "row", "columns": [
        {"text": "කිරි පැකට්", "width": 3},
        {"text": "2", "width": 1, "align": "right"},
        {"text": "560.00", "width": 2, "align": "right"}
      ]},
      {"type": "row", "columns": [
        {"text": "பால்", "width": 3},
        {"text": "1", "width": 1, "align": "right"},
        {"text": "310.00", "width": 2, "align": "right"}
      ]},
      {"type": "row", "columns": [
        {"text": "حليب", "width": 3},
        {"text": "3", "width": 1, "align": "right"},
        {"text": "1250.00", "width": 2, "align": "right"}
      ]},
      {"type": "divider"},
      {"type": "row", "bold": true, "columns": [
        {"text": "Total", "width": 3},
        {"text": "2120.00", "width": 3, "align": "right"}
      ]},
      {"type": "space"},
      {"type": "text", "text": "ස්තූතියි / நன்றி / شكراً", "align": "center"},
      {"type": "qr", "value": "https://shop.example/orders/1042"},
      {"type": "space", "lines": 2},
      {"type": "cut"}
    ]
  }
}
```

## Label document

The `data` of a `label` job: the label stock, and what each label shows. It needs a printer set up as
a label printer; on any other printer the job fails and says so.

```json
{
  "version": "1",
  "widthMM": 38, "heightMM": 25,
  "across": 2, "gapXMM": 2, "gapMM": 3, "edgeMM": 1,
  "labels": [
    {"copies": 3, "blocks": [
      {"type": "text", "text": "Milk packet 1 l", "bold": true},
      {"type": "barcode", "symbology": "ean13", "value": "4006381333931"},
      {"type": "text", "text": "4006381333931", "maxLines": 1},
      {"type": "text", "text": "LKR 560.00", "bold": true, "sizeMM": 3}
    ]}
  ]
}
```

| Field | Meaning |
| --- | --- |
| `widthMM`, `heightMM` | Required. One label, 5 to 300 mm |
| `across` | labels side by side on the liner, default 1, at most 10 |
| `gapXMM`, `gapMM` | the space between labels side by side, and between one row and the next. `gapMM` 0 means a roll without gaps |
| `edgeMM` | from the liner's edge to the first label |
| `labels` | the designs, each with `copies` (default 1) and `blocks`. At most 5,000 labels |

Labels fill the places across the liner one after the other, so a new design starts where the last
one ended. Blocks are stacked from top to bottom, at most 20 on a label:

| `type` | Fields | Notes |
| --- | --- | --- |
| `text` | `text`, `align` (default `center`), `bold`, `sizeMM`, `maxLines` (default 2) | Without `sizeMM` the size follows the label's. Text that does not fit is made smaller, then cut after `maxLines` |
| `barcode` | `symbology`, `value`, `align`, `heightMM` | Without `heightMM` it takes the height the other blocks leave, at least 4 mm. Bars are always a whole number of dots, with the empty space scanners need |
| `qr` | `value`, `align`, `heightMM` | as `barcode` |
| `space` | `heightMM` | an empty strip |

A job fails when a barcode is too long for the label, the content does not fit, or the labels are
wider than the printer prints. Labels are sent as TSPL or ZPL pictures, whichever the model speaks.

## Minimal client

```js
const ws = new WebSocket("ws://127.0.0.1:17890");
const done = new Set();

ws.onmessage = (e) => {
  const m = JSON.parse(e.data);
  if (m.type === "hello") {
    ws.send(JSON.stringify(/* the print message above */));
  } else if (m.type === "job.status" && m.id === "order-1042-receipt") {
    if (m.state === "done" && !done.has(m.id)) { done.add(m.id); console.log("printed"); }
    if (m.state === "failed") console.error("print failed:", m.error);
  } else if (m.type === "error") {
    console.error(m.code, m.message);
  }
};
ws.onclose = (e) => { /* 1008: the site was blocked; 1009: a message was over 10 MiB */ };
```

## Running without a printer

`go run ./cmd/trayspool-dev -data ./data -out ./out -printers "Receipt58,Office" -receipt "Receipt58=58" -role "receipt=Receipt58" -allow "http://localhost:8080"`
starts the bridge with a fake spooler that writes every job to `./out` instead of printing:
`<n>-<printer>.bin` for ESC/POS to a receipt printer, `.png` for an image or a receipt to an office
printer, `.pdf` for a PDF. There is no prompt: the origins given to `-allow` are stored as allowed
in the `-data` directory, and stay allowed on later runs, with or without `-allow`, until that
directory is deleted. Every other site is refused. `-receipt` must name printers listed in
`-printers`. `go run ./cmd/trayspool-dev/client -origin http://localhost:8080 message.json`
sends a `print` message from a file and prints the statuses.
