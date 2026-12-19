/// The core through its C library (trayspool_core.dll, or libtrayspool_core.so in dev mode).
library;

import 'dart:async';
import 'dart:convert';
import 'dart:ffi';
import 'dart:isolate';

import 'package:ffi/ffi.dart';

import 'core.dart';

typedef _EmitC = Void Function(Pointer<Utf8>);
typedef _StartC = Int32 Function(
  Pointer<Utf8>,
  Pointer<NativeFunction<_EmitC>>,
);
typedef _StartDart = int Function(
  Pointer<Utf8>,
  Pointer<NativeFunction<_EmitC>>,
);
typedef _CallC = Pointer<Utf8> Function(Pointer<Utf8>);
typedef _ReplyC = Void Function(LongLong, Pointer<Utf8>);
typedef _ReplyDart = void Function(int, Pointer<Utf8>);
typedef _StopC = Void Function();
typedef _StopDart = void Function();
typedef _FreeC = Void Function(Pointer<Utf8>);
typedef _FreeDart = void Function(Pointer<Utf8>);

/// The library's functions, looked up in one isolate.
class _Lib {
  _Lib(String path) : this._(DynamicLibrary.open(path));

  _Lib._(DynamicLibrary l)
    : start = l.lookupFunction<_StartC, _StartDart>('TS_Start'),
      call = l.lookupFunction<_CallC, _CallC>('TS_Call'),
      reply = l.lookupFunction<_ReplyC, _ReplyDart>('TS_Reply'),
      stop = l.lookupFunction<_StopC, _StopDart>('TS_Stop'),
      free = l.lookupFunction<_FreeC, _FreeDart>('TS_Free');

  final _StartDart start;
  final _CallC call;
  final _ReplyDart reply;
  final _StopDart stop;
  final _FreeDart free;

  /// Copies a string the library returned and frees it.
  String take(Pointer<Utf8> p) {
    try {
      return p.toDartString();
    } finally {
      free(p);
    }
  }
}

/// [Core] through the C library at [libraryPath]. Start, stop and calls run on a short-lived
/// isolate, which opens the library again there, so the UI thread never waits for the core.
class FfiCore implements Core {
  FfiCore(this.libraryPath) : _lib = _Lib(libraryPath);

  final String libraryPath;
  final _Lib _lib;
  final _events = StreamController<CoreEvent>.broadcast();
  NativeCallable<_EmitC>? _emit;
  Completer<void>? _drained;
  Future<void>? _starting;
  Future<void>? _stopping;

  @override
  Stream<CoreEvent> get events => _events.stream;

  /// Starts the core. A start during a stop waits for the stop to finish.
  @override
  Future<void> start(CoreConfig c) {
    if ((_emit != null && _stopping == null) || _starting != null) {
      return Future.error(const CoreException('TraySpool has already started'));
    }
    // Set before any await, so a stop() right after this call sees the start.
    final starting = _starting = _startAfterStop(c);
    return starting.whenComplete(() {
      if (identical(_starting, starting)) _starting = null;
    });
  }

  Future<void> _startAfterStop(CoreConfig c) async {
    await _stopping;
    await _start(c);
  }

  Future<void> _start(CoreConfig c) async {
    final emit = NativeCallable<_EmitC>.listener(_onEvent);
    final int code;
    try {
      code = await _startIn(
        libraryPath,
        jsonEncode(c.toJson()),
        emit.nativeFunction.address,
      );
    } catch (_) {
      emit.close();
      rethrow;
    }
    if (code == 0) {
      _emit = emit;
      return;
    }
    emit.close();
    if (code == 1) throw const CoreException('TraySpool has already started');
    // The core answers every call with why it could not start.
    final answer = jsonDecode(
      await _callIn(libraryPath, '{"method":"status"}'),
    ) as Map<String, dynamic>;
    throw CoreException(
      answer['error'] as String? ?? 'TraySpool could not start',
    );
  }

  @override
  Future<dynamic> call(String method, [Map<String, dynamic>? params]) async {
    final request = jsonEncode({'method': method, 'params': ?params});
    final answer =
        jsonDecode(await _callIn(libraryPath, request)) as Map<String, dynamic>;
    if (answer.containsKey('error')) {
      throw CoreException(answer['error'] as String);
    }
    return answer['result'];
  }

  @override
  void reply(int id, Map<String, dynamic> payload) {
    final p = jsonEncode(payload).toNativeUtf8();
    try {
      _lib.reply(id, p);
    } finally {
      malloc.free(p);
    }
  }

  /// Stops the core. Calls at the same time share one stop; a stop during a start waits for the
  /// start to finish, then stops the core.
  @override
  Future<void> stop() {
    return _stopping ??= _stop().whenComplete(() => _stopping = null);
  }

  Future<void> _stop() async {
    try {
      await _starting;
    } on Object {
      // A failed start leaves nothing to stop.
    }
    final emit = _emit;
    if (emit == null) return;
    await _stopIn(libraryPath);
    // The core emits nothing more. Events it sent before stopping may still be waiting in this
    // isolate's queue; a null after them marks the end, so each one is freed before the close.
    final drained = _drained = Completer<void>();
    emit.nativeFunction.asFunction<void Function(Pointer<Utf8>)>()(nullptr);
    await drained.future;
    _drained = null;
    _emit = null;
    emit.close();
  }

  void _onEvent(Pointer<Utf8> p) {
    if (p == nullptr) {
      _drained?.complete();
      return;
    }
    final CoreEvent? event;
    try {
      event = CoreEvent.fromJson(
        jsonDecode(_lib.take(p)) as Map<String, dynamic>,
      );
    } on Object catch (e) {
      _events.addError(e);
      return;
    }
    if (event != null) _events.add(event);
  }
}

// The isolate entry points take only what they need, so nothing unsendable is captured.

Future<int> _startIn(String path, String config, int emit) => Isolate.run(() {
  final lib = _Lib(path);
  final c = config.toNativeUtf8();
  try {
    return lib.start(c, Pointer.fromAddress(emit));
  } finally {
    malloc.free(c);
  }
});

Future<String> _callIn(String path, String request) => Isolate.run(() {
  final lib = _Lib(path);
  final r = request.toNativeUtf8();
  try {
    return lib.take(lib.call(r));
  } finally {
    malloc.free(r);
  }
});

Future<void> _stopIn(String path) => Isolate.run(() => _Lib(path).stop());
