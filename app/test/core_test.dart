import 'package:flutter_test/flutter_test.dart';
import 'package:trayspool/core/core.dart';
import 'package:trayspool/core/fake_core.dart';

void main() {
  test('CoreEvent.fromJson reads every event the core sends', () {
    final ask = CoreEvent.fromJson({
      'event': 'ask',
      'id': 1,
      'origin': 'https://shop.example',
    });
    expect(
      ask,
      isA<AskEvent>()
          .having((e) => e.id, 'id', 1)
          .having((e) => e.origin, 'origin', 'https://shop.example'),
    );

    final pick = CoreEvent.fromJson({
      'event': 'pick',
      'id': 2,
      'role': 'kitchen',
      'printers': [
        {'name': 'Office', 'default': true},
        {'name': 'Receipt'},
      ],
    }) as PickEvent;
    expect(pick.role, 'kitchen');
    expect(pick.printers.map((p) => p['name']), ['Office', 'Receipt']);

    final render = CoreEvent.fromJson({
      'event': 'render',
      'id': 3,
      'origin': 'https://shop.example',
      'html': '<p>hi</p>',
      'url': '',
      'options': {
        'paperMM': [80, 150],
      },
      'pdfPath': '/data/render/3.pdf',
    }) as RenderEvent;
    expect(render.html, '<p>hi</p>');
    expect(render.options['paperMM'], [80, 150]);
    expect(render.pdfPath, '/data/render/3.pdf');

    expect(
      CoreEvent.fromJson({'event': 'cancel', 'id': 4}),
      isA<CancelEvent>().having((e) => e.id, 'id', 4),
    );

    final job = CoreEvent.fromJson({
      'event': 'job',
      'origin': 'https://shop.example',
      'status': {'type': 'job.status', 'id': 'a', 'state': 'done'},
    }) as JobEvent;
    expect(job.status['state'], 'done');

    expect(CoreEvent.fromJson({'event': 'sites'}), isA<SitesChanged>());
    final update = CoreEvent.fromJson({
      'event': 'update',
      'status': {
        'state': 'idle',
        'version': '',
        'error': '',
        'checkedAt': '0001-01-01T00:00:00Z',
      },
    }) as UpdateEvent;
    expect(update.status['state'], 'idle');

    expect(CoreEvent.fromJson({'event': 'something new'}), isNull);
  });

  test('CoreConfig leaves out the optional fields it does not have', () {
    expect(const CoreConfig(dataDir: 'd', tlsDir: 't', version: '1').toJson(), {
      'dataDir': 'd',
      'tlsDir': 't',
      'version': '1',
    });
    expect(
      const CoreConfig(
        dataDir: 'd',
        tlsDir: 't',
        version: '1',
        plainAddr: '127.0.0.1:0',
      ).toJson(),
      containsPair('plainAddr', '127.0.0.1:0'),
    );
  });

  test('FakeCore answers, fails, records and emits', () async {
    final core = FakeCore(
      results: {
        'status': {'version': '1.0.0'},
        'roles': (Map<String, dynamic>? p) => {'receipt': p?['x']},
      },
    );
    expect(await core.call('status'), {'version': '1.0.0'});
    expect(await core.call('roles', {'x': 'Office'}), {'receipt': 'Office'});
    expect(await core.call('printers'), isNull);

    core.fail('retryStart', 'port in use');
    await expectLater(
      core.call('retryStart'),
      throwsA(
        isA<CoreException>().having((e) => e.message, 'message', 'port in use'),
      ),
    );
    expect(core.calls.map((c) => c.method), [
      'status',
      'roles',
      'printers',
      'retryStart',
    ]);

    final got = <CoreEvent>[];
    core.events.listen(got.add);
    core.emit(const CancelEvent(7));
    expect(got.single, isA<CancelEvent>());

    core.reply(7, {'decision': 'allowed'});
    expect(core.replies.single.id, 7);
    expect(core.replies.single.payload, {'decision': 'allowed'});
  });
}
