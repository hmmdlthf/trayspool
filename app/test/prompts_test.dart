import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:trayspool/app.dart';
import 'package:trayspool/core/core.dart';
import 'package:trayspool/core/fake_core.dart';
import 'package:trayspool/prompts.dart';

/// Records what the prompts asked of the window.
class FakePromptWindow implements PromptWindow {
  final List<String> log = [];

  @override
  Future<void> bringForward() async => log.add('forward');

  @override
  Future<void> restore() async => log.add('restore');
}

const _printers = [
  {'name': 'Kitchen', 'default': false},
  {'name': 'Front desk', 'default': true},
];

Future<FakePromptWindow> _show(WidgetTester tester, FakeCore core) async {
  final window = FakePromptWindow();
  await tester.pumpWidget(
    MaterialApp(
      builder: (context, child) =>
          PromptLayer(core: core, window: window, child: child!),
      home: const Scaffold(body: Text('the app')),
    ),
  );
  await tester.pumpAndSettle();
  return window;
}

/// Each reply as `[id, payload]`, so payloads compare by content.
List<List<Object>> _replies(FakeCore core) => [
  for (final r in core.replies) [r.id, r.payload],
];

/// Sends [e] and waits until a prompt it shows takes clicks.
Future<void> _emit(WidgetTester tester, FakeCore core, CoreEvent e) async {
  core.emit(e);
  await tester.pumpAndSettle();
  await tester.pump(promptArmDelay);
}

