package daemon

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wireguard/ipc/namedpipe"
)

const (
	DefaultSocket  = `\\.\pipe\ProtectedPrefix\Administrators\Sitka\sitkad`
	permissionHint = "sign in to this computer in person, not over the network"

	// Accounts and keys: only for the system and administrators.
	stateAccess = "O:BAD:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"
	// Whoever is signed in at this computer controls its networks, as with its
	// Wi-Fi. Access over the network is refused.
	pipeAccess = "O:BAD:PAI(D;;GA;;;NU)(A;;GA;;;SY)(A;;GA;;;BA)(A;;GRGW;;;IU)"
)

var DefaultState = filepath.Join(programData(), "Sitka")

func programData() string {
	dir, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	if err != nil {
		return `C:\ProgramData`
	}
	return dir
}

// PrepareState creates the directory with accounts and keys. Any user may create
// directories in ProgramData, so one that somebody else made is refused.
func PrepareState(path string) error {
	sd, err := windows.SecurityDescriptorFromString(stateAccess)
	if err != nil {
		return err
	}
	attributes := &windows.SecurityAttributes{SecurityDescriptor: sd}
	attributes.Length = uint32(unsafe.Sizeof(*attributes))
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	err = windows.CreateDirectory(name, attributes)
	if err == nil {
		return nil
	}
	if !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return &os.PathError{Op: "mkdir", Path: path, Err: err}
	}
	found, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	owner, _, err := found.Owner()
	if err != nil {
		return err
	}
	if !owner.IsWellKnown(windows.WinBuiltinAdministratorsSid) && !owner.IsWellKnown(windows.WinLocalSystemSid) {
		return fmt.Errorf("%s belongs to somebody else, remove it", path)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
}

func stateDir(path string) error { return PrepareState(path) }

// dialSocket makes sure that the other side is the service and not a program that
// has taken its name.
func dialSocket(ctx context.Context, path string) (net.Conn, error) {
	admins, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return nil, err
	}
	return (&namedpipe.DialConfig{ExpectedOwner: admins}).DialContext(ctx, path)
}

// Listen opens the control pipe. Whoever can open it controls every account of
// this daemon.
func Listen(path string) (net.Listener, error) {
	sd, err := windows.SecurityDescriptorFromString(pipeAccess)
	if err != nil {
		return nil, err
	}
	ln, err := (&namedpipe.ListenConfig{SecurityDescriptor: sd}).Listen(path)
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return nil, errors.New("sitkad is already running, or this is not an administrator")
	}
	return ln, err
}
