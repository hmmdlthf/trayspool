/// Printers: each printer and its model, test prints, previews, and the printer for each kind of
/// job.
library;

import 'dart:convert';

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
  List<Map<String, dynamic>> _models = const [];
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
        if (_models.isEmpty) _core.call('models'),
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
        if (results.length > 2) {
          _models = [
            for (final m in (results[2] as List?) ?? const [])
              (m as Map).cast<String, dynamic>(),
          ];
        }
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

  Map<String, dynamic>? _model(String id) {
    for (final m in _models) {
      if (m['id'] == id) return m;
    }
    return null;
  }

  /// Sets [p] up as [model]; '' makes it an ordinary printer again.
  Future<void> _setup(Map<String, dynamic> p, String model, {int? rollMM}) =>
      _change('setup', {
        'name': p['name'],
        'model': model,
        'rollMM': ?rollMM,
      }, p['name'] as String);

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

  Future<void> _preview(Map<String, dynamic> p) async {
    final Map<String, dynamic> r;
    try {
      r = (await _core.call('preview', {
        'kind': p['label'] == true ? 'label' : 'receipt',
        'printer': {'name': p['name']},
      }) as Map).cast<String, dynamic>();
    } on CoreException catch (e) {
      if (mounted) _say("TraySpool can't draw the preview: ${e.message}");
      return;
    }
    if (!mounted) return;
    final sheets = [
      for (final s in (r['sheets'] as List?) ?? const [])
        (s as Map).cast<String, dynamic>(),
    ];
    final warnings = (r['warnings'] as List?)?.cast<String>() ?? const [];
    await showDialog<void>(
      context: context,
      builder: (context) => AlertDialog(
        title: Text('Preview: ${p['name']}'),
        content: SingleChildScrollView(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              for (final w in warnings)
                Text(
                  w,
                  style: TextStyle(color: Theme.of(context).colorScheme.error),
                ),
              for (final s in sheets) ...[
                Text('${_mm(s['widthMM'])} x ${_mm(s['heightMM'])} mm'),
                const SizedBox(height: 4),
                DecoratedBox(
                  decoration: BoxDecoration(
                    border: Border.all(color: Theme.of(context).dividerColor),
                  ),
                  child: Image.memory(
                    base64Decode(s['png'] as String),
                    filterQuality: FilterQuality.none,
                  ),
                ),
                const SizedBox(height: 12),
              ],
            ],
          ),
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
    final set = receipt || p['label'] == true;
    final suggested = _model(p['suggestModel'] as String? ?? '');
    var id = p['model'] as String? ?? '';
    // Printers set up before there were models.
    if (receipt && id.isEmpty) id = 'generic-80mm';
    final rolls = [
      for (final k in ((_model(id)?['rolls'] as Map?) ?? const {}).keys)
        int.parse(k as String),
    ]..sort();
    final driver = p['driver'] as String? ?? '';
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
            if (suggested != null && !set)
              Padding(
                padding: const EdgeInsets.only(top: 4),
                child: Row(
                  children: [
                    Flexible(
                      child: Text(
                        'Looks like: ${_modelName(suggested)}',
                        style: theme.textTheme.bodySmall?.copyWith(
                          color: theme.colorScheme.primary,
                        ),
                      ),
                    ),
                    TextButton(
                      onPressed: () => _setup(p, suggested['id'] as String),
                      child: const Text('Use it'),
                    ),
                  ],
                ),
              ),
            const SizedBox(height: 12),
            DropdownMenu<String>(
              // A new key when the model changes, so the field shows it.
              key: ValueKey('model-$name-$id-${_models.length}'),
              label: const Text('Model'),
              width: 420,
              menuHeight: 400,
              enableFilter: true,
              requestFocusOnTap: true,
              initialSelection: set ? id : '',
              dropdownMenuEntries: [
                const DropdownMenuEntry(
                  value: '',
                  label: 'Ordinary printer (A4, Letter)',
                ),
                for (final m in _models)
                  DropdownMenuEntry(
                    value: m['id'] as String,
                    label: _modelName(m),
                  ),
              ],
              onSelected: (m) {
                if (m != null && m != (set ? id : '')) _setup(p, m);
              },
            ),
            if (receipt && rolls.length > 1) ...[
              const SizedBox(height: 8),
              SegmentedButton<int>(
                segments: [
                  for (final mm in rolls)
                    ButtonSegment(value: mm, label: Text('$mm mm')),
                ],
                selected: {p['rollMM'] as int? ?? rolls.last},
                onSelectionChanged: (s) => _setup(p, id, rollMM: s.first),
              ),
            ],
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
                if (set)
                  OutlinedButton(
                    onPressed: () => _preview(p),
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

String _modelName(Map<String, dynamic> m) => m['vendor'] == 'Generic'
    ? 'Other: ${m['name']}'
    : '${m['vendor']} ${m['name']}';

String _mm(Object? v) => (v as num).toStringAsFixed(v % 1 == 0 ? 0 : 1);
