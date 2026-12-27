package app

import (
	"context"
	"sync"
	"time"

	"github.com/maxghenis/openmessage/internal/client"
)

// Google Messages sends live texts to one browser at a time. When Messages for
// web is opened on another computer the phone tells this session it is inactive
// and may stop sending it texts, while the connection itself stays up. So the
// app says so in its status, takes the session back after a while, and then
// fetches what it missed.

// googleTakeBackDelays spaces the attempts to take the session back. They grow
// so that someone working in Messages for web is interrupted at most once an
// hour, and texts here are never more than about an hour behind.
var googleTakeBackDelays = []time.Duration{
	5 * time.Minute, 10 * time.Minute, 20 * time.Minute, 40 * time.Minute, time.Hour,
}

// googleIdleTakeBackDelay applies when the phone dropped this session for being
// idle: nobody is using another one, so there is nobody to interrupt.
const googleIdleTakeBackDelay = 10 * time.Second

// googleTakeBackQuiet is how long the session must stay ours after a take-back
// before the delays start over.
const googleTakeBackQuiet = 3 * time.Hour

const googleElsewhereMessage = "Google Messages is open on another computer, so new texts may not arrive here. OpenMessage will take over again within the\u00a0hour."

type googleElsewhere struct {
	mu       sync.Mutex
	cli      *client.Client // the connection that was told it is inactive; nil when none
	attempts int
	lastTry  time.Time
	timer    *time.Timer
}

// googleBrowserInactive records that the phone made cli's session inactive.
// idle means it timed out rather than being replaced by another browser.
func (a *App) googleBrowserInactive(cli *client.Client, idle bool) {
	if cli == nil || a.GetClient() != cli {
		return
	}
	e := &a.googleElsewhere
	e.mu.Lock()
	if e.cli == cli {
		e.mu.Unlock()
		return // already waiting to take it back
	}
	e.cli = cli
	if time.Since(e.lastTry) > googleTakeBackQuiet {
		e.attempts = 0
	}
	delay := googleTakeBackDelay(e.attempts)
	if idle && e.attempts == 0 {
		delay = googleIdleTakeBackDelay
	}
	a.scheduleTakeBackLocked(cli, delay)
	e.mu.Unlock()

	a.noteGoogleGap()
	a.Logger.Warn().Bool("idle", idle).Dur("take_back_in", delay).Msg("Google Messages made this session inactive")
	a.emitStatusChange(a.Connected.Load())
}

// googleBrowserActive records that cli's session receives texts (again), and
// fetches what it missed if it had been inactive.
func (a *App) googleBrowserActive(cli *client.Client) {
	e := &a.googleElsewhere
	e.mu.Lock()
	if cli == nil || e.cli != cli {
		e.mu.Unlock()
		return
	}
	e.cli = nil
	if e.timer != nil {
		e.timer.Stop()
		e.timer = nil
	}
	e.mu.Unlock()

	if a.GetClient() != cli {
		return
	}
	a.Logger.Info().Msg("Google Messages session is active again")
	a.StartRecentReconcile("browser_active")
	a.emitStatusChange(a.Connected.Load())
}

// GoogleOpenElsewhere reports whether the current connection is inactive
// because Google Messages is in use in another browser.
func (a *App) GoogleOpenElsewhere() bool {
	cli := a.GetClient()
	a.googleElsewhere.mu.Lock()
	defer a.googleElsewhere.mu.Unlock()
	return cli != nil && a.googleElsewhere.cli == cli
}

func googleTakeBackDelay(attempts int) time.Duration {
	return googleTakeBackDelays[min(attempts, len(googleTakeBackDelays)-1)]
}

func (a *App) scheduleTakeBackLocked(cli *client.Client, delay time.Duration) {
	e := &a.googleElsewhere
	if e.timer != nil {
		e.timer.Stop()
	}
	e.timer = time.AfterFunc(delay, func() { a.takeBackGoogleSession(cli) })
}

// takeBackGoogleSession asks the phone to make cli's session the active one,
// and asks again later unless the phone confirms it. A replaced connection
// needs nothing: connecting makes the new one active.
func (a *App) takeBackGoogleSession(cli *client.Client) {
	if a.GetClient() != cli {
		return
	}
	e := &a.googleElsewhere
	e.mu.Lock()
	if e.cli != cli {
		e.mu.Unlock()
		return
	}
	e.attempts++
	e.lastTry = time.Now()
	a.scheduleTakeBackLocked(cli, googleTakeBackDelay(e.attempts))
	e.mu.Unlock()

	a.Logger.Info().Msg("Taking the Google Messages session back")
	if err := a.setGoogleSessionActive(cli); err != nil {
		a.Logger.Warn().Err(err).Msg("Could not take the Google Messages session back; will try again")
	}
}

func (a *App) setGoogleSessionActive(cli *client.Client) error {
	if a.googleSetActive != nil {
		return a.googleSetActive(cli)
	}
	return cli.GM.SetActiveSession(context.Background())
}
