import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:trayspool/app.dart';
import 'package:trayspool/core/core.dart';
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

    expect(find.text('TraySpool could not start: x'), findsOneWidget);
    expect(find.textContaining("can't receive print jobs"), findsNothing);
  });

  testWidgets(
    'Try again after a failed start starts the core again and clears the banner',
    (tester) async {
      var started = false;
      final core = FakeCore(
        results: {
          'status': (_) => started
              ? status
              : throw const CoreException('TraySpool could not start: x'),
          'autostart': (_) => started
              ? false
              : throw const CoreException('TraySpool could not start: x'),
        },
      );
      var starts = 0;
      await tester.pumpWidget(
        TraySpoolApp(
          core: core,
          startFailure: 'TraySpool could not start: x',
          startCore: () async {
            starts++;
            // The first retry still fails; the second one starts.
            if (starts == 1) return 'TraySpool could not start: y';
            started = true;
            return null;
          },
        ),
      );
      await tester.pumpAndSettle();

      await tester.tap(find.text('Try again'));
      await tester.pumpAndSettle();
      expect(starts, 1);
      expect(find.text('TraySpool could not start: y'), findsOneWidget);

      await tester.tap(find.text('Try again'));
      await tester.pumpAndSettle();
      expect(starts, 2);
      expect(find.textContaining('could not start'), findsNothing);
      expect(find.text('Try again'), findsNothing);
      expect(find.textContaining('127.0.0.1:17890'), findsOneWidget);
      expect(
        tester.widget<Switch>(find.byType(Switch)).onChanged,
        isNotNull,
        reason: 'the sign-in switch works once the core runs',
      );
    },
  );
}
