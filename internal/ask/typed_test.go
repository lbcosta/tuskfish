package ask

import (
	"fmt"
	"io"
	"os"
	"syscall"
	"testing"
	"unsafe"
)

// terminal opens a pair: what is written on keyboard is read from input, as if
// someone had typed it.
func terminal(t *testing.T) (keyboard, input *os.File) {
	t.Helper()
	keyboard, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = keyboard.Close() })
	var number, unlock int32
	for request, arg := range map[uintptr]*int32{0x80045430: &number, 0x40045431: &unlock} { // TIOCGPTN and TIOCSPTLCK
		if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, keyboard.Fd(), request, uintptr(unsafe.Pointer(arg))); e != 0 {
			t.Fatal(e)
		}
	}
	input, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = input.Close() })
	return keyboard, input
}

// onQuestion types only after the question is on the screen.
type onQuestion struct {
	keyboard io.Writer
	text     string
}

func (o onQuestion) Write(p []byte) (int, error) {
	_, err := io.WriteString(o.keyboard, o.text)
	return len(p), err
}

func TestWhatWasTypedBeforeTheQuestionDoesNotAnswerIt(t *testing.T) {
	keyboard, input := terminal(t)
	if _, err := io.WriteString(keyboard, "\n\nyes\n"); err != nil {
		t.Fatal(err)
	}
	ok, err := New(input, onQuestion{keyboard, "n\n"}).Yes("Do you approve it?")
	if ok || err != nil {
		t.Errorf("an Enter typed before the question approved it: %v, %v", ok, err)
	}
}
