package main

import (
	"bufio"
	"context"
	"io"
	"strings"
	"testing"
)

func TestDesktopNeedsExplicitLocalChoice(t *testing.T) {
	for input, want := range map[string]int{"": 0, "\n": 0, "1\n": 0, "22\n": 0, "2\n": 1, "\n2\n2\n": 1} {
		calls := 0
		chooseDesktop(context.Background(), console{bufio.NewScanner(strings.NewReader(input)), io.Discard}, func() bool { calls++; return true })
		if calls != want {
			t.Fatalf("input %q enabled desktop %d times", input, calls)
		}
	}
}
