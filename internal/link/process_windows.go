package link

import (
	"log"
	"os/exec"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Like Windows' OpenSSH, cmd.exe gets the line verbatim: Go's own argument quoting would break it.
func shellCommand(line string) *exec.Cmd {
	command := exec.Command("cmd.exe")
	command.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd.exe /d /s /c "` + line + `"`, HideWindow: true}
	return command
}

type processTree struct{ job windows.Handle }

// contain puts the command in a job object, so killing the job ends everything it started.
// BREAKAWAY_OK lets a program that asks to outlive its caller do so, as herdr-core's server
// must when a connecting client starts it. Without a job, only the command itself ends.
func contain(command *exec.Cmd, logger *log.Logger) processTree {
	tree, err := newJob(command)
	if err != nil {
		logger.Printf("can't contain %s, so only it ends on hang-up: %v", command.Path, err)
	}
	return tree
}

func newJob(command *exec.Cmd) (processTree, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return processTree{}, err
	}
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{LimitFlags: windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK},
	}
	_, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)))
	if err == nil {
		var process windows.Handle
		process, err = windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(command.Process.Pid))
		if err == nil {
			err = windows.AssignProcessToJobObject(job, process)
			_ = windows.CloseHandle(process)
		}
	}
	if err != nil {
		_ = windows.CloseHandle(job)
		return processTree{}, err
	}
	return processTree{job: job}, nil
}

func (tree processTree) kill() {
	if tree.job != 0 {
		_ = windows.TerminateJobObject(tree.job, 1)
	}
}

func (tree processTree) close() {
	if tree.job != 0 {
		_ = windows.CloseHandle(tree.job)
	}
}
