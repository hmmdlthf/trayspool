/// Settings: what the core listens on, wss, start at sign-in, updates, and why it can't start.
library;

import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../core/core.dart';

class SettingsPage extends StatefulWidget {
  const SettingsPage({super.key, required this.core, this.startFailure});

  final Core core;

  /// Why the core itself could not start, if it could not. Then every call fails with it.
  final String? startFailure;

  @override
  State<SettingsPage> createState() => _SettingsPageState();
}

class _SettingsPageState extends State<SettingsPage> {
  Map<String, dynamic>? _status;
  String? _statusError;
  bool? _autostart;
  String? _autostartError;
  Map<String, dynamic>? _update;
  bool _retrying = false;
  StreamSubscription<CoreEvent>? _events;

  Core get _core => widget.core;

  @override
  void initState() {
    super.initState();
    _events = _core.events.listen((e) {
      if (e is UpdateEvent && mounted) setState(() => _update = e.status);
    });
    _loadStatus();
    _loadAutostart();
    _loadUpdate();
  }

  @override
  void dispose() {
    _events?.cancel();
    super.dispose();
  }

  Future<void> _loadStatus() async {
    try {
      final s = (await _core.call('status') as Map).cast<String, dynamic>();
      if (!mounted) return;
      setState(() {
        _status = s;
        _statusError = null;
      });
    } on CoreException catch (e) {
      if (!mounted) return;
      setState(() {
        _status = null;
        _statusError = e.message;
      });
    }
  }

  Future<void> _loadAutostart() async {
    try {
      final on = await _core.call('autostart') as bool? ?? false;
      if (mounted) setState(() => _autostart = on);
    } on CoreException catch (e) {
      if (mounted) setState(() => _autostartError = e.message);
    }
  }

  Future<void> _loadUpdate() async {
    try {
      final u = await _core.call('update') as Map?;
      if (mounted) setState(() => _update = u?.cast<String, dynamic>());
    } on CoreException {
      // The updates line stays empty; nothing else depends on it.
    }
  }

  Future<void> _setAutostart(bool on) async {
    final was = _autostart;
    setState(() {
      _autostart = on;
      _autostartError = null;
    });
    try {
      await _core.call('setAutostart', {'on': on});
    } on CoreException catch (e) {
      if (!mounted) return;
      setState(() {
        _autostart = was;
        _autostartError = e.message;
      });
    }
  }

  Future<void> _retry() async {
    setState(() => _retrying = true);
    try {
      await _core.call('retryStart');
    } on CoreException {
      // status says why it still can't start.
    }
    await _loadStatus();
    if (mounted) setState(() => _retrying = false);
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final s = _status;
    final addrs = ((s?['addrs'] as List?) ?? const []).cast<String>();
    final startError = s?['startError'] as String? ?? '';
    final secure = s?['secure'] as bool? ?? false;
    // No addresses: nothing is listening. With addresses, startError is only a warning (for
    // example, wss is off because the certificate could not load).
    final stopped =
        widget.startFailure ??
        _statusError ??
        (startError.isNotEmpty && addrs.isEmpty ? startError : null);
    final warning = startError.isNotEmpty && addrs.isNotEmpty
        ? startError
        : null;

    return ListView(
      padding: const EdgeInsets.all(24),
      children: [
        Text('Settings', style: theme.textTheme.headlineSmall),
        const SizedBox(height: 16),
        if (stopped != null)
          _Banner(
            text: "TraySpool can't receive print jobs: $stopped",
            color: theme.colorScheme.errorContainer,
            icon: Icons.error_outline,
            action: widget.startFailure == null && _statusError == null
                ? TextButton(
                    onPressed: _retrying ? null : _retry,
                    child: const Text('Try again'),
                  )
                : null,
          ),
        if (warning != null)
          _Banner(
            text: warning,
            color: theme.colorScheme.tertiaryContainer,
            icon: Icons.warning_amber_outlined,
          ),
        if (s != null) ...[
          ListTile(
            title: const Text('Version'),
            subtitle: Text(s['version'] as String? ?? ''),
          ),
          ListTile(
            title: const Text('Listening on'),
            subtitle: Text(addrs.isEmpty ? 'Nothing' : addrs.join('\n')),
          ),
          ListTile(
            title: Text('Secure connections (wss): ${secure ? 'On' : 'Off'}'),
            subtitle: secure
                ? null
                : const Text('Run the TraySpool setup again to turn this on.'),
          ),
        ],
        SwitchListTile(
          title: const Text('Start TraySpool when I sign in'),
          subtitle: _autostartError == null ? null : Text(_autostartError!),
          value: _autostart ?? false,
          onChanged: _autostart == null ? null : _setAutostart,
        ),
        if (_update != null)
          ListTile(
            title: const Text('Updates'),
            subtitle: Text(updateLine(_update!)),
          ),
      ],
    );
  }
}

/// The updater's state as one plain sentence.
String updateLine(Map<String, dynamic> u) {
  final version = u['version'] as String? ?? '';
  final error = u['error'] as String? ?? '';
  return switch (u['state']) {
    'off' => 'Updates are off',
    'checking' => 'Checking for updates…',
    'downloading' => 'Downloading version $version…',
    'ready' =>
      'Version $version is ready. It installs when TraySpool restarts.',
    'error' => "Can't check for updates: $error",
    _ => 'TraySpool is up to date',
  };
}

class _Banner extends StatelessWidget {
  const _Banner({
    required this.text,
    required this.color,
    required this.icon,
    this.action,
  });

  final String text;
  final Color color;
  final IconData icon;
  final Widget? action;

  @override
  Widget build(BuildContext context) {
    return Card(
      color: color,
      margin: const EdgeInsets.only(bottom: 16),
      child: Padding(
        padding: const EdgeInsets.all(12),
        child: Row(
          children: [
            Icon(icon),
            const SizedBox(width: 12),
            Expanded(child: Text(text)),
            ?action,
          ],
        ),
      ),
    );
  }
}
