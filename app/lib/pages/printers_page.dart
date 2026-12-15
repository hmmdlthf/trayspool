/// Printers: each printer, which are receipt printers, test prints, receipt previews, and the
/// printer for each kind of job.
library;

import 'dart:convert';
import 'dart:typed_data';

import 'package:material_ui/material_ui.dart';

import '../core/core.dart';
import 'notice_banner.dart';

/// The kinds of job, as the core names them, with their labels.
const _roles = [
  ('receipt', 'Receipts'),
  ('kitchen', 'Kitchen tickets'),
  ('label', 'Labels'),
  ('document', 'Documents'),
];

class PrintersPage extends StatefulWidget {
  const PrintersPage({super.key, required this.core});

  final Core core;

  @override
  State<PrintersPage> createState() => _PrintersPageState();
}

class _PrintersPageState extends State<PrintersPage> {
  List<Map<String, dynamic>> _printers = const [];
  Map<String, String> _roleMap = const {};
  bool _loaded = false;
  String? _loadError;
  // Printers whose test print is on its way; their Test print button is off until it ends.
  final Set<String> _testing = {};
  late final AppLifecycleListener _lifecycle;

  Core get _core => widget.core;

  @override
  void initState() {
    super.initState();
    // On the desktop the app resumes when its window gets the focus.
    _lifecycle = AppLifecycleListener(onResume: _load);
    _load();
  }

  @override
  void dispose() {
    _lifecycle.dispose();
    super.dispose();
  }

  Future<void> _load() async {
    try {
      final results = await Future.wait([
        _core.call('printers'),
        _core.call('roles'),
      ]);
      if (!mounted) return;
      setState(() {
        _printers = [
          for (final p in (results[0] as List?) ?? const [])
            (p as Map).cast<String, dynamic>(),
        ];
        _roleMap = ((results[1] as Map?) ?? const {}).map(
          (k, v) => MapEntry(k as String, v as String? ?? ''),
        );
        _loaded = true;
        _loadError = null;
      });
    } on CoreException catch (e) {
      if (mounted) setState(() => _loadError = e.message);
    }
  }

  void _say(String text) {
    ScaffoldMessenger.of(context)
      ..hideCurrentSnackBar()
      ..showSnackBar(SnackBar(content: Text(text)));
  }

  /// Runs a change, says why if it fails, then reads the list again.
  Future<void> _change(
    String method,
    Map<String, dynamic> params,
    String what,
  ) async {
    try {
      await _core.call(method, params);
    } on CoreException catch (e) {
      if (mounted) _say("TraySpool can't change $what: ${e.message}");
    }
    await _load();
  }

  Future<void> _setReceipt(Map<String, dynamic> p, bool on) {
    final name = p['name'] as String;
    if (!on) return _change('unsetReceipt', {'name': name}, name);
    return _change('setReceipt', {'name': name, 'rollMM': _rollOf(p)}, name);
  }

  Future<void> _testPrint(String name) async {
    if (!_testing.add(name)) return;
    setState(() {});
    try {
      await _core.call('testPrint', {'printer': name});
      if (mounted) _say('Test page sent to $name');
    } on CoreException catch (e) {
      if (mounted) _say("TraySpool can't print to $name: ${e.message}");
    } finally {
      _testing.remove(name);
      if (mounted) setState(() {});
    }
  }

  Future<void> _preview(int rollMM) async {
    final Uint8List png;
    try {
      final r = (await _core.call('previewReceipt', {'rollMM': rollMM}) as Map)
          .cast<String, dynamic>();
      png = base64Decode(r['png'] as String);
    } on CoreException catch (e) {
      if (mounted) _say("TraySpool can't draw the preview: ${e.message}");
      return;
    }
    if (!mounted) return;
    await showDialog<void>(
      context: context,
      builder: (context) => AlertDialog(
        title: Text('Receipt preview, $rollMM mm roll'),
        content: SingleChildScrollView(
          child: Image.memory(png, filterQuality: FilterQuality.none),
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context),
            child: const Text('Close'),
          ),
        ],
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return ListView(
      padding: const EdgeInsets.all(24),
      children: [
        Row(
          children: [
            Expanded(
              child: Text('Printers', style: theme.textTheme.headlineSmall),
            ),
            IconButton(
              tooltip: 'Refresh',
              icon: const Icon(Icons.refresh),
              onPressed: _load,
            ),
          ],
        ),
        const SizedBox(height: 16),
        if (_loadError != null)
          NoticeBanner.error(
            context,
            "TraySpool can't list the printers: $_loadError",
            onRetry: _load,
          ),
        if (_loaded && _printers.isEmpty)
          const Padding(
            padding: EdgeInsets.symmetric(vertical: 16),
            child: Text('No printers found on this computer.'),
          ),
        for (final p in _printers) _printerCard(context, p),
        if (_loaded && _printers.isNotEmpty) _rolesCard(context),
      ],
    );
  }

