/// Sites: the websites that asked to print, whether each is allowed, and when each last printed.
library;

import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../core/core.dart';
import 'notice_banner.dart';

class SitesPage extends StatefulWidget {
  const SitesPage({super.key, required this.core, this.now = DateTime.now});

  final Core core;

  /// The clock "Last used … ago" counts from.
  final DateTime Function() now;

  @override
  State<SitesPage> createState() => _SitesPageState();
}

class _SitesPageState extends State<SitesPage> {
  List<Map<String, dynamic>> _sites = const [];
  bool _loaded = false;
  String? _loadError;
  StreamSubscription<CoreEvent>? _events;

  Core get _core => widget.core;

  @override
  void initState() {
    super.initState();
    _events = _core.events.listen((e) {
      if (e is SitesChanged) _load();
    });
    _load();
  }

  @override
  void dispose() {
    _events?.cancel();
    super.dispose();
  }

  Future<void> _load() async {
    try {
      final list = [
        for (final s in (await _core.call('sites') as List?) ?? const [])
          (s as Map).cast<String, dynamic>(),
      ];
      // Most recently used first; sites never used last, by origin.
      list.sort((a, b) {
        final byUse = _lastUsed(b).compareTo(_lastUsed(a));
        return byUse != 0
            ? byUse
            : (a['origin'] as String).compareTo(b['origin'] as String);
      });
      if (!mounted) return;
      setState(() {
        _sites = list;
        _loaded = true;
        _loadError = null;
      });
    } on CoreException catch (e) {
      if (mounted) setState(() => _loadError = e.message);
    }
  }

  /// Runs a change to [origin]; says why if it fails. The core sends SitesChanged on success,
  /// and the list is read again either way.
  Future<void> _change(
    String origin,
    String method,
    Map<String, dynamic> params,
  ) async {
    try {
      await _core.call(method, params);
    } on CoreException catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context)
          ..hideCurrentSnackBar()
          ..showSnackBar(
            SnackBar(
              content: Text("TraySpool can't change $origin: ${e.message}"),
            ),
          );
      }
    }
    await _load();
  }

  Future<void> _remove(String origin) async {
    final name = Uri.tryParse(origin)?.authority ?? '';
    final yes = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        content: Text(
          'Remove ${name.isEmpty ? origin : name}? '
          'It will have to ask again before it can print.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(context, true),
            child: const Text('Remove'),
          ),
        ],
      ),
    );
    if (yes == true && mounted) {
      await _change(origin, 'removeSite', {'origin': origin});
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final now = widget.now();
    return ListView(
      padding: const EdgeInsets.all(24),
      children: [
        Text('Sites', style: theme.textTheme.headlineSmall),
        const SizedBox(height: 16),
        if (_loadError != null)
          NoticeBanner.error(
            context,
            "TraySpool can't list the websites: $_loadError",
            onRetry: _load,
          ),
        if (_loaded && _loadError == null && _sites.isEmpty)
          const Text('No websites have asked to print yet.'),
        for (final s in _sites) _row(context, s, now),
      ],
    );
  }

  Widget _row(BuildContext context, Map<String, dynamic> s, DateTime now) {
    final origin = s['origin'] as String;
    final allowed = s['decision'] == 'allowed';
    final used = _lastUsedOrNull(s);
    return Card(
      margin: const EdgeInsets.only(bottom: 8),
      child: ListTile(
        title: Text(origin, key: const ValueKey('origin')),
        subtitle: Row(
          children: [
            Text(
              allowed ? 'Allowed' : 'Blocked',
              style: TextStyle(
                color: allowed ? null : Theme.of(context).colorScheme.error,
              ),
            ),
            const Text('  ·  '),
            Flexible(
              child: Text(
                used == null ? 'Never' : 'Last used ${timeAgo(used, now)}',
              ),
            ),
          ],
        ),
        trailing: Wrap(
          spacing: 8,
          children: [
            TextButton(
              onPressed: () => _change(origin, 'setSite', {
                'origin': origin,
                'decision': allowed ? 'blocked' : 'allowed',
              }),
              child: Text(allowed ? 'Block' : 'Allow'),
            ),
            TextButton(
              onPressed: () => _remove(origin),
              child: const Text('Remove'),
            ),
          ],
        ),
      ),
    );
  }
}

/// When the site last printed, or null if it never has (the core sends Go's zero time).
DateTime? _lastUsedOrNull(Map<String, dynamic> s) {
  final t = DateTime.tryParse(s['lastUsedAt'] as String? ?? '');
  return t == null || t.year <= 1 ? null : t;
}

DateTime _lastUsed(Map<String, dynamic> s) =>
    _lastUsedOrNull(s) ?? DateTime.utc(1);

/// How long before [now] [then] was, in words: "just now", "5 minutes ago", "1 day ago".
String timeAgo(DateTime then, DateTime now) {
  final d = now.difference(then);
  String n(int v, String unit) => '$v $unit${v == 1 ? '' : 's'} ago';
  if (d.inMinutes < 1) return 'just now';
  if (d.inHours < 1) return n(d.inMinutes, 'minute');
  if (d.inDays < 1) return n(d.inHours, 'hour');
  return n(d.inDays, 'day');
}
