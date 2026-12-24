//go:build windows

package daemon

import (
	"os"
	"os/exec"
	"syscall"
)

const (
	winDetachedProcess      = 0x00000008
	winCreateNewProcessGrp  = 0x00000200
)

func setDetachedProcAttr(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: winCreateNewProcessGrp | winDetachedProcess,
	}
}

func shutdownSignals() []os.Signal {
	return []os.Signal{os.Interrupt}
}
