package logx

import (
	"fmt"
	"io"
	"os"
	"syscall"
	"unsafe"
)

type Writer struct {
	w     io.Writer
	err   error
	color bool
}

func NewWriter(w io.Writer) *Writer {
	writer := &Writer{w: w}
	if f, ok := w.(*os.File); ok && os.Getenv("NO_COLOR") == "" {
		var term syscall.Termios
		_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), syscall.TCGETS, uintptr(unsafe.Pointer(&term)))
		writer.color = errno == 0
	}
	return writer
}

var (
	stdout *Writer
	stderr *Writer
)

func Out() *Writer {
	if stdout == nil {
		stdout = NewWriter(os.Stdout)
	}
	return stdout
}

func Err() *Writer {
	if stderr == nil {
		stderr = NewWriter(os.Stderr)
	}
	return stderr
}

func (w *Writer) Write(p []byte) (int, error) {
	n, err := w.w.Write(p)
	if err != nil {
		err = fmt.Errorf("logx: write: %w", err)
		if w.err == nil {
			w.err = err
		}
	}
	return n, err
}

func (w *Writer) Print(s string) {
	_, _ = w.Write([]byte(s))
}

func (w *Writer) Printf(format string, a ...any) {
	w.Print(fmt.Sprintf(format, a...))
}

func (w *Writer) Line(format string, a ...any) {
	w.Printf(format+"\n", a...)
}

func (w *Writer) Err() error {
	return w.err
}

func (w *Writer) status(color, label, format string, args ...any) {
	if w.color {
		label = "\033[0;" + color + "m" + label + "\033[0m"
	}
	w.Line(label+" "+format, args...)
}

func (w *Writer) Infof(format string, args ...any)    { w.status("34", "[+]", format, args...) }
func (w *Writer) Successf(format string, args ...any) { w.status("32", "[ok]", format, args...) }
func (w *Writer) Warnf(format string, args ...any)    { w.status("33", "[!]", format, args...) }

func Info(msg string) { Out().Infof("%s", msg) }
