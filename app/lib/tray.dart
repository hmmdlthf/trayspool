/// The window and the tray icon: closing hides to the tray, the tray opens or quits the app,
/// and a second launch asks this one to show itself.
library;

// window_manager's setPreventClose and its hidden-window lookup live in its 0.5-compatible API.
// ignore_for_file: deprecated_member_use

import 'dart:io';

import 'package:flutter/services.dart';
import 'package:tray_manager/tray_manager.dart';
import 'package:window_manager/legacy.dart';

/// The channel the Windows runner uses to pass on a second launch's "show".
const instanceChannel = MethodChannel('trayspool/instance');

/// Brings the window to the front, restored and focused. Works without a [TrayShell], for the
/// screens shown when the app can't start.
Future<void> showMainWindow() async {
  await windowManager.ensureInitialized();
  if (await windowManager.isMinimized()) await windowManager.restore();
  await windowManager.show();
  await windowManager.focus();
}

class TrayShell with WindowListener {
  TrayShell({required this.stopCore});

  /// Stops the core; "Quit" waits for it before the app exits.
  final Future<void> Function() stopCore;

  // Held for as long as the icon should show: a collected TrayIcon removes the icon.
  TrayIcon? _icon;
  bool _quitting = false;

  /// Sets up the window and the tray. With [background] the window stays hidden.
  Future<void> start({required bool background}) async {
    await windowManager.ensureInitialized();
    _icon = _createTray();
    // Without a tray there is no way back to a hidden window, so closing quits instead.
    if (_icon != null) {
      windowManager.addListener(this);
      await windowManager.setPreventClose(true);
    }
    await windowManager.waitUntilReadyToShow(
      const WindowOptions(
        title: 'TraySpool',
        size: Size(900, 640),
        minimumSize: Size(720, 520),
        center: true,
      ),
      () async {
        if (background && _icon != null) {
          await windowManager.hide();
        } else {
          await showWindow();
        }
      },
    );
    instanceChannel.setMethodCallHandler((call) async {
      if (call.method == 'show') await showWindow();
    });
  }

  /// Brings the window to the front, restored and focused.
  Future<void> showWindow() => showMainWindow();

  /// Stops the core, removes the tray icon and closes the window, which ends the app. The app
  /// ends even when stopping the core fails.
  Future<void> quit() async {
    if (_quitting) return;
    _quitting = true;
    try {
      await stopCore();
    } on Object catch (e) {
      stderr.writeln('TraySpool: stopping the core: $e');
    } finally {
      _icon?.dispose();
      _icon = null;
      try {
        await windowManager.setPreventClose(false);
        await windowManager.destroy();
      } on Object catch (e) {
        stderr.writeln('TraySpool: closing the window: $e');
        exit(0);
      }
    }
  }

  @override
  void onWindowClose() {
    if (!_quitting) windowManager.hide();
  }

  TrayIcon? _createTray() {
    final icon = TrayIcon.create();
    if (icon == null) return null;
    final image = ImageAsset.fromAsset(
      Platform.isWindows ? 'assets/tray.ico' : 'assets/tray.png',
    );
    if (image != null) icon.icon = image;
    icon.setTooltip('TraySpool');

    final menu = Menu.create()!;
    menu.addItem(_item('Open TraySpool', showWindow));
    menu.addSeparator();
    menu.addItem(_item('Quit', quit));
    icon.setContextMenu(menu);
    icon.setContextMenuTrigger(ContextMenuTrigger.rightClicked);
    icon.addListener((event) async {
      if (event is TrayIconClickedEvent) await showWindow();
    });
    icon.setVisible(true);
    return icon;
  }

  MenuItem _item(String label, Future<void> Function() onClick) {
    final item = MenuItem.createWithLabelAndType(label, MenuItemType.normal)!;
    item.addListener((event) async {
      if (event is MenuItemClickedEvent) await onClick();
    });
    return item;
  }
}
