#ifndef WB_RUN_NOTICE_POLICY_H
#define WB_RUN_NOTICE_POLICY_H
#include "WBRunPolicy.h"
typedef enum { WBRunNoticeNone, WBRunNoticeStartFailed, WBRunNoticeStopPending,
               WBRunNoticeStoppedWithError, WBRunNoticeRetiredWithError } WBRunNoticeKind;
// Evaluate BEFORE WBRunFinish releases busy. An old callback may still release
// its operation barrier, but may never publish a message for a newer intent.
static inline WBRunNoticeKind WBRunNoticeForResult(const WBRunPolicy *p,
        uint64_t token, WBRunAction action, bool completed, bool hasMessage) {
    if (!p->busy || token != p->operation || token != p->generation) return WBRunNoticeNone;
    if (action == WBRunStart && !completed) return WBRunNoticeStartFailed;
    if (action == WBRunStop && !completed) return WBRunNoticeStopPending;
    if (action == WBRunStop && hasMessage) return WBRunNoticeStoppedWithError;
    return WBRunNoticeNone;
}
typedef struct { unsigned seen; uint64_t runtime; bool managedStop; } WBRunNoticeState;
static inline void WBRunNoticeReset(WBRunNoticeState *s) {
    s->seen = 0; s->runtime = 0; s->managedStop = false;
}
static inline void WBRunNoticeObserveRunning(WBRunNoticeState *s, uint64_t runtime) {
    s->runtime = runtime; s->managedStop = false;
}
static inline bool WBRunNoticeObserveStart(WBRunNoticeState *s,
        const WBRunPolicy *p, uint64_t token, uint64_t runtime) {
    if (runtime == 0 || !p->busy || token != p->operation || token != p->generation) return false;
    WBRunNoticeObserveRunning(s, runtime);
    return true;
}
// Main queue calls this BEFORE WBRunNext can enqueue a successor Start. State 3
// deliberately keeps the observed identity until join has published state 0.
static inline bool WBRunNoticeMayCaptureRetirement(const WBRunNoticeState *s,
        const WBRunPolicy *p, int state, uint64_t runtime) {
    return !p->busy && p->desired && state == 0 && !s->managedStop &&
        s->runtime != 0 && s->runtime == runtime;
}
static inline WBRunNoticeKind WBRunNoticeRetirement(WBRunNoticeState *s,
        const WBRunPolicy *p, int state, uint64_t runtime, bool hasMessage) {
    if (!WBRunNoticeMayCaptureRetirement(s, p, state, runtime)) return WBRunNoticeNone;
    s->runtime = 0; // consume once, including normal exits with no error
    if (!hasMessage || (s->seen & (1U << WBRunNoticeRetiredWithError))) return WBRunNoticeNone;
    s->seen |= 1U << WBRunNoticeRetiredWithError;
    return WBRunNoticeRetiredWithError;
}
static inline WBRunNoticeKind WBRunNoticeAccept(WBRunNoticeState *s,
        const WBRunPolicy *p, uint64_t token, WBRunAction action,
        bool completed, bool hasMessage) {
    WBRunNoticeKind kind = WBRunNoticeForResult(p, token, action, completed, hasMessage);
    if (kind == WBRunNoticeNone || (s->seen & (1U << kind))) return WBRunNoticeNone;
    s->seen |= 1U << kind;
    return kind;
}
// No automatic retry/probe/success clears an unacknowledged notice. The native
// adapter retains the actual NSString; only a new explicit intent or user
// acknowledgement can clear it. This includes failures while the view is hidden.
#endif
