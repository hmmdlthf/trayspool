// Runs against the real core in its dev mode, which writes prints to files:
//   go build -buildmode=c-shared -o /tmp/core.so ./cmd/trayspool-core
//   cd dart/trayspool_core && TRAYSPOOL_CORE_LIB=/tmp/core.so dart test
import 'dart:convert';
import 'dart:io';

import 'package:test/test.dart';
import 'package:trayspool_core/trayspool_core.dart';

void main() {
  final skip = Platform.environment['TRAYSPOOL_CORE_LIB'] == null
      ? 'set TRAYSPOOL_CORE_LIB to the core library'
      : false;
  final site = Uri.parse('https://shop.example/app/');
  late Directory dir;
  late EmbeddedTraySpool tray;

  setUp(() async => dir = await Directory.systemTemp.createTemp('embedded_'));
  tearDown(() async {
    await tray.stop();
    await dir.delete(recursive: true);
  });

  Future<Map<String, dynamic>> next(Stream<dynamic> s, String type) async =>
      await s
          .map((m) => jsonDecode(m as String) as Map<String, dynamic>)
          .firstWhere((m) => m['type'] == type)
          .timeout(const Duration(seconds: 10));

  test('prints for its own site without a question', () async {
    tray = EmbeddedTraySpool(
      dataDir: dir.path,
      site: site,
      version: '1.2.3',
      address: '127.0.0.1:0',
    );
    final ws = await tray.connect();
    final messages = ws.asBroadcastStream();
    expect((await next(messages, 'hello'))['bridge'], '1.2.3');

    // no printer has been chosen yet: the job fails at once and says so
    final print = {
      'type': 'print',
      'kind': 'receipt',
      'copies': 1,
      'printer': {'role': 'receipt'},
      'data': {
        'version': '1',
        'blocks': [
          {'type': 'text', 'text': 'Tea'},
        ],
      },
    };
    Future<Map<String, dynamic>> done(String id) => messages
        .map((m) => jsonDecode(m as String) as Map<String, dynamic>)
        .firstWhere(
          (m) => m['id'] == id && ['done', 'failed'].contains(m['state']),
        )
        .timeout(const Duration(seconds: 10));
    var end = done('a');
    ws.add(jsonEncode({...print, 'id': 'a'}));
    final failed = await end;
    expect(failed['state'], 'failed');
    expect(failed['error'], contains('no printer was chosen'));

    end = done('b');
    ws.add(
      jsonEncode({
        ...print,
        'id': 'b',
        'printer': {'name': 'Receipt'},
      }),
    );
    final printed = await end;
    expect(printed['state'], 'done', reason: '$printed');
    expect(Directory('${dir.path}/out').listSync(), hasLength(1));

    // every other site is refused
    await expectLater(
      WebSocket.connect(
        '${await tray.start()}',
        headers: {'Origin': 'https://other.example'},
      ),
      throwsA(isA<WebSocketException>()),
    );
    await ws.close();
  }, skip: skip);

  test('takes a free port when TraySpool runs already', () async {
    final taken = await ServerSocket.bind('127.0.0.1', 0);
    addTearDown(taken.close);
    tray = EmbeddedTraySpool(
      dataDir: dir.path,
      site: site,
      version: '1',
      address: '127.0.0.1:${taken.port}',
    );
    expect((await tray.start()).port, isNot(taken.port));
    await (await tray.connect()).close();
  }, skip: skip);

  test('moves to another site', () async {
    tray = EmbeddedTraySpool(
      dataDir: dir.path,
      site: site,
      version: '1',
      address: '127.0.0.1:0',
    );
    await (await tray.connect()).close();
    await tray.stop();
    tray = EmbeddedTraySpool(
      dataDir: dir.path,
      site: Uri.parse('http://new.example:8080'),
      version: '1',
      address: '127.0.0.1:0',
    );
    await (await tray.connect()).close();
    await expectLater(
      WebSocket.connect(
        '${await tray.start()}',
        headers: {'Origin': site.origin},
      ),
      throwsA(isA<WebSocketException>()),
    );
  }, skip: skip);
}
