//go:build windows

package process

import (
	"os"
	"os/exec"
	"slices"
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestHideConsolePreservesInvocation(t *testing.T) {
	for _, conflict := range []uint32{windows.DETACHED_PROCESS, windows.CREATE_NEW_CONSOLE} {
		cmd := &exec.Cmd{SysProcAttr: &syscall.SysProcAttr{
			CreationFlags: conflict | windows.CREATE_NEW_PROCESS_GROUP,
			CmdLine:       "custom command line",
		}}
		HideConsole(cmd)
		got := cmd.SysProcAttr
		if !got.HideWindow || got.CreationFlags != windows.CREATE_NO_WINDOW|windows.CREATE_NEW_PROCESS_GROUP || got.CmdLine != "custom command line" {
			t.Fatalf("unexpected process attributes: %+v", got)
		}
	}
}

func TestHiddenConsoleInheritedByGrandchild(t *testing.T) {
	const name = "ARIADNE_CONSOLE_TEST"
	const arg = "-test.run=^TestHiddenConsoleInheritedByGrandchild$"
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	switch os.Getenv(name) {
	case "child":
		// Simulate an external tool that launches another console executable
		// with no Windows-specific startup flags.
		child := exec.Command(exe, arg)
		child.Env = append(os.Environ(), name+"=grandchild")
		if output, err := child.CombinedOutput(); err != nil {
			t.Fatalf("grandchild: %v: %s", err, output)
		}
	case "grandchild":
		kernel := windows.NewLazySystemDLL("kernel32.dll")
		var pids [16]uint32
		n, _, err := kernel.NewProc("GetConsoleProcessList").Call(uintptr(unsafe.Pointer(&pids[0])), uintptr(len(pids)))
		if n == 0 || n > uintptr(len(pids)) || !slices.Contains(pids[:n], uint32(os.Getppid())) {
			t.Fatalf("expected to share parent console, got %d processes %v: %v", n, pids, err)
		}
		hwnd, _, _ := kernel.NewProc("GetConsoleWindow").Call()
		if hwnd != 0 && windows.IsWindowVisible(windows.HWND(hwnd)) {
			t.Fatal("inherited console is visible")
		}
	default:
		r := Run(t.Context(), []string{exe, arg}, RunOptions{ForThread: true, Env: map[string]string{name: "child"}})
		if r.ExitCode != 0 {
			t.Fatal(r.Stdout, r.Stderr)
		}
	}
}
