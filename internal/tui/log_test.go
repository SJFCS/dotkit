package tui

import (
	"reflect"
	"testing"
)

func TestLineWriterNormalizesProgressAndANSI(t *testing.T) {
	var lines []string
	writer := NewLineWriter(func(line string) {
		lines = append(lines, line)
	})

	if _, err := writer.Write([]byte("\x1b[31m10%\r20%\r\nnext\tline\n")); err != nil {
		t.Fatal(err)
	}
	if got, want := lines, []string{"20%", "next  line"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("lines = %q, want %q", got, want)
	}
}

func TestLogBufferKeepsNewestLines(t *testing.T) {
	buffer := NewLogBuffer(2)
	buffer.Add("one")
	buffer.Add("two")
	buffer.Add("three")

	if got, want := buffer.Lines(), []string{"two", "three"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("lines = %q, want %q", got, want)
	}
}
