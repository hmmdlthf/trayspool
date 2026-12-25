import 'dart:async';
import 'dart:io';

import 'core.dart';
import 'ffi_core.dart';

/// TraySpool inside another desktop app, for the one site the app belongs to. There is nothing to
/// install and nobody is asked anything: the site is allowed, every other site is refused.
///
/// ```dart
/// final printing = EmbeddedTraySpool(
///   dataDir: r'C:\Users\…\AppData\Local\GoPOS\printing',
///   site: Uri.parse('https://shop.example.com'),
///   version: '1.0.0',
/// );
/// final socket = await printing.connect(); // the protocol in docs/PROTOCOL.md
/// ```
///
/// The site's own pages in this computer's browser reach it too, at TraySpool's usual address.
/// When TraySpool itself, or another such app, already has that address, this one takes a free
/// port, so [connect] always works.
///
/// There is one core in a process: [stop] one before you start another.
class EmbeddedTraySpool {
  EmbeddedTraySpool({
    required this.dataDir,
    required this.site,
    required this.version,
    Core? core,
    this.address = '127.0.0.1:17890',
  }) : _core = core ?? FfiCore(libraryPath());

  /// Where the printers' setup and the waiting jobs are kept. Only one app may use it at a time.
  final String dataDir;

  /// The site that may print: only its scheme, host and port count.
  final Uri site;
  final String version;

  /// The address to try first.
  final String address;

  final Core _core;
  StreamSubscription<CoreEvent>? _events;
  Future<Uri>? _started;

  /// The core library: next to the app on Windows, in its `lib` folder on Linux, or the file named
  /// by the environment variable TRAYSPOOL_CORE_LIB.
  static String libraryPath() {
    final set = Platform.environment['TRAYSPOOL_CORE_LIB'];
    if (set != null && set.isNotEmpty) return set;
    final dir = File(Platform.resolvedExecutable).parent.path;
    return Platform.isWindows
        ? '$dir\\trayspool_core.dll'
        : '$dir/lib/libtrayspool_core.so';
  }

  /// Starts the core, once, and answers with its address.
  Future<Uri> start() => _started ??= _start().catchError((Object e) {
    _started = null; // the next call tries again
    throw e;
  });

  Future<Uri> _start() async {
    _events ??= _core.events.listen(_onEvent, onError: (_) {});
    for (final addr in [address, '127.0.0.1:0']) {
      final open = await _startAt(addr);
      if (open != null) {
        await _allowOnlySite();
        return open;
      }
      await _core.stop();
    }
    throw const CoreException('Printing could not start on this computer');
  }

  /// Starts at [addr]; null when the port could not be opened.
  Future<Uri?> _startAt(String addr) async {
    await _core.start(
      CoreConfig(
        dataDir: dataDir,
        tlsDir: '$dataDir${Platform.pathSeparator}tls',
        version: version,
        plainAddr: addr,
      ),
    );
    final status = await _core.call('status') as Map<String, dynamic>;
    final open = status['addrs'] as List? ?? const [];
    return open.isEmpty ? null : Uri.parse('ws://${open.first}');
  }

  /// The folder may come from a time when the app belonged to another site.
  Future<void> _allowOnlySite() async {
    final sites = await _core.call('sites') as List? ?? const [];
    for (final s in sites.cast<Map<String, dynamic>>()) {
      if (s['origin'] != site.origin) {
        await _core.call('removeSite', {'origin': s['origin']});
      }
    }
    await _core.call('setSite', {'origin': site.origin, 'decision': 'allowed'});
  }

  /// Opens a connection as [site].
  Future<WebSocket> connect() async =>
      WebSocket.connect('${await start()}', headers: {'Origin': site.origin});

  Future<void> stop() async {
    final started = _started;
    if (started == null) return;
    try {
      await started;
    } catch (_) {
      // it has stopped already
    }
    await _core.stop();
    await _events?.cancel();
    _events = null;
    _started = null;
  }

  void _onEvent(CoreEvent e) {
    switch (e) {
      case AskEvent():
        final own = e.origin == site.origin;
        _core.reply(e.id, {'decision': own ? 'allowed' : 'blocked'});
      case PickEvent():
        // the app has its own screen to choose printers: fail the job, which says so
        _core.reply(e.id, {'printer': ''});
      case RenderEvent():
        _core.reply(e.id, {'error': 'This app does not print web pages'});
      default:
    }
  }
}
