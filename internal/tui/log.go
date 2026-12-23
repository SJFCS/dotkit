package tui

import (
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

const (
	MaxTaskLogLines   = 500
	maxLogLineRunes   = 2000
	maxPartialLogSize = 16 * 1024
)

// LogBuffer is a bounded per-task log store. Oldest lines are dropped first.
type LogBuffer struct {
	lines []string
	limit int
}

func NewLogBuffer(limit int) *LogBuffer {
	if limit <= 0 {
		limit = MaxTaskLogLines
	}
	return &LogBuffer{limit: limit}
}

func (b *LogBuffer) Add(line string) {
	b.lines = append(b.lines, line)
	if len(b.lines) > b.limit {
		drop := len(b.lines) - b.limit
		b.lines = append(b.lines[:0], b.lines[drop:]...)
	}
}

func (b *LogBuffer) Lines() []string {
	return b.lines
}

func (b *LogBuffer) String() string {
	return strings.Join(b.lines, "\n")
}

// LineWriter normalizes process output into clean log lines. ANSI escape
// sequences are stripped and carriage returns follow terminal progress
// semantics: intermediate overwritten text is dropped while CRLF terminates a
// line normally.
type LineWriter struct {
	mu      sync.Mutex
	buf     []byte
	afterCR bool
	onLine  func(string)
}

func NewLineWriter(onLine func(string)) *LineWriter {
	return &LineWriter{onLine: onLine}
}

func (w *LineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	var out []string
	for _, b := range p {
		if w.afterCR {
			w.afterCR = false
			if b == '\n' {
				if line, ok := normalizeLogLine(string(w.buf)); ok {
					out = append(out, line)
				}
				w.buf = w.buf[:0]
				continue
			}
			w.buf = w.buf[:0]
		}
		switch b {
		case '\n':
			if line, ok := normalizeLogLine(string(w.buf)); ok {
				out = append(out, line)
			}
			w.buf = w.buf[:0]
		case '\r':
			w.afterCR = true
		default:
			w.buf = append(w.buf, b)
		}
	}
	if len(w.buf) > maxPartialLogSize {
		start := len(w.buf) - maxPartialLogSize
		for start < len(w.buf) && !utf8.RuneStart(w.buf[start]) {
			start++
		}
		w.buf = append(w.buf[:0], w.buf[start:]...)
	}
	callback := w.onLine
	w.mu.Unlock()

	if callback != nil {
		for _, line := range out {
			callback(line)
		}
	}
	return len(p), nil
}

func (w *LineWriter) Flush() {
	w.mu.Lock()
	line := ""
	ok := false
	if !w.afterCR {
		line, ok = normalizeLogLine(string(w.buf))
	}
	w.buf = w.buf[:0]
	w.afterCR = false
	callback := w.onLine
	w.mu.Unlock()
	if ok && callback != nil {
		callback(line)
	}
}

func normalizeLogLine(raw string) (string, bool) {
	line := ansi.Strip(raw)
	var builder strings.Builder
	builder.Grow(len(line))
	for _, r := range line {
		switch {
		case r == '\t':
			builder.WriteString("  ")
		case r == '\n' || r == '\r':
			builder.WriteByte(' ')
		case r < 0x20 || r == 0x7f || (unicode.IsControl(r) && r != '\u200b'):
			continue
		default:
			builder.WriteRune(r)
		}
	}
	cleaned := strings.TrimRight(builder.String(), " ")
	if strings.TrimSpace(cleaned) == "" {
		return "", false
	}
	if utf8.RuneCountInString(cleaned) > maxLogLineRunes {
		cleaned = ansi.Truncate(cleaned, maxLogLineRunes, "…")
	}
	return cleaned, true
}
