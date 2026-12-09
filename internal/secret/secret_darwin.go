// SPDX-License-Identifier: AGPL-3.0-only

package secret

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Security -framework LocalAuthentication -framework AppKit -framework Foundation
#include <stdlib.h>
#import <Security/Security.h>
#import <LocalAuthentication/LocalAuthentication.h>
#import <AppKit/AppKit.h>

static NSMutableDictionary *query(const char *service, const char *account) {
	return [@{
		(__bridge id)kSecClass: (__bridge id)kSecClassGenericPassword,
		(__bridge id)kSecAttrService: [NSString stringWithUTF8String:service],
		(__bridge id)kSecAttrAccount: [NSString stringWithUTF8String:account],
	} mutableCopy];
}

static int kcSet(const char *service, const char *account, const void *data, int n) {
	NSMutableDictionary *q = query(service, account);
	SecItemDelete((__bridge CFDictionaryRef)q);
	q[(__bridge id)kSecValueData] = [NSData dataWithBytes:data length:n];
	return SecItemAdd((__bridge CFDictionaryRef)q, NULL);
}

static int kcGet(const char *service, const char *account, void **out, int *n) {
	NSMutableDictionary *q = query(service, account);
	q[(__bridge id)kSecReturnData] = @YES;
	q[(__bridge id)kSecMatchLimit] = (__bridge id)kSecMatchLimitOne;
	CFTypeRef result = NULL;
	OSStatus st = SecItemCopyMatching((__bridge CFDictionaryRef)q, &result);
	if (st != errSecSuccess) return st;
	NSData *d = (__bridge_transfer NSData *)result;
	*n = (int)d.length;
	*out = malloc(d.length);
	memcpy(*out, d.bytes, d.length);
	return 0;
}

static int kcDelete(const char *service, const char *account) {
	return SecItemDelete((__bridge CFDictionaryRef)query(service, account));
}

static int authenticate(const char *reason) {
	LAContext *ctx = [[LAContext alloc] init];
	if (![ctx canEvaluatePolicy:LAPolicyDeviceOwnerAuthentication error:nil]) return -1;
	dispatch_semaphore_t done = dispatch_semaphore_create(0);
	__block int ok = 0;
	[ctx evaluatePolicy:LAPolicyDeviceOwnerAuthentication
		localizedReason:[NSString stringWithUTF8String:reason]
		reply:^(BOOL success, NSError *err) {
			ok = success ? 1 : 0;
			dispatch_semaphore_signal(done);
		}];
	dispatch_semaphore_wait(done, DISPATCH_TIME_FOREVER);
	return ok;
}

// Touch ID alone, with no "Use Password" button: where a finger does not answer, Myna's own PIN does.
static int askBiometrics(const char *reason) {
	LAContext *ctx = [[LAContext alloc] init];
	ctx.localizedFallbackTitle = @"";
	if (![ctx canEvaluatePolicy:LAPolicyDeviceOwnerAuthenticationWithBiometrics error:nil]) return -1;
	dispatch_semaphore_t done = dispatch_semaphore_create(0);
	__block int ok = 0;
	[ctx evaluatePolicy:LAPolicyDeviceOwnerAuthenticationWithBiometrics
		localizedReason:[NSString stringWithUTF8String:reason]
		reply:^(BOOL success, NSError *err) {
			ok = success ? 1 : 0;
			dispatch_semaphore_signal(done);
		}];
	dispatch_semaphore_wait(done, DISPATCH_TIME_FOREVER);
	return ok;
}

static int hasBiometrics(void) {
	return [[[LAContext alloc] init] canEvaluatePolicy:LAPolicyDeviceOwnerAuthenticationWithBiometrics error:nil] ? 1 : 0;
}

// The concealed and transient types tell clipboard managers and Universal Clipboard history to skip the text.
static long copyConcealed(const char *text) {
	NSPasteboard *pb = [NSPasteboard generalPasteboard];
	[pb clearContents];
	[pb setString:[NSString stringWithUTF8String:text] forType:NSPasteboardTypeString];
	[pb setString:@"" forType:@"org.nspasteboard.ConcealedType"];
	[pb setString:@"" forType:@"org.nspasteboard.TransientType"];
	return [pb changeCount];
}

static void clearIfUnchanged(long count) {
	NSPasteboard *pb = [NSPasteboard generalPasteboard];
	if ([pb changeCount] == count) [pb clearContents];
}
*/
import "C"

import (
	"errors"
	"fmt"
	"time"
	"unsafe"
)

const errSecItemNotFound = -25300

// Saved through Security.framework by this app, so the item's access list trusts only Myna: another program that
// asks for it makes macOS ask the person first.
var Save = func(service, account, value string) error {
	s, a, w := C.CString(service), C.CString(account), C.CString(value)
	defer C.free(unsafe.Pointer(s))
	defer C.free(unsafe.Pointer(a))
	defer C.free(unsafe.Pointer(w))
	if st := C.kcSet(s, a, unsafe.Pointer(w), C.int(len(value))); st != 0 {
		return fmt.Errorf("myna: keychain: %d", int(st))
	}
	return nil
}

var Load = func(service, account string) (string, error) {
	s, a := C.CString(service), C.CString(account)
	defer C.free(unsafe.Pointer(s))
	defer C.free(unsafe.Pointer(a))
	var out unsafe.Pointer
	var n C.int
	if st := C.kcGet(s, a, &out, &n); st != 0 {
		if st == errSecItemNotFound {
			return "", ErrNotFound
		}
		return "", fmt.Errorf("myna: keychain: %d", int(st))
	}
	defer C.free(out)
	return C.GoStringN((*C.char)(out), n), nil
}

var Delete = func(service, account string) error {
	s, a := C.CString(service), C.CString(account)
	defer C.free(unsafe.Pointer(s))
	defer C.free(unsafe.Pointer(a))
	if st := C.kcDelete(s, a); st != 0 && st != errSecItemNotFound {
		return fmt.Errorf("myna: keychain: %d", int(st))
	}
	return nil
}

var AskSystem = func(reason string) error {
	r := C.CString(reason)
	defer C.free(unsafe.Pointer(r))
	switch C.authenticate(r) {
	case 1:
		return nil
	case -1:
		return errors.New("myna: this Mac has no password or Touch ID to confirm it is you")
	default:
		return ErrCancelled
	}
}

var AskTouchID = func(reason string) error {
	r := C.CString(reason)
	defer C.free(unsafe.Pointer(r))
	switch C.askBiometrics(r) {
	case 1:
		return nil
	case -1:
		return ErrNoTouchID
	default:
		return ErrCancelled
	}
}

var HasTouchID = func() bool { return C.hasBiometrics() == 1 }

func Copy(text string) {
	t := C.CString(text)
	defer C.free(unsafe.Pointer(t))
	count := C.copyConcealed(t)
	time.AfterFunc(time.Minute, func() { C.clearIfUnchanged(count) })
}
