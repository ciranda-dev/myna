// SPDX-License-Identifier: AGPL-3.0-only

package awake

/*
#cgo LDFLAGS: -framework IOKit -framework CoreFoundation
#include <IOKit/pwr_mgt/IOPMLib.h>

static unsigned int holdAwake(void) {
	IOPMAssertionID id = 0;
	IOPMAssertionCreateWithName(kIOPMAssertPreventUserIdleSystemSleep, kIOPMAssertionLevelOn,
		CFSTR("Myna is uploading or has posts to send"), &id);
	return id;
}

static void letSleep(unsigned int id) { IOPMAssertionRelease(id); }
*/
import "C"

import "sync"

var awake struct {
	sync.Mutex
	id C.uint
}

// Keep stops the Mac from going to sleep on its own while Myna has work pending. The screen can still turn
// off, and closing the lid still sleeps.
func Keep(on bool) {
	awake.Lock()
	defer awake.Unlock()
	switch {
	case on && awake.id == 0:
		awake.id = C.holdAwake()
	case !on && awake.id != 0:
		C.letSleep(awake.id)
		awake.id = 0
	}
}
