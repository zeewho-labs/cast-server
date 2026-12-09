//go:build darwin && cgo

package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Cocoa

#import <Cocoa/Cocoa.h>
#import <stdlib.h>

@interface CastTrayDelegate : NSObject
@property (nonatomic, copy) NSString *openURL;
@property (nonatomic, copy) NSString *localURL;
@property (nonatomic, strong) NSStatusItem *statusItem;
@end

@implementation CastTrayDelegate

- (void)openRemote:(id)sender {
    if (self.openURL.length > 0) {
        NSURL *u = [NSURL URLWithString:self.openURL];
        if (u != nil) {
            [[NSWorkspace sharedWorkspace] openURL:u];
        }
    }
}

- (void)openLocal:(id)sender {
    if (self.localURL.length > 0) {
        NSURL *u = [NSURL URLWithString:self.localURL];
        if (u != nil) {
            [[NSWorkspace sharedWorkspace] openURL:u];
        }
    }
}

- (void)quitApp:(id)sender {
    [NSApp stop:nil];
    NSEvent *ev = [NSEvent otherEventWithType:NSEventTypeApplicationDefined
                                     location:NSMakePoint(0, 0)
                                modifierFlags:0
                                    timestamp:0
                                 windowNumber:0
                                      context:nil
                                      subtype:0
                                        data1:0
                                        data2:0];
    [NSApp postEvent:ev atStart:YES];
}

@end

static CastTrayDelegate *gTrayDelegate = nil;

static void castTrayRun(const char *openURLCStr, const char *localURLCStr, const char *tooltipCStr) {
    @autoreleasepool {
        NSApplication *app = [NSApplication sharedApplication];
        [app setActivationPolicy:NSApplicationActivationPolicyAccessory];

        CastTrayDelegate *delegate = [[CastTrayDelegate alloc] init];
        delegate.openURL = openURLCStr ? [NSString stringWithUTF8String:openURLCStr] : @"";
        delegate.localURL = localURLCStr ? [NSString stringWithUTF8String:localURLCStr] : @"";

        NSStatusItem *item = [[NSStatusBar systemStatusBar] statusItemWithLength:NSVariableStatusItemLength];
        if (item.button != nil) {
            item.button.title = @"CAST";
            if (tooltipCStr != NULL && tooltipCStr[0] != '\0') {
                item.button.toolTip = [NSString stringWithUTF8String:tooltipCStr];
            }
        }

        NSMenu *menu = [[NSMenu alloc] init];
        NSMenuItem *openItem = [[NSMenuItem alloc] initWithTitle:@"Open" action:@selector(openRemote:) keyEquivalent:@""];
        [openItem setTarget:delegate];
        [menu addItem:openItem];

        NSMenuItem *localItem = [[NSMenuItem alloc] initWithTitle:@"Local" action:@selector(openLocal:) keyEquivalent:@""];
        [localItem setTarget:delegate];
        [menu addItem:localItem];

        [menu addItem:[NSMenuItem separatorItem]];

        NSMenuItem *quitItem = [[NSMenuItem alloc] initWithTitle:@"Quit" action:@selector(quitApp:) keyEquivalent:@""];
        [quitItem setTarget:delegate];
        [menu addItem:quitItem];

        item.menu = menu;
        delegate.statusItem = item;
        gTrayDelegate = delegate;

        [app run];

        [[NSStatusBar systemStatusBar] removeStatusItem:item];
        gTrayDelegate = nil;
    }
}

static void castTrayStop(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (gTrayDelegate != nil) {
            [gTrayDelegate quitApp:nil];
        } else if (NSApp != nil) {
            [NSApp stop:nil];
        }
    });
}
*/
import "C"

import (
	"context"
	"os/exec"
	"runtime"
	"unsafe"
)

func init() {
	// AppKit (NSApplication / NSStatusBar) must run on OS main thread (m=0).
	// Pin goroutine 1 at init time before net.Listen or engine startup can
	// migrate it to another OS thread.
	runtime.LockOSThread()
}

func runTray(ctx context.Context, cancel context.CancelFunc, cfg trayConfig) {
	done := make(chan struct{})
	defer close(done)

	go func() {
		select {
		case <-ctx.Done():
			C.castTrayStop()
		case <-done:
		}
	}()

	cOpen := C.CString(cfg.OpenURL)
	defer C.free(unsafe.Pointer(cOpen))
	cLocal := C.CString(cfg.LocalURL)
	defer C.free(unsafe.Pointer(cLocal))
	cTip := C.CString(cfg.Tooltip)
	defer C.free(unsafe.Pointer(cTip))

	C.castTrayRun(cOpen, cLocal, cTip)
	cancel()
}

func openBrowser(rawURL string) {
	if rawURL == "" {
		return
	}
	_ = exec.Command("open", rawURL).Start()
}
