import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:trayspool/core/core.dart';
import 'package:trayspool/core/fake_core.dart';
import 'package:trayspool/pages/sites_page.dart';

final _now = DateTime.utc(2026, 12, 15, 12);
const _never = '0001-01-01T00:00:00Z';

Map<String, dynamic> _site(String origin, String decision, String lastUsed) => {
  'origin': origin,
  'decision': decision,
  'decidedAt': '2026-12-01T00:00:00Z',
  'lastUsedAt': lastUsed,
};

Future<void> _show(WidgetTester tester, Core core) async {
  await tester.pumpWidget(
    MaterialApp(
      home: Scaffold(
        body: SitesPage(core: core, now: () => _now),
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
  testWidgets('rows are sorted by last use and say when', (tester) async {
    final core = FakeCore(
      results: {
        'sites': [
          _site('https://a.example', 'allowed', _never),
          _site('https://b.example', 'blocked', '2026-12-15T11:55:00Z'),
          _site('https://c.example', 'allowed', '2026-12-15T11:59:30Z'),
          _site('https://d.example', 'allowed', '2026-12-13T09:00:00Z'),
        ],
      },
    );
    await _show(tester, core);

    final origins = tester
        .widgetList<Text>(find.byKey(const ValueKey('origin')))
        .map((t) => t.data)
        .toList();
    expect(origins, [
      'https://c.example',
      'https://b.example',
      'https://d.example',
      'https://a.example',
    ]);
    expect(find.text('Last used just now'), findsOneWidget);
    expect(find.text('Last used 5 minutes ago'), findsOneWidget);
    expect(find.text('Last used 2 days ago'), findsOneWidget);
    expect(find.text('Never'), findsOneWidget);
    expect(find.text('Allowed'), findsNWidgets(3));
    expect(find.text('Blocked'), findsOneWidget);
    expect(find.text('Allow'), findsOneWidget);
    expect(find.text('Block'), findsNWidgets(3));
  });

  testWidgets('Block calls setSite blocked', (tester) async {
    final core = FakeCore(
      results: {
        'sites': [_site('https://shop.example', 'allowed', _never)],
      },
    );
    await _show(tester, core);

    await tester.tap(find.text('Block'));
    await tester.pumpAndSettle();

    expect(_params(core, 'setSite'), [
      {'origin': 'https://shop.example', 'decision': 'blocked'},
    ]);
  });

  testWidgets('Allow calls setSite allowed', (tester) async {
    final core = FakeCore(
      results: {
        'sites': [_site('https://shop.example', 'blocked', _never)],
      },
    );
    await _show(tester, core);

    await tester.tap(find.text('Allow'));
    await tester.pumpAndSettle();

    expect(_params(core, 'setSite'), [
      {'origin': 'https://shop.example', 'decision': 'allowed'},
    ]);
  });

  testWidgets('Remove asks first, then calls removeSite', (tester) async {
    final core = FakeCore(
      results: {
        'sites': [_site('https://shop.example', 'allowed', _never)],
      },
    );
    await _show(tester, core);

    await tester.tap(find.text('Remove'));
    await tester.pumpAndSettle();
    expect(
      find.text(
        'Remove shop.example? It will have to ask again before it can print.',
      ),
      findsOneWidget,
    );
    expect(_params(core, 'removeSite'), isEmpty);

    await tester.tap(find.widgetWithText(FilledButton, 'Remove'));
    await tester.pumpAndSettle();
    expect(_params(core, 'removeSite'), [
      {'origin': 'https://shop.example'},
    ]);
  });

  testWidgets('Cancel on the Remove question removes nothing', (tester) async {
    final core = FakeCore(
      results: {
        'sites': [_site('https://shop.example', 'allowed', _never)],
      },
    );
    await _show(tester, core);

    await tester.tap(find.text('Remove'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Cancel'));
    await tester.pumpAndSettle();

    expect(_params(core, 'removeSite'), isEmpty);
    expect(find.textContaining('It will have to ask again'), findsNothing);
  });

  testWidgets('the list refreshes on SitesChanged', (tester) async {
    var sites = <Map<String, dynamic>>[];
    final core = FakeCore(results: {'sites': (_) => sites});
    await _show(tester, core);
    expect(find.text('No websites have asked to print yet.'), findsOneWidget);

    sites = [_site('https://shop.example', 'allowed', _never)];
    core.emit(const SitesChanged());
    await tester.pumpAndSettle();

    expect(find.text('https://shop.example'), findsOneWidget);
    expect(find.text('No websites have asked to print yet.'), findsNothing);
  });

  testWidgets('a failed change is shown', (tester) async {
    final core = FakeCore(
      results: {
        'sites': [_site('https://shop.example', 'allowed', _never)],
      },
    )..fail('setSite', 'the settings file could not be saved');
    await _show(tester, core);

    await tester.tap(find.text('Block'));
    await tester.pumpAndSettle();

    expect(
      find.text(
        "TraySpool can't change https://shop.example: "
        'the settings file could not be saved',
      ),
      findsOneWidget,
    );
  });

  testWidgets('a list error shows why and Try again', (tester) async {
    var fail = true;
    final core = FakeCore(
      results: {
        'sites': (_) => fail
            ? throw const CoreException('TraySpool has not started')
            : <Map<String, dynamic>>[],
      },
    );
    await _show(tester, core);

    expect(
      find.text("TraySpool can't list the websites: TraySpool has not started"),
      findsOneWidget,
    );
    expect(find.text('No websites have asked to print yet.'), findsNothing);
    fail = false;
    await tester.tap(find.text('Try again'));
    await tester.pumpAndSettle();
    expect(find.text('No websites have asked to print yet.'), findsOneWidget);
  });
}
