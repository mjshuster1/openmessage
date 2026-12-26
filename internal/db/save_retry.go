package db

import (
	"sync"
	"time"
)

const (
	saveRetryFirst = 2 * time.Second
	saveRetryMax   = time.Minute
	// saveRetryLimit bounds memory while the disk stays full.
	saveRetryLimit = 10_000
)

// saveRetrier holds messages whose write failed (a busy database, a full disk)
// until a later write works. Google delivers a live message once, and catch-up
// looks only above the newest stored one, so a message dropped here is gone.
type saveRetrier struct {
	mu      sync.Mutex // also orders a retry against a newer copy of its message
	pending []*Message
	running bool
	closed  bool
	wake    chan struct{}
	first   time.Duration // tests shorten it
}

// SaveMessage is UpsertMessage for messages that can't be asked for again. On
// failure it returns the error and keeps trying in the background.
func (s *Store) SaveMessage(m *Message) error {
	r := &s.retry
	r.mu.Lock()
	defer r.mu.Unlock()
	err := s.UpsertMessage(m)
	r.forget(m.MessageID) // this copy is newer
	if err == nil || r.closed {
		return err
	}
	if len(r.pending) >= saveRetryLimit {
		r.pending = r.pending[1:]
	}
	queued := *m
	r.pending = append(r.pending, &queued)
	if !r.running {
		r.running = true
		r.wake = make(chan struct{})
		go s.retrySaves(r.wake)
	}
	return err
}

// UnsavedMessages is how many messages are waiting for a write to work.
func (s *Store) UnsavedMessages() int {
	s.retry.mu.Lock()
	defer s.retry.mu.Unlock()
	return len(s.retry.pending)
}

func (r *saveRetrier) forget(messageID string) {
	for i, m := range r.pending {
		if m.MessageID == messageID {
			r.pending = append(r.pending[:i], r.pending[i+1:]...)
			return
		}
	}
}

func (s *Store) retrySaves(closed <-chan struct{}) {
	r := &s.retry
	wait := r.first
	if wait == 0 {
		wait = saveRetryFirst
	}
	for {
		select {
		case <-closed:
			return
		case <-time.After(wait):
		}
		r.mu.Lock()
		if r.closed {
			r.mu.Unlock()
			return
		}
		s.flushSavesLocked()
		if len(r.pending) == 0 {
			r.running = false
			r.mu.Unlock()
			return
		}
		r.mu.Unlock()
		wait = min(wait*2, saveRetryMax)
	}
}

// flushSavesLocked writes pending messages in order, stopping at the first failure.
func (s *Store) flushSavesLocked() {
	r := &s.retry
	for len(r.pending) > 0 {
		m := r.pending[0]
		if s.UpsertMessage(m) != nil {
			// Try the others first next time, so one bad message can't hold them.
			r.pending = append(r.pending[1:], m)
			return
		}
		_ = s.AdvanceConversationRecency(m)
		r.pending = r.pending[1:]
	}
}

// closeSaves makes a last attempt and stops the background retry.
func (s *Store) closeSaves() {
	r := &s.retry
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	s.flushSavesLocked()
	r.closed = true
	if r.running {
		close(r.wake)
	}
}
