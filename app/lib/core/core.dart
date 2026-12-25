/// The TraySpool core as the app sees it: calls to it, replies to its prompts, and its events.
library;

/// What the core needs to start. [installRoot], [plainAddr] and [tlsAddr] are optional.
class CoreConfig {
  const CoreConfig({
    required this.dataDir,
    required this.tlsDir,
    required this.version,
    this.installRoot,
    this.plainAddr,
    this.tlsAddr,
  });

  final String dataDir;
  final String tlsDir;
  final String version;
  final String? installRoot;

  /// Listen addresses; each must be a loopback IP with a port, e.g. `127.0.0.1:0`.
  final String? plainAddr;
  final String? tlsAddr;

  Map<String, dynamic> toJson() => {
    'dataDir': dataDir,
    'tlsDir': tlsDir,
    'version': version,
    if (installRoot != null) 'installRoot': installRoot,
    if (plainAddr != null) 'plainAddr': plainAddr,
    if (tlsAddr != null) 'tlsAddr': tlsAddr,
  };
}

/// A call the core answered with an error. [message] is a plain sentence.
class CoreException implements Exception {
  const CoreException(this.message);

  final String message;

  @override
  String toString() => message;
}

/// The core: Go behind the app.
abstract class Core {
  /// Starts the core. A port that can't be bound does not fail it: `status` reports `startError`.
  Future<void> start(CoreConfig c);

  /// Runs [method] and returns its result; throws [CoreException] when the core answers an error.
  Future<dynamic> call(String method, [Map<String, dynamic>? params]);

  /// Answers the [AskEvent], [PickEvent] or [RenderEvent] with [id]. Late answers are ignored.
  void reply(int id, Map<String, dynamic> payload);

  /// The core's events, in the order it sent them.
  Stream<CoreEvent> get events;

  /// Stops the core. No events arrive after it completes.
  Future<void> stop();
}

/// One event from the core.
sealed class CoreEvent {
  const CoreEvent();

  /// Parses one event, or returns null for an event this app does not know.
  static CoreEvent? fromJson(Map<String, dynamic> j) {
    switch (j['event']) {
      case 'ask':
        return AskEvent(j['id'] as int, j['origin'] as String);
      case 'pick':
        return PickEvent(
          j['id'] as int,
          j['role'] as String,
          ((j['printers'] as List?) ?? const []).cast<Map<String, dynamic>>(),
        );
      case 'render':
        return RenderEvent(
          j['id'] as int,
          j['origin'] as String,
          j['html'] as String? ?? '',
          j['url'] as String? ?? '',
          (j['options'] as Map?)?.cast<String, dynamic>() ?? const {},
          j['pdfPath'] as String,
        );
      case 'cancel':
        return CancelEvent(j['id'] as int);
      case 'job':
        return JobEvent(
          j['origin'] as String,
          (j['status'] as Map).cast<String, dynamic>(),
        );
      case 'sites':
        return const SitesChanged();
      case 'update':
        return UpdateEvent((j['status'] as Map).cast<String, dynamic>());
    }
    return null;
  }
}

/// "Allow this site?": reply `{"decision":"allowed"}` or `{"decision":"blocked"}`.
final class AskEvent extends CoreEvent {
  const AskEvent(this.id, this.origin);
  final int id;
  final String origin;
}

/// "Which printer?" for [role]: reply `{"printer": name}`, or `{}` for none. Each printer is
/// `{"name", "default", "receipt", "rollMM", "roles"}`; only `name` is always there.
final class PickEvent extends CoreEvent {
  const PickEvent(this.id, this.role, this.printers);
  final int id;
  final String role;
  final List<Map<String, dynamic>> printers;
}

/// Render [html] or [url] for [origin] to a PDF at [pdfPath]: reply `{"ok":true}` or
/// `{"error": message}`. [options] is `{"copies","paperMM","orientation","marginMM"}`, each optional.
final class RenderEvent extends CoreEvent {
  const RenderEvent(
    this.id,
    this.origin,
    this.html,
    this.url,
    this.options,
    this.pdfPath,
  );
  final int id;
  final String origin;
  final String html;
  final String url;
  final Map<String, dynamic> options;
  final String pdfPath;
}

/// The core gave up on the ask, pick or render [id]: close it and send nothing.
final class CancelEvent extends CoreEvent {
  const CancelEvent(this.id);
  final int id;
}

/// A job of [origin] changed; [status] is `{"id","state","error"}`.
final class JobEvent extends CoreEvent {
  const JobEvent(this.origin, this.status);
  final String origin;
  final Map<String, dynamic> status;
}

/// The site list changed; read it again with `sites`.
final class SitesChanged extends CoreEvent {
  const SitesChanged();
}

/// The updater's state changed; [status] is `{"state","version","error","checkedAt"}`.
final class UpdateEvent extends CoreEvent {
  const UpdateEvent(this.status);
  final Map<String, dynamic> status;
}
