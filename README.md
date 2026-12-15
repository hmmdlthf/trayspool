# printbridge

A small desktop app that lets websites print silently (receipts, PDFs, images, HTML, raw ESC/POS)
to local printers over a loopback WebSocket. `printbridge` is a working name; the product name is
still open.

This repository holds the Go core: protocol, receipt renderer, ESC/POS encoder, job queue and the
local route. See [docs/design.md](docs/design.md) for the design.
