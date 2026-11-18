#ifndef WB_RUN_POLICY_H
#define WB_RUN_POLICY_H
#include <stdbool.h>
#include <stdint.h>
// Main queue owns this policy; the same functions execute in isolated C tests.
// Kernel state ABI: 0 stopped, 1 starting, 2 running, 3 stopping.
typedef enum { WBRunNone, WBRunStart, WBRunStop, WBRunProbe } WBRunAction;
typedef struct {
    bool desired, busy, probing, restart, ready, observingReady;
    uint64_t generation, operation, probe;
    unsigned failures, probeFailures;
    double retryAt, graceUntil, healthySince, lastReadyAt;
} WBRunPolicy;
static inline void WBRunRequest(WBRunPolicy *p, bool desired) {
    ++p->generation;
    p->desired = desired;
    p->restart = p->ready = p->observingReady = false;
    p->probeFailures = p->failures = 0;
    p->retryAt = p->graceUntil = 0;
    // Do not clear busy/probing: each old operation still owns its completion.
}
static inline void WBRunBackoff(WBRunPolicy *p, double now) {
    p->retryAt = now + (p->failures >= 6 ? 30 : 0.5 * (1U << p->failures));
    if (p->failures < 7) ++p->failures;
}
static inline WBRunAction WBRunNext(WBRunPolicy *p, int state, double now) {
    if (p->busy || state == 1 || state == 3) { p->ready = false; return WBRunNone; }
    if (state == 2 && p->desired && !p->restart) {
        if (p->probing) return WBRunNone;
        p->probing = true;
        p->probe = p->generation;
        return WBRunProbe;
    }
    p->ready = p->observingReady = false;
    if (state == 0 && !p->desired) return WBRunNone;
    if (now < p->retryAt) return WBRunNone;
    p->busy = true;
    p->operation = ++p->generation; // invalidates an old readiness probe
    if (state == 0 && p->desired) {
        p->restart = false;
        p->graceUntil = now + 10;
        return WBRunStart;
    }
    return WBRunStop;
}
static inline bool WBRunFinish(WBRunPolicy *p, uint64_t token,
                               WBRunAction action, bool ok, double now) {
    if (!p->busy || token != p->operation) return false;
    p->busy = false;
    if (token != p->generation) return true; // new intent converges immediately
    if (!ok) WBRunBackoff(p, now);
    else if (action == WBRunStop) {
        p->restart = false;
        if (p->desired) WBRunBackoff(p, now);
    } else {
        // Repeated successful binds followed by immediate Serve failure must not spin.
        WBRunBackoff(p, now);
    }
    return true;
}
static inline bool WBRunProbeFinished(WBRunPolicy *p, uint64_t token,
                                      bool ready, double now) {
    if (!p->probing || token != p->probe) return false;
    p->probing = false;
    if (token != p->generation || !p->desired) return false;
    p->ready = ready;
    if (ready) {
        p->probeFailures = 0;
        p->graceUntil = 0;
        if (!p->observingReady || now <= p->lastReadyAt || now - p->lastReadyAt > 4)
            p->healthySince = now;
        p->observingReady = true;
        p->lastReadyAt = now;
        if (now - p->healthySince >= 10) { p->failures = 0; p->retryAt = 0; }
    } else {
        p->observingReady = false;
        if (now >= p->graceUntil && ++p->probeFailures >= 3) {
            p->restart = true;
            p->probeFailures = 0;
        }
    }
    return true;
}
// Shared by the native panel adapter and isolated tests. A readiness callback
// belongs to one load AND one user/kernel generation, never just a reused port.
static inline bool WBPanelLoadIsCurrent(uint64_t load, uint64_t latestLoad,
                                       uint64_t generation, uint64_t latestGeneration,
                                       bool desired, int state, int port, int currentPort) {
    return load == latestLoad && generation == latestGeneration && desired &&
           state == 2 && port > 0 && port == currentPort;
}
#endif
