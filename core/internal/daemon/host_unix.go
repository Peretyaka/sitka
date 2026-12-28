//go:build !windows

package daemon

import (
	"context"
	"errors"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
)

const (
	DefaultSocket  = "/run/sitka/sitkad.sock"
	DefaultState   = "/var/lib/sitka"
	permissionHint = "use sudo or join the group sitka"
)

// stateDir creates the directory with accounts and keys, closed to other users.
func stateDir(path string) error { return os.MkdirAll(path, 0o700) }

func dialSocket(ctx context.Context, path string) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, "unix", path)
}

// Listen opens the control socket for root and, if it exists, the group sitka.
// Whoever can open it controls every account of this daemon.
func Listen(path string) (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	if c, err := net.Dial("unix", path); err == nil {
		c.Close()
		return nil, errors.New("sitkad is already running")
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	err = os.Chmod(path, 0o600)
	if g, e := user.LookupGroup("sitka"); e == nil && err == nil {
		gid, _ := strconv.Atoi(g.Gid)
		err = errors.Join(os.Chown(path, -1, gid), os.Chmod(path, 0o660))
	}
	if err != nil {
		ln.Close()
		return nil, err
	}
	return ln, nil
}
