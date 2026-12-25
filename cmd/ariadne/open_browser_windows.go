package main

import (
	"os/exec"

	"github.com/daidr/Ariadne/internal/process"
)

func hideWindow(command *exec.Cmd) {
	process.HideConsole(command)
}
