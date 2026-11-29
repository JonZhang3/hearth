//go:build darwin && cgo

#import <AppKit/AppKit.h>
#import <UserNotifications/UserNotifications.h>
#include <stdint.h>
extern void hearthNotificationPermissionResult(uintptr_t token,int authorization,int alert,int sound);

void hearthNotificationPermission(uintptr_t token,int request) {
    if(!NSBundle.mainBundle.bundleIdentifier) {hearthNotificationPermissionResult(token,-1,-1,-1);return;}
    UNUserNotificationCenter *center=UNUserNotificationCenter.currentNotificationCenter;
    void (^read)(void)=^{
        [center getNotificationSettingsWithCompletionHandler:^(UNNotificationSettings *settings){
            hearthNotificationPermissionResult(token,(int)settings.authorizationStatus,(int)settings.alertSetting,(int)settings.soundSetting);
        }];
    };
    if(request) [center requestAuthorizationWithOptions:UNAuthorizationOptionAlert|UNAuthorizationOptionBadge|UNAuthorizationOptionSound completionHandler:^(BOOL granted,NSError *error){
        if(error) NSLog(@"Hearth notification authorization failed: %@",error);
        read();
    }];
    else read();
}

static NSSound *previewSound;
int hearthPlayNotificationSound(void *data,int length,double volume) {
    @autoreleasepool {
    // Call on the application main thread; NSData copies Go-owned input bytes.
    NSData *bytes=[NSData dataWithBytes:data length:length];
    NSSound *next=[[NSSound alloc] initWithData:bytes];
    if(!next) return 0;
    [previewSound stop];[previewSound release];previewSound=next;
    previewSound.volume=volume;
    return [previewSound play]?1:0;
    }
}

int hearthOpenNotificationSettings(void) {
    @autoreleasepool {
    NSString *identifier=NSBundle.mainBundle.bundleIdentifier;
    NSString *url=[NSString stringWithFormat:@"x-apple.systempreferences:com.apple.Notifications-Settings.extension?id=%@",identifier?:@""];
    return [NSWorkspace.sharedWorkspace openURL:[NSURL URLWithString:url]] ? 1 : 0;
    }
}
