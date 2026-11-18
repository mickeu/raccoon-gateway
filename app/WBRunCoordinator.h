#import <Foundation/Foundation.h>
NS_ASSUME_NONNULL_BEGIN
// All entry points and properties are main-queue-only; no view owns run intent.
@interface WBRunCoordinator : NSObject
+ (instancetype)shared;
@property(nonatomic, readonly) BOOL targetRunning;
@property(nonatomic, readonly) BOOL busy;
@property(nonatomic, readonly) BOOL ready;
@property(nonatomic, readonly) uint64_t generation;
/// Sticky for this user intent, including across automatic retries and probes.
@property(nonatomic, readonly, copy, nullable) NSString *statusMessage;
- (void)beginWithAutoStart:(BOOL)allowAutoStart;
- (void)requestRunning:(BOOL)running;
- (void)recoverOnForeground;
- (void)enteredBackground;
- (void)requestAudioRecovery;
- (void)reconcile;
@end
NS_ASSUME_NONNULL_END
