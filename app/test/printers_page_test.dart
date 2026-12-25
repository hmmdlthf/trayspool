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
  bool label = false,
  String model = '',
  String suggestModel = '',
}) => {
  'name': name,
  'default': isDefault,
  'receipt': receipt,
  'rollMM': rollMM,
  'roles': <String>[],
  'driver': driver,
  'label': label,
  'model': model,
  'suggestModel': suggestModel,
};

const _models = [
  {
    'id': 'generic-80mm',
    'vendor': 'Generic',
    'name': '80 mm receipt printer',
    'kind': 'receipt',
    'rolls': {'58': 384, '80': 576},
  },
  {
    'id': 'epson-tm-t88v',
    'vendor': 'Epson',
    'name': 'TM-T88V',
    'kind': 'receipt',
    'rolls': {'80': 512},
  },
  {'id': 'tsc-te200', 'vendor': 'TSC', 'name': 'TE200', 'kind': 'label'},
];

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
            suggestModel: 'generic-80mm',
          ),
        ],
        'roles': _noRoles,
        'models': _models,
      },
    );
    await _show(tester, core);

    expect(find.text('Office'), findsWidgets);
    expect(find.text('Default'), findsOneWidget);
    expect(find.text('HP LaserJet'), findsOneWidget);
    expect(find.text('POS-80'), findsWidgets);
    expect(
      find.text('Looks like: Other: 80 mm receipt printer'),
      findsOneWidget,
    );
  });

  testWidgets('using the suggested model, then its rolls, then another model', (
    tester,
  ) async {
    var model = '';
    var roll = 80;
    final core = FakeCore(
      results: {
        'printers': (_) => [
          _printer(
            'POS-80',
            receipt: model.isNotEmpty,
            rollMM: roll,
            model: model,
            suggestModel: 'generic-80mm',
          ),
        ],
        'roles': _noRoles,
        'models': _models,
        'setup': (Map<String, dynamic>? p) {
          model = p!['model'] as String;
          roll = p['rollMM'] as int? ?? 80;
          return null;
        },
      },
    );
    await _show(tester, core);

    expect(find.text('58 mm'), findsNothing);
    await tester.tap(find.text('Use it'));
    await tester.pumpAndSettle();
    expect(_params(core, 'setup'), [
      {'name': 'POS-80', 'model': 'generic-80mm'},
    ]);
    expect(find.textContaining('Looks like'), findsNothing);

    await tester.tap(find.text('58 mm'));
    await tester.pumpAndSettle();
    expect(_params(core, 'setup').last, {
      'name': 'POS-80',
      'model': 'generic-80mm',
      'rollMM': 58,
    });

    await tester.tap(find.byType(DropdownMenu<String>));
    await tester.pumpAndSettle();
    await tester.enterText(
      find.descendant(
        of: find.byType(DropdownMenu<String>),
        matching: find.byType(TextField),
      ),
      't88',
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('Epson TM-T88V').last);
    await tester.pumpAndSettle();
    expect(_params(core, 'setup').last, {
      'name': 'POS-80',
      'model': 'epson-tm-t88v',
    });
    expect(find.text('58 mm'), findsNothing); // it takes one roll only
  });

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

  testWidgets('Preview shows the paper, its size and the warnings', (
    tester,
  ) async {
    final core = FakeCore(
      results: {
        'printers': [_printer('POS-58', receipt: true, rollMM: 58)],
        'roles': _noRoles,
        'models': _models,
        'preview': {
          'sheets': [
            {'png': _png, 'widthMM': 58, 'heightMM': 91.5, 'copies': 1},
          ],
          'warnings': ['the right side is cut off'],
        },
      },
    );
    await _show(tester, core);

    await tester.tap(find.text('Preview'));
    await tester.pumpAndSettle();

    expect(_params(core, 'preview'), [
      {
        'kind': 'receipt',
        'printer': {'name': 'POS-58'},
      },
    ]);
    final image = tester.widget<Image>(find.byType(Image));
    expect((image.image as MemoryImage).bytes, base64Decode(_png));
    expect(find.text('58 x 91.5 mm'), findsOneWidget);
    expect(find.text('the right side is cut off'), findsOneWidget);
  });

  testWidgets('Preview is not offered for an ordinary printer', (tester) async {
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
