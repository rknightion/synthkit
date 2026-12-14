// SPDX-License-Identifier: AGPL-3.0-only

package control

import (
	"context"
	"log"
	"sync"
	"time"

	"github.com/rknightion/synthkit/internal/demosetup"
)

type scheduleStatus struct {
	State string `json:"state"`
	Pairs int    `json:"pairs"`
}

// The run context belongs to the server. Never retain an HTTP request or
// restore permission to submit proposals from a control snapshot.
type guardSchedule struct {
	mu       sync.Mutex
	lifetime context.Context
	cancel   context.CancelFunc
	stops    uint64
	status   scheduleStatus
}

func (s *guardSchedule) snapshot() (scheduleStatus, uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.status
	if v.State == "" {
		v.State = "off"
	}
	return v, s.stops
}

func (s *guardSchedule) stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stops++
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	s.status.State = "off"
}

func (d *demoSetupHandler) start(stops uint64) bool {
	s := &d.schedule
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stops != stops || s.lifetime.Err() != nil {
		return false
	}
	if s.cancel == nil {
		var ctx context.Context
		ctx, s.cancel = context.WithCancel(s.lifetime)
		s.status = scheduleStatus{State: "running"}
		go d.runGuard(ctx)
	}
	return true
}

func (d *demoSetupHandler) runGuard(ctx context.Context) {
	s := &d.schedule
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(10 * time.Minute):
		}
		// Skip a busy interval. No queue, catch-up or concurrent writes.
		if !d.writing.TryLock() {
			continue
		}
		if ctx.Err() != nil {
			d.writing.Unlock()
			return
		}
		call, cancel := context.WithTimeout(ctx, 12*time.Second)
		report, err := d.service.Run(call, "exercise", "")
		ok := err == nil && call.Err() == nil && report.Guard.State == "verified" && report.Guard.Read == "allow" && report.Guard.Edit == "deny"
		cancel()
		s.mu.Lock()
		// Stop may cancel an in-flight probe. A late result never changes
		// the state or counters of a subsequent run.
		if ctx.Err() == nil {
			if !ok {
				s.status.State = "stopped"
				s.cancel()
				s.cancel = nil
				log.Print("WARN scheduled guard exercise stopped. Check the destination and rule before restarting.")
			} else {
				s.status.Pairs++
				log.Print("scheduled demo guard verified Read allow and Edit deny")
			}
		}
		s.mu.Unlock()
		d.writing.Unlock()
		if !ok {
			return
		}
	}
}

func (d *demoSetupHandler) withSchedule(report demosetup.Report) any {
	status, _ := d.schedule.snapshot()
	return struct {
		demosetup.Report
		Schedule scheduleStatus `json:"schedule"`
	}{report, status}
}
