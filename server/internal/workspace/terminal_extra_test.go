package workspace

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestDetectTerminalPreviewPortFromLogAndCommand(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	dir := t.TempDir()
	logPath := filepath.Join(dir, "t1.log")
	if err := os.WriteFile(logPath, []byte("Starting dev server...\n  Local: http://127.0.0.1:"+strconv.Itoa(port)+"/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := detectTerminalPreviewPort("npm run dev", logPath); got != port {
		t.Fatalf("from log = %d, want %d", got, port)
	}
	if got := detectTerminalPreviewPort("node server.js --port "+strconv.Itoa(port), filepath.Join(dir, "missing.log")); got != port {
		t.Fatalf("from command = %d, want %d", got, port)
	}
}

func TestInteractiveTerminalInput(t *testing.T) {
	root := t.TempDir()
	info, err := TerminalStartOpts(root, "bash", true)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer TerminalStop(root, info.ID)
	if !info.Interactive {
		t.Fatalf("interactive flag not set: %+v", info)
	}
	if _, err := TerminalInput(root, info.ID, "echo input-ok-176"); err != nil {
		t.Fatalf("input: %v", err)
	}
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		_, out, _, err := TerminalOutput(root, info.ID, -1)
		if err == nil && strings.Contains(out, "input-ok-176") {
			return
		}
		time.Sleep(80 * time.Millisecond)
	}
	t.Fatalf("interactive bash output did not contain echo result")
}

func TestNonInteractiveTerminalRejectsInput(t *testing.T) {
	root := t.TempDir()
	info, err := TerminalStart(root, "echo hi")
	if err != nil {
		t.Fatal(err)
	}
	defer TerminalStop(root, info.ID)
	if _, err := TerminalInput(root, info.ID, "x"); err == nil {
		t.Fatalf("expected error for non-interactive terminal")
	}
}
