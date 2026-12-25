import 'dart:ffi';
import 'dart:io';

import 'package:flutter/foundation.dart';
import 'package:material_ui/material_ui.dart';

import 'app.dart';
import 'args.dart';
import 'core/core.dart';
import 'core/ffi_core.dart';
import 'html_render.dart';
import 'paths.dart';
import 'tray.dart';

/// This build's version; the core reports it in `status`. scripts/build-windows.ps1 sets it with
/// `--dart-define=TRAYSPOOL_VERSION=X.Y.Z`.
const appVersion = String.fromEnvironment(
  'TRAYSPOOL_VERSION',
  defaultValue: '1.0.0',
);

Future<void> main(List<String> argv) async {
  WidgetsFlutterBinding.ensureInitialized();

  var args = const AppArgs();
  try {
    args = parseArgs(argv);
  } on FormatException catch (e) {
    stderr.writeln('TraySpool: ${e.message}; using the default folders');
  }
  final AppPaths paths;
  try {
    paths = args.dataDir == null
        ? defaultPaths()
        : AppPaths.under(args.dataDir!);
  } on StateError catch (e) {
    await _cantStart(e.message);
    return;
  }

  final lib = coreLibraryPath();
  final FfiCore core;
  try {
    core = FfiCore(lib);
  } on Object catch (e) {
    await _cantStart(
      "TraySpool can't start because part of it is missing. "
      'Install TraySpool again.',
      detail: '$lib: $e',
    );
    return;
  }

  // Hot restart (debug only) keeps the process, so the core from the last run is still started,
  // with an emit callback into the old isolate. Stop it before starting again.
  if (kDebugMode) _stopLeftoverCore(lib);

  final config = CoreConfig(
    dataDir: paths.dataDir,
    tlsDir: paths.tlsDir,
    version: appVersion,
    installRoot: paths.installRoot,
  );
  // Returns why the core could not start, as one sentence, or null once it has.
  Future<String?> startCore() async {
    try {
      await core.start(config);
      return null;
    } on CoreException catch (e) {
      return e.message; // "TraySpool could not start: <reason>"
    } on Object catch (e) {
      return 'TraySpool could not start: $e';
    }
  }

  // Listening before the core starts, so no render is missed. Lives as long as the app.
  final html = HtmlRenderer(core: core, userDataDir: paths.webviewDir);

  final startFailure = await startCore();
  final shell = TrayShell(stopCore: core.stop);
  runApp(
    TraySpoolApp(
      core: core,
      startFailure: startFailure,
      startCore: startCore,
      webView2Missing: Platform.isWindows ? html.runtimeMissing : null,
      quit: shell.quit,
    ),
  );
  try {
    await shell.start(background: args.background);
  } on Object catch (e) {
    // Without the tray the app must at least be visible, or it would run unseen.
    stderr.writeln('TraySpool: setting up the window and tray: $e');
    await _showWindowAnyway();
  }
}

/// The core library: `$TRAYSPOOL_CORE_LIB`, else the one shipped next to the executable.
String coreLibraryPath() {
  final override = Platform.environment['TRAYSPOOL_CORE_LIB'];
  if (override != null && override.isNotEmpty) return override;
  final dir = File(Platform.resolvedExecutable).parent.path;
  final sep = Platform.pathSeparator;
  return Platform.isWindows
      ? '$dir${sep}trayspool_core.dll'
      : '$dir${sep}lib${sep}libtrayspool_core.so';
}

void _stopLeftoverCore(String lib) {
  try {
    DynamicLibrary.open(lib)
        .lookupFunction<Void Function(), void Function()>('TS_Stop')();
  } on Object catch (e) {
    stderr.writeln('TraySpool: stopping the core left from a hot restart: $e');
  }
}

/// Shows [message] instead of the app, in a visible window (closing it quits).
Future<void> _cantStart(String message, {String? detail}) async {
  runApp(_CantStart(message, detail));
  await _showWindowAnyway();
}

Future<void> _showWindowAnyway() async {
  try {
    await showMainWindow();
  } on Object catch (e) {
    stderr.writeln('TraySpool: showing the window: $e');
  }
}

/// Shown instead of the app when it can't start at all.
class _CantStart extends StatelessWidget {
  const _CantStart(this.message, this.detail);

  final String message;
  final String? detail;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return MaterialApp(
      title: 'TraySpool',
      debugShowCheckedModeBanner: false,
      home: Scaffold(
        body: Padding(
          padding: const EdgeInsets.all(24),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(message, style: theme.textTheme.titleMedium),
              if (detail != null) ...[
                const SizedBox(height: 12),
                Text(detail!, style: theme.textTheme.bodySmall),
              ],
            ],
          ),
        ),
      ),
    );
  }
}
