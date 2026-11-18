#include "../WBRunNoticePolicy.h"
#include <assert.h>
#include <stdio.h>
static void retirement(void) {
    for (int observesStopping=0; observesStopping<=1; ++observesStopping) {
        WBRunPolicy p={0}; WBRunNoticeState s={0};
        WBRunRequest(&p,true);
        assert(WBRunNext(&p,0,0)==WBRunStart);
        uint64_t token=p.operation;
        // Real startAsync passes this Go identity even if Go retires before
        // the main-queue completion or the monitor's next tick.
        assert(WBRunNoticeObserveStart(&s,&p,token,41));
        assert(WBRunFinish(&p,token,WBRunStart,true,0));
        if (observesStopping) {
            assert(!WBRunNoticeMayCaptureRetirement(&s,&p,3,41));
            assert(WBRunNext(&p,3,1)==WBRunNone);
        }
        assert(WBRunNoticeMayCaptureRetirement(&s,&p,0,41));
        assert(WBRunNoticeRetirement(&s,&p,0,41,true)==WBRunNoticeRetiredWithError);
        unsigned retained=s.seen;
        assert(WBRunNext(&p,0,2)==WBRunStart);token=p.operation;
        assert(WBRunNoticeAccept(&s,&p,token,WBRunStart,true,false)==WBRunNoticeNone);
        assert(WBRunNoticeObserveStart(&s,&p,token,42));
        assert(WBRunFinish(&p,token,WBRunStart,true,2));
        assert(s.seen==retained); // successor success preserves captured error
        assert(WBRunNoticeRetirement(&s,&p,0,41,true)==WBRunNoticeNone);
        assert(s.runtime==42); // mismatched old generation cannot consume current
        assert(WBRunNoticeRetirement(&s,&p,0,42,true)==WBRunNoticeNone);
        assert(s.seen==retained); // same category stays bounded across recoveries
    }
    WBRunPolicy p={0};WBRunNoticeState s={0};
    WBRunRequest(&p,true);WBRunNoticeObserveRunning(&s,51);
    WBRunRequest(&p,false);WBRunNoticeReset(&s);
    assert(WBRunNext(&p,0,0)==WBRunNone); // no restart after user's stop
    assert(WBRunNoticeRetirement(&s,&p,0,51,true)==WBRunNoticeNone);
    WBRunRequest(&p,true);WBRunNoticeReset(&s);
    assert(WBRunNoticeRetirement(&s,&p,0,51,true)==WBRunNoticeNone); // explicit new intent
    WBRunNoticeObserveRunning(&s,52);
    assert(WBRunNoticeRetirement(&s,&p,0,52,false)==WBRunNoticeNone); // normal exit
    assert(s.seen==0 && s.runtime==0);
    WBRunNoticeObserveRunning(&s,53);s.managedStop=true;
    assert(!WBRunNoticeMayCaptureRetirement(&s,&p,0,53)); // stopAsync owns result
    WBRunRequest(&p,true);WBRunNoticeReset(&s);
    assert(WBRunNext(&p,0,3)==WBRunStart);uint64_t old=p.operation;
    WBRunRequest(&p,false);WBRunNoticeReset(&s);
    WBRunRequest(&p,true);WBRunNoticeReset(&s);
    assert(!WBRunNoticeObserveStart(&s,&p,old,54) && s.runtime==0);
    assert(WBRunFinish(&p,old,WBRunStart,true,3));
    assert(!WBRunNoticeMayCaptureRetirement(&s,&p,0,54));
    assert(WBRunNext(&p,0,4)==WBRunStart);
    assert(WBRunNoticeObserveStart(&s,&p,p.operation,55));
    // The actual kernel can fail while Start's native return is being checked.
    assert(WBRunFinish(&p,p.operation,WBRunStart,false,4));
    assert(WBRunNoticeRetirement(&s,&p,0,55,true)==WBRunNoticeRetiredWithError);
}
int main(void) {
    retirement();
    WBRunPolicy p={0}; WBRunNoticeState s={0};
    WBRunRequest(&p,true);
    assert(WBRunNext(&p,0,0)==WBRunStart);uint64_t token=p.operation;
    // Bad JSON/preparation/bind failures all deliver completed=false + message.
    assert(WBRunNoticeAccept(&s,&p,token,WBRunStart,false,true)==WBRunNoticeStartFailed);
    assert(WBRunFinish(&p,token,WBRunStart,false,0));unsigned saved=s.seen;
    assert(WBRunNext(&p,0,1)==WBRunStart);token=p.operation;
    assert(WBRunNoticeAccept(&s,&p,token,WBRunStart,true,false)==WBRunNoticeNone);
    assert(WBRunFinish(&p,token,WBRunStart,true,1));assert(s.seen==saved);
    assert(WBRunNext(&p,2,2)==WBRunProbe);
    assert(WBRunProbeFinished(&p,p.probe,true,2));assert(s.seen==saved);
    WBRunRequest(&p,false);WBRunNoticeReset(&s);
    assert(WBRunNext(&p,2,3)==WBRunStop);token=p.operation;
    // Go joined all tasks but closeRuntimeData retained a write failure.
    assert(WBRunNoticeAccept(&s,&p,token,WBRunStop,true,true)==WBRunNoticeStoppedWithError);
    assert(WBRunFinish(&p,token,WBRunStop,true,3));
    assert(!p.busy && !p.desired && WBRunNext(&p,0,4)==WBRunNone && s.seen);
    // Old stop callback cannot publish failure or clear a new intent's notice.
    WBRunRequest(&p,true);WBRunNoticeReset(&s);
    assert(WBRunNext(&p,0,5)==WBRunStart);token=p.operation;
    WBRunRequest(&p,false);WBRunRequest(&p,true);
    assert(WBRunNoticeAccept(&s,&p,token,WBRunStart,false,true)==WBRunNoticeNone);
    assert(!s.seen);assert(WBRunFinish(&p,token,WBRunStart,false,6));
    assert(WBRunNext(&p,0,6)==WBRunStart);token=p.operation;
    assert(WBRunNoticeAccept(&s,&p,token,WBRunStart,false,true)==WBRunNoticeStartFailed);
    assert(WBRunFinish(&p,token,WBRunStart,false,6));
    assert(WBRunNoticeAccept(&s,&p,token-1,WBRunStop,true,true)==WBRunNoticeNone);
    // The same intent can retain both a start failure and later close failure;
    // repeated automatic retries do not grow an unbounded message queue.
    assert(WBRunNext(&p,2,8)==WBRunProbe);
    p.probing=false;p.restart=true;
    assert(WBRunNext(&p,2,8)==WBRunStop);token=p.operation;
    assert(WBRunNoticeAccept(&s,&p,token,WBRunStop,true,true)==WBRunNoticeStoppedWithError);
    assert(WBRunNoticeAccept(&s,&p,token,WBRunStop,true,true)==WBRunNoticeNone);
    assert(WBRunFinish(&p,token,WBRunStop,true,8));
    puts("PASS production notice policy: startup failure, join versus persistence error, retry retention, old callbacks, category bound");
    return 0;
}
