//go:build windows

package platform

import (
	"fmt"

	"golang.org/x/sys/windows"
)

// FileIdentity reads the volume serial number and the file index, which
// together name the file on this machine. The handle asks for no access to
// the content and shares everything, so it never stands in another
// program's way.
func FileIdentity(path string) (string, error) {
	handle, err := openForQuery(path, 0)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(handle)
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return "", ErrNoFileIdentity
	}
	return fmt.Sprintf("volume %08X file %08X%08X", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow), nil
}

// CanWrite asks the system whether this user may write the file, or add a
// file to the folder, by opening it for that and closing it again at once.
// Opening changes nothing; the read-only attribute and the access control
// list both count.
func CanWrite(path string, folder bool) bool {
	access := uint32(windows.GENERIC_WRITE)
	if folder {
		access = windows.FILE_WRITE_DATA // on a folder this bit is FILE_ADD_FILE
	}
	handle, err := openForQuery(path, access)
	if err != nil {
		return false
	}
	windows.CloseHandle(handle)
	return true
}

func openForQuery(path string, access uint32) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	return windows.CreateFile(name, access,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
}
