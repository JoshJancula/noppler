//go:build darwin

package main

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa
#import <Cocoa/Cocoa.h>

static void setDockIcon(const void *bytes, int length) {
	NSData *data = [NSData dataWithBytes:bytes length:(NSUInteger)length];
	dispatch_async(dispatch_get_main_queue(), ^{
		NSImage *image = [[NSImage alloc] initWithData:data];
		if (image != nil) {
			[NSApp setApplicationIconImage:image];
		}
	});
}
*/
import "C"

import "unsafe"

func applyDockIcon(png []byte) {
	if len(png) == 0 {
		return
	}
	C.setDockIcon(unsafe.Pointer(&png[0]), C.int(len(png)))
}
