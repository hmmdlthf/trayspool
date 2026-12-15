import 'package:flutter_test/flutter_test.dart';
import 'package:trayspool/app.dart';
import 'package:trayspool/core/fake_core.dart';

void main() {
  final status = {
    'version': '1.0.0',
    'addrs': ['127.0.0.1:17890'],
    'secure': false,
    'startError': '',
  };

  testWidgets('the rail has Printers, Sites, History and Settings', (
    tester,
  ) async {
    final core = FakeCore(results: {'status': status, 'autostart': false});
    await tester.pumpWidget(TraySpoolApp(core: core));
    await tester.pumpAndSettle();

    for (final page in ['Printers', 'Sites', 'History', 'Settings']) {
      expect(find.text(page), findsWidgets);
    }
    expect(find.text('Start TraySpool when I sign in'), findsNothing);

    await tester.tap(find.text('Settings'));
    await tester.pumpAndSettle();
    expect(find.text('Start TraySpool when I sign in'), findsOneWidget);
  });

  testWidgets('a core that did not start opens on Settings', (tester) async {
    final core = FakeCore()..fail('status', 'TraySpool could not start: x');
    await tester.pumpWidget(
      TraySpoolApp(core: core, startFailure: 'TraySpool could not start: x'),
    );
    await tester.pumpAndSettle();

    expect(
      find.text(
        "TraySpool can't receive print jobs: TraySpool could not start: x",
      ),
      findsOneWidget,
    );
  });
}
