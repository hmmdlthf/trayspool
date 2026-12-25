import 'dart:async';
import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:trayspool/core/core.dart';
import 'package:trayspool/core/fake_core.dart';
import 'package:trayspool/pages/printers_page.dart';

// A 1x1 PNG.
const _png =
    'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNkYAAAAAYAAjCB0C8AAAAASUVORK5CYII=';

Map<String, dynamic> _printer(
  String name, {
  bool isDefault = false,
  bool receipt = false,
  int rollMM = 0,
  String driver = '',
  bool suggestReceipt = false,
  int suggestRollMM = 0,
}) => {
  'name': name,
  'default': isDefault,
  'receipt': receipt,
  'rollMM': rollMM,
  'roles': <String>[],
  'driver': driver,
  'suggestReceipt': suggestReceipt,
  'suggestRollMM': suggestRollMM,
};

const _noRoles = {'receipt': '', 'kitchen': '', 'label': '', 'document': ''};

Future<void> _show(WidgetTester tester, Core core) async {
  tester.view.physicalSize = const Size(1200, 2400);
  tester.view.devicePixelRatio = 1;
  addTearDown(tester.view.reset);
  await tester.pumpWidget(
    MaterialApp(
      home: Scaffold(body: PrintersPage(core: core)),
    ),
  );
  await tester.pumpAndSettle();
}

List<Map<String, dynamic>?> _params(FakeCore core, String method) => [
  for (final c in core.calls)
    if (c.method == method) c.params,
];

