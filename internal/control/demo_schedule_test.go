// SPDX-License-Identifier: AGPL-3.0-only

package control

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rknightion/synthkit/internal/demosetup"
)

func checkGuardSchedule(t *testing.T, h *Handler, action, state string, pairs int) {
	t.Helper()
	method, path, body := "GET", demoSetupPath, ""
	if action != "" {
		method, path, body = "POST", path+"/"+action, "{}"
	}
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.SetBasicAuth("control", "access")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var v struct {
		Evaluation demosetup.EvaluationStatus
		Schedule   struct {
			State string
			Pairs int
		}
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil || v.Schedule.State != state || v.Schedule.Pairs != pairs {
		t.Fatalf("%s got %d %s, want %s after %d pairs", action, w.Code, w.Body.String(), state, pairs)
	}
	if action == "stop" && v.Evaluation.State != "unavailable" {
		t.Fatalf("local stop must invalidate Cloud score status: %+v", v.Evaluation)
	}
}

func TestDemoGuardSchedule(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		service := setupFunc(func(ctx context.Context, action, revision string) (demosetup.Report, error) {
			report := demosetup.Report{Enabled: true, Guard: demosetup.GuardStatus{State: "ready"}}
			if action == "exercise" {
				if calls.Add(1) == 2 {
					return report, errors.New("changed policy")
				}
				report.Guard = demosetup.GuardStatus{State: "verified", Read: "allow", Edit: "deny"}
			} else if action != "check" {
				t.Errorf("unexpected action %s", action)
			}
			return report, nil
		})
		h := NewHandler(NewStore(""), nil, "access").SetDemoSetup(t.Context(), service, false)
		checkGuardSchedule(t, h, "", "off", 0)
		checkGuardSchedule(t, h, "start", "running", 0)
		time.Sleep(9 * time.Minute)
		checkGuardSchedule(t, h, "start", "running", 0)
		if calls.Load() != 0 {
			t.Fatal("early exercise")
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		checkGuardSchedule(t, h, "", "running", 1)
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		checkGuardSchedule(t, h, "", "stopped", 1)
		time.Sleep(time.Hour)
		checkGuardSchedule(t, h, "start", "running", 0)
		checkGuardSchedule(t, h, "stop", "off", 0)
		time.Sleep(time.Hour)
		if calls.Load() != 2 {
			t.Fatalf("unexpected retries after stop: %d", calls.Load())
		}
	})
}

func TestGuardScheduleStopCancelsProbe(t *testing.T) {
	for _, shutdown := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			lifetime, shutdownServer := context.WithCancel(t.Context())
			defer shutdownServer()
			started, done := make(chan struct{}), make(chan struct{})
			service := setupFunc(func(ctx context.Context, action, revision string) (demosetup.Report, error) {
				if action == "exercise" {
					close(started)
					<-ctx.Done()
					close(done)
					return demosetup.Report{}, ctx.Err()
				}
				return demosetup.Report{Enabled: true, Guard: demosetup.GuardStatus{State: "ready"}}, nil
			})
			h := NewHandler(NewStore(""), nil, "access").SetDemoSetup(lifetime, service, false)
			checkGuardSchedule(t, h, "start", "running", 0)
			<-started
			if shutdown {
				shutdownServer()
			} else {
				checkGuardSchedule(t, h, "stop", "off", 0)
			}
			synctest.Wait()
			select {
			case <-done:
			default:
				t.Fatal("in-flight exercise survived stop")
			}
			if !shutdown {
				checkGuardSchedule(t, h, "", "off", 0)
			}
			time.Sleep(time.Hour)
		})
	}
}

func TestGuardScheduleStopDuringStart(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var once atomic.Bool
	service := setupFunc(func(ctx context.Context, action, revision string) (demosetup.Report, error) {
		if once.CompareAndSwap(false, true) {
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
				return demosetup.Report{}, ctx.Err()
			}
		}
		return demosetup.Report{Enabled: true, Guard: demosetup.GuardStatus{State: "ready"}}, nil
	})
	h := NewHandler(NewStore(""), nil, "access").SetDemoSetup(t.Context(), service, false)
	response := make(chan int, 1)
	go func() {
		r := httptest.NewRequest("POST", demoSetupPath+"/start", strings.NewReader("{}"))
		r.Header.Set("Content-Type", "application/json")
		r.SetBasicAuth("control", "access")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		response <- w.Code
	}()
	select {
	case <-started:
	case code := <-response:
		t.Fatalf("unexpected start response: %d", code)
	}
	checkGuardSchedule(t, h, "stop", "off", 0)
	close(release)
	if code := <-response; code != 409 {
		t.Fatalf("stale start returned %d", code)
	}
	checkGuardSchedule(t, h, "", "off", 0)
}
