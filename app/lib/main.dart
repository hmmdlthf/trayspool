import 'dart:ffi';
import 'dart:io';

import 'package:flutter/foundation.dart';
import 'package:material_ui/material_ui.dart';

import 'app.dart';
import 'args.dart';
import 'core/core.dart';
import 'core/ffi_core.dart';
import 'paths.dart';
import 'tray.dart';

/// This build's version; the core reports it in `status`.
const appVersion = '1.0.0';

Future<void> main(List<String> argv) async {
  WidgetsFlutterBinding.ensureInitialized();

  var args = const AppArgs();
  try {
    args = parseArgs(argv);
  } on FormatException catch (e) {
    stderr.writeln('TraySpool: ${e.message}; using the default folders');
  }
  final paths = args.dataDir == null
      ? defaultPaths()
      : AppPaths.under(args.dataDir!);

  final lib = coreLibraryPath();
  final FfiCore core;
  try {
    core = FfiCore(lib);
  } on Object catch (e) {
    runApp(_CoreMissing('$lib: $e'));
    return;
  }

  // Hot restart (debug only) keeps the process, so the core from the last run is still started,
  // with an emit callback into the old isolate. Stop it before starting again.
  if (kDebugMode) _stopLeftoverCore(lib);

  String? startFailure;
  try {
    await core.start(
      CoreConfig(
        dataDir: paths.dataDir,
        tlsDir: paths.tlsDir,
        version: appVersion,
        installRoot: paths.installRoot,
      ),
    );
  } on CoreException catch (e) {
    startFailure = e.message;
  }

  runApp(TraySpoolApp(core: core, startFailure: startFailure));
  await TrayShell(stopCore: core.stop).start(background: args.background);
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
  DynamicLibrary.open(lib)
      .lookupFunction<Void Function(), void Function()>('TS_Stop')();
}

/// Shown instead of the app when the core library can't be loaded.
class _CoreMissing extends StatelessWidget {
  const _CoreMissing(this.detail);

  final String detail;

  @override
  Widget build(BuildContext context) {
    return MaterialApp(
      title: 'TraySpool',
      home: Scaffold(
        body: Padding(
          padding: const EdgeInsets.all(24),
          child: Text(
            "TraySpool can't start because part of it is missing. "
            'Install TraySpool again.\n\n$detail',
          ),
        ),
      ),
    );
  }
}
