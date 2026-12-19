import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:trayspool/core/core.dart';
import 'package:trayspool/core/fake_core.dart';
import 'package:trayspool/pages/settings_page.dart';

Map<String, dynamic> _status({
  List<String> addrs = const ['127.0.0.1:17890'],
  bool secure = false,
  String startError = '',
}) => {
  'version': '1.2.3',
  'addrs': addrs,
  'secure': secure,
  'startError': startError,
};

Future<void> _show(
  WidgetTester tester,
  Core core, {
  String? startFailure,
  Future<bool> Function()? webView2Missing,
  Future<void> Function()? quit,
}) async {
  await tester.pumpWidget(
    MaterialApp(
      home: Scaffold(
        body: SettingsPage(
          core: core,
          startFailure: startFailure,
          webView2Missing: webView2Missing,
          quit: quit,
        ),
      ),
    ),
  );
  await tester.pumpAndSettle();
}

void main() {
  testWidgets('shows the version, the addresses and that wss is off', (
    tester,
  ) async {
    final core = FakeCore(
      results: {
        'status': _status(),
        'autostart': false,
        'update': {'state': 'idle', 'version': '', 'error': ''},
      },
    );
    await _show(tester, core);

    expect(find.textContaining('1.2.3'), findsOneWidget);
    expect(find.textContaining('127.0.0.1:17890'), findsOneWidget);
    expect(find.text('Secure connections (wss): Off'), findsOneWidget);
    expect(
      find.text('Run the TraySpool setup again to turn this on.'),
      findsOneWidget,
    );
    expect(find.textContaining("can't receive print jobs"), findsNothing);
  });

  testWidgets('wss on hides the setup hint', (tester) async {
    final core = FakeCore(
      results: {
        'status': _status(
          addrs: ['127.0.0.1:17890', '127.0.0.1:17891'],
          secure: true,
        ),
        'autostart': false,
      },
    );
    await _show(tester, core);

    expect(find.text('Secure connections (wss): On'), findsOneWidget);
    // wss listening does not mean browsers trust it: that needs the certificate approved.
    expect(
      find.text(
        'Browsers accept them only if you approved the certificate during setup.',
      ),
      findsOneWidget,
    );
    expect(
      find.text('Run the TraySpool setup again to turn this on.'),
      findsNothing,
    );
    expect(find.textContaining('127.0.0.1:17891'), findsOneWidget);
  });

  testWidgets(
    'a start error shows the banner, and Try again calls retryStart',
    (tester) async {
      var retried = false;
      final core = FakeCore(
        results: {
          'status': (_) => retried
              ? _status()
              : _status(
                  addrs: [],
                  startError: 'port 17890 is already in use by another program',
                ),
          'autostart': false,
          'retryStart': (_) {
            retried = true;
            return null;
          },
        },
      );
      await _show(tester, core);

      expect(
        find.text(
          "TraySpool can't receive print jobs: "
          'port 17890 is already in use by another program',
        ),
        findsOneWidget,
      );
      await tester.tap(find.text('Try again'));
      await tester.pumpAndSettle();

      expect(core.calls.map((c) => c.method), contains('retryStart'));
      expect(find.textContaining("can't receive print jobs"), findsNothing);
      expect(find.textContaining('127.0.0.1:17890'), findsOneWidget);
    },
  );

  testWidgets('a start error while addresses are live is a warning', (
    tester,
  ) async {
    const warning =
        'TraySpool could not load its certificate, so secure connections '
        '(wss) are off. Run the TraySpool setup again to fix this.';
    final core = FakeCore(
      results: {
        'status': _status(startError: warning),
        'autostart': false,
      },
    );
    await _show(tester, core);

    expect(find.text(warning), findsOneWidget);
    expect(find.textContaining("can't receive print jobs"), findsNothing);
    expect(find.text('Try again'), findsNothing);
    expect(find.textContaining('127.0.0.1:17890'), findsOneWidget);
  });

  testWidgets('a core that did not start shows why', (tester) async {
    final core = FakeCore()
      ..fail(
        'status',
        'TraySpool could not start: config: dataDir is required',
      );
    await _show(
      tester,
      core,
      startFailure: 'TraySpool could not start: config: dataDir is required',
    );

    expect(
      find.text('TraySpool could not start: config: dataDir is required'),
      findsOneWidget,
    );
    expect(find.textContaining("can't receive print jobs"), findsNothing);
  });

  testWidgets('a status error offers Try again, which reads the status again', (
    tester,
  ) async {
    var calls = 0;
    final core = FakeCore(
      results: {
        'status': (_) => ++calls == 1
            ? throw const CoreException('the core did not answer')
            : _status(),
        'autostart': false,
      },
    );
    await _show(tester, core);

    expect(
      find.text("TraySpool can't read its status: the core did not answer"),
      findsOneWidget,
    );
    await tester.tap(find.text('Try again'));
    await tester.pumpAndSettle();

    expect(find.textContaining("can't read its status"), findsNothing);
    expect(find.textContaining('127.0.0.1:17890'), findsOneWidget);
    expect(core.calls.map((c) => c.method), isNot(contains('retryStart')));
  });

  testWidgets('the sign-in switch calls setAutostart', (tester) async {
    final core = FakeCore(results: {'status': _status(), 'autostart': false});
    await _show(tester, core);

    expect(find.text('Start TraySpool when I sign in'), findsOneWidget);
    await tester.tap(find.byType(Switch));
    await tester.pumpAndSettle();

    final set = core.calls.where((c) => c.method == 'setAutostart').toList();
    expect(set, hasLength(1));
    expect(set.single.params, {'on': true});
    expect(tester.widget<Switch>(find.byType(Switch)).value, isTrue);
  });

  testWidgets('a failed switch change shows why and keeps the old value', (
    tester,
  ) async {
    final core = FakeCore(results: {'status': _status(), 'autostart': false})
      ..fail('setAutostart', 'starting with Windows is not available');
    await _show(tester, core);

    await tester.tap(find.byType(Switch));
    await tester.pumpAndSettle();

    expect(find.text('starting with Windows is not available'), findsOneWidget);
    expect(tester.widget<Switch>(find.byType(Switch)).value, isFalse);
  });

  testWidgets('the updates line follows the update events', (tester) async {
    final core = FakeCore(
      results: {
        'status': _status(),
        'autostart': false,
        'update': {'state': 'off', 'version': '', 'error': ''},
      },
    );
    await _show(tester, core);
    expect(find.text('Updates are off'), findsOneWidget);

    core.emit(
      const UpdateEvent({'state': 'ready', 'version': '1.3.0', 'error': ''}),
    );
    await tester.pumpAndSettle();
    expect(find.text('Version 1.3.0 is ready to install.'), findsOneWidget);
  });

  testWidgets('Restart to update applies the update, then quits', (
    tester,
  ) async {
    var quits = 0;
    final core = FakeCore(
      results: {
        'status': _status(),
        'autostart': false,
        'update': {'state': 'ready', 'version': '1.3.0', 'error': ''},
      },
    );
    await _show(tester, core, quit: () async => quits++);

    expect(find.text('Check now'), findsNothing);
    await tester.tap(find.text('Restart to update'));
    await tester.pumpAndSettle();

    expect(core.calls.map((c) => c.method), contains('applyUpdate'));
    expect(quits, 1);
  });

  testWidgets('a failed Restart to update says why and does not quit', (
    tester,
  ) async {
    var quits = 0;
    final core = FakeCore(
      results: {
        'status': _status(),
        'autostart': false,
        'update': {'state': 'ready', 'version': '1.3.0', 'error': ''},
      },
    )..fail('applyUpdate', 'the TraySpool launcher is missing');
    await _show(tester, core, quit: () async => quits++);

    await tester.tap(find.text('Restart to update'));
    await tester.pumpAndSettle();

    expect(
      find.text("Can't update: the TraySpool launcher is missing"),
      findsOneWidget,
    );
    expect(quits, 0);
  });

  testWidgets('Restart to update shows only when an update is ready', (
    tester,
  ) async {
    final core = FakeCore(
      results: {
        'status': _status(),
        'autostart': false,
        'update': {'state': 'idle', 'version': '', 'error': ''},
      },
    );
    await _show(tester, core, quit: () async {});
    expect(find.text('Restart to update'), findsNothing);

    core.emit(
      const UpdateEvent({'state': 'ready', 'version': '1.3.0', 'error': ''}),
    );
    await tester.pumpAndSettle();
    expect(find.text('Restart to update'), findsOneWidget);
  });

  testWidgets('Check now calls checkUpdate', (tester) async {
    final core = FakeCore(
      results: {
        'status': _status(),
        'autostart': false,
        'update': {'state': 'idle', 'version': '', 'error': ''},
      },
    );
    await _show(tester, core);

    await tester.tap(find.text('Check now'));
    await tester.pumpAndSettle();
    expect(core.calls.map((c) => c.method), contains('checkUpdate'));
  });

  testWidgets('no Check now while updates are off or a check runs', (
    tester,
  ) async {
    final core = FakeCore(
      results: {
        'status': _status(),
        'autostart': false,
        'update': {'state': 'off', 'version': '', 'error': ''},
      },
    );
    await _show(tester, core);
    expect(find.text('Check now'), findsNothing);

    core.emit(
      const UpdateEvent({'state': 'checking', 'version': '', 'error': ''}),
    );
    await tester.pumpAndSettle();
    final button = tester.widget<TextButton>(
      find.widgetWithText(TextButton, 'Check now'),
    );
    expect(button.onPressed, isNull);
  });

  testWidgets('a missing WebView2 Runtime shows a notice with the link', (
    tester,
  ) async {
    final core = FakeCore(results: {'status': _status()});
    await _show(tester, core, webView2Missing: () async => true);

    expect(
      find.textContaining(
        'HTML printing needs the Microsoft Edge WebView2 Runtime',
      ),
      findsOneWidget,
    );
    expect(
      find.textContaining('https://go.microsoft.com/fwlink/p/?LinkId=2124703'),
      findsOneWidget,
    );
  });

  testWidgets('no notice when the WebView2 Runtime is there', (tester) async {
    final core = FakeCore(results: {'status': _status()});
    await _show(tester, core, webView2Missing: () async => false);

    expect(find.textContaining('WebView2'), findsNothing);
  });
}
