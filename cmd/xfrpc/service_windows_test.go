//go:build windows

package main

import (
	"github.com/gitpetyr/xfrpc/internal/config"
	"github.com/gitpetyr/xfrpc/internal/wire"
	"golang.org/x/sys/windows/svc"
	"path/filepath"
	"testing"
	"time"
)

func TestServiceStopsWhileOffline(t *testing.T) {
	path := filepath.Join(t.TempDir(), "client.json")
	c := config.Agent{Server: "127.0.0.1:1", ID: "offline", Token: wire.Random(), UUID: "a0123456-1234-1234-1234-123456789abc", ServerName: "localhost"}
	if e := config.Save(path, c); e != nil {
		t.Fatal(e)
	}
	changes := make(chan svc.ChangeRequest, 1)
	statuses := make(chan svc.Status, 3)
	done := make(chan bool, 1)
	go func() {
		specific, code := (&handler{path}).Execute(nil, changes, statuses)
		done <- (!specific && code == 0)
	}()
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	for {
		select {
		case s := <-statuses:
			if s.State == svc.Running {
				changes <- svc.ChangeRequest{Cmd: svc.Stop}
				select {
				case ok := <-done:
					if !ok {
						t.Fatal("stop reported service failure")
					}
					return
				case <-timer.C:
					t.Fatal("offline service did not stop")
				}
			}
		case <-timer.C:
			t.Fatal("service did not report running")
		}
	}
}
