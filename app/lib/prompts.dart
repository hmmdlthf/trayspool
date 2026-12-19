/// The core's questions to the person at the computer: "Allow this site?" and "Which printer?".
///
/// Prompts show one at a time, in the order the core asked, over the app and with the window
/// brought to the front. Each answer goes back to the core under the id of the prompt it was
/// given on, and only while that prompt is still showing: a prompt the core cancelled, or that was
/// closed, can never send anything.
library;

// window_manager's always-on-top and visibility calls live in its 0.5-compatible API, as in tray.dart.
// ignore_for_file: deprecated_member_use

import 'dart:async';
import 'dart:io';

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';
import 'package:window_manager/legacy.dart';

import 'core/core.dart';

/// What the prompts need from the window.
abstract class PromptWindow {
  /// Shows the window in front of everything, focused and always on top. Called for each prompt
  /// that comes up; the state to go back to is the one before the first of them.
  Future<void> bringForward();

  /// Turns always-on-top off and puts the window back as it was before [bringForward]: hidden
  /// again if it was hidden, minimized again if it was minimized.
  Future<void> restore();
}

/// [PromptWindow] for the app's real window.
class AppPromptWindow implements PromptWindow {
  bool _forward = false;
  bool _wasVisible = true;
  bool _wasMinimized = false;

  @override
  Future<void> bringForward() async {
    await windowManager.ensureInitialized();
    if (!_forward) {
      _forward = true;
      _wasVisible = await windowManager.isVisible();
      _wasMinimized = await windowManager.isMinimized();
    }
    await windowManager.setAlwaysOnTop(true);
    if (await windowManager.isMinimized()) await windowManager.restore();
    await windowManager.show();
    await windowManager.focus();
  }

  @override
  Future<void> restore() async {
    if (!_forward) return;
    _forward = false;
    await windowManager.setAlwaysOnTop(false);
    if (!_wasVisible) {
      await windowManager.hide();
    } else if (_wasMinimized) {
      await windowManager.minimize();
    }
  }
}

/// The queue of open prompts. The first one is the one showing.
class PromptController extends ChangeNotifier {
  PromptController({required this._core, required this._window}) {
    _events = _core.events.listen(_onEvent);
  }

  final Core _core;
  final PromptWindow _window;
  late final StreamSubscription<CoreEvent> _events;
  final List<CoreEvent> _queue = [];

  // Window changes run one after another, in the order they were asked for.
  Future<void> _windowOps = Future.value();

  // Completes once the window has been brought forward for the current prompt, or has failed to.
  Future<void> _currentShown = Future.value();

  /// The prompt showing now, an [AskEvent] or a [PickEvent], or null.
  CoreEvent? get current => _queue.isEmpty ? null : _queue.first;

  /// Completes when the window is in front for [current] (or bringing it forward failed). It
  /// never completes with an error.
  Future<void> get currentShown => _currentShown;

  void _onEvent(CoreEvent e) {
    switch (e) {
      case AskEvent() || PickEvent():
        _queue.add(e);
        if (_queue.length == 1) _showCurrent();
      case CancelEvent(:final id):
        final i = _queue.indexWhere((p) => _idOf(p) == id);
        if (i >= 0) _remove(i);
      default:
    }
  }

  /// Sends [payload] for [prompt] if it is still the one showing, and shows the next prompt.
  void answer(CoreEvent prompt, Map<String, dynamic> payload) {
    if (!identical(current, prompt)) return;
    _remove(0);
    _core.reply(_idOf(prompt), payload);
  }

  /// Closes [prompt] without answering it; the core gives up on it in its own time.
  void dismiss(CoreEvent prompt) {
    final i = _queue.indexWhere((p) => identical(p, prompt));
    if (i >= 0) _remove(i);
  }

  void _remove(int i) {
    _queue.removeAt(i);
    if (i != 0) {
      notifyListeners();
    } else if (_queue.isEmpty) {
      _onWindow(_window.restore);
      notifyListeners();
    } else {
      _showCurrent();
    }
  }

