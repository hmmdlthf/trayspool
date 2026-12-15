/// Where the app keeps its files.
library;

import 'dart:io';

/// The app's folders. [installRoot] is null where the app is not installed by the setup (Linux).
class AppPaths {
  const AppPaths({
    required this.dataDir,
    required this.tlsDir,
    required this.webviewDir,
    this.installRoot,
  });

  /// Every folder under [root], as `--data-dir` asks: `root/data`, `root/tls`, `root/webview`.
  factory AppPaths.under(String root, {bool? windows, String? installRoot}) {
    final sep = (windows ?? Platform.isWindows) ? r'\' : '/';
    return AppPaths(
      dataDir: '$root${sep}data',
      tlsDir: '$root${sep}tls',
      webviewDir: '$root${sep}webview',
      installRoot: installRoot,
    );
  }

  /// Settings, allowed sites, job history and rendered pages.
  final String dataDir;

  /// The local certificate (`cert.pem`, `key.pem`).
  final String tlsDir;

  /// The WebView2 profile that renders HTML jobs.
  final String webviewDir;

  /// The per-user install folder, where the launcher lives.
  final String? installRoot;
}

/// The folders for this user: under `%LOCALAPPDATA%` on Windows, `~/.local/share/trayspool` on
/// Linux. [windows] and [environment] are for tests.
AppPaths defaultPaths({bool? windows, Map<String, String>? environment}) {
  final win = windows ?? Platform.isWindows;
  final env = environment ?? Platform.environment;
  if (win) {
    final local =
        env['LOCALAPPDATA'] ?? '${env['USERPROFILE']}\\AppData\\Local';
    return AppPaths.under(
      '$local\\TraySpool',
      windows: true,
      installRoot: '$local\\Programs\\TraySpool',
    );
  }
  return AppPaths.under(
    '${env['HOME'] ?? ''}/.local/share/trayspool',
    windows: false,
  );
}
