//go:build windows

package main

import (
	"context"
	"fmt"
	"github.com/gitpetyr/xfrpc/internal/rollinglog"
	"log"
	"os"
	"path/filepath"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const serviceName = "XFRPC"

type handler struct{ path string }

func (h *handler) Execute(args []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- runClient(ctx, h.path) }()
	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for {
		select {
		case e := <-done:
			if e != nil {
				log.Printf("service stopped with error: %v", e)
				return true, 1
			}
			return false, 0
		case r := <-requests:
			switch r.Cmd {
			case svc.Interrogate:
				status <- r.CurrentStatus
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending}
				cancel()
				select {
				case <-done:
				case <-time.After(15 * time.Second):
				}
				return false, 0
			}
		}
	}
}
func platformClient(ctx context.Context, path string) error {
	is, e := svc.IsWindowsService()
	if e != nil {
		return e
	}
	if is {
		if e = os.MkdirAll("logs", 0700); e != nil {
			return e
		}
		w, e := rollinglog.Open(filepath.Join("logs", "client.log"), 5<<20)
		if e != nil {
			return e
		}
		defer w.Close()
		log.SetOutput(w)
		return svc.Run(serviceName, &handler{path})
	}
	return runClient(ctx, path)
}
func serviceCommand(args []string, path string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: xfrpc service -config C:\\xfrpc\\client.json install|start|stop|uninstall|status")
	}
	m, e := mgr.Connect()
	if e != nil {
		return e
	}
	defer m.Disconnect()
	if args[0] == "install" {
		exe, e := os.Executable()
		if e != nil {
			return e
		}
		exe, e = filepath.Abs(exe)
		if e != nil {
			return e
		}
		s, e := m.CreateService(serviceName, exe, mgr.Config{DisplayName: "XFRPC tunnel client", Description: "Persistent reverse TCP tunnel client", StartType: mgr.StartAutomatic, DelayedAutoStart: true, ServiceStartName: "NT AUTHORITY\\LocalService"}, "client", "-config", path)
		if e != nil {
			return e
		}
		defer s.Close()
		if e = s.SetRecoveryActions([]mgr.RecoveryAction{{Type: mgr.ServiceRestart, Delay: 5 * time.Second}, {Type: mgr.ServiceRestart, Delay: 15 * time.Second}, {Type: mgr.ServiceRestart, Delay: time.Minute}}, 86400); e != nil {
			s.Delete()
			return e
		}
		var recoverOnError uint32 = 1
		if e = windows.ChangeServiceConfig2(s.Handle, windows.SERVICE_CONFIG_FAILURE_ACTIONS_FLAG, (*byte)(unsafe.Pointer(&recoverOnError))); e != nil {
			s.Delete()
			return e
		}
		return nil
	}
	s, e := m.OpenService(serviceName)
	if e != nil {
		return e
	}
	defer s.Close()
	switch args[0] {
	case "start":
		return s.Start()
	case "stop":
		_, e = s.Control(svc.Stop)
		return e
	case "uninstall":
		st, e := s.Query()
		if e != nil {
			return e
		}
		if st.State != svc.Stopped {
			return fmt.Errorf("stop the service before uninstalling")
		}
		return s.Delete()
	case "status":
		st, e := s.Query()
		if e == nil {
			fmt.Printf("state=%d\n", st.State)
		}
		return e
	default:
		return fmt.Errorf("unknown service command")
	}
}
