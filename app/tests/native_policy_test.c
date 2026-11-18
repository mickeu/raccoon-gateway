#include "../WBAudioRecoveryPolicy.h"
#include "../WBRunPolicy.h"
#include <assert.h>
#include <stdio.h>

static void audio(void) {
    WBAudioRecoveryPolicy p = {0};
    assert(!WBRecoveryMayStart(&p));
    assert(WBRecoverySetDesired(&p, true, false));
    assert(WBRecoveryMayStart(&p));
    // A thrown scheduleBuffer/start error uses this same fault+retry path.
    WBRecoveryFault(&p);
    assert(WBRecoveryScheduleRetry(&p) == 0.5);
    uint64_t g = p.generation;
    assert(!WBRecoverySetDesired(&p, true, false));
    assert(!WBRecoveryRequest(&p, false, false)); // cannot bypass pending retry
    assert(WBRecoveryScheduleRetry(&p) == 0);
    assert(WBRecoveryConsumeRetry(&p, g));
    WBRecoveryFault(&p);
    assert(WBRecoveryScheduleRetry(&p) == 1);
    g = p.generation;
    WBRecoverySetDesired(&p, false, false);
    assert(!WBRecoveryConsumeRetry(&p, g));
    assert(!WBRecoveryRequest(&p, false, false)); // stop + foreground
    assert(!WBRecoveryMayStart(&p)); // stop + background watchdog
    assert(!WBRecoveryDelayedIsCurrent(&p, p.generation, 1, 1));
    WBRecoverySetDesired(&p, true, true);
    WBRecoveryInterruption(&p, true); WBRecoveryFault(&p);
    assert(!WBRecoveryMayStart(&p));
    assert(WBRecoveryScheduleRetry(&p) == 0); // timers cannot grant activation
    WBRecoveryMediaLost(&p); WBRecoveryFault(&p);
    assert(!WBRecoveryRequest(&p, false, false));
    WBRecoveryMediaReset(&p); WBRecoveryFault(&p);
    assert(!WBRecoveryMayStart(&p)); // media reset must preserve interruption
    assert(WBRecoveryRequest(&p, false, false)); // explicit foreground permit
    assert(WBRecoveryMayStart(&p));
    WBRecoveryFault(&p); assert(p.activationPermit);
    assert(WBRecoveryScheduleRetry(&p) > 0);
    assert(WBRecoveryConsumeRetry(&p, p.generation));
    WBRecoveryActivated(&p);
    assert(!p.interrupted && !p.activationPermit);
    assert(!WBRecoveryRequest(&p, true, true)); // don't replace unconfirmed startup
    g = p.generation;
    assert(WBRecoveryDelayedIsCurrent(&p, g, 4, 4));
    assert(!WBRecoveryDelayedIsCurrent(&p, g, 3, 4));
    WBRecoveryFault(&p);
    assert(!WBRecoveryDelayedIsCurrent(&p, g, 4, 4));
    for (int i=0;i<50;i++) {
        double d = WBRecoveryScheduleRetry(&p);
        assert(d > 0 && d <= 30);
        assert(WBRecoveryConsumeRetry(&p, p.generation));
        WBRecoveryFault(&p);
    }
    assert(p.failures == 7);
    for (int i=0;i<=10;i++) assert(WBRecoveryProgress(&p, i, true) == (i==10));
    assert(!WBRecoveryProgress(&p, 11, false));
    assert(!WBRecoveryProgress(&p, 30, true));
    WBRecoveryInterruption(&p, true); WBRecoveryFault(&p);
    WBRecoverySetDesired(&p, false, false);
    WBRecoveryInterruption(&p, false); WBRecoveryFault(&p);
    assert(!WBRecoveryMayStart(&p)); // late Ended never undoes stop
}
static void render(void) {
    WBAudioRenderPolicy r;
    WBRenderReset(&r, 0);
    assert(WBRenderObserve(&r, 1, true, 100) == 0);
    assert(!r.running);
    assert(WBRenderObserve(&r, 2, true, 200) == 1);
    assert(r.running);
    assert(WBRenderObserve(&r, 3, true, 200) == 0 && !r.running);
    assert(WBRenderObserve(&r, 4, false, 0) == 0);
    assert(WBRenderObserve(&r, 5, true, 200) == 0);
    assert(WBRenderObserve(&r, 6, false, 0) == 0);
    assert(WBRenderObserve(&r, 8, true, 200) == -1); // alternation is not progress
    WBRenderReset(&r, 20);
    assert(WBRenderObserve(&r, 21, false, 0) == 0);
    assert(WBRenderObserve(&r, 26, false, 0) == -1);
    WBRenderReset(&r, 0);
    assert(WBRenderObserve(&r, 1, true, 100) == 0);
    assert(WBRenderObserve(&r, 2, true, 200) == 1);
    assert(WBRenderObserve(&r, 3, true, 0) == 0); // sample clock reset
    assert(WBRenderObserve(&r, 4, true, 100) == 1);
    assert(WBRenderObserve(&r, 7, true, 300) == 0); // observation gap
    assert(WBRenderObserve(&r, 8, true, 400) == 1);
}
static void run(void) {
    WBRunPolicy p = {0};
    WBRunRequest(&p, true);
    assert(WBRunNext(&p, 0, 0) == WBRunStart);
    uint64_t g = p.operation;
    WBRunRequest(&p, false); // user stop during blocked start
    assert(WBRunNext(&p, 1, 10) == WBRunNone);
    assert(WBRunFinish(&p, g, WBRunStart, true, 10));
    assert(!p.desired);
    assert(WBRunNext(&p, 2, 10) == WBRunStop);
    g = p.operation;
    for (int i=0;i<200;i++) assert(WBRunNext(&p, 3, i+11) == WBRunNone);
    assert(WBRunFinish(&p, g, WBRunStop, true, 220));
    assert(WBRunNext(&p, 0, 221) == WBRunNone);
    WBRunRequest(&p, true);
    assert(WBRunNext(&p, 0, 222) == WBRunStart);
    assert(WBRunFinish(&p, p.operation, WBRunStart, true, 222));
    assert(WBRunNext(&p, 2, 223) == WBRunProbe);
    g = p.probe;
    WBRunRequest(&p, false);
    assert(WBRunNext(&p, 2, 224) == WBRunStop);
    assert(!WBRunProbeFinished(&p, g, true, 224)); // stale success cannot revive
    assert(!p.ready && !p.desired && !p.probing);
    assert(WBRunFinish(&p, p.operation, WBRunStop, true, 225));
    WBRunRequest(&p, true);
    assert(WBRunNext(&p, 0, 226) == WBRunStart);
    assert(WBRunFinish(&p, p.operation, WBRunStart, true, 226));
    for (int i=0;i<3;i++) {
        assert(WBRunNext(&p, 2, 240+i) == WBRunProbe);
        assert(WBRunProbeFinished(&p, p.probe, false, 240+i));
        assert(p.restart == (i==2));
    }
    assert(WBRunNext(&p, 2, 244) == WBRunStop);
    g = p.operation;
    WBRunRequest(&p, false);
    assert(WBRunFinish(&p, g, WBRunStop, true, 245));
    assert(WBRunNext(&p, 0, 246) == WBRunNone); // recovery cannot override stop
    WBRunRequest(&p, true);
    assert(WBRunNext(&p, 0, 250) == WBRunStart);
    g=p.operation;
    WBRunRequest(&p, false); WBRunRequest(&p, true);
    assert(WBRunFinish(&p, g, WBRunStart, false, 251));
    assert(p.desired && WBRunNext(&p, 0, 251) == WBRunStart);
    assert(WBRunFinish(&p, p.operation, WBRunStart, false, 251));
    assert(WBRunNext(&p, 0, 251.1) == WBRunNone);
    assert(WBRunNext(&p, 0, 252) == WBRunStart);
    assert(WBRunFinish(&p, p.operation, WBRunStart, true, 252));
    for(int i=0;i<=10;i++) {
        assert(WBRunNext(&p, 2, 253+i) == WBRunProbe);
        assert(WBRunProbeFinished(&p, p.probe, true, 253+i));
    }
    assert(p.failures==0 && p.ready);
}
static void panel(void) {
    assert(WBPanelLoadIsCurrent(7, 7, 12, 12, true, 2, 17867, 17867));
    assert(!WBPanelLoadIsCurrent(7, 8, 12, 12, true, 2, 17867, 17867)); // newer load / close
    assert(!WBPanelLoadIsCurrent(7, 7, 12, 13, true, 2, 17867, 17867)); // stop then start, same port
    assert(!WBPanelLoadIsCurrent(7, 7, 12, 12, false, 2, 17867, 17867)); // stop intent, kernel not joined
    for (int state = 0; state < 4; ++state) {
        if (state != 2) assert(!WBPanelLoadIsCurrent(7, 7, 12, 12, true, state, 17867, 17867));
    }
    assert(!WBPanelLoadIsCurrent(7, 7, 12, 12, true, 2, 0, 0));
    assert(!WBPanelLoadIsCurrent(7, 7, 12, 12, true, 2, 17867, 17868));
}
int main(void) { audio(); render(); run(); panel(); puts("PASS audio recovery, render confirmation, coordinator intent/generation/readiness, panel stale-load gates"); return 0; }