void main() {
  testWidgets('shows each printer with Default, the driver and the hint', (
    tester,
  ) async {
    final core = FakeCore(
      results: {
        'printers': [
          _printer('Office', isDefault: true, driver: 'HP LaserJet'),
          _printer(
            'POS-80',
            driver: 'POS-80 Printer',
            suggestReceipt: true,
            suggestRollMM: 80,
          ),
        ],
        'roles': _noRoles,
      },
    );
    await _show(tester, core);

    expect(find.text('Office'), findsWidgets);
    expect(find.text('Default'), findsOneWidget);
    expect(find.text('HP LaserJet'), findsOneWidget);
    expect(find.text('POS-80'), findsWidgets);
    expect(find.text('Looks like a receipt printer'), findsOneWidget);
  });

  testWidgets(
    'turning on the receipt switch for POS-80 calls setReceipt with 80 mm',
    (tester) async {
      var receipt = false;
      final core = FakeCore(
        results: {
          'printers': (_) => [
            _printer(
              'POS-80',
              receipt: receipt,
              rollMM: receipt ? 80 : 0,
              suggestReceipt: true,
              suggestRollMM: 80,
            ),
          ],
          'roles': _noRoles,
          'setReceipt': (_) {
            receipt = true;
            return null;
          },
          'unsetReceipt': (_) {
            receipt = false;
            return null;
          },
        },
      );
      await _show(tester, core);

      expect(find.text('58 mm'), findsNothing);
      await tester.tap(find.widgetWithText(SwitchListTile, 'Receipt printer'));
      await tester.pumpAndSettle();

      expect(_params(core, 'setReceipt'), [
        {'name': 'POS-80', 'rollMM': 80},
      ]);
      expect(find.text('Looks like a receipt printer'), findsNothing);
      expect(find.text('58 mm'), findsOneWidget);
      expect(find.text('80 mm'), findsOneWidget);

      await tester.tap(find.text('58 mm'));
      await tester.pumpAndSettle();
      expect(_params(core, 'setReceipt').last, {
        'name': 'POS-80',
        'rollMM': 58,
      });

      await tester.tap(find.widgetWithText(SwitchListTile, 'Receipt printer'));
      await tester.pumpAndSettle();
      expect(_params(core, 'unsetReceipt'), [
        {'name': 'POS-80'},
      ]);
      expect(find.text('58 mm'), findsNothing);
    },
  );

  testWidgets('a role dropdown calls setRole', (tester) async {
    final core = FakeCore(
      results: {
        'printers': [_printer('Office'), _printer('Kitchen')],
        'roles': _noRoles,
      },
    );
    await _show(tester, core);

    expect(find.text('Printer for each kind of job'), findsOneWidget);
    for (final label in [
      'Receipts',
      'Kitchen tickets',
      'Labels',
      'Documents',
    ]) {
      expect(find.text(label), findsOneWidget);
    }
    expect(find.text('Not set'), findsNWidgets(4));

    await tester.tap(find.byKey(const ValueKey('role-kitchen')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Kitchen').last);
    await tester.pumpAndSettle();

    expect(_params(core, 'setRole'), [
      {'role': 'kitchen', 'printer': 'Kitchen'},
    ]);
  });

  testWidgets('choosing Not set clears a role', (tester) async {
    final core = FakeCore(
      results: {
        'printers': [_printer('Office')],
        'roles': {..._noRoles, 'document': 'Office'},
      },
    );
    await _show(tester, core);

    await tester.tap(find.byKey(const ValueKey('role-document')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Not set').last);
    await tester.pumpAndSettle();

    expect(_params(core, 'setRole'), [
      {'role': 'document', 'printer': ''},
    ]);
  });

  testWidgets('Test print says the page was sent', (tester) async {
    final core = FakeCore(
      results: {
        'printers': [_printer('Office')],
        'roles': _noRoles,
      },
    );
    await _show(tester, core);

    await tester.tap(find.text('Test print'));
    await tester.pumpAndSettle();

    expect(_params(core, 'testPrint'), [
      {'printer': 'Office'},
    ]);
    expect(find.text('Test page sent to Office'), findsOneWidget);
  });

  testWidgets('Test print is off for that printer until its call ends', (
    tester,
  ) async {
    final sent = Completer<void>();
    final core = FakeCore(
      results: {
        'printers': [_printer('Office'), _printer('Kitchen')],
        'roles': _noRoles,
        'testPrint': (Map<String, dynamic>? p) => sent.future,
      },
    );
    await _show(tester, core);
    final buttons = find.widgetWithText(OutlinedButton, 'Test print');
    OutlinedButton button(int i) => tester.widget(buttons.at(i));

    // A double-click on Office's button.
    await tester.tap(buttons.at(0));
    await tester.pump(const Duration(milliseconds: 100));
    await tester.tap(buttons.at(0), warnIfMissed: false);
    await tester.pump();
    expect(_params(core, 'testPrint'), [
      {'printer': 'Office'},
    ]);
    expect(button(0).onPressed, isNull);
    expect(button(1).onPressed, isNotNull);

    sent.complete();
    await tester.pumpAndSettle();
    expect(button(0).onPressed, isNotNull);
    expect(find.text('Test page sent to Office'), findsOneWidget);
  });

  testWidgets('a test print error is shown', (tester) async {
    final core = FakeCore(
      results: {
        'printers': [_printer('Kitchen')],
        'roles': _noRoles,
      },
    )..fail('testPrint', 'the printer is offline');
    await _show(tester, core);

    await tester.tap(find.text('Test print'));
    await tester.pumpAndSettle();

    expect(
      find.text("TraySpool can't print to Kitchen: the printer is offline"),
      findsOneWidget,
    );
    expect(find.textContaining('Test page sent'), findsNothing);
  });

  testWidgets('Preview shows the image from previewReceipt', (tester) async {
    final core = FakeCore(
      results: {
        'printers': [_printer('POS-58', receipt: true, rollMM: 58)],
        'roles': _noRoles,
        'previewReceipt': {'png': _png},
      },
    );
    await _show(tester, core);

    await tester.tap(find.text('Preview'));
    await tester.pumpAndSettle();

    expect(_params(core, 'previewReceipt'), [
      {'rollMM': 58},
    ]);
    final image = tester.widget<Image>(find.byType(Image));
    expect((image.image as MemoryImage).bytes, base64Decode(_png));
    expect(find.textContaining('58 mm'), findsWidgets);
  });

  testWidgets('Preview is only offered for receipt printers', (tester) async {
    final core = FakeCore(
      results: {
        'printers': [_printer('Office')],
        'roles': _noRoles,
      },
    );
    await _show(tester, core);

    expect(find.text('Preview'), findsNothing);
  });

  testWidgets('the list refreshes on the refresh button and on window focus', (
    tester,
  ) async {
    var names = ['Office'];
    final core = FakeCore(
      results: {
        'printers': (_) => [for (final n in names) _printer(n)],
        'roles': _noRoles,
      },
    );
    await _show(tester, core);
    expect(find.text('Kitchen'), findsNothing);

    names = ['Office', 'Kitchen'];
    await tester.tap(find.byTooltip('Refresh'));
    await tester.pumpAndSettle();
    expect(find.text('Kitchen'), findsWidgets);

    names = ['Office', 'Kitchen', 'Labels-1'];
    tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.inactive);
    tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.resumed);
    await tester.pumpAndSettle();
    expect(find.text('Labels-1'), findsWidgets);
  });

  testWidgets('no printers', (tester) async {
    final core = FakeCore(results: {'printers': [], 'roles': _noRoles});
    await _show(tester, core);

    expect(find.text('No printers found on this computer.'), findsOneWidget);
  });

  testWidgets('a list error shows why and Try again', (tester) async {
    var fail = true;
    final core = FakeCore(
      results: {
        'printers': (_) => fail
            ? throw const CoreException('TraySpool has not started')
            : [_printer('Office')],
        'roles': _noRoles,
      },
    );
    await _show(tester, core);

    expect(
      find.text("TraySpool can't list the printers: TraySpool has not started"),
      findsOneWidget,
    );
    fail = false;
    await tester.tap(find.text('Try again'));
    await tester.pumpAndSettle();
    expect(find.textContaining("can't list the printers"), findsNothing);
    expect(find.text('Office'), findsWidgets);
  });
}
