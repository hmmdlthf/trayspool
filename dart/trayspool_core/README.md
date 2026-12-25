# trayspool_core

The TraySpool core for Dart. The TraySpool app is built on it, and so can any Flutter desktop app
that should print receipts and labels by itself.

`EmbeddedTraySpool` runs the core inside your app for one site: that site prints without a
question, every other site is refused. It speaks the protocol in
[docs/PROTOCOL.md](../../docs/PROTOCOL.md).

The app has to carry the core library, `trayspool_core.dll`, next to its `.exe`:

```
go build -buildmode=c-shared -o trayspool_core.dll ./cmd/trayspool-core
```

It needs a C compiler (MinGW-w64 on Windows). On Linux the library is `lib/libtrayspool_core.so`
and only writes prints to files, for tests.
