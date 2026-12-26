package app

import (
	"sync"
	"time"
)

// A recent reconcile fills the gap left while the phone or the connection was
// away. It can fail (the phone answers, then goes quiet again), and texts keep
// arriving live meanwhile. So the app remembers where the gap began until one
// reconcile has covered it, and tries again: judging the gap by each thread's
// newest stored text alone would hide it behind the first text to arrive.

// reconcileRetryDelays spaces the retries after a failed reconcile. After the
// last one the gap stays recorded for the next reconnect or phone recovery.
var reconcileRetryDelays = []time.Duration{
	30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute,
	15 * time.Minute, 15 * time.Minute, 15 * time.Minute, 30 * time.Minute, 30 * time.Minute,
}

// reconcileGapMarginMS allows for texts stored slightly out of order.
const reconcileGapMarginMS = 2 * 60 * 1000

type reconcileGap struct {
	mu       sync.Mutex
	sinceMS  int64 // texts from here on may be missing; 0 when none are
	seq      uint64
	again    bool // asked for while another reconcile or a backfill ran
	attempts int
	timer    *time.Timer
	closed   bool
}

// noteGoogleGap records that texts may be missed from now on.
func (a *App) noteGoogleGap() {
	g := &a.reconcileGap
	g.mu.Lock()
	defer g.mu.Unlock()
	g.seq++
	a.openGapLocked()
}

func (a *App) openGapLocked() {
	g := &a.reconcileGap
	if g.sinceMS != 0 || a.Store == nil {
		return // an earlier gap is still open, and covers this one
	}
	latest, err := a.Store.LatestTimestamp("sms")
	if err != nil {
		a.Logger.Warn().Err(err).Msg("Could not record where the Google Messages gap began")
		return
	}
	if latest > 0 {
		g.sinceMS = max(min(latest, time.Now().UnixMilli())-reconcileGapMarginMS, 1)
	}
}

func (a *App) googleGapSince() (sinceMS int64, seq uint64) {
	a.reconcileGap.mu.Lock()
	defer a.reconcileGap.mu.Unlock()
	return a.reconcileGap.sinceMS, a.reconcileGap.seq
}

// startReconcile runs one reconcile in the background. When a reconcile or a
// backfill is already running, it runs after that instead and reports false.
func (a *App) startReconcile(reason string, retry bool) bool {
	g := &a.reconcileGap
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return false
	}
	if !retry {
		g.attempts = 0
	}
	if g.timer != nil {
		g.timer.Stop()
		g.timer = nil
	}
	a.openGapLocked()
	if a.backfillRunning.Load() || !a.reconcileRunning.CompareAndSwap(false, true) {
		g.again = true
		return false
	}
	g.again = false
	go a.reconcileRecentConversations(reason)
	return true
}

// finishReconcile closes the gap after a complete run, or schedules a retry.
func (a *App) finishReconcile(reason string, complete bool, seq uint64) {
	g := &a.reconcileGap
	g.mu.Lock()
	a.reconcileRunning.Store(false)
	if g.closed {
		g.mu.Unlock()
		return
	}
	if complete {
		g.attempts = 0
		if g.seq == seq { // no new gap opened during the run
			g.sinceMS = 0
		}
	}
	if g.again {
		g.mu.Unlock()
		a.startReconcile(reason, false)
		return
	}
	if !complete && g.timer == nil && g.attempts < len(reconcileRetryDelays) {
		delay := reconcileRetryDelays[g.attempts]
		g.attempts++
		g.timer = time.AfterFunc(delay, a.retryReconcile)
		a.Logger.Info().Str("reason", reason).Dur("delay", delay).Msg("Recent reconcile incomplete; will try again")
	}
	g.mu.Unlock()
}

// retryReconcile runs a scheduled retry. While Google or the phone is away it
// does nothing: their return starts a reconcile of its own.
func (a *App) retryReconcile() {
	if !a.Connected.Load() || !a.GooglePhoneResponding() {
		return
	}
	a.startReconcile("retry", true)
}

// runQueuedReconcile starts a reconcile that a backfill held back.
func (a *App) runQueuedReconcile() {
	a.reconcileGap.mu.Lock()
	again := a.reconcileGap.again
	a.reconcileGap.mu.Unlock()
	if again && !a.reconcileRunning.Load() {
		a.startReconcile("after_backfill", false)
	}
}

func (a *App) stopReconcileRetries() {
	g := &a.reconcileGap
	g.mu.Lock()
	defer g.mu.Unlock()
	g.closed = true
	if g.timer != nil {
		g.timer.Stop()
		g.timer = nil
	}
}
