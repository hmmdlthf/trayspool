// Runs the Dart binding against the real core library in its dev mode (a FileSpooler with the
// printers Office and Receipt). Build the library, then from app/:
//   TRAYSPOOL_CORE_LIB=$PWD/linux/core/libtrayspool_core.so flutter test --tags ffi
@Tags(['ffi'])
library;

import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:trayspool/core/core.dart';
import 'package:trayspool/core/ffi_core.dart';

const _origin = 'https://shop.example';

void main() {
  final libPath = Platform.environment['TRAYSPOOL_CORE_LIB'];
  final skip = libPath == null
      ? 'set TRAYSPOOL_CORE_LIB to the core library'
      : false;

  late FfiCore core;
  late Directory dataDir;
  late int port;

  setUpAll(() async {
    if (libPath == null) return;
    dataDir = await Directory.systemTemp.createTemp('trayspool_ffi_');
    core = FfiCore(libPath);
    await core.start(
      CoreConfig(
        dataDir: dataDir.path,
        tlsDir: '${dataDir.path}/tls',
        version: '9.9.9-ffi',
        plainAddr: '127.0.0.1:0',
      ),
    );
  });

  tearDownAll(() async {
    if (libPath == null) return;
    await core.stop();
    await dataDir.delete(recursive: true);
  });

  test('status reports the version and the address', () async {
    final status = await core.call('status') as Map<String, dynamic>;
    expect(status['version'], '9.9.9-ffi');
    expect(status['startError'], '');
    final addrs = (status['addrs'] as List).cast<String>();
    expect(addrs, hasLength(1));
    port = int.parse(addrs.single.split(':').last);
  }, skip: skip);

  test('an error answer throws CoreException', () async {
    await expectLater(
      core.call('setRole', {'role': 'nope', 'printer': 'Office'}),
      throwsA(
        isA<CoreException>().having(
          (e) => e.message,
          'message',
          contains('not a role'),
        ),
      ),
    );
    await expectLater(core.call('noSuchMethod'), throwsA(isA<CoreException>()));
  }, skip: skip);

  test('a new site raises AskEvent, allowing it delivers hello, and a receipt prints', () async {
    final ask = core.events.where((e) => e is AskEvent).cast<AskEvent>().first;
    final connecting = WebSocket.connect(
      'ws://127.0.0.1:$port',
      headers: {'Origin': _origin},
    );

    final event = await ask.timeout(const Duration(seconds: 10));
    expect(event.origin, _origin);
    core.reply(event.id, {'decision': 'allowed'});

    final ws = await connecting.timeout(const Duration(seconds: 10));
    final messages = StreamIterator(
      ws.map((m) => jsonDecode(m as String) as Map<String, dynamic>),
    );
    expect(
      await messages.moveNext().timeout(const Duration(seconds: 10)),
      isTrue,
    );
    expect(messages.current['type'], 'hello');
    expect(messages.current['bridge'], '9.9.9-ffi');

    await core.call('setReceipt', {'name': 'Receipt', 'rollMM': 80});
    final done = core.events
        .where(
          (e) =>
              e is JobEvent &&
              e.status['id'] == 'ffi-1' &&
              e.status['state'] != 'queued' &&
              e.status['state'] != 'printing',
        )
        .cast<JobEvent>()
        .first;
    ws.add(
      jsonEncode({
        'type': 'print',
        'id': 'ffi-1',
        'kind': 'receipt',
        'printer': {'name': 'Receipt'},
        'data': {
          'version': '1',
          'rollMM': 80,
          'blocks': [
            {'type': 'text', 'text': 'TraySpool'},
            {'type': 'cut'},
          ],
        },
      }),
    );
    final job = await done.timeout(const Duration(seconds: 20));
    expect(job.origin, _origin);
    expect(job.status['state'], 'done', reason: '${job.status['error']}');

    final out = Directory('${dataDir.path}/out')
        .listSync()
        .whereType<File>()
        .toList();
    expect(out, hasLength(1));
    expect(out.single.path, endsWith('-Receipt.bin'));
    expect(out.single.readAsBytesSync().take(2), [0x1B, 0x40]);

    await messages.cancel();
    await ws.close();
  }, skip: skip);
}
