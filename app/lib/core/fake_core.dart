/// A [Core] for widget tests: canned results, failures, events on demand, and a record of calls
/// and replies.
library;

import 'dart:async';

import 'core.dart';

class FakeCore implements Core {
  FakeCore({Map<String, dynamic>? results}) : results = {...?results};

  /// The result of each method. A function is called with the params and its return value used.
  /// A method with no entry returns null.
  final Map<String, dynamic> results;

  /// Every call, in order.
  final List<({String method, Map<String, dynamic>? params})> calls = [];

  /// Every reply, in order.
  final List<({int id, Map<String, dynamic> payload})> replies = [];

  final Map<String, String> _failures = {};
  final _events = StreamController<CoreEvent>.broadcast(sync: true);
  CoreConfig? started;
  bool stopped = false;

  /// Makes [method] throw `CoreException(message)` from now on.
  void fail(String method, String message) => _failures[method] = message;

  /// Sends [e] to the listeners of [events].
  void emit(CoreEvent e) => _events.add(e);

  @override
  Stream<CoreEvent> get events => _events.stream;

  @override
  Future<void> start(CoreConfig c) async => started = c;

  @override
  Future<dynamic> call(String method, [Map<String, dynamic>? params]) async {
    calls.add((method: method, params: params));
    final failure = _failures[method];
    if (failure != null) throw CoreException(failure);
    final r = results[method];
    return r is Function ? r(params) : r;
  }

  @override
  void reply(int id, Map<String, dynamic> payload) =>
      replies.add((id: id, payload: payload));

  @override
  Future<void> stop() async => stopped = true;
}
