package app

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"go.mau.fi/mautrix-gmessages/pkg/libgm/gmproto"

	"github.com/maxghenis/openmessage/internal/client"
)

func alert(kind gmproto.AlertType) *gmproto.UserAlertEvent {
	return &gmproto.UserAlertEvent{AlertType: kind}
}

// newElsewhereApp is newGapApp with a live connection whose take-backs are
// counted and answered by takeBack.
func newElsewhereApp(t *testing.T, takeBack func(*client.EventHandler) error) (*App, *client.EventHandler, *atomic.Int32) {
	t.Helper()
	delays := googleTakeBackDelays
	googleTakeBackDelays = []time.Duration{20 * time.Millisecond, 20 * time.Millisecond}
	a, _ := newGapApp(t)
	var tries atomic.Int32
	handler := a.BeginGoogleGeneration(&client.Client{}).Handler
	a.Connected.Store(true)
	a.googleSetActive = func(*client.Client) error {
		tries.Add(1)
		return takeBack(handler)
	}
	t.Cleanup(func() {
		a.setClient(nil) // a timer still due finds no connection
		time.Sleep(50 * time.Millisecond)
		googleTakeBackDelays = delays
	})
	return a, handler, &tries
}

func TestAnotherBrowserIsReportedThenTakenBackAndCaughtUp(t *testing.T) {
	a, handler, tries := newElsewhereApp(t, func(h *client.EventHandler) error {
		go h.Handle(alert(gmproto.AlertType_BROWSER_ACTIVE))
		return nil
	})
	googleTakeBackDelays[0] = 200 * time.Millisecond
	handler.Handle(alert(gmproto.AlertType_BROWSER_INACTIVE))
	if status := a.GoogleStatus(); !status.OpenElsewhere || status.LastError == "" {
		t.Fatalf("status = %+v, want open elsewhere with a message", status)
	}
	if tries.Load() != 0 {
		t.Fatal("took the session back at once")
	}
	waitForAllTexts(t, a)
	if status := a.GoogleStatus(); status.OpenElsewhere || status.LastError != "" {
		t.Fatalf("status after take-back = %+v", status)
	}
	if tries.Load() != 1 {
		t.Fatalf("take-backs = %d, want 1", tries.Load())
	}
}

func TestTakeBackIsRepeatedUntilThePhoneConfirms(t *testing.T) {
	var calls atomic.Int32
	a, handler, _ := newElsewhereApp(t, func(h *client.EventHandler) error {
		switch calls.Add(1) {
		case 1:
			return errors.New("offline")
		case 3:
			go h.Handle(alert(gmproto.AlertType_BROWSER_ACTIVE))
		}
		return nil // the second is sent, but nothing comes back
	})
	handler.Handle(alert(gmproto.AlertType_BROWSER_INACTIVE))
	waitForAllTexts(t, a)
	if got := calls.Load(); got != 3 {
		t.Fatalf("take-backs = %d, want 3", got)
	}
}

func TestReplacedConnectionIsNotTakenBack(t *testing.T) {
	a, handler, tries := newElsewhereApp(t, func(*client.EventHandler) error { return nil })
	handler.Handle(alert(gmproto.AlertType_BROWSER_INACTIVE))
	a.BeginGoogleGeneration(&client.Client{})
	if a.GoogleOpenElsewhere() {
		t.Fatal("the new connection inherited the inactive state")
	}
	handler.Handle(alert(gmproto.AlertType_BROWSER_INACTIVE)) // late, from the old one
	time.Sleep(80 * time.Millisecond)
	if tries.Load() != 0 || a.GoogleOpenElsewhere() {
		t.Fatal("acted for a replaced connection")
	}
}

func TestActiveAlertWithoutAnInactiveOneChangesNothing(t *testing.T) {
	a, handler, _ := newElsewhereApp(t, func(*client.EventHandler) error { return nil })
	handler.Handle(alert(gmproto.AlertType_BROWSER_ACTIVE)) // sent on every connect
	if a.reconcileRunning.Load() {
		t.Fatal("started a catch-up")
	}
}

func TestTakeBacksSpreadOutWhileSomeoneKeepsUsingAnotherBrowser(t *testing.T) {
	want := []time.Duration{5 * time.Minute, 10 * time.Minute, 20 * time.Minute, 40 * time.Minute, time.Hour, time.Hour}
	for attempts, delay := range want {
		if got := googleTakeBackDelay(attempts); got != delay {
			t.Fatalf("delay after %d = %v, want %v", attempts, got, delay)
		}
	}
}
