//go:build darwin && cgo

#import <Foundation/Foundation.h>
#import <IOKit/pwr_mgt/IOPMLib.h>
#import <IOKit/pwr_mgt/IOPM.h>
#include <notify.h>
#include <stdint.h>

extern void hearthHostConstraintsChanged(uintptr_t token,int kind,int value);

@interface HearthHostConstraints : NSObject {
    uintptr_t _token;
    id _thermal;
    int _speedToken;
    NSUInteger _generation;
    BOOL _closed;
}
- (id)initWithToken:(uintptr_t)token;
- (void)sampleSpeed;
- (void)stop;
@end

@implementation HearthHostConstraints
- (id)initWithToken:(uintptr_t)token {
    self = [super init];
    if (!self) return nil;
    _token = token; _speedToken = -1;
    _thermal = [[NSNotificationCenter.defaultCenter addObserverForName:NSProcessInfoThermalStateDidChangeNotification object:nil queue:NSOperationQueue.mainQueue usingBlock:^(NSNotification *note) {
        if (!self->_closed) hearthHostConstraintsChanged(self->_token,1,(int)NSProcessInfo.processInfo.thermalState);
    }] retain];
    int status = notify_register_dispatch(kIOPMCPUPowerNotificationKey,&_speedToken,dispatch_get_main_queue(),^(int value) {
        if (!self->_closed) [self sampleSpeed];
    });
    if (status != NOTIFY_STATUS_OK) _speedToken = -1;
    hearthHostConstraintsChanged(_token,1,(int)NSProcessInfo.processInfo.thermalState);
    [self sampleSpeed];
    return self;
}
- (void)sampleSpeed {
    NSUInteger generation = ++_generation;
    // IOPMCopyCPUPowerStatus can block. A newer notification supersedes an
    // outstanding sample; queued blocks retain this observer through teardown.
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_UTILITY,0),^{
        CFDictionaryRef status = NULL;
        int limit = 100;
        if (IOPMCopyCPUPowerStatus(&status) == kIOReturnSuccess && status) {
            CFTypeRef number = CFDictionaryGetValue(status,CFSTR(kIOPMCPUPowerLimitProcessorSpeedKey));
            if (number && CFGetTypeID(number) == CFNumberGetTypeID()) CFNumberGetValue(number,kCFNumberIntType,&limit);
            CFRelease(status);
        }
        dispatch_async(dispatch_get_main_queue(),^{
            if (!self->_closed && generation == self->_generation) hearthHostConstraintsChanged(self->_token,2,limit);
        });
    });
}
- (void)stop {
    if (_closed) return;
    _closed = YES; ++_generation;
    [NSNotificationCenter.defaultCenter removeObserver:_thermal];
    [_thermal release]; _thermal = nil;
    if (_speedToken >= 0) { notify_cancel(_speedToken); _speedToken = -1; }
}
@end

uintptr_t hearthWatchHostConstraints(uintptr_t token) {
    return (uintptr_t)[[HearthHostConstraints alloc] initWithToken:token];
}
void hearthStopHostConstraints(uintptr_t observer) {
    HearthHostConstraints *value = (HearthHostConstraints *)observer;
    [value stop]; [value release];
}
