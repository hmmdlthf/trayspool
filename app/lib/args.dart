/// The app's command line.
library;

/// What the app was started with.
class AppArgs {
  const AppArgs({
    this.background = false,
    this.dataDir,
    this.afterUpdate = false,
  });

  /// `--background`: start hidden in the tray (as at sign-in).
  final bool background;

  /// `--data-dir <path>`: keep data, TLS and render folders under this folder instead (tests).
  final String? dataDir;

  /// `--after-update`: started by the updater, so the old version may still be closing.
  final bool afterUpdate;
}

/// Reads [args]. Unknown arguments are ignored; `--data-dir` without a folder throws a
/// [FormatException].
AppArgs parseArgs(List<String> args) {
  var background = false, afterUpdate = false;
  String? dataDir;
  for (var i = 0; i < args.length; i++) {
    final a = args[i];
    if (a == '--background') {
      background = true;
    } else if (a == '--after-update') {
      afterUpdate = true;
    } else if (a == '--data-dir' || a.startsWith('--data-dir=')) {
      final String? v;
      if (a == '--data-dir') {
        v = i + 1 < args.length ? args[++i] : null;
      } else {
        v = a.substring('--data-dir='.length);
      }
      if (v == null || v.isEmpty || v.startsWith('--')) {
        throw const FormatException('--data-dir needs a folder');
      }
      dataDir = v;
    }
  }
  return AppArgs(
    background: background,
    dataDir: dataDir,
    afterUpdate: afterUpdate,
  );
}
