package main

import (
	"fmt"
	"os"
	"os/exec"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32        = windows.NewLazySystemDLL("user32.dll")
	createDesktop = user32.NewProc("CreateDesktopW")
	closeDesktop  = user32.NewProc("CloseDesktop")
)

// genericAll is every right to a desktop, which its creator may ask for.
const genericAll = 0x10000000

// run starts the command on a desktop made for it and waits for it. Go's
// os/exec cannot name a desktop to a new process, so the process is started
// with CreateProcess itself.
func run(arguments []string) (exitCode int, err error) {
	program, err := exec.LookPath(arguments[0])
	if err != nil {
		return 0, err
	}
	desktopName := fmt.Sprintf("troth-apart-%d", os.Getpid())
	desktop, _, failure := createDesktop.Call(uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(desktopName))), 0, 0, 0, genericAll, 0)
	if desktop == 0 {
		return 0, fmt.Errorf("no desktop could be made: %w", failure)
	}
	defer closeDesktop.Call(desktop)

	// A job that ends its processes when this program does, however it ends.
	// A window left running where nobody sees it would never be closed.
	job, err := killingJob()
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(job)

	startup := windows.StartupInfo{
		Desktop:   windows.StringToUTF16Ptr("WinSta0\\" + desktopName),
		Flags:     windows.STARTF_USESTDHANDLES,
		StdInput:  inheritable(os.Stdin),
		StdOutput: inheritable(os.Stdout),
		StdErr:    inheritable(os.Stderr),
	}
	startup.Cb = uint32(unsafe.Sizeof(startup))
	var process windows.ProcessInformation
	commandLine := windows.StringToUTF16Ptr(windows.ComposeCommandLine(arguments))
	// Suspended, so that it is in the job before it can start anything.
	err = windows.CreateProcess(windows.StringToUTF16Ptr(program), commandLine, nil, nil, true,
		windows.CREATE_SUSPENDED|windows.CREATE_UNICODE_ENVIRONMENT, nil, nil, &startup, &process)
	if err != nil {
		return 0, fmt.Errorf("%s could not be started: %w", program, err)
	}
	defer windows.CloseHandle(process.Process)
	defer windows.CloseHandle(process.Thread)
	if err := windows.AssignProcessToJobObject(job, process.Process); err != nil {
		windows.TerminateProcess(process.Process, 1)
		return 0, fmt.Errorf("the command could not be tied to this program: %w", err)
	}
	if _, err := windows.ResumeThread(process.Thread); err != nil {
		return 0, err
	}
	if _, err := windows.WaitForSingleObject(process.Process, windows.INFINITE); err != nil {
		return 0, err
	}
	var code uint32
	if err := windows.GetExitCodeProcess(process.Process, &code); err != nil {
		return 0, err
	}
	return int(code), nil
}

// inheritable returns a file's handle, made one that a new process inherits.
func inheritable(file *os.File) windows.Handle {
	handle := windows.Handle(file.Fd())
	_ = windows.SetHandleInformation(handle, windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT)
	return handle
}

// killingJob makes a job whose processes end when its last handle is closed.
func killingJob() (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, err
	}
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE},
	}
	_, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)))
	if err != nil {
		windows.CloseHandle(job)
		return 0, err
	}
	return job, nil
}