  Widget _printerCard(BuildContext context, Map<String, dynamic> p) {
    final theme = Theme.of(context);
    final name = p['name'] as String;
    final receipt = p['receipt'] as bool? ?? false;
    final driver = p['driver'] as String? ?? '';
    final roll = _rollOf(p);
    return Card(
      margin: const EdgeInsets.only(bottom: 12),
      child: Padding(
        padding: const EdgeInsets.all(12),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              children: [
                Flexible(child: Text(name, style: theme.textTheme.titleMedium)),
                if (p['default'] == true) ...[
                  const SizedBox(width: 8),
                  const Chip(label: Text('Default')),
                ],
              ],
            ),
            if (driver.isNotEmpty)
              Text(driver, style: theme.textTheme.bodySmall),
            if (p['suggestReceipt'] == true && !receipt)
              Padding(
                padding: const EdgeInsets.only(top: 4),
                child: Text(
                  'Looks like a receipt printer',
                  style: theme.textTheme.bodySmall?.copyWith(
                    color: theme.colorScheme.primary,
                  ),
                ),
              ),
            SwitchListTile(
              contentPadding: EdgeInsets.zero,
              title: const Text('Receipt printer'),
              value: receipt,
              onChanged: (on) => _setReceipt(p, on),
            ),
            if (receipt)
              SegmentedButton<int>(
                segments: const [
                  ButtonSegment(value: 58, label: Text('58 mm')),
                  ButtonSegment(value: 80, label: Text('80 mm')),
                ],
                selected: {roll},
                onSelectionChanged: (s) => _change('setReceipt', {
                  'name': name,
                  'rollMM': s.first,
                }, name),
              ),
            const SizedBox(height: 8),
            Wrap(
              spacing: 8,
              children: [
                OutlinedButton(
                  onPressed: _testing.contains(name)
                      ? null
                      : () => _testPrint(name),
                  child: const Text('Test print'),
                ),
                if (receipt)
                  OutlinedButton(
                    onPressed: () => _preview(roll),
                    child: const Text('Preview'),
                  ),
              ],
            ),
          ],
        ),
      ),
    );
  }

  Widget _rolesCard(BuildContext context) {
    final names = [for (final p in _printers) p['name'] as String];
    return Card(
      child: Padding(
        padding: const EdgeInsets.all(12),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(
              'Printer for each kind of job',
              style: Theme.of(context).textTheme.titleMedium,
            ),
            for (final (role, label) in _roles)
              ListTile(
                contentPadding: EdgeInsets.zero,
                title: Text(label),
                trailing: _roleDropdown(role, label, names),
              ),
          ],
        ),
      ),
    );
  }

  Widget _roleDropdown(String role, String label, List<String> names) {
    final current = _roleMap[role] ?? '';
    // A printer that was set but is gone (renamed or removed) still shows, so the choice is seen.
    final choices = [
      ...names,
      if (current.isNotEmpty && !names.contains(current)) current,
    ];
    return DropdownButton<String>(
      key: ValueKey('role-$role'),
      value: current,
      items: [
        const DropdownMenuItem(value: '', child: Text('Not set')),
        for (final n in choices) DropdownMenuItem(value: n, child: Text(n)),
      ],
      onChanged: (printer) {
        if (printer == null || printer == current) return;
        _change('setRole', {
          'role': role,
          'printer': printer,
        }, 'the printer for ${label.toLowerCase()}');
      },
    );
  }
}

/// The roll width to show or set for [p]: its own, else the suggested one, else 80 mm.
int _rollOf(Map<String, dynamic> p) {
  for (final k in ['rollMM', 'suggestRollMM']) {
    final v = p[k] as int? ?? 0;
    if (v == 58 || v == 80) return v;
  }
  return 80;
}
