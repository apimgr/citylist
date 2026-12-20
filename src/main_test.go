package main

import (
	"io"
	"os"
	"strings"
	"testing"
)

func TestBuildEpoch(t *testing.T) {
	previous := BuildEpoch
	t.Cleanup(func() { BuildEpoch = previous })
	tests := []struct {
		name  string
		value string
		want  int64
	}{
		{name: "valid", value: "1763596800", want: 1763596800},
		{name: "empty", value: "", want: 0},
		{name: "invalid", value: "invalid", want: 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			BuildEpoch = test.value
			if got := buildEpoch(); got != test.want {
				t.Fatalf("buildEpoch() = %d, want %d", got, test.want)
			}
		})
	}
}

func TestMainEntrypointHelp(t *testing.T) {
	previousArgs, previousOutput := os.Args, os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("create output pipe: %v", err)
	}
	os.Args = []string{"citylist", "--help"}
	os.Stdout = w
	t.Cleanup(func() {
		os.Args = previousArgs
		os.Stdout = previousOutput
		_ = r.Close()
	})
	main()
	if err := w.Close(); err != nil {
		t.Fatalf("close output pipe: %v", err)
	}
	os.Stdout = previousOutput
	output, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	if !strings.Contains(string(output), "Usage:") {
		t.Fatalf("main() help output missing usage text: %s", output)
	}
}
