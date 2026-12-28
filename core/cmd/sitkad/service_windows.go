package main

import (
	"context"
	"io"
	"log"
	"log/slog"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows/svc"

	"sitka/internal/daemon"
)

const maxLog = 5 << 20

func asService() bool {
	yes, err := svc.IsWindowsService()
	return err == nil && yes
}

// runService runs under the service manager, which has no console: messages go
// to a file next to the state.
func runService(ctx context.Context) error {
	s := &service{ctx: ctx}
	if err := svc.Run("sitkad", s); err != nil {
		return err
	}
	return s.err
}

type service struct {
	ctx context.Context
	err error
}

func (s *service) Execute(_ []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}
	if f, err := openLog(); err == nil {
		defer f.Close()
		log.SetOutput(f)
	}
	ctx, stop := context.WithCancel(s.ctx)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- run(ctx) }()
	const accepts = svc.AcceptStop | svc.AcceptShutdown
	status <- svc.Status{State: svc.Running, Accepts: accepts}
	for {
		select {
		case s.err = <-done:
			status <- svc.Status{State: svc.StopPending}
			if s.err != nil {
				slog.Error("stopped", "err", s.err)
				return true, 1 // the service manager starts it again
			}
			return false, 0
		case r := <-requests:
			switch r.Cmd {
			case svc.Interrogate:
				status <- r.CurrentStatus
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending}
				stop()
			}
		}
	}
}

func openLog() (io.WriteCloser, error) {
	if err := daemon.PrepareState(daemon.DefaultState); err != nil {
		return nil, err
	}
	path := filepath.Join(daemon.DefaultState, "sitkad.log")
	flags := os.O_CREATE | os.O_APPEND | os.O_WRONLY
	if i, err := os.Stat(path); err == nil && i.Size() > maxLog {
		flags |= os.O_TRUNC
	}
	return os.OpenFile(path, flags, 0o600)
}
