package proc

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procGetPackageFamilyName = kernel32.NewProc("GetPackageFamilyName")

// packageFamilyLength is the longest package family name Windows gives, 64
// characters, with the null after it.
const packageFamilyLength = 64 + 1

// PackageFamily is the family of the package process pid runs from, as a
// program installed from the Microsoft Store runs from its own, or "" for one
// that runs from none. A process that exited runs from none, and so does one
// this user may not read, or whose token he may not read, as Windows audio
// runs: it runs as another account, and WSL keeps each user's distributions
// apart, so it runs from none of his.
func PackageFamily(pid int) (string, error) {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) || errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("proc: open process %d: %w", pid, err)
	}
	defer windows.CloseHandle(handle)
	name := make([]uint16, packageFamilyLength)
	length := uint32(len(name))
	code, _, _ := procGetPackageFamilyName.Call(uintptr(handle), uintptr(unsafe.Pointer(&length)), uintptr(unsafe.Pointer(&name[0])))
	switch windows.Errno(code) {
	case windows.ERROR_SUCCESS:
		return windows.UTF16ToString(name), nil
	case windows.APPMODEL_ERROR_NO_PACKAGE, windows.ERROR_ACCESS_DENIED:
		return "", nil
	}
	return "", fmt.Errorf("proc: read the package of process %d: %w", pid, windows.Errno(code))
}
