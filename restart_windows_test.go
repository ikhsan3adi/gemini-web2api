//go:build windows

package main

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ikhsan3adi/gemini-web2api/internal/update"
)

func buildProgram(t *testing.T, exe, body string) {
	t.Helper()
	src := filepath.Join(t.TempDir(), "main.go")
	if err := os.WriteFile(src, []byte("package main\nimport (\"net\"; \"os\")\nfunc main() {"+body+"}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("go", "build", "-o", exe, src).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestAVersionThatDoesNotStartIsRolledBack(t *testing.T) {
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := free.Addr().String()
	_ = free.Close()
	t.Setenv("TEST_ADDR", addr)

	exe := filepath.Join(t.TempDir(), "server.exe")
	buildProgram(t, exe, `_, _ = net.Listen, os.Args; os.Exit(3)`)
	// The previous version serves one connection, then answers on a second and ends.
	buildProgram(t, exe+".old", `l, err := net.Listen("tcp", os.Getenv("TEST_ADDR")); if err != nil { os.Exit(4) }
		for range 2 { c, _ := l.Accept(); _, _ = c.Write([]byte("old")); _ = c.Close() }`)

	err = restartUpdated(&update.Updater{Exe: exe, Current: "1.0.0"}, addr)
	if err == nil || !strings.Contains(err.Error(), "exit status 3") {
		t.Fatalf("the failed start is not reported: %v", err)
	}
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("the previous version is not running: %v", err)
	}
	defer func() { _ = conn.Close() }()
	reply := make([]byte, 3)
	if _, err := conn.Read(reply); err != nil || string(reply) != "old" {
		t.Fatalf("answered %q, %v", reply, err)
	}
}
