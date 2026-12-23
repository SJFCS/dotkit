package tui

import (
	"io"
	"sync"

	"github.com/charmbracelet/x/ansi"
)

type lockedTerminalWriter struct {
	mu  sync.Mutex
	out io.Writer
}

func newLockedTerminalWriter(out io.Writer) *lockedTerminalWriter {
	return &lockedTerminalWriter{out: out}
}

func (w *lockedTerminalWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.out.Write(p)
}

func (w *lockedTerminalWriter) Read(p []byte) (int, error) {
	if reader, ok := w.out.(io.Reader); ok {
		return reader.Read(p)
	}
	return 0, io.EOF
}

func (w *lockedTerminalWriter) Close() error {
	if closer, ok := w.out.(io.Closer); ok {
		return closer.Close()
	}
	return nil
}

func (w *lockedTerminalWriter) Fd() uintptr {
	if file, ok := w.out.(interface{ Fd() uintptr }); ok {
		return file.Fd()
	}
	return ^uintptr(0)
}

func (w *lockedTerminalWriter) WriteClipboard(text string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	_, _ = io.WriteString(w.out, ansi.SetSystemClipboard(text))
}