  void _showCurrent() {
    _currentShown = _onWindow(_window.bringForward);
    notifyListeners();
  }

  /// Queues [op] after the window changes before it; the result completes when [op] has.
  Future<void> _onWindow(Future<void> Function() op) {
    return _windowOps = _windowOps.then((_) => op()).catchError((Object e) {
      stderr.writeln('TraySpool: moving the window for a prompt: $e');
    });
  }

  static int _idOf(CoreEvent e) => switch (e) {
    AskEvent(:final id) || PickEvent(:final id) => id,
    _ => throw ArgumentError('not a prompt: $e'),
  };

  @override
  void dispose() {
    _events.cancel();
    if (_queue.isNotEmpty) {
      _queue.clear();
      _onWindow(_window.restore);
    }
    super.dispose();
  }
}

/// Shows [child], with the core's prompts over it one at a time. Meant for `MaterialApp.builder`,
/// above the navigator, so a prompt is on top of every route.
class PromptLayer extends StatefulWidget {
  const PromptLayer({
    super.key,
    required this.core,
    required this.child,
    this.window,
  });

  final Core core;
  final Widget child;

  /// The window to bring forward; the app's own window when null.
  final PromptWindow? window;

  @override
  State<PromptLayer> createState() => _PromptLayerState();
}

class _PromptLayerState extends State<PromptLayer> {
  late final PromptController _prompts = PromptController(
    core: widget.core,
    window: widget.window ?? AppPromptWindow(),
  )..addListener(_changed);

  void _changed() => setState(() {});

  @override
  void dispose() {
    _prompts.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final prompt = _prompts.current;
    return Stack(
      children: [
        ExcludeFocus(excluding: prompt != null, child: widget.child),
        if (prompt != null) ...[
          const ModalBarrier(dismissible: false, color: Colors.black54),
          Center(
            child: _PromptFrame(
              key: ObjectKey(prompt),
              shown: _prompts.currentShown,
              onClose: () => _prompts.dismiss(prompt),
              child: switch (prompt) {
                AskEvent() => _AskPrompt(
                  ask: prompt,
                  onAnswer: (p) => _prompts.answer(prompt, p),
                ),
                PickEvent() => _PickPrompt(
                  pick: prompt,
                  onAnswer: (p) => _prompts.answer(prompt, p),
                ),
                _ => const SizedBox.shrink(),
              },
            ),
          ),
        ],
      ],
    );
  }
}

/// How long a new prompt ignores clicks and keys once its window is in front, so a click or a key
/// meant for the browser, or the second click of a double-click on the prompt before, can't
/// answer it.
const promptArmDelay = Duration(milliseconds: 500);

/// The dialog around a prompt: a close button, and Esc closing it, both without an answer. Its
/// buttons take clicks and keyboard focus only [promptArmDelay] after [shown] completes.
class _PromptFrame extends StatefulWidget {
  const _PromptFrame({
    super.key,
    required this.shown,
    required this.onClose,
    required this.child,
  });

  /// Completes when the window is in front.
  final Future<void> shown;
  final VoidCallback onClose;
  final Widget child;

  @override
  State<_PromptFrame> createState() => _PromptFrameState();
}

class _PromptFrameState extends State<_PromptFrame> {
  bool _armed = false;
  Timer? _arm;

  @override
  void initState() {
    super.initState();
    widget.shown.whenComplete(() {
      if (!mounted) return;
      _arm = Timer(promptArmDelay, () => setState(() => _armed = true));
    });
  }

