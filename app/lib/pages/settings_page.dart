/// Settings: what the core listens on, wss, start at sign-in, updates, and why it can't start.
library;

import 'dart:async';

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../core/core.dart';
import '../html_render.dart' show webView2DownloadUrl;
import 'notice_banner.dart';

class SettingsPage extends StatefulWidget {
  const SettingsPage({
    super.key,
    required this.core,
    this.startFailure,
    this.onStartAgain,
    this.webView2Missing,
    this.quit,
  });

  final Core core;

  /// Why the core itself could not start, if it could not: one sentence such as
  /// "TraySpool could not start: …". Then every call fails with it.
  final String? startFailure;

  /// Starts the core again after [startFailure]; the parent then passes the new failure or null.
  final Future<void> Function()? onStartAgain;

  /// Whether the WebView2 Runtime, which HTML printing needs, is missing; a notice says where
  /// to get it.
  final Future<bool> Function()? webView2Missing;

  /// Quits the app; "Restart to update" calls it once the update is switched on, and the
  /// launcher then starts the new version.
  final Future<void> Function()? quit;

  @override
  State<SettingsPage> createState() => _SettingsPageState();
}

class _SettingsPageState extends State<SettingsPage> {
  Map<String, dynamic>? _status;
  String? _statusError;
  bool? _autostart;
  String? _autostartError;
  Map<String, dynamic>? _update;
  String? _updateError;
  bool _updating = false;
  bool _retrying = false;
  bool _noWebView2 = false;
  StreamSubscription<CoreEvent>? _events;

  Core get _core => widget.core;

  @override
  void initState() {
    super.initState();
    _events = _core.events.listen((e) {
      if (e is UpdateEvent && mounted) {
        setState(() {
          _update = e.status;
          _updateError = null;
        });
      }
    });
    _loadStatus();
    _loadAutostart();
    _loadUpdate();
    _loadWebView2();
  }

  Future<void> _loadWebView2() async {
    final missing = await widget.webView2Missing?.call() ?? false;
    if (mounted && missing) setState(() => _noWebView2 = true);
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

  /// "Check now": the state follows in update events; an error shows in the updates line.
  Future<void> _checkUpdate() async {
    setState(() {
      _updating = true;
      _updateError = null;
    });
    try {
      await _core.call('checkUpdate');
    } on CoreException {
      // The updater's state says why, in the line itself.
    }
    await _loadUpdate();
    if (mounted) setState(() => _updating = false);
  }

  /// "Restart to update": switch to the downloaded version, then quit; the launcher starts it.
  Future<void> _applyUpdate() async {
    setState(() {
      _updating = true;
      _updateError = null;
    });
    try {
      await _core.call('applyUpdate');
    } on CoreException catch (e) {
      if (mounted) {
        setState(() {
          _updating = false;
          _updateError = "Can't update: ${e.message}";
        });
      }
      return;
    }
    await widget.quit?.call();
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

  /// "Try again": start the core again if it never started, else ask it to listen again, then
  /// read everything again.
  Future<void> _retry() async {
    setState(() => _retrying = true);
    if (widget.startFailure != null) {
      await widget.onStartAgain?.call();
    } else if (_statusError == null) {
      try {
        await _core.call('retryStart');
      } on CoreException {
        // status says why it still can't start.
      }
    }
    if (!mounted) return;
    _autostartError = null;
    _loadAutostart();
    _loadUpdate();
    await _loadStatus();
    if (mounted) setState(() => _retrying = false);
  }

  /// The updates line, with "Check now", or "Restart to update" once an update is ready.
  Widget _updateTile(Map<String, dynamic> u) {
    final state = u['state'];
    final Widget? action;
    if (state == 'ready' && widget.quit != null) {
      action = FilledButton(
        onPressed: _updating ? null : _applyUpdate,
        child: const Text('Restart to update'),
      );
    } else if (state != 'off' && state != 'ready') {
      final busy = _updating || state == 'checking' || state == 'downloading';
      action = TextButton(
        onPressed: busy ? null : _checkUpdate,
        child: const Text('Check now'),
      );
    } else {
      action = null;
    }
    return ListTile(
      title: const Text('Updates'),
      subtitle: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(updateLine(u)),
          if (_updateError != null) Text(_updateError!),
        ],
      ),
      trailing: action,
    );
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
    // The core did not start, or its status can't be read: a sentence of its own. Otherwise
    // nothing listens when there are no addresses.
    final String? stopped;
    if (widget.startFailure != null) {
      stopped = widget.startFailure;
    } else if (_statusError != null) {
      stopped = "TraySpool can't read its status: $_statusError";
    } else if (startError.isNotEmpty && addrs.isEmpty) {
      stopped = "TraySpool can't receive print jobs: $startError";
    } else {
      stopped = null;
    }
    final canRetry = widget.startFailure == null || widget.onStartAgain != null;
    final warning = startError.isNotEmpty && addrs.isNotEmpty
        ? startError
        : null;

    return ListView(
      padding: const EdgeInsets.all(24),
      children: [
        Text('Settings', style: theme.textTheme.headlineSmall),
        const SizedBox(height: 16),
        if (stopped != null)
          NoticeBanner(
            text: stopped,
            color: theme.colorScheme.errorContainer,
            icon: Icons.error_outline,
            action: canRetry
                ? TextButton(
                    onPressed: _retrying ? null : _retry,
                    child: const Text('Try again'),
                  )
                : null,
          ),
        if (warning != null)
          NoticeBanner(
            text: warning,
            color: theme.colorScheme.tertiaryContainer,
            icon: Icons.warning_amber_outlined,
          ),
        if (_noWebView2)
          NoticeBanner(
            text:
                'HTML printing needs the Microsoft Edge WebView2 Runtime. '
                'Download it from $webView2DownloadUrl',
            color: theme.colorScheme.tertiaryContainer,
            icon: Icons.warning_amber_outlined,
            action: TextButton(
              onPressed: () => Clipboard.setData(
                const ClipboardData(text: webView2DownloadUrl),
              ),
              child: const Text('Copy link'),
            ),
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
            // Listening is not the same as trusted: browsers refuse the certificate unless it
            // was approved when TraySpool was installed.
            subtitle: Text(
              secure
                  ? 'Browsers accept them only if you approved the certificate during setup.'
                  : 'Run the TraySpool setup again to turn this on.',
            ),
          ),
        ],
        SwitchListTile(
          title: const Text('Start TraySpool when I sign in'),
          subtitle: _autostartError == null ? null : Text(_autostartError!),
          value: _autostart ?? false,
          onChanged: _autostart == null ? null : _setAutostart,
        ),
        if (_update != null) _updateTile(_update!),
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
    'ready' => 'Version $version is ready to install.',
    'error' => "Can't check for updates: $error",
    _ => 'TraySpool is up to date',
  };
}
