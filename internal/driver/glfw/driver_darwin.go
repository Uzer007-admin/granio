//go:build darwin

package glfw

/*
#import <stdbool.h>

void setDisableDisplaySleep(bool);
double doubleClickInterval();
*/
import "C"
import "time"

func setDisableScreenBlank(disable bool) {
	C.setDisableDisplaySleep(C.bool(disable))
}

func (*gLDriver) DoubleTapDelay() time.Duration {
	return time.Duration(float64(C.doubleClickInterval()) * float64(time.Second)).Truncate(time.Millisecond)
}