  @override
  void dispose() {
    _arm?.cancel();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    return CallbackShortcuts(
      bindings: {
        const SingleActivator(LogicalKeyboardKey.escape): widget.onClose,
      },
      child: FocusScope(
        autofocus: true,
        child: Dialog(
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 460),
            child: Stack(
              children: [
                Padding(
                  padding: const EdgeInsets.all(24),
                  // Until armed, neither clicks nor Tab and Enter can reach the buttons.
                  child: ExcludeFocus(
                    excluding: !_armed,
                    child: IgnorePointer(
                      ignoring: !_armed,
                      child: widget.child,
                    ),
                  ),
                ),
                Positioned(
                  top: 4,
                  right: 4,
                  // No tooltip: above the navigator there is no overlay to show one in.
                  child: IconButton(
                    icon: const Icon(Icons.close, semanticLabel: 'Close'),
                    onPressed: widget.onClose,
                  ),
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }
}

/// "Allow this site?"
class _AskPrompt extends StatelessWidget {
  const _AskPrompt({required this.ask, required this.onAnswer});

  final AskEvent ask;
  final void Function(Map<String, dynamic>) onAnswer;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final host = Uri.tryParse(ask.origin)?.authority ?? '';
    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Padding(
          padding: const EdgeInsets.only(right: 32),
          child: Text('Allow this site?', style: theme.textTheme.titleLarge),
        ),
        const SizedBox(height: 16),
        Text.rich(
          TextSpan(
            children: [
              TextSpan(
                text: host.isEmpty ? ask.origin : host,
                style: const TextStyle(fontWeight: FontWeight.bold),
              ),
              const TextSpan(text: ' wants to print on this computer'),
            ],
          ),
          style: theme.textTheme.bodyLarge,
        ),
        const SizedBox(height: 4),
        Text(ask.origin, style: theme.textTheme.bodySmall),
        const SizedBox(height: 16),
        const Text(
          'Only allow websites you trust. An allowed website can print without asking again.',
        ),
        const SizedBox(height: 24),
        Row(
          mainAxisAlignment: MainAxisAlignment.end,
          children: [
            TextButton(
              onPressed: () => onAnswer({'decision': 'blocked'}),
              child: const Text('Block'),
            ),
            const SizedBox(width: 8),
            FilledButton(
              onPressed: () => onAnswer({'decision': 'allowed'}),
              child: const Text('Allow'),
            ),
          ],
        ),
      ],
    );
  }
}

/// How each role reads in "Which printer should print …?".
const _roleWords = {
  'receipt': 'receipts',
  'kitchen': 'kitchen tickets',
  'label': 'labels',
  'document': 'documents',
};

/// "Which printer?"
class _PickPrompt extends StatefulWidget {
  const _PickPrompt({required this.pick, required this.onAnswer});

  final PickEvent pick;
  final void Function(Map<String, dynamic>) onAnswer;

  @override
  State<_PickPrompt> createState() => _PickPromptState();
}

class _PickPromptState extends State<_PickPrompt> {
  String? _chosen;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final pick = widget.pick;
    final names = [
      for (final p in pick.printers)
        if (p['name'] case final String name) (name, p['default'] == true),
    ];
    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Padding(
          padding: const EdgeInsets.only(right: 32),
          child: Text(
            'Which printer should print ${_roleWords[pick.role] ?? pick.role}?',
            style: theme.textTheme.titleLarge,
          ),
        ),
        const SizedBox(height: 16),
        if (names.isEmpty)
          const Text('No printers were found on this computer.')
        else
          ConstrainedBox(
            constraints: const BoxConstraints(maxHeight: 320),
            child: SingleChildScrollView(
              child: RadioGroup<String>(
                groupValue: _chosen,
                onChanged: (v) => setState(() => _chosen = v),
                child: Column(
                  children: [
                    for (final (name, isDefault) in names)
                      RadioListTile<String>(
                        value: name,
                        title: Text(name),
                        subtitle: isDefault
                            ? const Text('Default printer')
                            : null,
                      ),
                  ],
                ),
              ),
            ),
          ),
        const SizedBox(height: 24),
        Row(
          mainAxisAlignment: MainAxisAlignment.end,
          children: [
            TextButton(
              onPressed: () => widget.onAnswer({}),
              child: const Text('Not now'),
            ),
            const SizedBox(width: 8),
            FilledButton(
              onPressed: _chosen == null
                  ? null
                  : () => widget.onAnswer({'printer': _chosen}),
              child: const Text('Use this printer'),
            ),
          ],
        ),
      ],
    );
  }
}
