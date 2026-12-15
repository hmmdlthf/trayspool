/* trayspool_core: the TraySpool core as a C shared library (trayspool_core.dll on Windows).
 *
 * Memory: every string the library returns, and every event string it passes to emit, is
 * allocated by the library and must be freed with TS_Free. The library copies the strings it is
 * given before the call returns and keeps no pointer to them.
 *
 * Threads: emit is called from a thread of the library's own, one event at a time, in order. It is
 * not called once TS_Stop has returned. TS_Call may be called from any thread.
 */
#ifndef TRAYSPOOL_CORE_H
#define TRAYSPOOL_CORE_H

#ifdef __cplusplus
extern "C" {
#endif

#if defined(_WIN32) && !defined(TRAYSPOOL_CORE_STATIC)
#define TS_API __declspec(dllimport)
#else
#define TS_API
#endif

/* emit receives one event as JSON, e.g. {"event":"ask","id":1,"origin":"https://shop.example"}.
 * The receiver frees event_json with TS_Free. */
typedef void (*ts_emit_fn)(char *event_json);

/* TS_Start starts the core. config_json is
 * {"dataDir","tlsDir","version","installRoot","plainAddr","tlsAddr"}; the last three are optional.
 * Returns 0 ok (also when a port can't be bound: status.startError says why), 1 already started,
 * 2 bad config or the core can't be built; then, until a start succeeds, every TS_Call answers
 * {"error":"TraySpool could not start: <reason>"}. */
TS_API int TS_Start(const char *config_json, ts_emit_fn emit);

/* TS_Call runs {"method":"…","params":{…}} and returns {"result":…} or {"error":"…"}. While the
 * core is not running it answers an error: why the last start failed, or that it has not started.
 * Never NULL; free with TS_Free. */
TS_API char *TS_Call(const char *request_json);

/* TS_Reply answers the ask, pick or render event id. Late or unknown ids are ignored. */
TS_API void TS_Reply(long long id, const char *reply_json);

/* TS_Stop stops the core, waiting at most about 10 s. TS_Start may start it again. */
TS_API void TS_Stop(void);

/* TS_Free frees a string from TS_Call or emit. NULL is ignored. */
TS_API void TS_Free(char *p);

#ifdef __cplusplus
}
#endif

#endif /* TRAYSPOOL_CORE_H */