void main() {
  testWidgets(
    'Allow sends allowed for that ask, and the window comes forward then back',
    (tester) async {
      final core = FakeCore();
      final window = await _show(tester, core);

      await _emit(tester, core, const AskEvent(7, 'https://shop.example'));
      expect(window.log, ['forward']);
      expect(
        find.text(
          'shop.example wants to print on this computer',
          findRichText: true,
        ),
        findsOneWidget,
      );
      expect(find.text('https://shop.example'), findsOneWidget);
      expect(
        find.text(
          'Only allow websites you trust. An allowed website can print without asking again.',
        ),
        findsOneWidget,
      );

      await tester.tap(find.widgetWithText(FilledButton, 'Allow'));
      await tester.pumpAndSettle();
      expect(_replies(core), [
        [
          7,
          {'decision': 'allowed'},
        ],
      ]);
      expect(find.text('Allow'), findsNothing);
      expect(window.log, ['forward', 'restore']);
    },
  );

  testWidgets('a new prompt ignores clicks at first', (tester) async {
    final core = FakeCore();
    await _show(tester, core);
    core.emit(const AskEvent(1, 'https://shop.example'));
    await tester.pumpAndSettle();

    await tester.tap(
      find.widgetWithText(FilledButton, 'Allow'),
      warnIfMissed: false,
    );
    await tester.pumpAndSettle();
    expect(core.replies, isEmpty);

    await tester.pump(promptArmDelay);
    await tester.tap(find.widgetWithText(FilledButton, 'Allow'));
    await tester.pumpAndSettle();
    expect(_replies(core), [
      [
        1,
        {'decision': 'allowed'},
      ],
    ]);
  });

  testWidgets('Block sends blocked', (tester) async {
    final core = FakeCore();
    await _show(tester, core);
    await _emit(tester, core, const AskEvent(3, 'https://shop.example'));

    await tester.tap(find.text('Block'));
    await tester.pumpAndSettle();
    expect(_replies(core), [
      [
        3,
        {'decision': 'blocked'},
      ],
    ]);
  });

  testWidgets('Esc and the close button send nothing', (tester) async {
    final core = FakeCore();
    final window = await _show(tester, core);

    await _emit(tester, core, const AskEvent(1, 'https://a.example'));
    await tester.sendKeyEvent(LogicalKeyboardKey.escape);
    await tester.pumpAndSettle();
    expect(find.text('Allow'), findsNothing);

    await _emit(tester, core, const AskEvent(2, 'https://b.example'));
    await tester.tap(find.byIcon(Icons.close));
    await tester.pumpAndSettle();
    expect(find.text('Allow'), findsNothing);

    expect(core.replies, isEmpty);
    expect(window.log, ['forward', 'restore', 'forward', 'restore']);
  });

  testWidgets(
    'a cancel closes the open prompt, and a tap after it sends nothing',
    (tester) async {
      final core = FakeCore();
      final window = await _show(tester, core);
      await _emit(tester, core, const AskEvent(5, 'https://shop.example'));

      // Keep the button's handler, as a click already on its way would.
      final allow = tester.widget<FilledButton>(
        find.widgetWithText(FilledButton, 'Allow'),
      );
      await _emit(tester, core, const CancelEvent(5));
      expect(find.text('Allow'), findsNothing);
      expect(window.log, ['forward', 'restore']);

      allow.onPressed!();
      await tester.pumpAndSettle();
      expect(core.replies, isEmpty);
    },
  );

  testWidgets('pick needs a choice first, then sends the printer', (
    tester,
  ) async {
    final core = FakeCore();
    await _show(tester, core);
    await _emit(tester, core, const PickEvent(9, 'kitchen', _printers));

    expect(
      find.text('Which printer should print kitchen tickets?'),
      findsOneWidget,
    );
    FilledButton use() =>
        tester.widget(find.widgetWithText(FilledButton, 'Use this printer'));
    expect(use().onPressed, isNull);

    await tester.tap(find.text('Front desk'));
    await tester.pumpAndSettle();
    expect(use().onPressed, isNotNull);

    await tester.tap(find.text('Use this printer'));
    await tester.pumpAndSettle();
    expect(_replies(core), [
      [
        9,
        {'printer': 'Front desk'},
      ],
    ]);
  });

  testWidgets('Not now sends {}', (tester) async {
    final core = FakeCore();
    await _show(tester, core);
    await _emit(tester, core, const PickEvent(4, 'document', _printers));
    expect(find.text('Which printer should print documents?'), findsOneWidget);

    await tester.tap(find.text('Not now'));
    await tester.pumpAndSettle();
    expect(_replies(core), [
      [4, <String, dynamic>{}],
    ]);
  });

  testWidgets('each role reads as plain words', (tester) async {
    final core = FakeCore();
    await _show(tester, core);
    for (final (role, words) in [
      ('receipt', 'receipts'),
      ('label', 'labels'),
    ]) {
      await _emit(tester, core, PickEvent(1, role, _printers));
      expect(find.text('Which printer should print $words?'), findsOneWidget);
      await tester.tap(find.text('Not now'));
      await tester.pumpAndSettle();
    }
  });

  testWidgets('two asks show in order, each answer going to its own site', (
    tester,
  ) async {
    final core = FakeCore();
    final window = await _show(tester, core);
    await _emit(tester, core, const AskEvent(1, 'https://first.example'));
    await _emit(tester, core, const AskEvent(2, 'https://second.example'));

    expect(find.text('https://first.example'), findsOneWidget);
    expect(find.text('https://second.example'), findsNothing);

    await tester.tap(find.text('Block'));
    await tester.pumpAndSettle();
    expect(find.text('https://second.example'), findsOneWidget);
    expect(window.log, ['forward', 'forward']);

    // The second click of a double-click lands on the next prompt's button: it does nothing.
    await tester.tap(find.text('Block'), warnIfMissed: false);
    await tester.pumpAndSettle();
    expect(find.text('https://second.example'), findsOneWidget);
    await tester.pump(promptArmDelay);

    await tester.tap(find.widgetWithText(FilledButton, 'Allow'));
    await tester.pumpAndSettle();
    expect(_replies(core), [
      [
        1,
        {'decision': 'blocked'},
      ],
      [
        2,
        {'decision': 'allowed'},
      ],
    ]);
    expect(window.log, ['forward', 'forward', 'restore']);
  });

  testWidgets('a cancel of the queued one drops it', (tester) async {
    final core = FakeCore();
    await _show(tester, core);
    await _emit(tester, core, const AskEvent(1, 'https://first.example'));
    await _emit(tester, core, const AskEvent(2, 'https://second.example'));
    await _emit(tester, core, const CancelEvent(2));

    expect(find.text('https://first.example'), findsOneWidget);
    await tester.tap(find.widgetWithText(FilledButton, 'Allow'));
    await tester.pumpAndSettle();

    expect(find.text('https://second.example'), findsNothing);
    expect(find.text('Allow'), findsNothing);
    expect(_replies(core), [
      [
        1,
        {'decision': 'allowed'},
      ],
    ]);
  });

  testWidgets('a pick choice does not carry over to the next pick', (
    tester,
  ) async {
    final core = FakeCore();
    await _show(tester, core);
    await _emit(tester, core, const PickEvent(1, 'kitchen', _printers));
    await _emit(tester, core, const PickEvent(2, 'kitchen', _printers));

    await tester.tap(find.text('Kitchen'));
    await tester.pumpAndSettle();
    await _emit(tester, core, const CancelEvent(1));

    final use = tester.widget<FilledButton>(
      find.widgetWithText(FilledButton, 'Use this printer'),
    );
    expect(use.onPressed, isNull);
    expect(core.replies, isEmpty);
  });

  testWidgets('other events are not prompts', (tester) async {
    final core = FakeCore();
    final window = await _show(tester, core);
    await _emit(tester, core, const SitesChanged());
    await _emit(tester, core, const CancelEvent(42));
    expect(find.text('the app'), findsOneWidget);
    expect(window.log, isEmpty);
    expect(core.replies, isEmpty);
  });

  testWidgets('the app shows a prompt on top of a page\'s own dialog', (
    tester,
  ) async {
    final core = FakeCore(
      results: {'printers': const [], 'roles': const <String, dynamic>{}},
    );
    final window = FakePromptWindow();
    await tester.pumpWidget(TraySpoolApp(core: core, promptWindow: window));
    await tester.pumpAndSettle();
    final navigator = tester.state<NavigatorState>(find.byType(Navigator));
    showDialog<void>(
      context: navigator.context,
      builder: (_) => const AlertDialog(content: Text('a page dialog')),
    );
    await tester.pumpAndSettle();

    await _emit(tester, core, const AskEvent(1, 'https://shop.example'));
    await tester.tap(find.widgetWithText(FilledButton, 'Allow'));
    await tester.pumpAndSettle();
    expect(_replies(core), [
      [
        1,
        {'decision': 'allowed'},
      ],
    ]);
    expect(find.text('a page dialog'), findsOneWidget);
    expect(window.log, ['forward', 'restore']);
  });
}
