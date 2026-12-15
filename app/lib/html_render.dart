/// HTML print jobs: the core asks for a page to be turned into a PDF, and the Windows runner does
/// it in a hidden WebView2 (`windows/runner/html_renderer.cpp`) over the `trayspool/html`
/// channel. Where there is no runner for it (Linux), every render fails with a plain sentence.
library;

import 'dart:async';
import 'dart:io';

import 'package:flutter/services.dart';

import 'core/core.dart';

/// The channel to the runner's HTML renderer.
const htmlChannel = MethodChannel('trayspool/html');

/// How long a page has to load and print, in milliseconds.
const htmlRenderTimeoutMs = 30000;

/// The reply when this system has no HTML renderer.
const htmlNotAvailable = 'html printing is not available on this system';

const _notRendered = 'the page could not be rendered';

/// Where to get the WebView2 Runtime when it is missing.
const webView2DownloadUrl = 'https://go.microsoft.com/fwlink/p/?LinkId=2124703';

/// The bridge's own ports; a page may never call them.
const bridgePorts = [17890, 17891];

const _mmPerInch = 25.4;
const _a4WidthIn = 8.27;
const _a4HeightIn = 11.69;
const _defaultMarginMM = 10.0;

/// The page size, margin and orientation for the job [options] (`paperMM`, `marginMM`,
/// `orientation`): `{pageWidthIn, pageHeightIn, marginIn, landscape}`. No `paperMM`, or one with
/// an unset side, means A4; a `marginMM` of 0 or less means 10 mm.
Map<String, dynamic> renderArgs(Map<String, dynamic> options) {
  var width = _a4WidthIn;
  var height = _a4HeightIn;
  if (options['paperMM'] case [final num w, final num h] when w > 0 && h > 0) {
    width = w / _mmPerInch;
    height = h / _mmPerInch;
  }
  final margin = switch (options['marginMM']) {
    final num m when m > 0 => m.toDouble(),
    _ => _defaultMarginMM,
  };
  return {
    'pageWidthIn': width,
    'pageHeightIn': height,
    'marginIn': margin / _mmPerInch,
    'landscape': options['orientation'] == 'landscape',
  };
}

/// [url] without a user name and password, so they are never sent on. Anything that is not a
/// URL is returned as it is.
String withoutUserInfo(String url) {
  final u = Uri.tryParse(url);
  if (u == null || u.userInfo.isEmpty) return url;
  return u.replace(userInfo: '').toString();
}

final _hasBase = RegExp(r'<base\b[^>]*\bhref\s*=', caseSensitive: false);
final _headTag = RegExp(r'<head(\s[^>]*)?>', caseSensitive: false);
final _htmlTag = RegExp(r'<html(\s[^>]*)?>', caseSensitive: false);
final _doctype = RegExp(r'^\s*<!doctype[^>]*>', caseSensitive: false);

/// [html] with `<base href="origin/">` added, so its relative links resolve against the site,
/// unless it has a base with an href already. It goes right after `<head>`, else after `<html>`,
/// else after the doctype, else first.
String withBase(String html, String origin) {
  if (_hasBase.hasMatch(html)) return html;
  final href = _escapeAttr('${withoutUserInfo(origin)}/');
  final base = '<base href="$href">';
  final at =
      _headTag.firstMatch(html) ??
      _htmlTag.firstMatch(html) ??
      _doctype.firstMatch(html);
  if (at == null) return '$base$html';
  return html.replaceRange(at.end, at.end, base);
}

String _escapeAttr(String s) => s
    .replaceAll('&', '&amp;')
    .replaceAll('"', '&quot;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;');

/// The ports a page may not call: [bridgePorts] and the port of each listen address in [addrs]
/// (`host:port`), sorted.
List<int> blockedPorts(Iterable<String> addrs) {
  final ports = {...bridgePorts};
  for (final a in addrs) {
    final i = a.lastIndexOf(':');
    final p = i < 0 ? null : int.tryParse(a.substring(i + 1));
    if (p != null && p > 0 && p < 65536) ports.add(p);
  }
  return ports.toList()..sort();
}

/// Answers the core's [RenderEvent]s through the runner, and passes on its [CancelEvent]s.
class HtmlRenderer {
  HtmlRenderer({
    required this._core,
    required this.userDataDir,
    this._channel = htmlChannel,
  }) {
    _events = _core.events.listen(_onEvent, onError: (_) {});
  }

  final Core _core;
  final MethodChannel _channel;
  late final StreamSubscription<CoreEvent> _events;

  /// The WebView2 profile folder; pages are written under its `pages` folder.
  final String userDataDir;

  // Renders waiting for the runner, and those of them the core cancelled: a cancelled render's
  // result is never sent.
  final Set<int> _rendering = {};
  final Set<int> _cancelled = {};

  void _onEvent(CoreEvent e) {
    switch (e) {
      case RenderEvent():
        _render(e);
      case CancelEvent(:final id):
        _cancel(id);
      default:
    }
  }

  Future<void> _render(RenderEvent e) async {
    _rendering.add(e.id);
    Map<String, dynamic>? reply;
    try {
      final ports = await _blockedPorts();
      if (_cancelled.contains(e.id)) return; // cancelled before it started
      await _channel.invokeMethod<void>('render', {
        'id': e.id,
        'origin': withoutUserInfo(e.origin),
        'html': e.html.isEmpty ? '' : withBase(e.html, e.origin),
        'url': withoutUserInfo(e.url),
        ...renderArgs(e.options),
        'pdfPath': e.pdfPath,
        'timeoutMs': htmlRenderTimeoutMs,
        'userDataDir': userDataDir,
        'blockedPorts': ports,
      });
      reply = {'ok': true};
    } on MissingPluginException {
      reply = {'error': htmlNotAvailable};
    } on PlatformException catch (x) {
      final m = x.message ?? '';
      reply = {'error': m.isEmpty ? _notRendered : m};
    } on Object catch (x) {
      stderr.writeln('TraySpool: rendering page ${e.id}: $x');
      reply = {'error': _notRendered};
    } finally {
      _rendering.remove(e.id);
      // A cancelled render's result is never sent.
      if (!_cancelled.remove(e.id) && reply != null) _core.reply(e.id, reply);
    }
  }

  Future<List<int>> _blockedPorts() async {
    try {
      final s = await _core.call('status');
      final addrs = s is Map ? s['addrs'] : null;
      return blockedPorts(addrs is List ? addrs.whereType<String>() : const []);
    } on Object {
      return blockedPorts(const []);
    }
  }

  Future<void> _cancel(int id) async {
    if (!_rendering.contains(id)) return; // an ask or pick, or already answered
    _cancelled.add(id);
    try {
      await _channel.invokeMethod<void>('cancel', {'id': id});
    } on MissingPluginException {
      // Nothing is rendering here.
    } on PlatformException catch (x) {
      stderr.writeln('TraySpool: cancelling page $id: ${x.message}');
    }
  }

  /// Whether HTML printing can't work because the WebView2 Runtime is not installed. False where
  /// the runner has no HTML renderer at all.
  Future<bool> runtimeMissing() async {
    try {
      return await _channel.invokeMethod<bool>('runtimeMissing') ?? false;
    } on MissingPluginException {
      return false;
    } on PlatformException {
      return false;
    }
  }

  void dispose() => _events.cancel();
}
