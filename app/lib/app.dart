/// The main window: a rail with Printers, Sites, History and Settings.
library;

import 'package:material_ui/material_ui.dart';

import 'core/core.dart';
import 'pages/settings_page.dart';

class TraySpoolApp extends StatelessWidget {
  const TraySpoolApp({super.key, required this.core, this.startFailure});

  /// The core every page reads from and calls.
  final Core core;

  /// Why the core could not start, if it could not; Settings shows it.
  final String? startFailure;

  @override
  Widget build(BuildContext context) {
    return MaterialApp(
      title: 'TraySpool',
      debugShowCheckedModeBanner: false,
      theme: ThemeData(colorScheme: .fromSeed(seedColor: Colors.blue)),
      home: HomeShell(core: core, startFailure: startFailure),
    );
  }
}

class HomeShell extends StatefulWidget {
  const HomeShell({super.key, required this.core, this.startFailure});

  final Core core;
  final String? startFailure;

  @override
  State<HomeShell> createState() => _HomeShellState();
}

class _HomeShellState extends State<HomeShell> {
  // Settings first while the core can't receive jobs, so the reason is the first thing seen.
  late int _page = widget.startFailure == null ? 0 : 3;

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
              0 => const _Placeholder('Printers'),
              1 => const _Placeholder('Sites'),
              2 => const _Placeholder('History'),
              _ => SettingsPage(
                core: widget.core,
                startFailure: widget.startFailure,
              ),
            },
          ),
        ],
      ),
    );
  }
}

/// A page that comes in a later task.
class _Placeholder extends StatelessWidget {
  const _Placeholder(this.title);

  final String title;

  @override
  Widget build(BuildContext context) {
    return Center(
      child: Text(title, style: Theme.of(context).textTheme.headlineSmall),
    );
  }
}
