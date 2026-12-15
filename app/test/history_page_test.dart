import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:trayspool/core/core.dart';
import 'package:trayspool/core/fake_core.dart';
import 'package:trayspool/pages/history_page.dart';

final _now = DateTime(2026, 12, 15, 14, 30);

Map<String, dynamic> _entry(
  String origin,
  String id,
  String state, {
  String error = '',
  DateTime? at,
}) => {
  'origin': origin,
  'id': id,
  'state': state,
  'error': error,
  'at': (at ?? DateTime(2026, 12, 15, 9, 5)).toUtc().toIso8601String(),
};

Future<void> _show(WidgetTester tester, Core core) async {
  await tester.pumpWidget(
    MaterialApp(
      home: Scaffold(
        body: HistoryPage(core: core, now: () => _now),
      ),
    ),
  );
  await tester.pumpAndSettle();
}

List<Map<String, dynamic>?> _params(FakeCore core, String method) => [
  for (final c in core.calls)
    if (c.method == method) c.params,
];

void main() {
  testWidgets('reads the newest 100 and says each state in words', (
    tester,
  ) async {
    final core = FakeCore(
      results: {
        'history': [
          _entry(
            'https://shop.example',
            'j4',
            'failed',
            error: 'the printer is offline',
          ),
          _entry('https://shop.example', 'j3', 'done'),
          _entry('https://shop.example', 'j2', 'printing'),
          _entry(
            'https://pos.example',
            'j1',
            'queued',
            at: DateTime(2026, 12, 12, 8, 7),
          ),
        ],
      },
    );
    await _show(tester, core);

    expect(_params(core, 'history'), [
      {'limit': 100},
    ]);
    expect(find.text('Failed: the printer is offline'), findsOneWidget);
    expect(find.text('Printed'), findsOneWidget);
    expect(find.text('Printing'), findsOneWidget);
    expect(find.text('Waiting'), findsOneWidget);
    expect(find.text('09:05 · https://shop.example · j3'), findsOneWidget);
    expect(
      find.text('12 Dec 08:07 · https://pos.example · j1'),
      findsOneWidget,
    );
  });

  testWidgets('history updates on JobEvent', (tester) async {
    final core = FakeCore(
      results: {
        'history': [_entry('https://shop.example', 'j1', 'queued')],
      },
    );
    await _show(tester, core);
    expect(find.text('Waiting'), findsOneWidget);

    core.emit(
      const JobEvent('https://shop.example', {
        'type': 'status',
        'id': 'j1',
        'state': 'printing',
      }),
    );
    await tester.pumpAndSettle();
    expect(find.text('Printing'), findsOneWidget);
    expect(find.text('Waiting'), findsNothing);

    core.emit(
      const JobEvent('https://pos.example', {
        'type': 'status',
        'id': 'j1',
        'state': 'failed',
        'error': 'the printer is paused',
      }),
    );
    await tester.pumpAndSettle();
    final titles = tester
        .widgetList<ListTile>(find.byType(ListTile))
        .map((t) => (t.title as Text).data)
        .toList();
    expect(titles, ['Failed: the printer is paused', 'Printing']);
    expect(find.text('14:30 · https://pos.example · j1'), findsOneWidget);
  });

  testWidgets('Clear history asks first', (tester) async {
    final core = FakeCore(
      results: {
        'history': [_entry('https://shop.example', 'j1', 'done')],
      },
    );
    await _show(tester, core);

    await tester.tap(find.text('Clear history'));
    await tester.pumpAndSettle();
    expect(_params(core, 'clearHistory'), isEmpty);
    await tester.tap(find.text('Cancel'));
    await tester.pumpAndSettle();
    expect(_params(core, 'clearHistory'), isEmpty);
    expect(find.text('Printed'), findsOneWidget);

    await tester.tap(find.text('Clear history'));
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(FilledButton, 'Clear'));
    await tester.pumpAndSettle();
    expect(_params(core, 'clearHistory'), hasLength(1));
    expect(find.text('Printed'), findsNothing);
    expect(find.text('No print jobs yet.'), findsOneWidget);
  });

  testWidgets('no jobs', (tester) async {
    final core = FakeCore(results: {'history': []});
    await _show(tester, core);

    expect(find.text('No print jobs yet.'), findsOneWidget);
    final clear = tester.widget<TextButton>(
      find.widgetWithText(TextButton, 'Clear history'),
    );
    expect(clear.onPressed, isNull);
  });

  testWidgets('a read error shows why and Try again', (tester) async {
    var fail = true;
    final core = FakeCore(
      results: {
        'history': (_) => fail
            ? throw const CoreException('TraySpool has not started')
            : [_entry('https://shop.example', 'j1', 'done')],
      },
    );
    await _show(tester, core);

    expect(
      find.text("TraySpool can't read the history: TraySpool has not started"),
      findsOneWidget,
    );
    fail = false;
    await tester.tap(find.text('Try again'));
    await tester.pumpAndSettle();
    expect(find.text('Printed'), findsOneWidget);
  });
}
