import 'dart:async';

import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:trayspool/core/core.dart';
import 'package:trayspool/core/fake_core.dart';
import 'package:trayspool/html_render.dart';

const _origin = 'https://shop.example';

RenderEvent _render({
  int id = 5,
  String origin = _origin,
  String html = '<p>hi</p>',
  String url = '',
  Map<String, dynamic> options = const {},
}) => RenderEvent(id, origin, html, url, options, r'C:\data\render\5.pdf');

/// Answers trayspool/html calls with [handler], recording each call.
List<MethodCall> _mockChannel(
  Future<Object?> Function(MethodCall call) handler,
) {
  final calls = <MethodCall>[];
  TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
      .setMockMethodCallHandler(htmlChannel, (call) {
        calls.add(call);
        return handler(call);
      });
  addTearDown(
    () => TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(htmlChannel, null),
  );
  return calls;
}

/// Waits until [core] has [n] replies.
Future<void> _replies(FakeCore core, int n) async {
  for (var i = 0; i < 100 && core.replies.length < n; i++) {
    await Future<void>.delayed(Duration.zero);
  }
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('renderArgs', () {
    test('no options: A4 portrait with 10 mm margins', () {
      final a = renderArgs(const {});
      expect(a['pageWidthIn'], 8.27);
      expect(a['pageHeightIn'], 11.69);
      expect(a['marginIn'], closeTo(10 / 25.4, 1e-9));
      expect(a['landscape'], false);
    });

    test('paperMM is converted to inches', () {
      final a = renderArgs(const {
        'paperMM': [80, 150],
      });
      expect(a['pageWidthIn'], closeTo(80 / 25.4, 1e-9));
      expect(a['pageHeightIn'], closeTo(150 / 25.4, 1e-9));
    });

    test('a paperMM with an unset side means A4', () {
      final a = renderArgs(const {
        'paperMM': [80, 0],
      });
      expect(a['pageWidthIn'], 8.27);
      expect(a['pageHeightIn'], 11.69);
    });

    test('marginMM above 0 is used as given, 0 means 10 mm', () {
      expect(
        renderArgs(const {'marginMM': 2.5})['marginIn'],
        closeTo(2.5 / 25.4, 1e-9),
      );
      expect(
        renderArgs(const {'marginMM': 0})['marginIn'],
        closeTo(10 / 25.4, 1e-9),
      );
    });

    test('landscape comes from orientation', () {
      expect(renderArgs(const {'orientation': 'landscape'})['landscape'], true);
      expect(renderArgs(const {'orientation': 'portrait'})['landscape'], false);
    });
  });

  group('withBase', () {
    test('goes right after <head>', () {
      expect(
        withBase(
          '<html><HEAD lang="x"><title>t</title></head></html>',
          _origin,
        ),
        '<html><HEAD lang="x"><base href="https://shop.example/"><title>t</title></head></html>',
      );
    });

    test('goes after <html> when there is no head, else first', () {
      expect(
        withBase('<html><p>a</p></html>', _origin),
        '<html><base href="https://shop.example/"><p>a</p></html>',
      );
      expect(
        withBase('<!doctype html><p>a</p>', _origin),
        '<!doctype html><base href="https://shop.example/"><p>a</p>',
      );
      expect(
        withBase('<p>a</p>', _origin),
        '<base href="https://shop.example/"><p>a</p>',
      );
    });

    test('markup with its own base is left alone', () {
      const html =
          '<head><BASE target="_top" HREF="https://cdn.example/"></head>';
      expect(withBase(html, _origin), html);
    });

    test('a <header> is not a <head>', () {
      expect(
        withBase('<header>x</header>', _origin),
        '<base href="https://shop.example/"><header>x</header>',
      );
    });

    test('the origin is escaped and loses any user name and password', () {
      expect(
        withBase('<p>a</p>', 'https://user:pw@shop.example:8443'),
        '<base href="https://shop.example:8443/"><p>a</p>',
      );
      expect(withBase('', 'https://a"b'), '<base href="https://a&quot;b/">');
    });
  });

  test('withoutUserInfo drops a user name and password only', () {
    expect(
      withoutUserInfo('https://user:pass@shop.example/r?a=1#f'),
      'https://shop.example/r?a=1#f',
    );
    expect(withoutUserInfo('https://shop.example/r'), 'https://shop.example/r');
    expect(withoutUserInfo(''), '');
  });

  test('blockedPorts: the bridge ports and every bound port', () {
    expect(blockedPorts(const []), [17890, 17891]);
    expect(
      blockedPorts(const ['127.0.0.1:17890', '127.0.0.1:50123', '[::1]:40000']),
      [17890, 17891, 40000, 50123],
    );
    expect(blockedPorts(const ['nonsense']), [17890, 17891]);
  });

  group('HtmlRenderer', () {
    test('sends render with the job and replies ok', () async {
      final core = FakeCore(
        results: {
          'status': {
            'addrs': ['127.0.0.1:17890', '127.0.0.1:61000'],
          },
        },
      );
      final calls = _mockChannel((_) async => null);
      final r = HtmlRenderer(core: core, userDataDir: r'C:\TraySpool\webview');
      addTearDown(r.dispose);

      core.emit(
        _render(
          options: const {
            'paperMM': [80, 150],
            'marginMM': 3,
            'orientation': 'landscape',
          },
        ),
      );
      await _replies(core, 1);

      expect(calls.single.method, 'render');
      final a = (calls.single.arguments as Map).cast<String, Object?>();
      expect(a['id'], 5);
      expect(a['origin'], _origin);
      expect(a['html'], '<base href="https://shop.example/"><p>hi</p>');
      expect(a['url'], '');
      expect(a['pageWidthIn'], closeTo(80 / 25.4, 1e-9));
      expect(a['pageHeightIn'], closeTo(150 / 25.4, 1e-9));
      expect(a['marginIn'], closeTo(3 / 25.4, 1e-9));
      expect(a['landscape'], true);
      expect(a['pdfPath'], r'C:\data\render\5.pdf');
      expect(a['timeoutMs'], 30000);
      expect(a['userDataDir'], r'C:\TraySpool\webview');
      expect(a['blockedPorts'], [17890, 17891, 61000]);
      expect(core.replies.single.id, 5);
      expect(core.replies.single.payload, {'ok': true});
    });

    test('a URL job sends the URL without credentials and no html', () async {
      final core = FakeCore();
      final calls = _mockChannel((_) async => null);
      final r = HtmlRenderer(core: core, userDataDir: 'w');
      addTearDown(r.dispose);

      core.emit(_render(html: '', url: 'https://u:p@shop.example/receipt/1'));
      await _replies(core, 1);

      final a = (calls.single.arguments as Map).cast<String, Object?>();
      expect(a['url'], 'https://shop.example/receipt/1');
      expect(a['html'], '');
      expect(a['blockedPorts'], [17890, 17891]); // status gave nothing
    });

    test('a platform error replies its message', () async {
      final core = FakeCore();
      _mockChannel(
        (_) async => throw PlatformException(
          code: 'load',
          message: 'the page could not be loaded',
        ),
      );
      final r = HtmlRenderer(core: core, userDataDir: 'w');
      addTearDown(r.dispose);

      core.emit(_render());
      await _replies(core, 1);

      expect(core.replies.single.payload, {
        'error': 'the page could not be loaded',
      });
    });

    test('a platform error without a message replies a plain one', () async {
      final core = FakeCore();
      _mockChannel((_) async => throw PlatformException(code: 'x'));
      final r = HtmlRenderer(core: core, userDataDir: 'w');
      addTearDown(r.dispose);

      core.emit(_render());
      await _replies(core, 1);

      expect(core.replies.single.payload, {
        'error': 'the page could not be rendered',
      });
    });

    test('without the channel (Linux) replies not available', () async {
      final core = FakeCore();
      final r = HtmlRenderer(core: core, userDataDir: 'w');
      addTearDown(r.dispose);

      core.emit(_render());
      await _replies(core, 1);

      expect(core.replies.single.payload, {
        'error': 'html printing is not available on this system',
      });
    });

    test('cancel calls cancel and the render then sends nothing', () async {
      final core = FakeCore();
      final calls = _mockChannel((call) async {
        if (call.method == 'render') {
          await Future<void>.delayed(const Duration(milliseconds: 20));
          throw PlatformException(code: 'cancelled', message: 'cancelled');
        }
        return null;
      });
      final r = HtmlRenderer(core: core, userDataDir: 'w');
      addTearDown(r.dispose);

      core.emit(_render(id: 9));
      await Future<void>.delayed(Duration.zero);
      core.emit(const CancelEvent(9));
      await Future<void>.delayed(const Duration(milliseconds: 50));

      expect([for (final c in calls) c.method], ['render', 'cancel']);
      expect(calls[1].arguments, {'id': 9});
      expect(core.replies, isEmpty);
    });

    test('runtimeMissing asks the runner; false without one', () async {
      final core = FakeCore();
      final r = HtmlRenderer(core: core, userDataDir: 'w');
      addTearDown(r.dispose);
      expect(await r.runtimeMissing(), false);

      _mockChannel((call) async => call.method == 'runtimeMissing');
      expect(await r.runtimeMissing(), true);
    });

    test('a cancel while reading the ports never starts the render', () async {
      final status = Completer<Object?>();
      final core = FakeCore(results: {'status': (_) => status.future});
      final calls = _mockChannel((_) async => null);
      final r = HtmlRenderer(core: core, userDataDir: 'w');
      addTearDown(r.dispose);

      core.emit(_render(id: 11));
      await Future<void>.delayed(Duration.zero);
      core.emit(const CancelEvent(11));
      await Future<void>.delayed(Duration.zero);
      status.complete({'addrs': <String>[]});
      await Future<void>.delayed(const Duration(milliseconds: 20));

      expect([for (final c in calls) c.method], ['cancel']);
      expect(core.replies, isEmpty);
    });

    test('any other failure replies a plain sentence', () async {
      final core = FakeCore();
      final r = HtmlRenderer(
        core: core,
        userDataDir: 'w',
        channel: _ThrowingChannel(),
      );
      addTearDown(r.dispose);

      core.emit(_render(id: 12));
      await _replies(core, 1);
      expect(core.replies.single.payload, {
        'error': 'the page could not be rendered',
      });

      // Nothing is left marked as rendering: a late cancel sends nothing on.
      core.emit(const CancelEvent(12));
      await Future<void>.delayed(Duration.zero);
    });
  });
}

class _ThrowingChannel extends MethodChannel {
  _ThrowingChannel() : super('trayspool/html');

  @override
  Future<T?> invokeMethod<T>(String method, [dynamic arguments]) =>
      throw StateError('E_SECRET 0x80004005');
}
