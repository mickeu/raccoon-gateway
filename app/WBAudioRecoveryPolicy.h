#ifndef WB_AUDIO_RECOVERY_POLICY_H
#define WB_AUDIO_RECOVERY_POLICY_H
#include <stdbool.h>
#include <stdint.h>

// AudioQueue owns this state. Linux tests execute these same production decisions.
// Interrupted and mediaLost are independent; only explicit user/foreground events
// may authorize activation across a stale interruption. Timers never grant it.
// A failed authorized activation retains its permit for backoff retries; a new
// began, media loss, stop, or successful activation revokes it.
typedef struct {
    bool desired, interrupted, mediaLost, activationPermit, retryPending;
    uint64_t generation;
    unsigned failures;
    bool observing, healthy;
    double healthySince, lastObservation;
} WBAudioRecoveryPolicy;

static inline bool WBRecoveryBlocked(const WBAudioRecoveryPolicy *p) {
    return p->mediaLost || (p->interrupted && !p->activationPermit);
}
static inline bool WBRecoveryMayStart(const WBAudioRecoveryPolicy *p) {
    return p->desired && !WBRecoveryBlocked(p);
}
static inline void WBRecoveryResetHealth(WBAudioRecoveryPolicy *p) {
    p->observing = p->healthy = false;
    p->healthySince = p->lastObservation = 0;
}
static inline void WBRecoveryFault(WBAudioRecoveryPolicy *p) {
    ++p->generation;
    p->retryPending = false;
    WBRecoveryResetHealth(p);
}
// Returns whether AVAudio resources must be discarded and intent applied.
static inline bool WBRecoverySetDesired(WBAudioRecoveryPolicy *p, bool desired,
                                       bool explicitRequest) {
    if (p->desired && desired) return false; // preserve backoff on repeated start
    p->desired = desired;
    p->activationPermit = desired && explicitRequest && !p->mediaLost;
    p->failures = 0;
    WBRecoveryFault(p);
    return true;
}
// Actual engine/player state, NOT the delayed rendering/UI snapshot, decides
// whether a startup needs replacing. Existing backoff is never bypassed.
static inline bool WBRecoveryRequest(WBAudioRecoveryPolicy *p,
                                     bool engineRunning, bool playerPlaying) {
    if (!p->desired || p->mediaLost || (engineRunning && playerPlaying)) return false;
    p->activationPermit = true;
    return !p->retryPending;
}
static inline void WBRecoveryInterruption(WBAudioRecoveryPolicy *p, bool began) {
    p->interrupted = began;
    p->activationPermit = false;
}
static inline void WBRecoveryMediaLost(WBAudioRecoveryPolicy *p) {
    p->mediaLost = true;
    p->activationPermit = false;
}
static inline void WBRecoveryMediaReset(WBAudioRecoveryPolicy *p) {
    p->mediaLost = false; // must not erase an active audio interruption
}
static inline void WBRecoveryActivated(WBAudioRecoveryPolicy *p) {
    p->interrupted = false;
    p->activationPermit = false;
}
// Zero means no retry. The caller captures generation for dispatch_after.
static inline double WBRecoveryScheduleRetry(WBAudioRecoveryPolicy *p) {
    if (!WBRecoveryMayStart(p) || p->retryPending) return 0;
    p->retryPending = true;
    double delay = p->failures >= 6 ? 30.0 : 0.5 * (1U << p->failures);
    if (p->failures < 7) ++p->failures;
    return delay;
}
static inline bool WBRecoveryConsumeRetry(WBAudioRecoveryPolicy *p, uint64_t generation) {
    if (generation != p->generation || !p->retryPending) return false;
    p->retryPending = false;
    return WBRecoveryMayStart(p);
}
// now must be monotonic uptime. Every non-advancing sample or observation gap
// breaks continuity; zero uptime is a valid start, not a sentinel.
static inline bool WBRecoveryProgress(WBAudioRecoveryPolicy *p, double now, bool advanced) {
    if (!advanced || !p->observing || now <= p->lastObservation ||
        now - p->lastObservation > 2.5) p->healthy = false;
    p->observing = true;
    p->lastObservation = now;
    if (!advanced) return false;
    if (!p->healthy) { p->healthy = true; p->healthySince = now; }
    return now - p->healthySince >= 10;
}
// AVAudio render samples are fed by the adapter; decisions execute unchanged in tests.
typedef struct {
    int64_t sample;
    bool hasSample, running;
    double observedAt, progressAt;
} WBAudioRenderPolicy;
static inline void WBRenderReset(WBAudioRenderPolicy *r, double now) {
    *r = (WBAudioRenderPolicy){ .progressAt = now };
}
// 1 = confirmed progress, 0 = awaiting progress, -1 = stalled (rebuild).
static inline int WBRenderObserve(WBAudioRenderPolicy *r, double now,
                                  bool valid, int64_t sample) {
    bool continuous = r->hasSample && now > r->observedAt && now - r->observedAt <= 2.5;
    bool advanced = valid && sample >= 0 && continuous && sample > r->sample;
    if (valid && sample >= 0) {
        // First observation establishes a baseline; it never proves playback.
        if (advanced) r->progressAt = now;
        r->sample = sample;
    }
    r->hasSample = valid && sample >= 0;
    r->observedAt = now;
    r->running = advanced;
    if (!advanced && now - r->progressAt > 5) return -1;
    return advanced ? 1 : 0;
}
static inline bool WBRecoveryDelayedIsCurrent(const WBAudioRecoveryPolicy *p,
                                               uint64_t generation,
                                               uint64_t serial, uint64_t latest) {
    return generation == p->generation && serial == latest && WBRecoveryMayStart(p);
}
#endif
