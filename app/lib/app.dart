/// The main window: a rail with Printers, Sites, History and Settings.
library;

import 'package:material_ui/material_ui.dart';

import 'core/core.dart';
import 'pages/history_page.dart';
import 'pages/printers_page.dart';
import 'pages/settings_page.dart';
import 'pages/sites_page.dart';
import 'prompts.dart';

/// Starts the core again; returns why it still could not start, or null once it has.
typedef StartCore = Future<String?> Function();

class TraySpoolApp extends StatelessWidget {
  const TraySpoolApp({
    super.key,
    required this.core,
    this.startFailure,
    this.startCore,
    this.promptWindow,
    this.webView2Missing,
    this.quit,
  });

  /// The core every page reads from and calls.
  final Core core;

  /// Why the core could not start, if it could not; Settings shows it.
  final String? startFailure;

  /// Starts the core again after [startFailure]; Settings' "Try again" calls it.
  final StartCore? startCore;

  /// The window the core's prompts bring forward; the app's own window when null.
  final PromptWindow? promptWindow;

  /// Whether HTML printing's WebView2 Runtime is missing; Settings shows a notice when it is.
  final Future<bool> Function()? webView2Missing;

  /// Quits the app; Settings' "Restart to update" calls it.
  final Future<void> Function()? quit;

  @override
  Widget build(BuildContext context) {
    return MaterialApp(
      title: 'TraySpool',
      debugShowCheckedModeBanner: false,
      theme: ThemeData(colorScheme: .fromSeed(seedColor: Colors.blue)),
      // Above the navigator, so a prompt is on top of any dialog a page has open.
      builder: (context, child) =>
          PromptLayer(core: core, window: promptWindow, child: child!),
      home: HomeShell(
        core: core,
        startFailure: startFailure,
        startCore: startCore,
        webView2Missing: webView2Missing,
        quit: quit,
      ),
    );
  }
}

class HomeShell extends StatefulWidget {
  const HomeShell({
    super.key,
    required this.core,
    this.startFailure,
    this.startCore,
    this.webView2Missing,
    this.quit,
  });

  final Core core;
  final String? startFailure;
  final StartCore? startCore;
  final Future<bool> Function()? webView2Missing;
  final Future<void> Function()? quit;

  @override
  State<HomeShell> createState() => _HomeShellState();
}

class _HomeShellState extends State<HomeShell> {
  // Settings first while the core can't receive jobs, so the reason is the first thing seen.
  late int _page = widget.startFailure == null ? 0 : 3;
  late String? _startFailure = widget.startFailure;

  Future<void> _startAgain() async {
    final failure = await widget.startCore!();
    if (mounted) setState(() => _startFailure = failure);
  }

  @override
  Widget build(BuildContext context) {
    return Scaffold(
      body: Row(
        children: [
          NavigationRail(
            selectedIndex: _page,
            onDestinationSelected: (i) => setState(() => _page = i),
            labelType: NavigationRailLabelType.all,
            destinations: const [
              NavigationRailDestination(
                icon: Icon(Icons.print_outlined),
                selectedIcon: Icon(Icons.print),
                label: Text('Printers'),
              ),
              NavigationRailDestination(
                icon: Icon(Icons.public_outlined),
                selectedIcon: Icon(Icons.public),
                label: Text('Sites'),
              ),
              NavigationRailDestination(
                icon: Icon(Icons.history_outlined),
                selectedIcon: Icon(Icons.history),
                label: Text('History'),
              ),
              NavigationRailDestination(
                icon: Icon(Icons.settings_outlined),
                selectedIcon: Icon(Icons.settings),
                label: Text('Settings'),
              ),
            ],
          ),
          const VerticalDivider(width: 1),
          Expanded(
            child: switch (_page) {
              0 => PrintersPage(core: widget.core),
              1 => SitesPage(core: widget.core),
              2 => HistoryPage(core: widget.core),
              _ => SettingsPage(
                core: widget.core,
                startFailure: _startFailure,
                onStartAgain: widget.startCore == null ? null : _startAgain,
                webView2Missing: widget.webView2Missing,
                quit: widget.quit,
              ),
            },
          ),
        ],
      ),
    );
  }
}
