/// History: the newest print jobs and how each went, updated as jobs change.
library;

import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../core/core.dart';
import 'notice_banner.dart';

/// How many jobs the page shows.
const historyLimit = 100;

/// One job: its site, id, latest state, error and when that state was seen.
typedef _Entry = ({
  String origin,
  String id,
  String state,
  String error,
  DateTime at,
});

class HistoryPage extends StatefulWidget {
  const HistoryPage({super.key, required this.core, this.now = DateTime.now});

  final Core core;

  /// The clock for jobs that change while the page is open, and for "today".
  final DateTime Function() now;

  @override
  State<HistoryPage> createState() => _HistoryPageState();
}

class _HistoryPageState extends State<HistoryPage> {
  List<_Entry> _entries = const [];
  bool _loaded = false;
  String? _loadError;
  StreamSubscription<CoreEvent>? _events;

  /// Job changes that arrived while a read was in flight; applied again on top of its result.
  List<_Entry>? _duringLoad;

  Core get _core => widget.core;

  @override
  void initState() {
    super.initState();
    _events = _core.events.listen((e) {
      if (e is! JobEvent) return;
      final entry = (
        origin: e.origin,
        id: e.status['id'] as String? ?? '',
        state: e.status['state'] as String? ?? '',
        error: e.status['error'] as String? ?? '',
        at: widget.now(),
      );
      _duringLoad?.add(entry);
      if (mounted) setState(() => _entries = _record(_entries, entry));
    });
    _load();
  }

  @override
  void dispose() {
    _events?.cancel();
    super.dispose();
  }

  Future<void> _load() async {
    final during = _duringLoad = [];
    try {
      final raw = await _core.call('history', {'limit': historyLimit}) as List?;
      var list = [
        for (final j in raw ?? const [])
          _fromJson((j as Map).cast<String, dynamic>()),
      ];
      for (final e in during) {
        list = _record(list, e);
      }
      if (!mounted) return;
      setState(() {
        _entries = list;
        _loaded = true;
        _loadError = null;
      });
    } on CoreException catch (e) {
      if (mounted) setState(() => _loadError = e.message);
    } finally {
      if (identical(_duringLoad, during)) _duringLoad = null;
    }
  }

  Future<void> _clear() async {
    final yes = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        content: const Text('Clear the print history? This cannot be undone.'),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(context, true),
            child: const Text('Clear'),
          ),
        ],
      ),
    );
    if (yes != true || !mounted) return;
    try {
      await _core.call('clearHistory');
      if (mounted) setState(() => _entries = const []);
    } on CoreException catch (e) {
      if (!mounted) return;
      ScaffoldMessenger.of(context)
        ..hideCurrentSnackBar()
        ..showSnackBar(
          SnackBar(
            content: Text("TraySpool can't clear the history: ${e.message}"),
          ),
        );
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final now = widget.now();
    return ListView(
      padding: const EdgeInsets.all(24),
      children: [
        Row(
          children: [
            Expanded(
              child: Text('History', style: theme.textTheme.headlineSmall),
            ),
            TextButton(
              onPressed: _entries.isEmpty ? null : _clear,
              child: const Text('Clear history'),
            ),
          ],
        ),
        const SizedBox(height: 16),
        if (_loadError != null)
          NoticeBanner.error(
            context,
            "TraySpool can't read the history: $_loadError",
            onRetry: _load,
          ),
        if (_loaded && _loadError == null && _entries.isEmpty)
          const Text('No print jobs yet.'),
        for (final e in _entries)
          ListTile(
            title: Text(stateWords(e.state, e.error)),
            subtitle: Text('${_time(e.at, now)} · ${e.origin} · ${e.id}'),
          ),
      ],
    );
  }
}

/// A job's state in words: Waiting, Printing, Printed, or `Failed: reason`.
String stateWords(String state, String error) => switch (state) {
  'queued' => 'Waiting',
  'printing' => 'Printing',
  'done' => 'Printed',
  'failed' => error.isEmpty ? 'Failed' : 'Failed: $error',
  _ => state,
};

_Entry _fromJson(Map<String, dynamic> j) => (
  origin: j['origin'] as String? ?? '',
  id: j['id'] as String? ?? '',
  state: j['state'] as String? ?? '',
  error: j['error'] as String? ?? '',
  at: DateTime.tryParse(j['at'] as String? ?? '') ?? DateTime.utc(1),
);

/// [list] with [e] as its newest entry, replacing the same job's older one, kept to the limit.
List<_Entry> _record(List<_Entry> list, _Entry e) => [
  e,
  ...list
      .where((x) => x.origin != e.origin || x.id != e.id)
      .take(historyLimit - 1),
];

const _months = [
  'Jan',
  'Feb',
  'Mar',
  'Apr',
  'May',
  'Jun',
  'Jul',
  'Aug',
  'Sep',
  'Oct',
  'Nov',
  'Dec',
];

/// Local time: "14:05" today, else "12 Dec 14:05".
String _time(DateTime at, DateTime now) {
  final t = at.toLocal();
  final n = now.toLocal();
  String two(int v) => v.toString().padLeft(2, '0');
  final clock = '${two(t.hour)}:${two(t.minute)}';
  if (t.year == n.year && t.month == n.month && t.day == n.day) return clock;
  return '${t.day} ${_months[t.month - 1]} $clock';
}
